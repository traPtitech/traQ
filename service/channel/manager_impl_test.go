package channel

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"github.com/golang/mock/gomock"
	"github.com/leandro-lugaresi/hub"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"gorm.io/gorm"

	"github.com/traPtitech/traQ/event"
	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/repository"
	"github.com/traPtitech/traQ/repository/mock_repository"
	"github.com/traPtitech/traQ/testutils"
	"github.com/traPtitech/traQ/utils/jsonutil"
	"github.com/traPtitech/traQ/utils/optional"
	"github.com/traPtitech/traQ/utils/random"
	"github.com/traPtitech/traQ/utils/set"
)

func mustGenerateUUID(version ...int) uuid.UUID { // デフォルトがv7
	v := 7
	if len(version) > 0 {
		v = version[0]
	}
	switch v {
	case 4:
		return uuid.Must(uuid.NewV4())
	case 7:
		return uuid.Must(uuid.NewV7())
	default:
		panic(fmt.Sprintf("unsupported UUID version: %d", v))
	}
}

// Channel and message operations use mocks; other methods remain unimplemented.
type channelTestRepository struct {
	testutils.EmptyTestRepository
	repository.ChannelRepository
	repository.MessageRepository
}

type testMessageCache struct{}

func (testMessageCache) Forget(uuid.UUID) {}

func initCM(t *testing.T, repo repository.ChannelRepository) *managerImpl {
	t.Helper()
	fullRepo, ok := repo.(repository.Repository)
	if !ok {
		fullRepo = channelTestRepository{ChannelRepository: repo}
	}
	h := hub.New()
	t.Cleanup(h.Close)
	return &managerImpl{
		tx:              &testutils.TransactionManager{},
		hub:             h,
		cache:           testMessageCache{},
		R:               fullRepo,
		L:               zap.NewNop(),
		T:               makeTestChannelTree(t),
		MaxChannelDepth: 5,
	}
}

func assertCachedThreadCounts(t *testing.T, tree Tree, id uuid.UUID, visible, total int64) {
	t.Helper()
	ch, err := tree.GetModel(id)
	require.NoError(t, err)
	assert.Equal(t, visible, ch.VisibleThreadCount)
	assert.Equal(t, total, ch.TotalThreadCount)
}

func TestInitChannelManager(t *testing.T) {
	t.Parallel()

	t.Run("repository error", func(t *testing.T) {
		t.Parallel()
		ctrl := gomock.NewController(t)
		repo := mock_repository.NewMockChannelRepository(ctrl)

		mockErr := errors.New("mock error")
		repo.EXPECT().
			GetPublicChannels(gomock.Any()).
			Return(nil, mockErr).
			Times(1)

		_, err := InitChannelManager(channelTestRepository{ChannelRepository: repo}, zap.NewNop(), &testutils.TransactionManager{}, hub.New(), testMessageCache{})
		if assert.Error(t, err) {
			assert.Equal(t, mockErr, errors.Unwrap(err))
		}
	})

	t.Run("bad tree", func(t *testing.T) {
		t.Parallel()
		ctrl := gomock.NewController(t)
		repo := mock_repository.NewMockChannelRepository(ctrl)

		repo.EXPECT().
			GetPublicChannels(gomock.Any()).
			Return([]*model.Channel{
				{ID: cABC, Name: "c", ParentID: cAB, Topic: "", IsForced: false, Type: model.ChannelTypePublic, IsVisible: true},
				{ID: cABCD, Name: "d", ParentID: cABC, Topic: "", IsForced: false, Type: model.ChannelTypePublic, IsVisible: true},
				{ID: cABCE, Name: "e", ParentID: cABC, Topic: "", IsForced: false, Type: model.ChannelTypePublic, IsVisible: true},
			}, nil).
			Times(1)

		_, err := InitChannelManager(channelTestRepository{ChannelRepository: repo}, zap.NewNop(), &testutils.TransactionManager{}, hub.New(), testMessageCache{})
		assert.Error(t, err)
	})

	t.Run("success", func(t *testing.T) {
		t.Parallel()
		ctrl := gomock.NewController(t)
		repo := mock_repository.NewMockChannelRepository(ctrl)

		repo.EXPECT().
			GetPublicChannels(gomock.Any()).
			Return([]*model.Channel{}, nil).
			Times(1)

		m, err := InitChannelManager(channelTestRepository{ChannelRepository: repo}, zap.NewNop(), &testutils.TransactionManager{}, hub.New(), testMessageCache{})
		if assert.NoError(t, err) {
			assert.NotNil(t, m)
		}
	})

	t.Run("success (cached thread counts)", func(t *testing.T) {
		t.Parallel()
		ctrl := gomock.NewController(t)
		repo := mock_repository.NewMockChannelRepository(ctrl)
		channel := &model.Channel{
			ID:                 cA,
			Name:               "a",
			Type:               model.ChannelTypePublic,
			IsVisible:          true,
			VisibleThreadCount: 1,
			TotalThreadCount:   2,
		}

		repo.EXPECT().
			GetPublicChannels(gomock.Any()).
			Return([]*model.Channel{channel}, nil).
			Times(1)

		cm, err := InitChannelManager(channelTestRepository{ChannelRepository: repo}, zap.NewNop(), &testutils.TransactionManager{}, hub.New(), testMessageCache{})
		require.NoError(t, err)
		tree := cm.PublicChannelTree(context.TODO())
		assertCachedThreadCounts(t, tree, channel.ID, 1, 2)
		assert.Contains(t, string(tree.CachedJSON(false)), `"threadCount":1`)
		assert.Contains(t, string(tree.CachedJSON(true)), `"threadCount":2`)

		ch, err := cm.GetChannelFromPath(context.TODO(), channel.Name)
		require.NoError(t, err)
		assert.Equal(t, channel.ID, ch.ID)
		assert.Equal(t, channel.VisibleThreadCount, ch.VisibleThreadCount)
		assert.Equal(t, channel.TotalThreadCount, ch.TotalThreadCount)
	})
}

func TestManagerImpl_GetChannel(t *testing.T) {
	t.Parallel()

	must := func(c *model.Channel, _ error) *model.Channel { return c }

	t.Run("success", func(t *testing.T) {
		t.Parallel()
		ctrl := gomock.NewController(t)
		repo := mock_repository.NewMockChannelRepository(ctrl)
		cm := initCM(t, repo)

		dm1 := &model.Channel{
			ID:        uuid.NewV3(uuid.Nil, "c 1-1"),
			Name:      "a",
			ParentID:  dmChannelRootUUID,
			IsForced:  false,
			Type:      model.ChannelTypeDM,
			IsVisible: true,
		}

		repo.EXPECT().
			GetChannel(gomock.Any(), dm1.ID).
			Return(dm1, nil).
			Times(1)

		cases := []struct {
			ID  uuid.UUID
			Exp *model.Channel
		}{
			{ID: cABFA, Exp: must(cm.PublicChannelTree(context.TODO()).GetModel(cABFA))},
			{ID: cABB, Exp: must(cm.PublicChannelTree(context.TODO()).GetModel(cABB))},
			{ID: dm1.ID, Exp: dm1},
		}
		for i, c := range cases {
			t.Run(strconv.Itoa(i), func(t *testing.T) {
				ch, err := cm.GetChannel(context.TODO(), c.ID)
				if assert.NoError(t, err) {
					assert.EqualValues(t, c.Exp, ch)
				}
			})
		}
	})

	t.Run("ErrChannelNotFound", func(t *testing.T) {
		t.Parallel()
		ctrl := gomock.NewController(t)
		repo := mock_repository.NewMockChannelRepository(ctrl)
		cm := initCM(t, repo)

		repo.EXPECT().
			GetChannel(gomock.Any(), cNotFound).
			Return(nil, repository.ErrNotFound).
			Times(1)

		_, err := cm.GetChannel(context.TODO(), cNotFound)
		assert.EqualError(t, err, ErrChannelNotFound.Error())
	})

	t.Run("repository error", func(t *testing.T) {
		t.Parallel()
		ctrl := gomock.NewController(t)
		repo := mock_repository.NewMockChannelRepository(ctrl)
		cm := initCM(t, repo)

		mockErr := errors.New("mock error")
		repo.EXPECT().
			GetChannel(gomock.Any(), cNotFound).
			Return(nil, mockErr).
			Times(1)

		_, err := cm.GetChannel(context.TODO(), cNotFound)
		if assert.Error(t, err) {
			assert.Equal(t, mockErr, errors.Unwrap(err))
		}
	})
}

func TestManagerImpl_CreatePublicChannel(t *testing.T) {
	t.Parallel()

	t.Run("ErrInvalidChannelName", func(t *testing.T) {
		t.Parallel()
		ctrl := gomock.NewController(t)
		repo := mock_repository.NewMockChannelRepository(ctrl)
		cm := initCM(t, repo)

		cases := []string{
			"ああああ",
		}
		for _, name := range cases {
			_, err := cm.CreatePublicChannel(context.TODO(), name, uuid.Nil, uuid.Nil)
			assert.EqualError(t, err, ErrInvalidChannelName.Error())
		}
	})

	t.Run("ErrChannelNameConflicts", func(t *testing.T) {
		t.Parallel()
		ctrl := gomock.NewController(t)
		repo := mock_repository.NewMockChannelRepository(ctrl)
		cm := initCM(t, repo)

		cases := []struct {
			Name   string
			Parent uuid.UUID
		}{
			{Name: "a", Parent: uuid.Nil},
			{Name: "b", Parent: cA},
			{Name: "d", Parent: cA},
			{Name: "c", Parent: cAB},
			{Name: "f", Parent: cAB},
			{Name: "b", Parent: cAB},
			{Name: "e", Parent: uuid.Nil},
		}
		for _, ch := range cases {
			_, err := cm.CreatePublicChannel(context.TODO(), ch.Name, ch.Parent, uuid.Nil)
			assert.EqualError(t, err, ErrChannelNameConflicts.Error())
		}
	})

	t.Run("ErrInvalidParentChannel", func(t *testing.T) {
		t.Parallel()
		ctrl := gomock.NewController(t)
		repo := mock_repository.NewMockChannelRepository(ctrl)
		cm := initCM(t, repo)

		cases := []struct {
			Name   string
			Parent uuid.UUID
		}{
			{Name: "b", Parent: cNotFound},
		}
		for _, c := range cases {
			_, err := cm.CreatePublicChannel(context.TODO(), c.Name, c.Parent, uuid.Nil)
			assert.EqualError(t, err, ErrInvalidParentChannel.Error())
		}
	})

	t.Run("ErrChannelArchived", func(t *testing.T) {
		t.Parallel()
		ctrl := gomock.NewController(t)
		repo := mock_repository.NewMockChannelRepository(ctrl)
		cm := initCM(t, repo)

		cases := []struct {
			Name   string
			Parent uuid.UUID
		}{
			{Name: "a", Parent: cABB},
			{Name: "a", Parent: cABBC},
		}
		for _, c := range cases {
			_, err := cm.CreatePublicChannel(context.TODO(), c.Name, c.Parent, uuid.Nil)
			assert.EqualError(t, err, ErrChannelArchived.Error())
		}
	})

	t.Run("ErrTooDeepChannel", func(t *testing.T) {
		t.Parallel()
		ctrl := gomock.NewController(t)
		repo := mock_repository.NewMockChannelRepository(ctrl)
		cm := initCM(t, repo)

		cases := []struct {
			Name   string
			Parent uuid.UUID
		}{
			{Name: "a", Parent: cEFGHI},
		}
		for _, c := range cases {
			_, err := cm.CreatePublicChannel(context.TODO(), c.Name, c.Parent, uuid.Nil)
			assert.EqualError(t, err, ErrTooDeepChannel.Error())
		}
	})

	t.Run("ErrChannelNameConflictsWithThread", func(t *testing.T) {
		t.Parallel()
		ctrl := gomock.NewController(t)
		repo := mock_repository.NewMockChannelRepository(ctrl)
		cm := initCM(t, repo)

		repo.EXPECT().
			CreateChannel(gomock.Any(), gomock.Any(), gomock.Any(), model.ChannelTypePublic).
			Return(nil, fmt.Errorf("duplicate: %w", repository.ErrAlreadyExists)).
			Times(1)

		_, err := cm.CreatePublicChannel(context.TODO(), "a", cA, uuid.Nil)
		require.ErrorIs(t, err, ErrChannelNameConflicts)
	})

	t.Run("repository error", func(t *testing.T) {
		t.Parallel()
		ctrl := gomock.NewController(t)
		repo := mock_repository.NewMockChannelRepository(ctrl)
		cm := initCM(t, repo)

		mockErr := errors.New("mock error")
		repo.EXPECT().
			CreateChannel(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).
			Return(nil, mockErr).
			AnyTimes()

		_, err := cm.CreatePublicChannel(context.TODO(), "test", uuid.Nil, uuid.Nil)
		if assert.Error(t, err) {
			assert.Equal(t, mockErr, errors.Unwrap(err))
		}
	})

	t.Run("success", func(t *testing.T) {
		t.Parallel()

		cases := []struct {
			Name    string
			Parent  uuid.UUID
			Creator uuid.UUID
		}{
			{Name: "test1", Parent: uuid.Nil, Creator: cA},
			{Name: "test1", Parent: cA, Creator: cAB},
			{Name: "test2", Parent: cA, Creator: cABC},
			{Name: "test2", Parent: cEFGJ, Creator: cABCD},
		}

		for _, uuidVersion := range []int{4, 7} {
			t.Run(fmt.Sprintf("UUIDv%d", uuidVersion), func(t *testing.T) {
				t.Parallel()
				for i, c := range cases {
					t.Run(strconv.Itoa(i), func(t *testing.T) {
						ctrl := gomock.NewController(t)
						repo := mock_repository.NewMockChannelRepository(ctrl)
						cm := initCM(t, repo)

						cid := mustGenerateUUID(uuidVersion)
						createdAt := time.Now()
						expected := &model.Channel{
							ID:         cid,
							Name:       c.Name,
							ParentID:   c.Parent,
							CreatorID:  c.Creator,
							UpdaterID:  c.Creator,
							Type:       model.ChannelTypePublic,
							IsForced:   false,
							IsVisible:  true,
							CreatedAt:  createdAt,
							UpdatedAt:  createdAt,
							DeletedAt:  gorm.DeletedAt{},
							ChildrenID: make([]uuid.UUID, 0),
						}

						repo.EXPECT().
							CreateChannel(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).
							Return(expected, nil).
							AnyTimes()

						if c.Parent != uuid.Nil {
							repo.EXPECT().
								RecordChannelEvent(gomock.Any(), c.Parent, model.ChannelEventChildCreated, gomock.Eq(model.ChannelEventDetail{
									"userId":    c.Creator,
									"channelId": cid,
								}), createdAt).
								Return(nil).
								Times(1)
						}

						ch, err := cm.CreatePublicChannel(context.TODO(), c.Name, c.Parent, c.Creator)
						cm.P.Wait()
						if assert.NoError(t, err) {
							assert.Equal(t, expected, ch)
							assert.True(t, cm.PublicChannelTree(context.TODO()).IsChannelPresent(cid))
						}
					})
				}
			})
		}
	})
}

func TestManagerImpl_CreateThreadChannel(t *testing.T) {
	t.Parallel()

	t.Run("invalid name", func(t *testing.T) {
		t.Parallel()
		ctrl := gomock.NewController(t)
		cm := initCM(t, channelTestRepository{
			ChannelRepository: mock_repository.NewMockChannelRepository(ctrl),
			MessageRepository: mock_repository.NewMockMessageRepository(ctrl),
		})

		th, err := cm.CreateThreadChannel(context.Background(), "a/b", mustGenerateUUID(), mustGenerateUUID())
		require.ErrorIs(t, err, ErrInvalidChannelName)
		assert.Nil(t, th)
	})

	for _, version := range []int{4, 7} {
		t.Run(fmt.Sprintf("UUIDv%d", version), func(t *testing.T) {
			t.Parallel()

			t.Run("parent message not found", func(t *testing.T) {
				t.Parallel()
				ctrl := gomock.NewController(t)
				channels := mock_repository.NewMockChannelRepository(ctrl)
				messages := mock_repository.NewMockMessageRepository(ctrl)
				cm := initCM(t, channelTestRepository{
					ChannelRepository: channels,
					MessageRepository: messages,
				})

				mid, uid := mustGenerateUUID(version), mustGenerateUUID(version)
				ctx := context.Background()

				messages.EXPECT().
					GetMessageByID(gomock.Any(), mid).
					Return(nil, repository.ErrNotFound)

				th, err := cm.CreateThreadChannel(ctx, "thread", mid, uid)
				require.ErrorIs(t, err, ErrParentMessageNotFound)
				assert.Nil(t, th)
			})

			t.Run("message lookup failure", func(t *testing.T) {
				t.Parallel()
				ctrl := gomock.NewController(t)
				channels := mock_repository.NewMockChannelRepository(ctrl)
				messages := mock_repository.NewMockMessageRepository(ctrl)
				cm := initCM(t, channelTestRepository{
					ChannelRepository: channels,
					MessageRepository: messages,
				})

				mid, uid := mustGenerateUUID(version), mustGenerateUUID(version)
				ctx := context.Background()

				mockErr := errors.New("database unavailable")

				messages.EXPECT().
					GetMessageByID(gomock.Any(), mid).
					Return(nil, mockErr)

				th, err := cm.CreateThreadChannel(ctx, "thread", mid, uid)
				require.ErrorIs(t, err, mockErr)
				assert.Nil(t, th)
			})

			t.Run("root parent", func(t *testing.T) {
				t.Parallel()
				ctrl := gomock.NewController(t)
				channels := mock_repository.NewMockChannelRepository(ctrl)
				messages := mock_repository.NewMockMessageRepository(ctrl)
				cm := initCM(t, channelTestRepository{
					ChannelRepository: channels,
					MessageRepository: messages,
				})

				mid, uid := mustGenerateUUID(version), mustGenerateUUID(version)
				ctx := context.Background()

				messages.EXPECT().
					GetMessageByID(gomock.Any(), mid).
					Return(&model.Message{ID: mid, ChannelID: uuid.Nil}, nil)

				th, err := cm.CreateThreadChannel(ctx, "thread", mid, uid)
				require.ErrorIs(t, err, ErrInvalidParentChannel)
				assert.Nil(t, th)
			})

			t.Run("parent channel not found", func(t *testing.T) {
				t.Parallel()
				ctrl := gomock.NewController(t)
				channels := mock_repository.NewMockChannelRepository(ctrl)
				messages := mock_repository.NewMockMessageRepository(ctrl)
				cm := initCM(t, channelTestRepository{
					ChannelRepository: channels,
					MessageRepository: messages,
				})

				mid, uid := mustGenerateUUID(version), mustGenerateUUID(version)
				ctx := context.Background()

				messages.EXPECT().
					GetMessageByID(gomock.Any(), mid).
					Return(&model.Message{ID: mid, ChannelID: cNotFound}, nil)

				channels.EXPECT().
					GetChannel(gomock.Any(), cNotFound).
					Return(nil, repository.ErrNotFound)

				th, err := cm.CreateThreadChannel(ctx, "thread", mid, uid)
				require.ErrorIs(t, err, ErrChannelNotFound)
				assert.Nil(t, th)
			})

			t.Run("parent lookup failure", func(t *testing.T) {
				t.Parallel()
				ctrl := gomock.NewController(t)
				channels := mock_repository.NewMockChannelRepository(ctrl)
				messages := mock_repository.NewMockMessageRepository(ctrl)
				cm := initCM(t, channelTestRepository{
					ChannelRepository: channels,
					MessageRepository: messages,
				})

				mid, uid := mustGenerateUUID(version), mustGenerateUUID(version)
				ctx := context.Background()

				mockErr := errors.New("database unavailable")

				messages.EXPECT().
					GetMessageByID(gomock.Any(), mid).
					Return(&model.Message{ID: mid, ChannelID: cNotFound}, nil)

				channels.EXPECT().
					GetChannel(gomock.Any(), cNotFound).
					Return(nil, mockErr)

				th, err := cm.CreateThreadChannel(ctx, "thread", mid, uid)
				require.ErrorIs(t, err, mockErr)
				assert.Nil(t, th)
			})

			t.Run("cached parent missing in DB", func(t *testing.T) {
				t.Parallel()
				ctrl := gomock.NewController(t)
				channels := mock_repository.NewMockChannelRepository(ctrl)
				messages := mock_repository.NewMockMessageRepository(ctrl)
				cm := initCM(t, channelTestRepository{
					ChannelRepository: channels,
					MessageRepository: messages,
				})

				mid, uid := mustGenerateUUID(version), mustGenerateUUID(version)
				ctx := context.Background()

				messages.EXPECT().
					GetMessageByID(gomock.Any(), mid).
					Return(&model.Message{ID: mid, ChannelID: cA}, nil)

				channels.EXPECT().
					GetChannel(gomock.Any(), cA).
					Return(nil, repository.ErrNotFound)

				th, err := cm.CreateThreadChannel(ctx, "thread", mid, uid)
				require.ErrorIs(t, err, ErrChannelNotFound)
				assert.Nil(t, th)
			})

			t.Run("cached parent archived in DB", func(t *testing.T) {
				t.Parallel()
				ctrl := gomock.NewController(t)
				channels := mock_repository.NewMockChannelRepository(ctrl)
				messages := mock_repository.NewMockMessageRepository(ctrl)
				cm := initCM(t, channelTestRepository{
					ChannelRepository: channels,
					MessageRepository: messages,
				})

				mid, uid := mustGenerateUUID(version), mustGenerateUUID(version)
				ctx := context.Background()

				messages.EXPECT().
					GetMessageByID(gomock.Any(), mid).
					Return(&model.Message{ID: mid, ChannelID: cA}, nil)

				channels.EXPECT().
					GetChannel(gomock.Any(), cA).
					Return(&model.Channel{ID: cA, Type: model.ChannelTypePublic, IsVisible: false}, nil)

				th, err := cm.CreateThreadChannel(ctx, "thread", mid, uid)
				require.ErrorIs(t, err, ErrChannelArchived)
				assert.Nil(t, th)
			})

			t.Run("thread parent outside tree", func(t *testing.T) {
				t.Parallel()
				ctrl := gomock.NewController(t)
				channels := mock_repository.NewMockChannelRepository(ctrl)
				messages := mock_repository.NewMockMessageRepository(ctrl)
				cm := initCM(t, channelTestRepository{
					ChannelRepository: channels,
					MessageRepository: messages,
				})

				mid, uid := mustGenerateUUID(version), mustGenerateUUID(version)
				ctx := context.Background()

				messages.EXPECT().
					GetMessageByID(gomock.Any(), mid).
					Return(&model.Message{ID: mid, ChannelID: cNotFound}, nil)

				channels.EXPECT().
					GetChannel(gomock.Any(), cNotFound).
					Return(&model.Channel{ID: cNotFound, Type: model.ChannelTypeThread, IsVisible: true}, nil)

				th, err := cm.CreateThreadChannel(ctx, "thread", mid, uid)
				require.ErrorIs(t, err, ErrChannelThreadParent)
				assert.Nil(t, th)
			})

			t.Run("DM parent", func(t *testing.T) {
				t.Parallel()
				ctrl := gomock.NewController(t)
				channels := mock_repository.NewMockChannelRepository(ctrl)
				messages := mock_repository.NewMockMessageRepository(ctrl)
				cm := initCM(t, channelTestRepository{
					ChannelRepository: channels,
					MessageRepository: messages,
				})

				mid, uid := mustGenerateUUID(version), mustGenerateUUID(version)
				ctx := context.Background()

				messages.EXPECT().
					GetMessageByID(gomock.Any(), mid).
					Return(&model.Message{ID: mid, ChannelID: cNotFound}, nil)

				channels.EXPECT().
					GetChannel(gomock.Any(), cNotFound).
					Return(&model.Channel{ID: cNotFound, Type: model.ChannelTypeDM, IsVisible: true}, nil)

				th, err := cm.CreateThreadChannel(ctx, "thread", mid, uid)
				require.ErrorIs(t, err, ErrInvalidParentChannel)
				assert.Nil(t, th)
			})

			t.Run("archived parent", func(t *testing.T) {
				t.Parallel()
				ctrl := gomock.NewController(t)
				channels := mock_repository.NewMockChannelRepository(ctrl)
				messages := mock_repository.NewMockMessageRepository(ctrl)
				cm := initCM(t, channelTestRepository{
					ChannelRepository: channels,
					MessageRepository: messages,
				})

				mid, uid := mustGenerateUUID(version), mustGenerateUUID(version)
				ctx := context.Background()

				messages.EXPECT().
					GetMessageByID(gomock.Any(), mid).
					Return(&model.Message{ID: mid, ChannelID: cABB}, nil)

				channels.EXPECT().
					GetChannel(gomock.Any(), cABB).
					Return(&model.Channel{ID: cABB, Type: model.ChannelTypePublic, IsVisible: false}, nil)

				th, err := cm.CreateThreadChannel(ctx, "thread", mid, uid)
				require.ErrorIs(t, err, ErrChannelArchived)
				assert.Nil(t, th)
			})

			t.Run("archived descendant", func(t *testing.T) {
				t.Parallel()
				ctrl := gomock.NewController(t)
				channels := mock_repository.NewMockChannelRepository(ctrl)
				messages := mock_repository.NewMockMessageRepository(ctrl)
				cm := initCM(t, channelTestRepository{
					ChannelRepository: channels,
					MessageRepository: messages,
				})

				mid, uid := mustGenerateUUID(version), mustGenerateUUID(version)
				ctx := context.Background()

				messages.EXPECT().
					GetMessageByID(gomock.Any(), mid).
					Return(&model.Message{ID: mid, ChannelID: cABBC}, nil)

				channels.EXPECT().
					GetChannel(gomock.Any(), cABBC).
					Return(&model.Channel{ID: cABBC, Type: model.ChannelTypePublic, IsVisible: false}, nil)

				th, err := cm.CreateThreadChannel(ctx, "thread", mid, uid)
				require.ErrorIs(t, err, ErrChannelArchived)
				assert.Nil(t, th)
			})

			t.Run("duplicate name", func(t *testing.T) {
				t.Parallel()
				ctrl := gomock.NewController(t)
				channels := mock_repository.NewMockChannelRepository(ctrl)
				messages := mock_repository.NewMockMessageRepository(ctrl)
				cm := initCM(t, channelTestRepository{
					ChannelRepository: channels,
					MessageRepository: messages,
				})

				mid, uid := mustGenerateUUID(version), mustGenerateUUID(version)
				ctx := context.Background()

				messages.EXPECT().
					GetMessageByID(gomock.Any(), mid).
					Return(&model.Message{ID: mid, ChannelID: cA}, nil)

				channels.EXPECT().
					GetChannel(gomock.Any(), cA).
					Return(&model.Channel{ID: cA, Type: model.ChannelTypePublic, IsVisible: true}, nil)

				channels.EXPECT().
					IsChildPresent(gomock.Any(), "thread", cA).
					Return(true, nil)

				th, err := cm.CreateThreadChannel(ctx, "thread", mid, uid)
				require.ErrorIs(t, err, ErrChannelNameConflicts)
				assert.Nil(t, th)
			})

			t.Run("name lookup failure", func(t *testing.T) {
				t.Parallel()
				ctrl := gomock.NewController(t)
				channels := mock_repository.NewMockChannelRepository(ctrl)
				messages := mock_repository.NewMockMessageRepository(ctrl)
				cm := initCM(t, channelTestRepository{
					ChannelRepository: channels,
					MessageRepository: messages,
				})

				mid, uid := mustGenerateUUID(version), mustGenerateUUID(version)
				ctx := context.Background()

				mockErr := errors.New("database unavailable")

				messages.EXPECT().
					GetMessageByID(gomock.Any(), mid).
					Return(&model.Message{ID: mid, ChannelID: cA}, nil)

				channels.EXPECT().
					GetChannel(gomock.Any(), cA).
					Return(&model.Channel{ID: cA, Type: model.ChannelTypePublic, IsVisible: true}, nil)

				channels.EXPECT().
					IsChildPresent(gomock.Any(), "thread", cA).
					Return(false, mockErr)

				th, err := cm.CreateThreadChannel(ctx, "thread", mid, uid)
				require.ErrorIs(t, err, mockErr)
				assert.Nil(t, th)
			})

			t.Run("database conflict", func(t *testing.T) {
				t.Parallel()
				ctrl := gomock.NewController(t)
				channels := mock_repository.NewMockChannelRepository(ctrl)
				messages := mock_repository.NewMockMessageRepository(ctrl)
				cm := initCM(t, channelTestRepository{
					ChannelRepository: channels,
					MessageRepository: messages,
				})

				mid, uid := mustGenerateUUID(version), mustGenerateUUID(version)
				ctx := context.Background()

				messages.EXPECT().
					GetMessageByID(gomock.Any(), mid).
					Return(&model.Message{ID: mid, ChannelID: cA}, nil)

				channels.EXPECT().
					GetChannel(gomock.Any(), cA).
					Return(&model.Channel{ID: cA, Type: model.ChannelTypePublic, IsVisible: true}, nil)

				channels.EXPECT().
					IsChildPresent(gomock.Any(), "thread", cA).
					Return(false, nil)
				args := model.Channel{Name: "thread", ParentID: cA, CreatorID: uid, UpdaterID: uid, IsVisible: true}

				channels.EXPECT().
					CreateThread(gomock.Any(), args, model.Thread{MessageID: mid}).
					Return(nil, repository.ErrAlreadyExists)

				th, err := cm.CreateThreadChannel(ctx, "thread", mid, uid)
				require.ErrorIs(t, err, ErrThreadConflicts)
				assert.Nil(t, th)
			})

			t.Run("create failure", func(t *testing.T) {
				t.Parallel()
				ctrl := gomock.NewController(t)
				channels := mock_repository.NewMockChannelRepository(ctrl)
				messages := mock_repository.NewMockMessageRepository(ctrl)
				cm := initCM(t, channelTestRepository{
					ChannelRepository: channels,
					MessageRepository: messages,
				})

				mid, uid := mustGenerateUUID(version), mustGenerateUUID(version)
				ctx := context.Background()

				mockErr := errors.New("database unavailable")

				messages.EXPECT().
					GetMessageByID(gomock.Any(), mid).
					Return(&model.Message{ID: mid, ChannelID: cA}, nil)

				channels.EXPECT().
					GetChannel(gomock.Any(), cA).
					Return(&model.Channel{ID: cA, Type: model.ChannelTypePublic, IsVisible: true}, nil)

				channels.EXPECT().
					IsChildPresent(gomock.Any(), "thread", cA).
					Return(false, nil)
				args := model.Channel{Name: "thread", ParentID: cA, CreatorID: uid, UpdaterID: uid, IsVisible: true}

				channels.EXPECT().
					CreateThread(gomock.Any(), args, model.Thread{MessageID: mid}).
					Return(nil, mockErr)

				th, err := cm.CreateThreadChannel(ctx, "thread", mid, uid)
				require.ErrorIs(t, err, mockErr)
				assert.Nil(t, th)
			})

			t.Run("success", func(t *testing.T) {
				t.Parallel()
				ctrl := gomock.NewController(t)
				channels := mock_repository.NewMockChannelRepository(ctrl)
				messages := mock_repository.NewMockMessageRepository(ctrl)
				cm := initCM(t, channelTestRepository{
					ChannelRepository: channels,
					MessageRepository: messages,
				})

				mid, uid := mustGenerateUUID(version), mustGenerateUUID(version)
				ctx := context.Background()

				parentMessage := &model.Message{ID: mid, ChannelID: cA}

				messages.EXPECT().
					GetMessageByID(gomock.Any(), mid).
					Return(parentMessage, nil)

				channels.EXPECT().
					GetChannel(gomock.Any(), cA).
					Return(&model.Channel{ID: cA, Type: model.ChannelTypePublic, IsVisible: true}, nil)

				channels.EXPECT().
					IsChildPresent(gomock.Any(), "thread", cA).
					Return(false, nil)
				args := model.Channel{Name: "thread", ParentID: cA, CreatorID: uid, UpdaterID: uid, IsVisible: true}
				created := &model.Channel{
					ID: mustGenerateUUID(version), Name: "thread", ParentID: cA,
					CreatorID: uid, UpdaterID: uid, Type: model.ChannelTypeThread,
					IsVisible: true, CreatedAt: time.Now(),
				}

				channels.EXPECT().
					CreateThread(gomock.Any(), args, model.Thread{MessageID: mid}).
					Return(&repository.ThreadCreation{Thread: &model.Thread{ChannelID: created.ID, MessageID: mid, Channel: created}, Before: parentMessage, After: &model.Message{ID: mid}}, nil)
				channels.EXPECT().GetThreadSubscriptionDefault(gomock.Any(), uid, cA).Return(model.ChannelSubscribeLevelMark, nil)

				channels.EXPECT().
					RecordChannelEvent(gomock.Any(), cA, model.ChannelEventChildCreated,
						model.ChannelEventDetail{"userId": uid, "channelId": created.ID}, created.CreatedAt).
					Return(nil)

				th, err := cm.CreateThreadChannel(ctx, "thread", mid, uid)
				cm.Wait()
				require.NoError(t, err)
				require.NotNil(t, th)
				assert.Equal(t, created.ID, th.ChannelID)
				assert.Equal(t, mid, th.MessageID)
				assert.Same(t, created, th.Channel)
				assert.Same(t, parentMessage, th.Message)
				assertCachedThreadCounts(t, cm.T, cA, 1, 1)
			})
		})
	}
}

func TestManagerImpl_CreateThreadChannelArchiveFirst(t *testing.T) {
	t.Parallel()
	ctrl := gomock.NewController(t)
	channels := mock_repository.NewMockChannelRepository(ctrl)
	messages := mock_repository.NewMockMessageRepository(ctrl)
	cm := initCM(t, channelTestRepository{
		ChannelRepository: channels,
		MessageRepository: messages,
	})

	ctx := context.Background()

	mid, uid := mustGenerateUUID(), mustGenerateUUID()
	parentRead := make(chan struct{})
	messageRead := make(chan struct{})
	archiving := make(chan struct{})
	proceed := make(chan struct{})
	defer func() {
		select {
		case <-proceed:
		default:
			close(proceed)
		}
	}()
	var archived atomic.Bool

	messages.EXPECT().
		GetMessageByID(gomock.Any(), mid).
		DoAndReturn(func(context.Context, uuid.UUID) (*model.Message, error) {
			close(messageRead)
			return &model.Message{ID: mid, ChannelID: cA}, nil
		})

	channels.EXPECT().
		GetChannel(gomock.Any(), cA).
		DoAndReturn(func(context.Context, uuid.UUID) (*model.Channel, error) {
			// The parent must be read while archiving is excluded, without a nested Tree lock.
			if cm.writer.TryLock() {
				cm.writer.Unlock()
				t.Error("parent lookup did not exclude competing writers")
			}
			close(parentRead)
			return &model.Channel{ID: cA, Type: model.ChannelTypePublic, IsVisible: !archived.Load()}, nil
		})

	channels.EXPECT().
		ArchiveChannels(gomock.Any(), gomock.Any()).
		DoAndReturn(func(context.Context, []uuid.UUID) ([]*model.Channel, error) {
			close(archiving)
			<-proceed

			archived.Store(true)
			return []*model.Channel{{ID: cA, Type: model.ChannelTypePublic, IsVisible: false}}, nil
		})

	channels.EXPECT().
		RecordChannelEvent(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).
		Return(nil).AnyTimes()

	wait := func(signal <-chan struct{}) {
		t.Helper()
		select {
		case <-signal:
		case <-time.After(5 * time.Second):
			t.Fatal("operation blocked, possibly on a nested Tree write lock")
		}
	}
	createDone, archiveDone := make(chan error, 1), make(chan error, 1)
	create := func() {
		_, err := cm.CreateThreadChannel(ctx, "thread", mid, uid)
		createDone <- err
	}
	archive := func() {
		archiveDone <- cm.ArchiveChannel(ctx, cA, uid)
	}

	go archive()
	wait(archiving)
	go create()
	wait(messageRead)
	select {
	case <-parentRead:
		t.Error("parent lookup ran before archiving finished")
	case <-time.After(50 * time.Millisecond):
	}

	close(proceed)
	select {
	case err := <-createDone:
		require.ErrorIs(t, err, ErrChannelArchived)
	case <-time.After(5 * time.Second):
		t.Fatal("thread creation did not finish")
	}
	select {
	case err := <-archiveDone:
		require.NoError(t, err)
	case <-time.After(5 * time.Second):
		t.Fatal("archiving did not finish")
	}
	cm.Wait()
	assertCachedThreadCounts(t, cm.T, cA, 0, 0)
}

func TestManagerImpl_CreateThreadChannelCreateFirst(t *testing.T) {
	t.Parallel()
	ctrl := gomock.NewController(t)
	channels := mock_repository.NewMockChannelRepository(ctrl)
	messages := mock_repository.NewMockMessageRepository(ctrl)
	cm := initCM(t, channelTestRepository{
		ChannelRepository: channels,
		MessageRepository: messages,
	})

	ctx := context.Background()

	mid, uid := mustGenerateUUID(), mustGenerateUUID()
	threadID := mustGenerateUUID()
	inserting := make(chan struct{})
	archiving := make(chan struct{})
	proceed := make(chan struct{})
	defer func() {
		select {
		case <-proceed:
		default:
			close(proceed)
		}
	}()

	messages.EXPECT().
		GetMessageByID(gomock.Any(), mid).
		Return(&model.Message{ID: mid, ChannelID: cA}, nil)

	channels.EXPECT().
		GetChannel(gomock.Any(), cA).
		DoAndReturn(func(context.Context, uuid.UUID) (*model.Channel, error) {
			// The parent must be read while archiving is excluded, without a nested Tree lock.
			if cm.writer.TryLock() {
				cm.writer.Unlock()
				t.Error("parent lookup did not exclude competing writers")
			}

			return &model.Channel{ID: cA, Type: model.ChannelTypePublic, IsVisible: true}, nil
		})

	channels.EXPECT().
		ArchiveChannels(gomock.Any(), gomock.Any()).
		DoAndReturn(func(context.Context, []uuid.UUID) ([]*model.Channel, error) {
			close(archiving)

			return []*model.Channel{
				{ID: cA, Type: model.ChannelTypePublic, IsVisible: false},
				{ID: threadID, ParentID: cA, Type: model.ChannelTypeThread, IsVisible: false},
			}, nil
		})

	channels.EXPECT().
		RecordChannelEvent(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).
		Return(nil).AnyTimes()

	channels.EXPECT().
		IsChildPresent(gomock.Any(), "thread", cA).
		Return(false, nil)

	channels.EXPECT().
		CreateThread(gomock.Any(), gomock.Any(), model.Thread{MessageID: mid}).
		DoAndReturn(func(_ context.Context, ch model.Channel, th model.Thread) (*repository.ThreadCreation, error) {
			if cm.writer.TryLock() {
				cm.writer.Unlock()
				t.Error("thread insert did not exclude competing writers")
			}
			close(inserting)
			<-proceed
			ch.ID = threadID
			ch.Type = model.ChannelTypeThread
			th.ChannelID, th.Channel = ch.ID, &ch
			return &repository.ThreadCreation{Thread: &th, Before: &model.Message{ID: mid}, After: &model.Message{ID: mid}}, nil
		})
	channels.EXPECT().GetThreadSubscriptionDefault(gomock.Any(), uid, cA).Return(model.ChannelSubscribeLevelMark, nil)

	wait := func(signal <-chan struct{}) {
		t.Helper()
		select {
		case <-signal:
		case <-time.After(5 * time.Second):
			t.Fatal("operation blocked, possibly on a nested Tree write lock")
		}
	}
	createDone, archiveDone := make(chan error, 1), make(chan error, 1)
	create := func() {
		_, err := cm.CreateThreadChannel(ctx, "thread", mid, uid)
		createDone <- err
	}
	archive := func() {
		archiveDone <- cm.ArchiveChannel(ctx, cA, uid)
	}

	go create()
	wait(inserting)
	// INSERT 中も読み手にはコミット済みのツリーが見える。
	if cm.T.TryRLock() {
		cm.T.RUnlock()
		assertCachedThreadCounts(t, cm.T, cA, 0, 0)
	} else {
		t.Error("thread insert blocked readers")
	}
	go archive()
	select {
	case <-archiving:
		t.Error("archiving ran before thread insertion finished")
	case <-time.After(50 * time.Millisecond):
	}

	close(proceed)
	select {
	case err := <-createDone:
		require.NoError(t, err)
	case <-time.After(5 * time.Second):
		t.Fatal("thread creation did not finish")
	}
	select {
	case err := <-archiveDone:
		require.NoError(t, err)
	case <-time.After(5 * time.Second):
		t.Fatal("archiving did not finish")
	}
	cm.Wait()
	assertCachedThreadCounts(t, cm.T, cA, 0, 1)
}

func TestManagerImpl_IsThreadChannel(t *testing.T) {
	t.Parallel()

	t.Run("public in tree", func(t *testing.T) {
		t.Parallel()
		repo := mock_repository.NewMockChannelRepository(gomock.NewController(t))
		cm := initCM(t, repo)

		got, err := cm.IsThreadChannel(context.Background(), cA)
		require.NoError(t, err)
		assert.Equal(t, false, got)
	})

	t.Run("thread outside tree", func(t *testing.T) {
		t.Parallel()
		repo := mock_repository.NewMockChannelRepository(gomock.NewController(t))
		cm := initCM(t, repo)

		repo.EXPECT().
			GetChannel(gomock.Any(), cNotFound).
			Return(&model.Channel{ID: cNotFound, Type: model.ChannelTypeThread}, nil)

		got, err := cm.IsThreadChannel(context.Background(), cNotFound)
		require.NoError(t, err)
		assert.Equal(t, true, got)
	})

	t.Run("DM", func(t *testing.T) {
		t.Parallel()
		repo := mock_repository.NewMockChannelRepository(gomock.NewController(t))
		cm := initCM(t, repo)

		repo.EXPECT().
			GetChannel(gomock.Any(), cNotFound).
			Return(&model.Channel{ID: cNotFound, Type: model.ChannelTypeDM}, nil)

		got, err := cm.IsThreadChannel(context.Background(), cNotFound)
		require.NoError(t, err)
		assert.Equal(t, false, got)
	})

	t.Run("missing", func(t *testing.T) {
		t.Parallel()
		repo := mock_repository.NewMockChannelRepository(gomock.NewController(t))
		cm := initCM(t, repo)

		repo.EXPECT().
			GetChannel(gomock.Any(), cNotFound).
			Return(nil, repository.ErrNotFound)

		got, err := cm.IsThreadChannel(context.Background(), cNotFound)
		require.ErrorIs(t, err, ErrChannelNotFound)
		assert.Equal(t, false, got)
	})

	t.Run("database failure", func(t *testing.T) {
		t.Parallel()
		repo := mock_repository.NewMockChannelRepository(gomock.NewController(t))
		cm := initCM(t, repo)

		mockErr := errors.New("database unavailable")

		repo.EXPECT().
			GetChannel(gomock.Any(), cNotFound).
			Return(nil, mockErr)

		got, err := cm.IsThreadChannel(context.Background(), cNotFound)
		require.ErrorIs(t, err, mockErr)
		assert.Equal(t, false, got)
	})
}

func TestManagerImpl_GetChannelStats(t *testing.T) {
	t.Parallel()
	repo := mock_repository.NewMockChannelRepository(gomock.NewController(t))
	cm := initCM(t, repo)
	const want = `{
		"totalMessageCount": 5,
		"stamps": [{"id": "9d5cdfcc-b67d-4518-b485-95ad406b2ae4", "count": 2, "total": 3}],
		"users": [{"id": "db507b70-17ca-420f-b420-f96d9aaf26e8", "messageCount": 4}],
		"datetime": "2026-01-01T00:00:00Z"
	}`
	var stats repository.ChannelStats
	require.NoError(t, jsonutil.Unmarshal([]byte(want), &stats))
	repo.EXPECT().GetChannelStats(t.Context(), cA, true).Return(&stats, nil)
	repo.EXPECT().GetChannelStats(t.Context(), cNotFound, false).Return(nil, repository.ErrNotFound)

	got, err := cm.GetChannelStats(t.Context(), cA, true)
	require.NoError(t, err)
	data, err := jsonutil.MarshalToString(got)
	require.NoError(t, err)
	assert.JSONEq(t, want, data)

	_, err = cm.GetChannelStats(t.Context(), cNotFound, false)
	assert.ErrorIs(t, err, ErrChannelNotFound)
}

func TestManagerImpl_GetChannelEvents(t *testing.T) {
	t.Parallel()
	repo := mock_repository.NewMockChannelRepository(gomock.NewController(t))
	cm := initCM(t, repo)
	now := time.Now()
	since, until := optional.From(now.Add(-time.Hour)), optional.From(now)
	events := []*model.ChannelEvent{{ChannelID: cA, DateTime: now}}
	repo.EXPECT().GetChannelEvents(t.Context(), repository.ChannelEventsQuery{
		Channel: cA, Since: since, Until: until, Inclusive: true, Limit: 1, Offset: 2, Asc: true,
	}).Return(events, true, nil)

	got, more, err := cm.GetChannelEvents(t.Context(), cA, EventsQuery{
		Since: since, Until: until, Inclusive: true, Limit: 1, Offset: 2, Asc: true,
	})
	require.NoError(t, err)
	assert.Equal(t, events, got)
	assert.True(t, more)

	_, _, err = cm.GetChannelEvents(t.Context(), uuid.Nil, EventsQuery{})
	assert.ErrorIs(t, err, ErrInvalidChannel)
}

func TestManagerImpl_GetThreadParentMessageID(t *testing.T) {
	t.Parallel()
	repo := mock_repository.NewMockChannelRepository(gomock.NewController(t))
	cm := initCM(t, repo)
	parentID := mustGenerateUUID()
	repo.EXPECT().GetThread(t.Context(), cEKL).Return(&model.Thread{ChannelID: cEKL, MessageID: parentID}, nil)
	repo.EXPECT().GetThread(t.Context(), cNotFound).Return(nil, repository.ErrNotFound)

	got, err := cm.GetThreadParentMessageID(t.Context(), cEKL)
	require.NoError(t, err)
	assert.Equal(t, parentID, got)

	_, err = cm.GetThreadParentMessageID(t.Context(), cNotFound)
	assert.ErrorIs(t, err, ErrParentMessageNotFound)
}

func TestManagerImpl_GetThreadChannels(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		parentID uuid.UUID
		query    ThreadQuery
		want     repository.GetThreadChannelQuery
	}{
		{
			name:     "visible threads, newest first",
			parentID: cEK,
			query:    ThreadQuery{Limit: 20, Sort: ThreadSortCreatedAtDesc},
			want:     repository.GetThreadChannelQuery{ChannelID: cEK, Limit: 20, Sort: repository.ThreadChannelSortCreatedAtDesc},
		},
		{
			name:     "include archived, oldest first, with offset",
			parentID: cA,
			query:    ThreadQuery{IncludeArchived: true, Limit: 10, Offset: 20, Sort: ThreadSortCreatedAtAsc},
			want:     repository.GetThreadChannelQuery{ChannelID: cA, Archived: true, Limit: 10, Offset: 20, Sort: repository.ThreadChannelSortCreatedAtAsc},
		},
		{
			name:     "all threads for notifications",
			parentID: cEK,
			query:    ThreadQuery{IncludeArchived: true, Limit: -1},
			want:     repository.GetThreadChannelQuery{ChannelID: cEK, Archived: true, Limit: -1},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			repo := mock_repository.NewMockChannelRepository(gomock.NewController(t))
			cm := initCM(t, repo)
			threads := []*model.Thread{
				{ChannelID: cEKL, MessageID: mustGenerateUUID(), Channel: &model.Channel{ID: cEKL, ParentID: tt.parentID, Type: model.ChannelTypeThread, IsVisible: true}},
			}
			if tt.query.IncludeArchived {
				threads = append(threads, &model.Thread{ChannelID: mustGenerateUUID(), MessageID: mustGenerateUUID()})
			}
			repo.EXPECT().GetThreadChannels(t.Context(), tt.want).Return(threads, nil)

			actual, err := cm.GetThreadChannels(t.Context(), tt.parentID, tt.query)
			require.NoError(t, err)
			assert.Equal(t, threads, actual)
		})
	}

	t.Run("error", func(t *testing.T) {
		t.Parallel()
		repo := mock_repository.NewMockChannelRepository(gomock.NewController(t))
		cm := initCM(t, repo)
		mockErr := errors.New("test error")
		repo.EXPECT().GetThreadChannels(t.Context(), repository.GetThreadChannelQuery{ChannelID: cEK, Limit: 20}).Return(nil, mockErr)

		_, err := cm.GetThreadChannels(t.Context(), cEK, ThreadQuery{Limit: 20})
		assert.ErrorIs(t, err, mockErr)
	})
}

func TestManagerImpl_UpdateChannel(t *testing.T) {
	t.Parallel()

	t.Run("ErrChannelNotFound", func(t *testing.T) {
		t.Parallel()
		ctrl := gomock.NewController(t)
		repo := mock_repository.NewMockChannelRepository(ctrl)
		cm := initCM(t, repo)

		repo.EXPECT().
			GetChannel(gomock.Any(), gomock.Any()).
			Return(nil, repository.ErrNotFound).
			AnyTimes()

		err := cm.UpdateChannel(context.TODO(), cNotFound, UpdateChannelArgs{Topic: optional.From("test")})
		assert.EqualError(t, err, ErrChannelNotFound.Error())
	})

	t.Run("ErrChannelNameConflicts", func(t *testing.T) {
		t.Parallel()
		ctrl := gomock.NewController(t)
		repo := mock_repository.NewMockChannelRepository(ctrl)
		cm := initCM(t, repo)

		err := cm.UpdateChannel(context.TODO(), cA, UpdateChannelArgs{Name: optional.From("e")})
		assert.EqualError(t, err, ErrChannelNameConflicts.Error())
	})

	t.Run("ErrChannelNameConflicts from repository", func(t *testing.T) {
		t.Parallel()
		ctrl := gomock.NewController(t)
		repo := mock_repository.NewMockChannelRepository(ctrl)
		cm := initCM(t, repo)

		repo.EXPECT().
			UpdateChannel(gomock.Any(), cA, gomock.Any()).
			Return(nil, fmt.Errorf("duplicate: %w", repository.ErrAlreadyExists))

		err := cm.UpdateChannel(context.TODO(), cA, UpdateChannelArgs{Name: optional.From("new-name")})
		assert.EqualError(t, err, ErrChannelNameConflicts.Error())
	})

	t.Run("ErrInvalidChannelName", func(t *testing.T) {
		t.Parallel()
		ctrl := gomock.NewController(t)
		repo := mock_repository.NewMockChannelRepository(ctrl)
		cm := initCM(t, repo)

		err := cm.UpdateChannel(context.TODO(), cA, UpdateChannelArgs{Name: optional.From("あああ")})
		assert.EqualError(t, err, ErrInvalidChannelName.Error())
	})

	t.Run("ErrInvalidParentChannel", func(t *testing.T) {
		t.Parallel()
		ctrl := gomock.NewController(t)
		repo := mock_repository.NewMockChannelRepository(ctrl)
		cm := initCM(t, repo)

		err := cm.UpdateChannel(context.TODO(), cA, UpdateChannelArgs{Parent: optional.From(cNotFound)})
		assert.EqualError(t, err, ErrInvalidParentChannel.Error())
	})

	t.Run("ErrInvalidParentChannel (archived)", func(t *testing.T) {
		t.Parallel()
		ctrl := gomock.NewController(t)
		repo := mock_repository.NewMockChannelRepository(ctrl)
		cm := initCM(t, repo)

		err := cm.UpdateChannel(context.TODO(), cA, UpdateChannelArgs{Parent: optional.From(cABBC)})
		assert.EqualError(t, err, ErrInvalidParentChannel.Error())
	})

	t.Run("ErrTooDeepChannel (loop)", func(t *testing.T) {
		t.Parallel()
		ctrl := gomock.NewController(t)
		repo := mock_repository.NewMockChannelRepository(ctrl)
		cm := initCM(t, repo)

		err := cm.UpdateChannel(context.TODO(), cA, UpdateChannelArgs{Parent: optional.From(cABCE)})
		assert.EqualError(t, err, ErrTooDeepChannel.Error())
	})

	t.Run("ErrTooDeepChannel (limit exceeded)", func(t *testing.T) {
		t.Parallel()
		ctrl := gomock.NewController(t)
		repo := mock_repository.NewMockChannelRepository(ctrl)
		cm := initCM(t, repo)

		err := cm.UpdateChannel(context.TODO(), cA, UpdateChannelArgs{Parent: optional.From(cEF)})
		assert.EqualError(t, err, ErrTooDeepChannel.Error())
	})

	t.Run("repository error", func(t *testing.T) {
		t.Parallel()
		ctrl := gomock.NewController(t)
		repo := mock_repository.NewMockChannelRepository(ctrl)
		cm := initCM(t, repo)

		mockErr := errors.New("mock error")
		repo.EXPECT().
			UpdateChannel(gomock.Any(), gomock.Any(), gomock.Any()).
			Return(nil, mockErr).
			AnyTimes()

		err := cm.UpdateChannel(context.TODO(), cA, UpdateChannelArgs{Topic: optional.From("test")})
		if assert.Error(t, err) {
			assert.Equal(t, mockErr, errors.Unwrap(err))
		}
	})

	t.Run("success", func(t *testing.T) {
		t.Parallel()

		cases := []struct {
			ID   uuid.UUID
			Args func(uuidVersion int) UpdateChannelArgs
		}{
			{
				ID: cA,
				Args: func(uuidVersion int) UpdateChannelArgs {
					return UpdateChannelArgs{
						UpdaterID: mustGenerateUUID(uuidVersion),
						Topic:     optional.From(""),
					}
				},
			},
			{
				ID: cA,
				Args: func(uuidVersion int) UpdateChannelArgs {
					return UpdateChannelArgs{
						UpdaterID:  mustGenerateUUID(uuidVersion),
						Visibility: optional.From(true),
					}
				},
			},
			{
				ID: cA,
				Args: func(uuidVersion int) UpdateChannelArgs {
					return UpdateChannelArgs{
						UpdaterID:          mustGenerateUUID(uuidVersion),
						ForcedNotification: optional.From(true),
					}
				},
			},
			{
				ID: cABBC,
				Args: func(uuidVersion int) UpdateChannelArgs {
					return UpdateChannelArgs{
						UpdaterID: mustGenerateUUID(uuidVersion),
						Parent:    optional.From(pubChannelRootUUID),
					}
				},
			},
			{
				ID: cABCE,
				Args: func(uuidVersion int) UpdateChannelArgs {
					return UpdateChannelArgs{
						UpdaterID: mustGenerateUUID(uuidVersion),
						Parent:    optional.From(cABCD),
					}
				},
			},
			{
				ID: cEFGHI,
				Args: func(uuidVersion int) UpdateChannelArgs {
					return UpdateChannelArgs{
						UpdaterID:          mustGenerateUUID(uuidVersion),
						Name:               optional.From("test"),
						Topic:              optional.From("test"),
						Visibility:         optional.From(false),
						ForcedNotification: optional.From(true),
						Parent:             optional.From(cE),
					}
				},
			},
		}

		for _, uuidVersion := range []int{4, 7} {
			t.Run(fmt.Sprintf("UUIDv%d", uuidVersion), func(t *testing.T) {
				t.Parallel()
				for i, c := range cases {
					c := c
					t.Run(strconv.Itoa(i), func(t *testing.T) {
						t.Parallel()
						ctrl := gomock.NewController(t)
						repo := mock_repository.NewMockChannelRepository(ctrl)
						cm := initCM(t, repo)

						ch, err := cm.PublicChannelTree(context.TODO()).GetModel(c.ID)
						require.NoError(t, err)
						args := c.Args(uuidVersion)
						newChan := *ch
						newChan.UpdaterID = args.UpdaterID
						newChan.UpdatedAt = time.Now()

						// トピックが同じだった場合、トピックの引数自体を無効化
						if ch.Topic == args.Topic.V {
							args.Topic = optional.New("", false)
						}
						if args.Topic.Valid {
							repo.EXPECT().
								RecordChannelEvent(gomock.Any(), c.ID, model.ChannelEventTopicChanged, model.ChannelEventDetail{
									"userId": args.UpdaterID,
									"before": ch.Topic,
									"after":  args.Topic.V,
								}, gomock.Any()).
								Return(nil).
								Times(1)
							newChan.Topic = args.Topic.V
						}
						if args.Visibility.Valid && ch.IsVisible != args.Visibility.V {
							repo.EXPECT().
								RecordChannelEvent(gomock.Any(), c.ID, model.ChannelEventVisibilityChanged, model.ChannelEventDetail{
									"userId":     args.UpdaterID,
									"visibility": args.Visibility.V,
								}, gomock.Any()).
								Return(nil).
								Times(1)
							newChan.IsVisible = args.Visibility.V
						}
						if args.ForcedNotification.Valid && ch.IsForced != args.ForcedNotification.V {
							repo.EXPECT().
								RecordChannelEvent(gomock.Any(), c.ID, model.ChannelEventForcedNotificationChanged, model.ChannelEventDetail{
									"userId": args.UpdaterID,
									"force":  args.ForcedNotification.V,
								}, gomock.Any()).
								Return(nil).
								Times(1)
							newChan.IsForced = args.ForcedNotification.V
						}
						if args.Name.Valid {
							repo.EXPECT().
								RecordChannelEvent(gomock.Any(), c.ID, model.ChannelEventNameChanged, model.ChannelEventDetail{
									"userId": args.UpdaterID,
									"before": ch.Name,
									"after":  args.Name.V,
								}, gomock.Any()).
								Return(nil).
								Times(1)
							newChan.Name = args.Name.V
						}
						if args.Parent.Valid {
							repo.EXPECT().
								RecordChannelEvent(gomock.Any(), c.ID, model.ChannelEventParentChanged, model.ChannelEventDetail{
									"userId": args.UpdaterID,
									"before": ch.ParentID,
									"after":  args.Parent.V,
								}, gomock.Any()).
								Return(nil).
								Times(1)
							newChan.ParentID = args.Parent.V
						}

						repo.EXPECT().
							UpdateChannel(gomock.Any(), c.ID, repository.UpdateChannelArgs(args)).
							Return(&newChan, nil).
							Times(1)

						err = cm.UpdateChannel(context.TODO(), c.ID, args)
						cm.P.Wait()
						if assert.NoError(t, err) {
							v, err := cm.GetChannel(context.TODO(), c.ID)
							require.NoError(t, err)
							sort.Slice(v.ChildrenID, func(i, j int) bool {
								return strings.Compare(v.ChildrenID[i].String(), v.ChildrenID[j].String()) > 0
							})
							sort.Slice(newChan.ChildrenID, func(i, j int) bool {
								return strings.Compare(newChan.ChildrenID[i].String(), newChan.ChildrenID[j].String()) > 0
							})
							assert.EqualValues(t, &newChan, v)
						}
					})
				}
			})
		}
	})

	t.Run("success (preserves cached thread counts)", func(t *testing.T) {
		t.Parallel()
		ctrl := gomock.NewController(t)
		repo := mock_repository.NewMockChannelRepository(ctrl)
		cm := initCM(t, repo)
		cm.T.nodes[cA].visibleThreadCount = 1
		cm.T.nodes[cA].totalThreadCount = 2

		args := UpdateChannelArgs{Topic: optional.From("updated topic")}
		repo.EXPECT().
			UpdateChannel(gomock.Any(), cA, repository.UpdateChannelArgs(args)).
			Return(&model.Channel{
				ID:        cA,
				Name:      "a",
				Topic:     args.Topic.V,
				Type:      model.ChannelTypePublic,
				IsVisible: true,
			}, nil)
		repo.EXPECT().
			RecordChannelEvent(gomock.Any(), cA, model.ChannelEventTopicChanged, gomock.Any(), gomock.Any()).
			Return(nil)

		err := cm.UpdateChannel(context.TODO(), cA, args)
		cm.Wait()
		require.NoError(t, err)

		ch, err := cm.GetChannel(context.TODO(), cA)
		require.NoError(t, err)
		assert.Equal(t, args.Topic.V, ch.Topic)
		assert.EqualValues(t, 1, ch.VisibleThreadCount)
		assert.EqualValues(t, 2, ch.TotalThreadCount)
	})
}

func TestManagerImpl_UpdateThread(t *testing.T) {
	t.Parallel()

	t.Run("thread not found", func(t *testing.T) {
		t.Parallel()
		repo := mock_repository.NewMockChannelRepository(gomock.NewController(t))
		cm := initCM(t, repo)
		repo.EXPECT().GetChannel(gomock.Any(), cEKL).Return(nil, fmt.Errorf("lookup: %w", repository.ErrNotFound))

		err := cm.UpdateThread(t.Context(), cEKL, UpdateThreadArgs{})
		require.ErrorIs(t, err, ErrChannelNotFound)
	})

	t.Run("GetChannel database error", func(t *testing.T) {
		t.Parallel()
		repo := mock_repository.NewMockChannelRepository(gomock.NewController(t))
		cm := initCM(t, repo)
		dbErr := errors.New("database unavailable")
		repo.EXPECT().GetChannel(gomock.Any(), cEKL).Return(nil, dbErr)

		err := cm.UpdateThread(t.Context(), cEKL, UpdateThreadArgs{})
		require.ErrorIs(t, err, dbErr)
		require.EqualError(t, err, "failed to GetChannel: database unavailable")
	})

	t.Run("invalid name", func(t *testing.T) {
		t.Parallel()
		ctrl := gomock.NewController(t)
		repo := mock_repository.NewMockChannelRepository(ctrl)
		cm := initCM(t, repo)
		args := UpdateThreadArgs{Name: optional.From("a/b")}

		err := cm.UpdateThread(context.Background(), cEKL, args)
		require.ErrorIs(t, err, ErrInvalidChannelName)
	})

	t.Run("duplicate name reported by repository", func(t *testing.T) {
		t.Parallel()
		ctrl := gomock.NewController(t)
		repo := mock_repository.NewMockChannelRepository(ctrl)
		cm := initCM(t, repo)
		args := UpdateThreadArgs{Name: optional.From("duplicate")}
		repo.EXPECT().UpdateThread(gomock.Any(), cEKL, repository.UpdateThreadArgs{Name: args.Name}).
			Return(nil, repository.ErrAlreadyExists)

		repo.EXPECT().
			GetChannel(gomock.Any(), cEKL).
			Return(&model.Channel{
				ID:        cEKL,
				ParentID:  cEK,
				Type:      model.ChannelTypeThread,
				IsVisible: true,
			}, nil)
		err := cm.UpdateThread(context.Background(), cEKL, args)
		require.ErrorIs(t, err, ErrChannelNameConflicts)
	})

	t.Run("unarchive with archived parent", func(t *testing.T) {
		t.Parallel()
		ctrl := gomock.NewController(t)
		repo := mock_repository.NewMockChannelRepository(ctrl)
		cm := initCM(t, repo)
		parent, err := cm.T.GetModel(cEK)
		require.NoError(t, err)
		parent.IsVisible = false
		thread, err := cm.T.GetModel(cEKL)
		require.NoError(t, err)
		thread.IsVisible = false
		cm.T.Lock()
		cm.T.updateSingle(parent.ID, parent)
		cm.T.updateSingle(thread.ID, thread)
		cm.T.Unlock()

		args := UpdateThreadArgs{
			UpdaterID: mustGenerateUUID(),
			Name:      optional.From("renamed"),
			Archived:  optional.From(false),
		}

		repo.EXPECT().
			GetChannel(gomock.Any(), cEKL).
			Return(thread, nil)
		err = cm.UpdateThread(context.Background(), cEKL, args)
		require.ErrorIs(t, err, ErrInvalidParentChannel)
	})

	t.Run("success unarchive with active parent", func(t *testing.T) {
		t.Parallel()
		ctrl := gomock.NewController(t)
		repo := mock_repository.NewMockChannelRepository(ctrl)
		cm := initCM(t, repo)
		parent, err := cm.T.GetModel(cEK)
		require.NoError(t, err)
		parent.IsVisible = true
		thread, err := cm.T.GetModel(cEKL)
		require.NoError(t, err)
		thread.IsVisible = false
		cm.T.Lock()
		cm.T.updateSingle(parent.ID, parent)
		cm.T.updateSingle(thread.ID, thread)
		cm.T.nodes[cEK].visibleThreadCount = 0
		cm.T.nodes[cEK].totalThreadCount = 2
		cm.T.Unlock()

		args := UpdateThreadArgs{
			UpdaterID: mustGenerateUUID(),
			Name:      optional.From("renamed"),
			Archived:  optional.From(false),
		}
		updated := *thread
		updated.IsVisible = !args.Archived.V
		repo.EXPECT().
			GetChannel(gomock.Any(), cEKL).
			Return(thread, nil)
		repo.EXPECT().
			UpdateThread(gomock.Any(), cEKL, repository.UpdateThreadArgs{UpdaterID: args.UpdaterID, Name: args.Name, Visibility: optional.From(true)}).
			Return(&updated, nil)
		repo.EXPECT().
			RecordChannelEvent(gomock.Any(), cEKL, gomock.Any(), gomock.Any(), gomock.Any()).
			Return(nil).
			AnyTimes()

		err = cm.UpdateThread(context.Background(), cEKL, args)
		cm.Wait()
		require.NoError(t, err)
		assertCachedThreadCounts(t, cm.T, cEK, 1, 2)
	})

	t.Run("archive with archived parent", func(t *testing.T) {
		t.Parallel()
		ctrl := gomock.NewController(t)
		repo := mock_repository.NewMockChannelRepository(ctrl)
		cm := initCM(t, repo)
		parent, err := cm.T.GetModel(cEK)
		require.NoError(t, err)
		parent.IsVisible = false
		thread, err := cm.T.GetModel(cEKL)
		require.NoError(t, err)
		thread.IsVisible = false
		cm.T.Lock()
		cm.T.updateSingle(parent.ID, parent)
		cm.T.updateSingle(thread.ID, thread)
		cm.T.Unlock()

		args := UpdateThreadArgs{
			UpdaterID: mustGenerateUUID(),
			Name:      optional.From("renamed"),
			Archived:  optional.From(true),
		}

		repo.EXPECT().
			GetChannel(gomock.Any(), cEKL).
			Return(thread, nil)
		err = cm.UpdateThread(context.Background(), cEKL, args)
		require.ErrorIs(t, err, ErrInvalidParentChannel)
	})

	t.Run("success archive with active parent", func(t *testing.T) {
		t.Parallel()
		ctrl := gomock.NewController(t)
		repo := mock_repository.NewMockChannelRepository(ctrl)
		cm := initCM(t, repo)
		parent, err := cm.T.GetModel(cEK)
		require.NoError(t, err)
		parent.IsVisible = true
		thread, err := cm.T.GetModel(cEKL)
		require.NoError(t, err)
		thread.IsVisible = true
		cm.T.Lock()
		cm.T.updateSingle(parent.ID, parent)
		cm.T.updateSingle(thread.ID, thread)
		cm.T.nodes[cEK].visibleThreadCount = 1
		cm.T.nodes[cEK].totalThreadCount = 2
		cm.T.Unlock()

		args := UpdateThreadArgs{
			UpdaterID: mustGenerateUUID(),
			Name:      optional.From("renamed"),
			Archived:  optional.From(true),
		}
		updated := *thread
		updated.IsVisible = !args.Archived.V
		repo.EXPECT().
			GetChannel(gomock.Any(), cEKL).
			Return(thread, nil)
		repo.EXPECT().
			UpdateThread(gomock.Any(), cEKL, repository.UpdateThreadArgs{UpdaterID: args.UpdaterID, Name: args.Name, Visibility: optional.From(false)}).
			Return(&updated, nil)
		repo.EXPECT().
			RecordChannelEvent(gomock.Any(), cEKL, gomock.Any(), gomock.Any(), gomock.Any()).
			Return(nil).
			AnyTimes()

		err = cm.UpdateThread(context.Background(), cEKL, args)
		cm.Wait()
		require.NoError(t, err)
		assertCachedThreadCounts(t, cm.T, cEK, 0, 2)
	})

	t.Run("rename with archived parent", func(t *testing.T) {
		t.Parallel()
		ctrl := gomock.NewController(t)
		repo := mock_repository.NewMockChannelRepository(ctrl)
		cm := initCM(t, repo)
		parent, err := cm.T.GetModel(cEK)
		require.NoError(t, err)
		parent.IsVisible = false
		thread, err := cm.T.GetModel(cEKL)
		require.NoError(t, err)
		thread.IsVisible = false
		cm.T.Lock()
		cm.T.updateSingle(parent.ID, parent)
		cm.T.updateSingle(thread.ID, thread)
		cm.T.Unlock()

		args := UpdateThreadArgs{
			UpdaterID: mustGenerateUUID(),
			Name:      optional.From("renamed"),
			Archived:  optional.Of[bool]{},
		}

		repo.EXPECT().
			GetChannel(gomock.Any(), cEKL).
			Return(thread, nil)
		err = cm.UpdateThread(context.Background(), cEKL, args)
		require.ErrorIs(t, err, ErrInvalidParentChannel)
	})

	t.Run("success rename with active parent", func(t *testing.T) {
		t.Parallel()
		ctrl := gomock.NewController(t)
		repo := mock_repository.NewMockChannelRepository(ctrl)
		cm := initCM(t, repo)
		parent, err := cm.T.GetModel(cEK)
		require.NoError(t, err)
		parent.IsVisible = true
		thread, err := cm.T.GetModel(cEKL)
		require.NoError(t, err)
		thread.IsVisible = false
		cm.T.Lock()
		cm.T.updateSingle(parent.ID, parent)
		cm.T.updateSingle(thread.ID, thread)
		cm.T.nodes[cEK].visibleThreadCount = 0
		cm.T.nodes[cEK].totalThreadCount = 2
		cm.T.Unlock()

		args := UpdateThreadArgs{
			UpdaterID: mustGenerateUUID(),
			Name:      optional.From("renamed"),
			Archived:  optional.Of[bool]{},
		}
		updated := *thread
		updated.Name = args.Name.V
		repo.EXPECT().
			GetChannel(gomock.Any(), cEKL).
			Return(thread, nil)
		repo.EXPECT().
			UpdateThread(gomock.Any(), cEKL, repository.UpdateThreadArgs{UpdaterID: args.UpdaterID, Name: args.Name}).
			Return(&updated, nil)
		repo.EXPECT().
			RecordChannelEvent(gomock.Any(), cEKL, gomock.Any(), gomock.Any(), gomock.Any()).
			Return(nil).
			AnyTimes()

		err = cm.UpdateThread(context.Background(), cEKL, args)
		cm.Wait()
		require.NoError(t, err)
		assertCachedThreadCounts(t, cm.T, cEK, 0, 2)
	})

	t.Run("success (concurrent archive)", func(t *testing.T) {
		t.Parallel()
		ctrl := gomock.NewController(t)
		repo := mock_repository.NewMockChannelRepository(ctrl)
		cm := initCM(t, repo)
		cm.T.nodes[cEK].visibleThreadCount = 1
		cm.T.nodes[cEK].totalThreadCount = 2

		thread := model.Channel{
			ID:        cEKL,
			ParentID:  cEK,
			Type:      model.ChannelTypeThread,
			IsVisible: true,
		}
		args := UpdateThreadArgs{Archived: optional.From(true)}
		repo.EXPECT().
			GetChannel(gomock.Any(), cEKL).
			DoAndReturn(func(context.Context, uuid.UUID) (*model.Channel, error) {
				current := thread
				return &current, nil
			}).
			Times(2)
		repo.EXPECT().
			UpdateThread(gomock.Any(), cEKL, repository.UpdateThreadArgs{Visibility: optional.From(false)}).
			DoAndReturn(func(context.Context, uuid.UUID, repository.UpdateThreadArgs) (*model.Channel, error) {
				thread.IsVisible = false
				current := thread
				return &current, nil
			}).
			Times(2)
		repo.EXPECT().
			RecordChannelEvent(gomock.Any(), cEKL, model.ChannelEventVisibilityChanged, gomock.Any(), gomock.Any()).
			Return(nil).
			Times(1)

		// 同じ更新が並行しても、公開スレッド数の増減は一度だけ反映する。
		results := make(chan error, 2)
		for range 2 {
			go func() {
				results <- cm.UpdateThread(context.TODO(), cEKL, args)
			}()
		}
		firstErr := <-results
		secondErr := <-results
		cm.Wait()
		require.NoError(t, firstErr)
		require.NoError(t, secondErr)
		assertCachedThreadCounts(t, cm.T, cEK, 0, 2)
	})
}

func TestManagerImpl_ChangeChannelSubscriptions(t *testing.T) {
	t.Parallel()

	uid1 := uuid.NewV3(uuid.Nil, "u1")
	uid2 := uuid.NewV3(uuid.Nil, "u2")

	t.Run("ErrInvalidChannel", func(t *testing.T) {
		t.Parallel()
		ctrl := gomock.NewController(t)
		repo := mock_repository.NewMockChannelRepository(ctrl)
		cm := initCM(t, repo)

		err := cm.ChangeChannelSubscriptions(context.TODO(), cNotFound, map[uuid.UUID]model.ChannelSubscribeLevel{}, false, uuid.Nil)
		assert.EqualError(t, err, ErrInvalidChannel.Error())
	})

	t.Run("ErrForcedNotification", func(t *testing.T) {
		t.Parallel()
		ctrl := gomock.NewController(t)
		repo := mock_repository.NewMockChannelRepository(ctrl)
		cm := initCM(t, repo)

		err := cm.ChangeChannelSubscriptions(context.TODO(), cE, map[uuid.UUID]model.ChannelSubscribeLevel{}, false, uuid.Nil)
		assert.EqualError(t, err, ErrForcedNotification.Error())
	})

	t.Run("repository error", func(t *testing.T) {
		t.Parallel()
		ctrl := gomock.NewController(t)
		repo := mock_repository.NewMockChannelRepository(ctrl)
		cm := initCM(t, repo)

		mockErr := errors.New("mock error")
		repo.EXPECT().
			ChangeChannelSubscription(gomock.Any(), gomock.Any(), gomock.Any()).
			Return(nil, nil, mockErr).
			AnyTimes()

		err := cm.ChangeChannelSubscriptions(context.TODO(), cA, map[uuid.UUID]model.ChannelSubscribeLevel{}, false, uuid.Nil)
		if assert.Error(t, err) {
			assert.Equal(t, mockErr, errors.Unwrap(err))
		}
	})

	t.Run("success", func(t *testing.T) {
		t.Parallel()

		cases := []struct {
			ID            uuid.UUID
			Subscriptions map[uuid.UUID]model.ChannelSubscribeLevel
		}{
			{ID: cAB, Subscriptions: map[uuid.UUID]model.ChannelSubscribeLevel{uid1: model.ChannelSubscribeLevelMarkAndNotify, uid2: model.ChannelSubscribeLevelNone}},
			{ID: cABC, Subscriptions: map[uuid.UUID]model.ChannelSubscribeLevel{uid1: model.ChannelSubscribeLevelMark, uid2: model.ChannelSubscribeLevelMarkAndNotify}},
		}
		for i, c := range cases {
			t.Run(strconv.Itoa(i), func(t *testing.T) {
				ctrl := gomock.NewController(t)
				repo := mock_repository.NewMockChannelRepository(ctrl)
				cm := initCM(t, repo)

				on := make([]uuid.UUID, 0)
				off := make([]uuid.UUID, 0)
				for u, level := range c.Subscriptions {
					switch level {
					case model.ChannelSubscribeLevelMarkAndNotify:
						on = append(on, u)
					case model.ChannelSubscribeLevelNone:
						off = append(off, u)
					}
				}

				repo.EXPECT().
					ChangeChannelSubscription(gomock.Any(), c.ID, gomock.Any()).
					Return(on, off, nil).
					AnyTimes()
				repo.EXPECT().
					RecordChannelEvent(gomock.Any(), c.ID, model.ChannelEventSubscribersChanged, model.ChannelEventDetail{
						"userId": uid1,
						"on":     on,
						"off":    off,
					}, gomock.Any()).
					Return(nil).
					Times(1)

				err := cm.ChangeChannelSubscriptions(context.TODO(), c.ID, c.Subscriptions, false, uid1)
				cm.P.Wait()
				assert.NoError(t, err)
			})
		}
	})
}

func TestManagerImpl_ArchiveChannel(t *testing.T) {
	t.Parallel()

	t.Run("ErrChannelNotFound", func(t *testing.T) {
		t.Parallel()
		ctrl := gomock.NewController(t)
		repo := mock_repository.NewMockChannelRepository(ctrl)
		cm := initCM(t, repo)

		repo.EXPECT().
			GetChannel(gomock.Any(), gomock.Any()).
			Return(nil, repository.ErrNotFound).
			AnyTimes()

		err := cm.ArchiveChannel(context.TODO(), cNotFound, uuid.Nil)
		assert.EqualError(t, err, ErrChannelNotFound.Error())
	})

	t.Run("ErrInvalidChannel", func(t *testing.T) {
		t.Parallel()
		ctrl := gomock.NewController(t)
		repo := mock_repository.NewMockChannelRepository(ctrl)
		cm := initCM(t, repo)

		dm1 := &model.Channel{
			ID:        uuid.NewV3(uuid.Nil, "c 1-1"),
			Name:      "a",
			ParentID:  dmChannelRootUUID,
			IsForced:  false,
			Type:      model.ChannelTypeDM,
			IsVisible: true,
		}

		repo.EXPECT().
			GetChannel(gomock.Any(), dm1.ID).
			Return(dm1, nil).
			AnyTimes()

		err := cm.ArchiveChannel(context.TODO(), dm1.ID, uuid.Nil)
		assert.EqualError(t, err, ErrInvalidChannel.Error())
	})

	t.Run("already archived", func(t *testing.T) {
		t.Parallel()
		ctrl := gomock.NewController(t)
		repo := mock_repository.NewMockChannelRepository(ctrl)
		cm := initCM(t, repo)

		repo.EXPECT().
			ArchiveChannels(gomock.Any(), gomock.InAnyOrder([]uuid.UUID{cABBC})).
			Return(nil, nil)

		err := cm.ArchiveChannel(context.TODO(), cABBC, uuid.Nil)
		assert.NoError(t, err)
	})

	t.Run("success", func(t *testing.T) {
		t.Parallel()
		ctrl := gomock.NewController(t)
		repo := mock_repository.NewMockChannelRepository(ctrl)
		cm := initCM(t, repo)

		cm.T.nodes[cA].visibleThreadCount = 1
		cm.T.nodes[cA].totalThreadCount = 1
		cm.T.nodes[cAB].visibleThreadCount = 1
		cm.T.nodes[cAB].totalThreadCount = 2

		expects := []*model.Channel{
			{ID: cA, Name: "a", ParentID: uuid.Nil, Topic: "", IsForced: false, Type: model.ChannelTypePublic, IsVisible: false},
			{ID: cAB, Name: "b", ParentID: cA, Topic: "", IsForced: false, Type: model.ChannelTypePublic, IsVisible: false},
			{ID: cABC, Name: "c", ParentID: cAB, Topic: "", IsForced: false, Type: model.ChannelTypePublic, IsVisible: false},
			{ID: cABCD, Name: "d", ParentID: cABC, Topic: "", IsForced: false, Type: model.ChannelTypePublic, IsVisible: false},
			{ID: cABCE, Name: "e", ParentID: cABC, Topic: "", IsForced: false, Type: model.ChannelTypePublic, IsVisible: false},
			{ID: cABF, Name: "f", ParentID: cAB, Topic: "", IsForced: false, Type: model.ChannelTypePublic, IsVisible: false},
			{ID: cABFA, Name: "a", ParentID: cABF, Topic: "", IsForced: false, Type: model.ChannelTypePublic, IsVisible: false},
			{ID: cAD, Name: "d", ParentID: cA, Topic: "", IsForced: false, Type: model.ChannelTypePublic, IsVisible: false},
		}
		archivedThreads := []*model.Channel{
			{ID: mustGenerateUUID(), ParentID: cA, Type: model.ChannelTypeThread, IsVisible: false},
			{ID: mustGenerateUUID(), ParentID: cAB, Type: model.ChannelTypeThread, IsVisible: false},
		}
		repo.EXPECT().
			ArchiveChannels(gomock.Any(), gomock.InAnyOrder([]uuid.UUID{cA, cAB, cABB, cABBC, cABC, cABCD, cABCE, cABF, cABFA, cAD})).
			Return(append(expects, archivedThreads...), nil).
			Times(1)
		repo.EXPECT().
			RecordChannelEvent(gomock.Any(), gomock.Any(), model.ChannelEventVisibilityChanged, gomock.Any(), gomock.Any()).
			Return(nil).
			Times(len(expects) + len(archivedThreads))

		err := cm.ArchiveChannel(context.TODO(), cA, uuid.Nil)
		cm.P.Wait()
		if assert.NoError(t, err) {
			for _, expect := range expects {
				assert.True(t, cm.PublicChannelTree(context.TODO()).IsArchivedChannel(expect.ID))
			}
			assert.False(t, cm.PublicChannelTree(context.TODO()).IsArchivedChannel(cE))
			assertCachedThreadCounts(t, cm.T, cA, 0, 1)
			assertCachedThreadCounts(t, cm.T, cAB, 0, 2)
		}
	})
}

func TestManagerImpl_UnarchiveChannel(t *testing.T) {
	t.Parallel()

	t.Run("ErrChannelNotFound", func(t *testing.T) {
		t.Parallel()
		ctrl := gomock.NewController(t)
		repo := mock_repository.NewMockChannelRepository(ctrl)
		cm := initCM(t, repo)

		repo.EXPECT().
			GetChannel(gomock.Any(), gomock.Any()).
			Return(nil, repository.ErrNotFound).
			AnyTimes()

		err := cm.UnarchiveChannel(context.TODO(), cNotFound, uuid.Nil)
		assert.EqualError(t, err, ErrChannelNotFound.Error())
	})

	t.Run("noop (already not archived)", func(t *testing.T) {
		t.Parallel()
		ctrl := gomock.NewController(t)
		repo := mock_repository.NewMockChannelRepository(ctrl)
		cm := initCM(t, repo)

		err := cm.UnarchiveChannel(context.TODO(), cA, uuid.Nil)
		assert.NoError(t, err)
	})

	t.Run("ErrInvalidParentChannel", func(t *testing.T) {
		t.Parallel()
		ctrl := gomock.NewController(t)
		repo := mock_repository.NewMockChannelRepository(ctrl)
		cm := initCM(t, repo)

		err := cm.UnarchiveChannel(context.TODO(), cABBC, uuid.Nil)
		assert.EqualError(t, err, ErrInvalidParentChannel.Error())
	})

	t.Run("success", func(t *testing.T) {
		t.Parallel()
		ctrl := gomock.NewController(t)
		repo := mock_repository.NewMockChannelRepository(ctrl)
		cm := initCM(t, repo)

		cm.T.nodes[cABB].totalThreadCount = 1

		repo.EXPECT().
			UpdateChannel(gomock.Any(), cABB, repository.UpdateChannelArgs{Visibility: optional.From(true)}).
			Return(&model.Channel{ID: cABB, Name: "b", ParentID: cAB, Topic: "", IsForced: false, Type: model.ChannelTypePublic, IsVisible: true}, nil).
			Times(1)
		repo.EXPECT().
			RecordChannelEvent(gomock.Any(), gomock.Any(), model.ChannelEventVisibilityChanged, gomock.Any(), gomock.Any()).
			Return(nil).
			Times(1)

		err := cm.UnarchiveChannel(context.TODO(), cABB, uuid.Nil)
		cm.P.Wait()
		if assert.NoError(t, err) {
			assert.False(t, cm.PublicChannelTree(context.TODO()).IsArchivedChannel(cABB))
			assert.True(t, cm.PublicChannelTree(context.TODO()).IsArchivedChannel(cABBC))
			assertCachedThreadCounts(t, cm.T, cABB, 0, 1)
		}
	})
}

func TestManagerImpl_GetDMChannel(t *testing.T) {
	t.Parallel()

	for _, uuidVersion := range []int{4, 7} {
		t.Run(fmt.Sprintf("UUIDv%d", uuidVersion), func(t *testing.T) {
			t.Parallel()
			t.Run("ErrChannelNotFound", func(t *testing.T) {
				t.Parallel()
				ctrl := gomock.NewController(t)
				repo := mock_repository.NewMockChannelRepository(ctrl)
				cm := initCM(t, repo)

				_, err := cm.GetDMChannel(context.TODO(), uuid.Nil, uuid.Nil)
				assert.EqualError(t, err, ErrChannelNotFound.Error())
				_, err = cm.GetDMChannel(context.TODO(), mustGenerateUUID(uuidVersion), uuid.Nil)
				assert.EqualError(t, err, ErrChannelNotFound.Error())
				_, err = cm.GetDMChannel(context.TODO(), uuid.Nil, mustGenerateUUID(uuidVersion))
				assert.EqualError(t, err, ErrChannelNotFound.Error())
			})

			t.Run("repository error1", func(t *testing.T) {
				t.Parallel()
				ctrl := gomock.NewController(t)
				repo := mock_repository.NewMockChannelRepository(ctrl)
				cm := initCM(t, repo)

				mockErr := errors.New("mock error")
				repo.EXPECT().
					GetDirectMessageChannel(gomock.Any(), gomock.Any(), gomock.Any()).
					Return(nil, mockErr).
					AnyTimes()

				_, err := cm.GetDMChannel(context.TODO(), mustGenerateUUID(uuidVersion), mustGenerateUUID(uuidVersion))
				if assert.Error(t, err) {
					assert.Equal(t, mockErr, errors.Unwrap(err))
				}
			})

			t.Run("repository error2", func(t *testing.T) {
				t.Parallel()
				ctrl := gomock.NewController(t)
				repo := mock_repository.NewMockChannelRepository(ctrl)
				cm := initCM(t, repo)

				mockErr := errors.New("mock error")
				repo.EXPECT().
					GetDirectMessageChannel(gomock.Any(), gomock.Any(), gomock.Any()).
					Return(nil, repository.ErrNotFound).
					Times(1)
				repo.EXPECT().
					CreateChannel(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).
					Return(nil, mockErr).
					Times(1)

				_, err := cm.GetDMChannel(context.TODO(), mustGenerateUUID(uuidVersion), mustGenerateUUID(uuidVersion))
				if assert.Error(t, err) {
					assert.Equal(t, mockErr, errors.Unwrap(err))
				}
			})

			t.Run("success (found)", func(t *testing.T) {
				t.Parallel()
				ctrl := gomock.NewController(t)
				repo := mock_repository.NewMockChannelRepository(ctrl)
				cm := initCM(t, repo)

				uid1 := uuid.NewV3(uuid.Nil, "u1")
				uid2 := uuid.NewV3(uuid.Nil, "u2")
				dm1 := &model.Channel{
					ID:        uuid.NewV3(uuid.Nil, "c 1-1"),
					Name:      "a",
					ParentID:  dmChannelRootUUID,
					IsForced:  false,
					Type:      model.ChannelTypeDM,
					IsVisible: true,
				}
				repo.EXPECT().
					GetDirectMessageChannel(gomock.Any(), uid1, uid2).
					Return(dm1, nil).
					Times(1)

				ch, err := cm.GetDMChannel(context.TODO(), uid1, uid2)
				if assert.NoError(t, err) {
					assert.EqualValues(t, dm1, ch)
				}
			})

			t.Run("succes (create)", func(t *testing.T) {
				t.Parallel()
				ctrl := gomock.NewController(t)
				repo := mock_repository.NewMockChannelRepository(ctrl)
				cm := initCM(t, repo)

				uid1 := uuid.NewV3(uuid.Nil, "u1")
				uid2 := uuid.NewV3(uuid.Nil, "u2")
				repo.EXPECT().
					GetDirectMessageChannel(gomock.Any(), uid1, uid2).
					Return(nil, repository.ErrNotFound).
					Times(1)

				repo.EXPECT().
					CreateChannel(gomock.Any(), gomock.Any(), set.UUIDSetFromArray([]uuid.UUID{uid1, uid2}), model.ChannelTypeDM).
					Return(&model.Channel{
						ID:        uuid.NewV3(uuid.Nil, "c 1-1"),
						Name:      "dm_" + random.AlphaNumeric(17),
						ParentID:  dmChannelRootUUID,
						IsForced:  false,
						Type:      model.ChannelTypeDM,
						IsVisible: true,
					}, nil).
					Times(1)

				_, err := cm.GetDMChannel(context.TODO(), uid1, uid2)
				assert.NoError(t, err)
			})
		})
	}
}

func TestManagerImpl_GetDMChannelMembers(t *testing.T) {
	t.Parallel()

	for _, uuidVersion := range []int{4, 7} {
		t.Run(fmt.Sprintf("UUIDv%d", uuidVersion), func(t *testing.T) {
			t.Parallel()
			t.Run("success", func(t *testing.T) {
				t.Parallel()
				ctrl := gomock.NewController(t)
				repo := mock_repository.NewMockChannelRepository(ctrl)
				cm := initCM(t, repo)

				id := mustGenerateUUID(uuidVersion)
				expected := []uuid.UUID{cA, cE}
				repo.EXPECT().
					GetPrivateChannelMemberIDs(gomock.Any(), id).
					Return(expected, nil).
					Times(1)

				repo.EXPECT().
					GetPrivateChannelMemberIDs(gomock.Any(), cNotFound).
					Return([]uuid.UUID{}, nil).
					Times(1)

				if ids, err := cm.GetDMChannelMembers(context.TODO(), id); assert.NoError(t, err) {
					assert.ElementsMatch(t, expected, ids)
				}

				if ids, err := cm.GetDMChannelMembers(context.TODO(), cNotFound); assert.NoError(t, err) {
					assert.Empty(t, ids)
				}
			})

			t.Run("repository error", func(t *testing.T) {
				t.Parallel()
				ctrl := gomock.NewController(t)
				repo := mock_repository.NewMockChannelRepository(ctrl)
				cm := initCM(t, repo)

				mockErr := errors.New("mock error")
				repo.EXPECT().
					GetPrivateChannelMemberIDs(gomock.Any(), gomock.Any()).
					Return(nil, mockErr).
					Times(1)

				_, err := cm.GetDMChannelMembers(context.TODO(), uuid.Nil)
				if assert.Error(t, err) {
					assert.Equal(t, mockErr, errors.Unwrap(err))
				}
			})
		})
	}
}

func TestManagerImpl_GetDMChannelMapping(t *testing.T) {
	t.Parallel()

	uid1 := uuid.NewV3(uuid.Nil, "u1")
	uid2 := uuid.NewV3(uuid.Nil, "u2")
	uid3 := uuid.NewV3(uuid.Nil, "u3")
	uid4 := uuid.NewV3(uuid.Nil, "u4")
	cid1 := uuid.NewV3(uuid.Nil, "c 1-1")
	cid2 := uuid.NewV3(uuid.Nil, "c 1-2")
	cid3 := uuid.NewV3(uuid.Nil, "c 1-3")

	t.Run("success", func(t *testing.T) {
		t.Parallel()
		ctrl := gomock.NewController(t)
		repo := mock_repository.NewMockChannelRepository(ctrl)
		cm := initCM(t, repo)

		repo.EXPECT().
			GetDirectMessageChannelMapping(gomock.Any(), uid1).
			Return([]*model.DMChannelMapping{
				{ChannelID: cid1, User1: uid1, User2: uid1},
				{ChannelID: cid2, User1: uid1, User2: uid2},
				{ChannelID: cid3, User1: uid1, User2: uid3},
			}, nil).
			Times(1)

		repo.EXPECT().
			GetDirectMessageChannelMapping(gomock.Any(), uid2).
			Return([]*model.DMChannelMapping{
				{ChannelID: cid2, User1: uid1, User2: uid2},
			}, nil).
			Times(1)

		repo.EXPECT().
			GetDirectMessageChannelMapping(gomock.Any(), uid4).
			Return([]*model.DMChannelMapping{}, nil).
			Times(1)

		if m, err := cm.GetDMChannelMapping(context.TODO(), uid1); assert.NoError(t, err) {
			assert.EqualValues(t, m, map[uuid.UUID]uuid.UUID{
				cid1: uid1,
				cid2: uid2,
				cid3: uid3,
			})
		}

		if m, err := cm.GetDMChannelMapping(context.TODO(), uid2); assert.NoError(t, err) {
			assert.EqualValues(t, m, map[uuid.UUID]uuid.UUID{
				cid2: uid1,
			})
		}

		if m, err := cm.GetDMChannelMapping(context.TODO(), uid4); assert.NoError(t, err) {
			assert.EqualValues(t, m, map[uuid.UUID]uuid.UUID{})
		}
	})

	t.Run("repository error", func(t *testing.T) {
		t.Parallel()
		ctrl := gomock.NewController(t)
		repo := mock_repository.NewMockChannelRepository(ctrl)
		cm := initCM(t, repo)

		mockErr := errors.New("mock error")
		repo.EXPECT().
			GetDirectMessageChannelMapping(gomock.Any(), uid1).
			Return(nil, mockErr).
			Times(1)

		_, err := cm.GetDMChannelMapping(context.TODO(), uid1)
		if assert.Error(t, err) {
			assert.Equal(t, mockErr, errors.Unwrap(err))
		}
	})
}

func TestManagerImpl_IsChannelAccessibleToUser(t *testing.T) {
	t.Parallel()

	uid1 := uuid.NewV3(uuid.Nil, "u1")
	uid2 := uuid.NewV3(uuid.Nil, "u2")
	uid3 := uuid.NewV3(uuid.Nil, "u3")
	//接頭語cはDMチャンネル、接頭語tはThreadチャンネル
	cid1 := uuid.NewV3(uuid.Nil, "c 1-1")
	cid2 := uuid.NewV3(uuid.Nil, "c 1-2")
	cid3 := uuid.NewV3(uuid.Nil, "c 1-3")
	tid1 := uuid.NewV3(uuid.Nil, "t 1-1")

	t.Run("success", func(t *testing.T) {
		t.Parallel()
		ctrl := gomock.NewController(t)
		repo := mock_repository.NewMockChannelRepository(ctrl)
		cm := initCM(t, repo)

		//GetChannelのリポジトリ予測
		repo.EXPECT().
			GetChannel(gomock.Any(), cNotFound).
			Return(nil, repository.ErrNotFound).
			AnyTimes()

		repo.EXPECT().
			GetChannel(gomock.Any(), cA).
			Return(&model.Channel{ID: cA, Type: model.ChannelTypePublic}, nil).
			AnyTimes()

		repo.EXPECT().
			GetChannel(gomock.Any(), cABB).
			Return(&model.Channel{ID: cABB, Type: model.ChannelTypePublic}, nil).
			AnyTimes()

		repo.EXPECT().
			GetChannel(gomock.Any(), cid1).
			Return(&model.Channel{ID: cid1, Type: model.ChannelTypeDM}, nil).
			AnyTimes()

		repo.EXPECT().
			GetChannel(gomock.Any(), cid2).
			Return(&model.Channel{ID: cid2, Type: model.ChannelTypeDM}, nil).
			AnyTimes()

		repo.EXPECT().
			GetChannel(gomock.Any(), cid3).
			Return(&model.Channel{ID: cid3, Type: model.ChannelTypeDM}, nil).
			AnyTimes()

		repo.EXPECT().
			GetChannel(gomock.Any(), tid1).
			Return(&model.Channel{ID: tid1, Type: model.ChannelTypeThread}, nil).
			AnyTimes()

		//GetPrivateChannelMemberIDsのEXPECT
		repo.EXPECT().
			GetPrivateChannelMemberIDs(gomock.Any(), cNotFound).
			Return([]uuid.UUID{}, nil).
			AnyTimes()

		repo.EXPECT().
			GetPrivateChannelMemberIDs(gomock.Any(), cid1).
			Return([]uuid.UUID{uid1}, nil).
			AnyTimes()

		repo.EXPECT().
			GetPrivateChannelMemberIDs(gomock.Any(), cid2).
			Return([]uuid.UUID{uid1, uid2}, nil).
			AnyTimes()

		repo.EXPECT().
			GetPrivateChannelMemberIDs(gomock.Any(), cid3).
			Return([]uuid.UUID{uid1, uid3}, nil).
			AnyTimes()

		cases := []struct {
			User    uuid.UUID
			Channel uuid.UUID
			OK      bool
		}{
			{User: uid1, Channel: cA, OK: true},
			{User: uid1, Channel: cid1, OK: true},
			{User: uid1, Channel: cid2, OK: true},
			{User: uid2, Channel: cABB, OK: true},
			{User: uid2, Channel: cid2, OK: true},
			{User: uid2, Channel: cid3, OK: false},
			{User: uid3, Channel: cid1, OK: false},
			{User: uid1, Channel: cNotFound, OK: false},

			//スレッドのテストケース
			//スレッドはどのユーザーでもアクセス可能
			{User: uid1, Channel: tid1, OK: true},
			{User: uid2, Channel: tid1, OK: true},
			{User: uid3, Channel: tid1, OK: true},
		}
		for i, c := range cases {
			t.Run(strconv.Itoa(i), func(t *testing.T) {
				ok, err := cm.IsChannelAccessibleToUser(context.TODO(), c.User, c.Channel)
				if assert.NoError(t, err) {
					assert.Equal(t, c.OK, ok)
				}
			})
		}
	})

	t.Run("repository error", func(t *testing.T) {
		t.Parallel()
		ctrl := gomock.NewController(t)
		repo := mock_repository.NewMockChannelRepository(ctrl)
		cm := initCM(t, repo)

		mockErr := errors.New("mock error")
		repo.EXPECT().
			GetChannel(gomock.Any(), gomock.Any()).
			Return(&model.Channel{ID: cid1, Type: model.ChannelTypeDM}, nil).
			Times(1)

		repo.EXPECT().
			GetPrivateChannelMemberIDs(gomock.Any(), gomock.Any()).
			Return(nil, mockErr).
			Times(1)

		_, err := cm.IsChannelAccessibleToUser(context.TODO(), uid1, cid1)
		if assert.Error(t, err) {
			assert.Equal(t, mockErr, errors.Unwrap(err))
		}
	})
}

func TestManagerImpl_IsPublicChannel(t *testing.T) {
	t.Parallel()

	ctrl := gomock.NewController(t)
	repo := mock_repository.NewMockChannelRepository(ctrl)
	cm := initCM(t, repo)

	assert.True(t, cm.IsPublicChannel(context.TODO(), cA))
	assert.False(t, cm.IsPublicChannel(context.TODO(), cNotFound))
}

func TestManagerImpl_GetChannelSubscribers(t *testing.T) {
	t.Parallel()

	t.Run("Public channel", func(t *testing.T) {
		t.Parallel()

		repo := mock_repository.NewMockChannelRepository(gomock.NewController(t))
		cm := initCM(t, repo)
		id := mustGenerateUUID()

		repo.EXPECT().GetChannelSubscriptions(gomock.Any(), repository.ChannelSubscriptionQuery{}.SetChannel(cA).SetLevel(model.ChannelSubscribeLevelMarkAndNotify)).Return([]*model.UserSubscribeChannel{{UserID: id}}, nil)

		users, err := cm.GetChannelSubscribers(context.Background(), cA)
		require.NoError(t, err)
		assert.Equal(t, []uuid.UUID{id}, users)
	})

	t.Run("Empty subscribers", func(t *testing.T) {
		t.Parallel()

		repo := mock_repository.NewMockChannelRepository(gomock.NewController(t))
		cm := initCM(t, repo)

		repo.EXPECT().GetChannelSubscriptions(gomock.Any(), gomock.Any()).Return(nil, nil)

		users, err := cm.GetChannelSubscribers(context.Background(), cA)
		require.NoError(t, err)
		assert.NotNil(t, users)
		assert.Empty(t, users)
	})

	t.Run("Thread channel", func(t *testing.T) {
		t.Parallel()

		repo := mock_repository.NewMockChannelRepository(gomock.NewController(t))
		cm := initCM(t, repo)
		id := mustGenerateUUID()

		repo.EXPECT().GetThreadSubscribers(gomock.Any(), cEKL).Return([]uuid.UUID{id}, nil)

		users, err := cm.GetChannelSubscribers(context.Background(), cEKL)
		require.NoError(t, err)
		assert.Equal(t, []uuid.UUID{id}, users)
	})

	t.Run("Not Found", func(t *testing.T) {
		t.Parallel()

		repo := mock_repository.NewMockChannelRepository(gomock.NewController(t))
		cm := initCM(t, repo)

		repo.EXPECT().GetChannel(gomock.Any(), cNotFound).Return(nil, repository.ErrNotFound)

		_, err := cm.GetChannelSubscribers(context.Background(), cNotFound)
		assert.ErrorIs(t, err, ErrChannelNotFound)
	})

	t.Run("Invalid channel", func(t *testing.T) {
		t.Parallel()

		repo := mock_repository.NewMockChannelRepository(gomock.NewController(t))
		cm := initCM(t, repo)

		repo.EXPECT().GetChannel(gomock.Any(), cNotFound).Return(&model.Channel{ID: cNotFound, Type: model.ChannelTypeDM}, nil)

		_, err := cm.GetChannelSubscribers(context.Background(), cNotFound)
		assert.ErrorIs(t, err, ErrInvalidChannel)
	})

	t.Run("Forced notification", func(t *testing.T) {
		t.Parallel()

		repo := mock_repository.NewMockChannelRepository(gomock.NewController(t))
		cm := initCM(t, repo)

		_, err := cm.GetChannelSubscribers(context.Background(), cE)
		assert.ErrorIs(t, err, ErrForcedNotification)
	})

	t.Run("Public repository error", func(t *testing.T) {
		t.Parallel()

		repo := mock_repository.NewMockChannelRepository(gomock.NewController(t))
		cm := initCM(t, repo)
		repoErr := errors.New("repository error")

		repo.EXPECT().GetChannelSubscriptions(gomock.Any(), gomock.Any()).Return(nil, repoErr)

		_, err := cm.GetChannelSubscribers(context.Background(), cA)
		assert.ErrorIs(t, err, repoErr)
	})

	t.Run("Thread repository error", func(t *testing.T) {
		t.Parallel()

		repo := mock_repository.NewMockChannelRepository(gomock.NewController(t))
		cm := initCM(t, repo)
		repoErr := errors.New("repository error")

		repo.EXPECT().GetThreadSubscribers(gomock.Any(), cEKL).Return(nil, repoErr)

		_, err := cm.GetChannelSubscribers(context.Background(), cEKL)
		assert.ErrorIs(t, err, repoErr)
	})
}

func TestManagerImpl_SetChannelSubscribers(t *testing.T) {
	t.Parallel()

	t.Run("Public channel", func(t *testing.T) {
		t.Parallel()

		repo := mock_repository.NewMockChannelRepository(gomock.NewController(t))
		cm := initCM(t, repo)
		added := mustGenerateUUID()
		removed := mustGenerateUUID()
		updater := mustGenerateUUID()
		args := repository.ChangeChannelSubscriptionArgs{Subscription: map[uuid.UUID]model.ChannelSubscribeLevel{added: model.ChannelSubscribeLevelMarkAndNotify}, KeepOffLevel: true, Replace: true}

		repo.EXPECT().ChangeChannelSubscription(gomock.Any(), cA, args).Return([]uuid.UUID{added}, []uuid.UUID{removed}, nil)
		repo.EXPECT().RecordChannelEvent(gomock.Any(), cA, model.ChannelEventSubscribersChanged, model.ChannelEventDetail{"userId": updater, "on": []uuid.UUID{added}, "off": []uuid.UUID{removed}}, gomock.Any()).Return(nil)

		err := cm.SetChannelSubscribers(context.Background(), cA, []uuid.UUID{added}, updater)
		require.NoError(t, err)
		cm.Wait()
	})

	t.Run("Thread channel", func(t *testing.T) {
		t.Parallel()

		repo := mock_repository.NewMockChannelRepository(gomock.NewController(t))
		cm := initCM(t, repo)
		added := mustGenerateUUID()
		removed := mustGenerateUUID()
		updater := mustGenerateUUID()
		args := repository.ChangeChannelSubscriptionArgs{Subscription: map[uuid.UUID]model.ChannelSubscribeLevel{added: model.ChannelSubscribeLevelMarkAndNotify}, KeepOffLevel: true, Replace: true}

		repo.EXPECT().ChangeThreadSubscription(gomock.Any(), cEKL, args).Return([]uuid.UUID{added}, []uuid.UUID{removed}, []uuid.UUID{added, removed}, nil)
		repo.EXPECT().RecordChannelEvent(gomock.Any(), cEKL, model.ChannelEventSubscribersChanged, model.ChannelEventDetail{"userId": updater, "on": []uuid.UUID{added}, "off": []uuid.UUID{removed}}, gomock.Any()).Return(nil)

		err := cm.SetChannelSubscribers(context.Background(), cEKL, []uuid.UUID{added}, updater)
		require.NoError(t, err)
		cm.Wait()
	})

	t.Run("Not Found", func(t *testing.T) {
		t.Parallel()

		repo := mock_repository.NewMockChannelRepository(gomock.NewController(t))
		cm := initCM(t, repo)

		repo.EXPECT().GetChannel(gomock.Any(), cNotFound).Return(nil, repository.ErrNotFound)

		err := cm.SetChannelSubscribers(context.Background(), cNotFound, nil, uuid.Nil)
		assert.ErrorIs(t, err, ErrChannelNotFound)
	})

	t.Run("DM", func(t *testing.T) {
		t.Parallel()

		repo := mock_repository.NewMockChannelRepository(gomock.NewController(t))
		cm := initCM(t, repo)

		repo.EXPECT().GetChannel(gomock.Any(), cNotFound).Return(&model.Channel{ID: cNotFound, Type: model.ChannelTypeDM}, nil)

		err := cm.SetChannelSubscribers(context.Background(), cNotFound, nil, uuid.Nil)
		assert.ErrorIs(t, err, ErrInvalidChannel)
	})

	t.Run("Forced notification", func(t *testing.T) {
		t.Parallel()

		repo := mock_repository.NewMockChannelRepository(gomock.NewController(t))
		cm := initCM(t, repo)

		err := cm.SetChannelSubscribers(context.Background(), cE, nil, uuid.Nil)
		assert.ErrorIs(t, err, ErrForcedNotification)
	})

	t.Run("Repository error", func(t *testing.T) {
		t.Parallel()

		repo := mock_repository.NewMockChannelRepository(gomock.NewController(t))
		cm := initCM(t, repo)
		repoErr := errors.New("repository error")

		repo.EXPECT().ChangeThreadSubscription(gomock.Any(), cEKL, gomock.Any()).Return(nil, nil, nil, repoErr)

		err := cm.SetChannelSubscribers(context.Background(), cEKL, nil, uuid.Nil)
		assert.ErrorIs(t, err, repoErr)
	})
}

func TestManagerImpl_EditChannelSubscribers(t *testing.T) {
	t.Parallel()

	t.Run("Public channel", func(t *testing.T) {
		t.Parallel()

		repo := mock_repository.NewMockChannelRepository(gomock.NewController(t))
		cm := initCM(t, repo)
		added := mustGenerateUUID()
		removed := mustGenerateUUID()
		unchanged := mustGenerateUUID()
		updater := mustGenerateUUID()
		args := repository.ChangeChannelSubscriptionArgs{Subscription: map[uuid.UUID]model.ChannelSubscribeLevel{added: model.ChannelSubscribeLevelMarkAndNotify, removed: model.ChannelSubscribeLevelNone}, KeepOffLevel: true}

		repo.EXPECT().ChangeChannelSubscription(gomock.Any(), cA, args).Return([]uuid.UUID{added}, []uuid.UUID{removed}, nil)
		repo.EXPECT().RecordChannelEvent(gomock.Any(), cA, model.ChannelEventSubscribersChanged, model.ChannelEventDetail{"userId": updater, "on": []uuid.UUID{added}, "off": []uuid.UUID{removed}}, gomock.Any()).Return(nil)

		err := cm.EditChannelSubscribers(context.Background(), cA, []uuid.UUID{added, unchanged, added}, []uuid.UUID{removed, unchanged, removed}, updater)
		require.NoError(t, err)
		cm.Wait()
	})

	t.Run("Thread channel", func(t *testing.T) {
		t.Parallel()

		repo := mock_repository.NewMockChannelRepository(gomock.NewController(t))
		cm := initCM(t, repo)
		added := mustGenerateUUID()
		removed := mustGenerateUUID()
		unchanged := mustGenerateUUID()
		updater := mustGenerateUUID()
		args := repository.ChangeChannelSubscriptionArgs{Subscription: map[uuid.UUID]model.ChannelSubscribeLevel{added: model.ChannelSubscribeLevelMarkAndNotify, removed: model.ChannelSubscribeLevelNone}, KeepOffLevel: true}

		repo.EXPECT().ChangeThreadSubscription(gomock.Any(), cEKL, args).Return([]uuid.UUID{added}, []uuid.UUID{removed}, []uuid.UUID{added, removed}, nil)
		repo.EXPECT().RecordChannelEvent(gomock.Any(), cEKL, model.ChannelEventSubscribersChanged, model.ChannelEventDetail{"userId": updater, "on": []uuid.UUID{added}, "off": []uuid.UUID{removed}}, gomock.Any()).Return(nil)

		err := cm.EditChannelSubscribers(context.Background(), cEKL, []uuid.UUID{added, unchanged, added}, []uuid.UUID{removed, unchanged, removed}, updater)
		require.NoError(t, err)
		cm.Wait()
	})

	t.Run("Not Found", func(t *testing.T) {
		t.Parallel()

		repo := mock_repository.NewMockChannelRepository(gomock.NewController(t))
		cm := initCM(t, repo)

		repo.EXPECT().GetChannel(gomock.Any(), cNotFound).Return(nil, repository.ErrNotFound)

		err := cm.EditChannelSubscribers(context.Background(), cNotFound, nil, nil, uuid.Nil)
		assert.ErrorIs(t, err, ErrChannelNotFound)
	})

	t.Run("DM", func(t *testing.T) {
		t.Parallel()

		repo := mock_repository.NewMockChannelRepository(gomock.NewController(t))
		cm := initCM(t, repo)

		repo.EXPECT().GetChannel(gomock.Any(), cNotFound).Return(&model.Channel{ID: cNotFound, Type: model.ChannelTypeDM}, nil)

		err := cm.EditChannelSubscribers(context.Background(), cNotFound, nil, nil, uuid.Nil)
		assert.ErrorIs(t, err, ErrInvalidChannel)
	})

	t.Run("Forced notification", func(t *testing.T) {
		t.Parallel()

		repo := mock_repository.NewMockChannelRepository(gomock.NewController(t))
		cm := initCM(t, repo)

		err := cm.EditChannelSubscribers(context.Background(), cE, nil, nil, uuid.Nil)
		assert.ErrorIs(t, err, ErrForcedNotification)
	})

	t.Run("Repository error", func(t *testing.T) {
		t.Parallel()

		repo := mock_repository.NewMockChannelRepository(gomock.NewController(t))
		cm := initCM(t, repo)
		repoErr := errors.New("repository error")

		repo.EXPECT().ChangeThreadSubscription(gomock.Any(), cEKL, gomock.Any()).Return(nil, nil, nil, repoErr)

		err := cm.EditChannelSubscribers(context.Background(), cEKL, nil, nil, uuid.Nil)
		assert.ErrorIs(t, err, repoErr)
	})
}

func TestManagerImpl_IsArchivedChannel(t *testing.T) {
	t.Parallel()

	t.Run("Public channel", func(t *testing.T) {
		t.Parallel()

		repo := mock_repository.NewMockChannelRepository(gomock.NewController(t))
		cm := initCM(t, repo)

		archived, err := cm.IsArchivedChannel(context.Background(), cA)
		require.NoError(t, err)
		assert.False(t, archived)

		archived, err = cm.IsArchivedChannel(context.Background(), cABB)
		require.NoError(t, err)
		assert.True(t, archived)
	})

	t.Run("Thread channel", func(t *testing.T) {
		t.Parallel()

		repo := mock_repository.NewMockChannelRepository(gomock.NewController(t))
		cm := initCM(t, repo)
		id := mustGenerateUUID()

		repo.EXPECT().GetChannel(gomock.Any(), id).Return(&model.Channel{ID: id, Type: model.ChannelTypeThread, IsVisible: true}, nil)

		archived, err := cm.IsArchivedChannel(context.Background(), id)
		require.NoError(t, err)
		assert.False(t, archived)
	})

	t.Run("Archived thread channel", func(t *testing.T) {
		t.Parallel()

		repo := mock_repository.NewMockChannelRepository(gomock.NewController(t))
		cm := initCM(t, repo)
		id := mustGenerateUUID()

		repo.EXPECT().GetChannel(gomock.Any(), id).Return(&model.Channel{ID: id, Type: model.ChannelTypeThread, IsVisible: false}, nil)

		archived, err := cm.IsArchivedChannel(context.Background(), id)
		require.NoError(t, err)
		assert.True(t, archived)
	})

	t.Run("DM", func(t *testing.T) {
		t.Parallel()

		repo := mock_repository.NewMockChannelRepository(gomock.NewController(t))
		cm := initCM(t, repo)
		id := mustGenerateUUID()

		repo.EXPECT().GetChannel(gomock.Any(), id).Return(&model.Channel{ID: id, Type: model.ChannelTypeDM, IsVisible: true}, nil)

		archived, err := cm.IsArchivedChannel(context.Background(), id)
		require.NoError(t, err)
		assert.False(t, archived)
	})

	t.Run("Archived DM", func(t *testing.T) {
		t.Parallel()

		repo := mock_repository.NewMockChannelRepository(gomock.NewController(t))
		cm := initCM(t, repo)
		id := mustGenerateUUID()

		repo.EXPECT().GetChannel(gomock.Any(), id).Return(&model.Channel{ID: id, Type: model.ChannelTypeDM, IsVisible: false}, nil)

		archived, err := cm.IsArchivedChannel(context.Background(), id)
		require.NoError(t, err)
		assert.True(t, archived)
	})

	t.Run("Not Found", func(t *testing.T) {
		t.Parallel()

		repo := mock_repository.NewMockChannelRepository(gomock.NewController(t))
		cm := initCM(t, repo)

		repo.EXPECT().GetChannel(gomock.Any(), cNotFound).Return(nil, repository.ErrNotFound)

		_, err := cm.IsArchivedChannel(context.Background(), cNotFound)
		assert.ErrorIs(t, err, ErrChannelNotFound)
	})

	t.Run("Repository error", func(t *testing.T) {
		t.Parallel()

		repo := mock_repository.NewMockChannelRepository(gomock.NewController(t))
		cm := initCM(t, repo)
		repoErr := errors.New("repository error")

		repo.EXPECT().GetChannel(gomock.Any(), cNotFound).Return(nil, repoErr)

		_, err := cm.IsArchivedChannel(context.Background(), cNotFound)
		assert.ErrorIs(t, err, repoErr)
	})
}

func TestTreeWriteCommitFailure(t *testing.T) {
	t.Parallel()
	repo := mock_repository.NewMockChannelRepository(gomock.NewController(t))
	cm := initCM(t, repo)
	tx := &testutils.TransactionManager{CommitErr: assert.AnError}
	cm.tx = tx
	id := mustGenerateUUID()
	repo.EXPECT().CreateChannel(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).
		Return(&model.Channel{ID: id, Name: "retry", IsVisible: true}, nil).Times(2)
	events := cm.hub.Subscribe(2, event.ChannelCreated).Receiver
	ctx := t.Context()
	ch, err := cm.CreatePublicChannel(ctx, "retry", uuid.Nil, uuid.Nil)
	require.ErrorIs(t, err, assert.AnError)
	require.Nil(t, ch)
	require.False(t, cm.T.IsChannelPresent(id))
	require.Empty(t, events)
	tx.CommitErr = nil
	_, err = cm.CreatePublicChannel(ctx, "retry", uuid.Nil, uuid.Nil)
	require.NoError(t, err)
	require.True(t, cm.T.IsChannelPresent(id))
	require.Len(t, events, 1)
}

func TestTreeWritePanicUnlocksWriter(t *testing.T) {
	t.Parallel()
	cm := initCM(t, nil)
	require.PanicsWithValue(t, "failed", func() {
		_ = cm.writeTree(t.Context(), func(context.Context, *treeUpdate) error {
			panic("failed")
		})
	})
	require.True(t, cm.writer.TryLock())
	cm.writer.Unlock()
}
