package channel

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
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
	"github.com/traPtitech/traQ/utils/optional"
	"github.com/traPtitech/traQ/utils/random"
)

var dmChannelRootUUID = uuid.Must(uuid.FromString(model.DirectMessageChannelRootID))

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

func newTestUsecase(t *testing.T, repo repository.ChannelRepository) *usecase {
	t.Helper()
	fullRepo, ok := repo.(repository.Repository)
	if !ok {
		fullRepo = channelTestRepository{ChannelRepository: repo}
	}
	return &usecase{
		resolver: resolver{repo: fullRepo, tree: makeTestChannelTree(t)},
		tx:       testutils.TestTxManager{}, hub: hub.New(), logger: zap.NewNop(),
	}
}

func assertCachedThreadCounts(t *testing.T, tree *channelTree, id uuid.UUID, visible, total int64) {
	t.Helper()
	ch, err := tree.lookupModel(id)
	require.NoError(t, err)
	assert.Equal(t, visible, ch.VisibleThreadCount)
	assert.Equal(t, total, ch.TotalThreadCount)
}

func TestNewUsecase(t *testing.T) {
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

		_, err := NewUsecase(channelTestRepository{ChannelRepository: repo}, testutils.TestTxManager{}, zap.NewNop(), hub.New())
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

		_, err := NewUsecase(channelTestRepository{ChannelRepository: repo}, testutils.TestTxManager{}, zap.NewNop(), hub.New())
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

		m, err := NewUsecase(channelTestRepository{ChannelRepository: repo}, testutils.TestTxManager{}, zap.NewNop(), hub.New())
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

		cm, err := NewUsecase(channelTestRepository{ChannelRepository: repo}, testutils.TestTxManager{}, zap.NewNop(), hub.New())
		require.NoError(t, err)
		tree := cm.(*usecase).tree
		assertCachedThreadCounts(t, tree, channel.ID, 1, 2)
		assert.Contains(t, string(tree.cachedJSON(false)), `"threadCount":1`)
		assert.Contains(t, string(tree.cachedJSON(true)), `"threadCount":2`)

		ch, err := cm.GetChannelFromPath(context.TODO(), channel.Name)
		require.NoError(t, err)
		assert.Equal(t, channel.ID, ch.ID)
		assert.Equal(t, channel.VisibleThreadCount, ch.VisibleThreadCount)
		assert.Equal(t, channel.TotalThreadCount, ch.TotalThreadCount)
	})
}

func TestUsecase_GetChannel(t *testing.T) {
	t.Parallel()

	must := func(c *model.Channel, _ error) *model.Channel { return c }

	t.Run("success", func(t *testing.T) {
		t.Parallel()
		ctrl := gomock.NewController(t)
		repo := mock_repository.NewMockChannelRepository(ctrl)
		cm := newTestUsecase(t, repo)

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
			Do(func(context.Context, uuid.UUID) {
				if assert.True(t, cm.tree.mu.TryLock(), "a tree miss must release the read lock before DB access") {
					cm.tree.mu.Unlock()
				}
			}).
			Return(dm1, nil).
			Times(1)

		cases := []struct {
			ID  uuid.UUID
			Exp *model.Channel
		}{
			{ID: cABFA, Exp: must(cm.tree.lookupModel(cABFA))},
			{ID: cABB, Exp: must(cm.tree.lookupModel(cABB))},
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
		cm := newTestUsecase(t, repo)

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
		cm := newTestUsecase(t, repo)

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

func TestUsecase_ChannelPathDuringRename(t *testing.T) {
	t.Parallel()
	cm := newTestUsecase(t, nil)
	var wg sync.WaitGroup

	// 大文字・小文字だけの変更なら、変更中も同じパスで子チャンネルを取得できる。
	cm.tree.mu.Lock()
	wg.Go(func() {
		assert.Equal(t, "a/b", strings.ToLower(cm.GetChannelPathFromID(t.Context(), cAB)))
	})
	wg.Go(func() {
		ch, err := cm.GetChannelFromPath(t.Context(), "a/b")
		if assert.NoError(t, err) {
			assert.Equal(t, cAB, ch.ID)
		}
	})
	cm.tree.move(cA, optional.Of[uuid.UUID]{}, optional.From("A"))
	cm.tree.mu.Unlock()
	wg.Wait()
}

func TestUsecase_CreatePublicChannel(t *testing.T) {
	t.Parallel()

	t.Run("ErrInvalidChannelName", func(t *testing.T) {
		t.Parallel()
		ctrl := gomock.NewController(t)
		repo := mock_repository.NewMockChannelRepository(ctrl)
		cm := newTestUsecase(t, repo)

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
		cm := newTestUsecase(t, repo)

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
		cm := newTestUsecase(t, repo)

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
		cm := newTestUsecase(t, repo)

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
		cm := newTestUsecase(t, repo)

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
		cm := newTestUsecase(t, repo)

		repo.EXPECT().
			CreateChannel(gomock.Any(), gomock.Any()).
			Return(nil, fmt.Errorf("duplicate: %w", repository.ErrAlreadyExists)).
			Times(1)

		_, err := cm.CreatePublicChannel(context.TODO(), "a", cA, uuid.Nil)
		require.ErrorIs(t, err, ErrChannelNameConflicts)
	})

	t.Run("repository error", func(t *testing.T) {
		t.Parallel()
		ctrl := gomock.NewController(t)
		repo := mock_repository.NewMockChannelRepository(ctrl)
		cm := newTestUsecase(t, repo)

		mockErr := errors.New("mock error")
		repo.EXPECT().
			CreateChannel(gomock.Any(), gomock.Any()).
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
						cm := newTestUsecase(t, repo)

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
							CreateChannel(gomock.Any(), gomock.Any()).
							Return(expected, nil).
							AnyTimes()

						if c.Parent != uuid.Nil {
							repo.EXPECT().
								RecordChannelEvents(gomock.Any(), []repository.ChannelEventInput{{ChannelID: c.Parent, EventType: model.ChannelEventChildCreated, Detail: model.ChannelEventDetail{
									"userId":    c.Creator,
									"channelId": cid,
								}}}).
								Return(nil).
								Times(1)
						}

						ch, err := cm.CreatePublicChannel(context.TODO(), c.Name, c.Parent, c.Creator)
						if assert.NoError(t, err) {
							assert.Equal(t, expected, ch)
							assert.True(t, cm.tree.contains(cid))
						}
					})
				}
			})
		}
	})
}

func TestUsecase_CreateThreadChannel(t *testing.T) {
	t.Parallel()

	t.Run("invalid name", func(t *testing.T) {
		t.Parallel()
		ctrl := gomock.NewController(t)
		cm := newTestUsecase(t, channelTestRepository{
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
				cm := newTestUsecase(t, channelTestRepository{
					ChannelRepository: channels,
					MessageRepository: messages,
				})

				mid, uid := mustGenerateUUID(version), mustGenerateUUID(version)
				ctx := context.Background()

				messages.EXPECT().
					GetMessageForUpdate(gomock.Any(), mid).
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
				cm := newTestUsecase(t, channelTestRepository{
					ChannelRepository: channels,
					MessageRepository: messages,
				})

				mid, uid := mustGenerateUUID(version), mustGenerateUUID(version)
				ctx := context.Background()

				mockErr := errors.New("database unavailable")

				messages.EXPECT().
					GetMessageForUpdate(gomock.Any(), mid).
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
				cm := newTestUsecase(t, channelTestRepository{
					ChannelRepository: channels,
					MessageRepository: messages,
				})

				mid, uid := mustGenerateUUID(version), mustGenerateUUID(version)
				ctx := context.Background()

				messages.EXPECT().
					GetMessageForUpdate(gomock.Any(), mid).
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
				cm := newTestUsecase(t, channelTestRepository{
					ChannelRepository: channels,
					MessageRepository: messages,
				})

				mid, uid := mustGenerateUUID(version), mustGenerateUUID(version)
				ctx := context.Background()

				messages.EXPECT().
					GetMessageForUpdate(gomock.Any(), mid).
					Return(&model.Message{ID: mid, ChannelID: cNotFound}, nil)

				channels.EXPECT().
					GetChannelForShare(gomock.Any(), cNotFound).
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
				cm := newTestUsecase(t, channelTestRepository{
					ChannelRepository: channels,
					MessageRepository: messages,
				})

				mid, uid := mustGenerateUUID(version), mustGenerateUUID(version)
				ctx := context.Background()

				mockErr := errors.New("database unavailable")

				messages.EXPECT().
					GetMessageForUpdate(gomock.Any(), mid).
					Return(&model.Message{ID: mid, ChannelID: cNotFound}, nil)

				channels.EXPECT().
					GetChannelForShare(gomock.Any(), cNotFound).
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
				cm := newTestUsecase(t, channelTestRepository{
					ChannelRepository: channels,
					MessageRepository: messages,
				})

				mid, uid := mustGenerateUUID(version), mustGenerateUUID(version)
				ctx := context.Background()

				messages.EXPECT().
					GetMessageForUpdate(gomock.Any(), mid).
					Return(&model.Message{ID: mid, ChannelID: cA}, nil)

				channels.EXPECT().
					GetChannelForShare(gomock.Any(), cA).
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
				cm := newTestUsecase(t, channelTestRepository{
					ChannelRepository: channels,
					MessageRepository: messages,
				})

				mid, uid := mustGenerateUUID(version), mustGenerateUUID(version)
				ctx := context.Background()

				messages.EXPECT().
					GetMessageForUpdate(gomock.Any(), mid).
					Return(&model.Message{ID: mid, ChannelID: cA}, nil)

				channels.EXPECT().
					GetChannelForShare(gomock.Any(), cA).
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
				cm := newTestUsecase(t, channelTestRepository{
					ChannelRepository: channels,
					MessageRepository: messages,
				})

				mid, uid := mustGenerateUUID(version), mustGenerateUUID(version)
				ctx := context.Background()

				messages.EXPECT().
					GetMessageForUpdate(gomock.Any(), mid).
					Return(&model.Message{ID: mid, ChannelID: cNotFound}, nil)

				channels.EXPECT().
					GetChannelForShare(gomock.Any(), cNotFound).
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
				cm := newTestUsecase(t, channelTestRepository{
					ChannelRepository: channels,
					MessageRepository: messages,
				})

				mid, uid := mustGenerateUUID(version), mustGenerateUUID(version)
				ctx := context.Background()

				messages.EXPECT().
					GetMessageForUpdate(gomock.Any(), mid).
					Return(&model.Message{ID: mid, ChannelID: cNotFound}, nil)

				channels.EXPECT().
					GetChannelForShare(gomock.Any(), cNotFound).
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
				cm := newTestUsecase(t, channelTestRepository{
					ChannelRepository: channels,
					MessageRepository: messages,
				})

				mid, uid := mustGenerateUUID(version), mustGenerateUUID(version)
				ctx := context.Background()

				messages.EXPECT().
					GetMessageForUpdate(gomock.Any(), mid).
					Return(&model.Message{ID: mid, ChannelID: cABB}, nil)

				channels.EXPECT().
					GetChannelForShare(gomock.Any(), cABB).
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
				cm := newTestUsecase(t, channelTestRepository{
					ChannelRepository: channels,
					MessageRepository: messages,
				})

				mid, uid := mustGenerateUUID(version), mustGenerateUUID(version)
				ctx := context.Background()

				messages.EXPECT().
					GetMessageForUpdate(gomock.Any(), mid).
					Return(&model.Message{ID: mid, ChannelID: cABBC}, nil)

				channels.EXPECT().
					GetChannelForShare(gomock.Any(), cABBC).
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
				cm := newTestUsecase(t, channelTestRepository{
					ChannelRepository: channels,
					MessageRepository: messages,
				})

				mid, uid := mustGenerateUUID(version), mustGenerateUUID(version)
				ctx := context.Background()

				messages.EXPECT().
					GetMessageForUpdate(gomock.Any(), mid).
					Return(&model.Message{ID: mid, ChannelID: cA}, nil)

				channels.EXPECT().
					GetChannelForShare(gomock.Any(), cA).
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
				cm := newTestUsecase(t, channelTestRepository{
					ChannelRepository: channels,
					MessageRepository: messages,
				})

				mid, uid := mustGenerateUUID(version), mustGenerateUUID(version)
				ctx := context.Background()

				mockErr := errors.New("database unavailable")

				messages.EXPECT().
					GetMessageForUpdate(gomock.Any(), mid).
					Return(&model.Message{ID: mid, ChannelID: cA}, nil)

				channels.EXPECT().
					GetChannelForShare(gomock.Any(), cA).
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
				cm := newTestUsecase(t, channelTestRepository{
					ChannelRepository: channels,
					MessageRepository: messages,
				})

				mid, uid := mustGenerateUUID(version), mustGenerateUUID(version)
				ctx := context.Background()

				messages.EXPECT().
					GetMessageForUpdate(gomock.Any(), mid).
					Return(&model.Message{ID: mid, ChannelID: cA}, nil)

				channels.EXPECT().
					GetChannelForShare(gomock.Any(), cA).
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
				cm := newTestUsecase(t, channelTestRepository{
					ChannelRepository: channels,
					MessageRepository: messages,
				})

				mid, uid := mustGenerateUUID(version), mustGenerateUUID(version)
				ctx := context.Background()

				mockErr := errors.New("database unavailable")

				messages.EXPECT().
					GetMessageForUpdate(gomock.Any(), mid).
					Return(&model.Message{ID: mid, ChannelID: cA}, nil)

				channels.EXPECT().
					GetChannelForShare(gomock.Any(), cA).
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
				cm := newTestUsecase(t, channelTestRepository{
					ChannelRepository: channels,
					MessageRepository: messages,
				})

				mid, uid := mustGenerateUUID(version), mustGenerateUUID(version)
				ctx := context.Background()

				parentMessage := &model.Message{ID: mid, ChannelID: cA}

				messages.EXPECT().
					GetMessageForUpdate(gomock.Any(), mid).
					Return(parentMessage, nil)

				channels.EXPECT().
					GetChannelForShare(gomock.Any(), cA).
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

				updatedParent := &model.Message{ID: mid, ChannelID: cA, Thread: &model.Thread{MessageID: mid, ChannelID: created.ID}}
				channels.EXPECT().CreateThread(gomock.Any(), args, model.Thread{MessageID: mid}).
					Return(&repository.CreatedThread{Thread: &model.Thread{ChannelID: created.ID, MessageID: mid, Channel: created}, Parent: updatedParent}, nil)

				channels.EXPECT().
					RecordChannelEvents(gomock.Any(), []repository.ChannelEventInput{{
						ChannelID: cA, EventType: model.ChannelEventChildCreated,
						Detail: model.ChannelEventDetail{"userId": uid, "channelId": created.ID},
					}}).
					Return(nil)

				th, err := cm.CreateThreadChannel(ctx, "thread", mid, uid)
				require.NoError(t, err)
				require.NotNil(t, th)
				assert.Equal(t, created.ID, th.ChannelID)
				assert.Equal(t, mid, th.MessageID)
				assert.Same(t, created, th.Channel)
				assert.Same(t, updatedParent, th.Message)
				assert.Nil(t, parentMessage.Thread)
				assertCachedThreadCounts(t, cm.tree, cA, 1, 1)
			})
		})
	}
}

func TestUsecase_CreateThreadChannelArchiveFirst(t *testing.T) {
	t.Parallel()
	ctrl := gomock.NewController(t)
	channels := mock_repository.NewMockChannelRepository(ctrl)
	messages := mock_repository.NewMockMessageRepository(ctrl)
	cm := newTestUsecase(t, channelTestRepository{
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
		GetMessageForUpdate(gomock.Any(), mid).
		DoAndReturn(func(context.Context, uuid.UUID) (*model.Message, error) {
			close(messageRead)
			return &model.Message{ID: mid, ChannelID: cA}, nil
		})

	channels.EXPECT().
		GetChannelForShare(gomock.Any(), cA).
		DoAndReturn(func(context.Context, uuid.UUID) (*model.Channel, error) {
			// The parent must be read while archiving is excluded, without a nested Tree lock.
			if cm.tree.mu.TryRLock() {
				cm.tree.mu.RUnlock()
				t.Error("parent lookup did not hold the Tree write lock")
			}
			close(parentRead)
			return &model.Channel{ID: cA, Type: model.ChannelTypePublic, IsVisible: !archived.Load()}, nil
		})

	channels.EXPECT().UpdateChannel(gomock.Any(), cA, repository.UpdateChannelArgs{Visibility: optional.From(false), UpdaterID: uid}).Return(&model.Channel{ID: cA, Type: model.ChannelTypePublic}, nil)
	channels.EXPECT().
		ArchiveChannels(gomock.Any(), gomock.Any()).
		DoAndReturn(func(context.Context, []uuid.UUID) ([]*model.Channel, error) {
			close(archiving)
			<-proceed

			archived.Store(true)
			return []*model.Channel{{ID: cA, Type: model.ChannelTypePublic, IsVisible: false}}, nil
		})

	channels.EXPECT().
		RecordChannelEvents(gomock.Any(), gomock.Any()).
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
		archiveDone <- cm.UpdateChannel(ctx, cA, UpdateChannelArgs{Visibility: optional.From(false), UpdaterID: uid})
	}

	go archive()
	wait(archiving)
	go create()
	select {
	case <-messageRead:
		t.Error("message lookup ran before archiving finished")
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
	assertCachedThreadCounts(t, cm.tree, cA, 0, 0)
}

func TestUsecase_CreateThreadChannelCreateFirst(t *testing.T) {
	t.Parallel()
	ctrl := gomock.NewController(t)
	channels := mock_repository.NewMockChannelRepository(ctrl)
	messages := mock_repository.NewMockMessageRepository(ctrl)
	cm := newTestUsecase(t, channelTestRepository{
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
		GetMessageForUpdate(gomock.Any(), mid).
		Return(&model.Message{ID: mid, ChannelID: cA}, nil)

	channels.EXPECT().
		GetChannelForShare(gomock.Any(), cA).
		DoAndReturn(func(context.Context, uuid.UUID) (*model.Channel, error) {
			// The parent must be read while archiving is excluded, without a nested Tree lock.
			if cm.tree.mu.TryRLock() {
				cm.tree.mu.RUnlock()
				t.Error("parent lookup did not hold the Tree write lock")
			}

			return &model.Channel{ID: cA, Type: model.ChannelTypePublic, IsVisible: true}, nil
		})

	channels.EXPECT().UpdateChannel(gomock.Any(), cA, repository.UpdateChannelArgs{Visibility: optional.From(false), UpdaterID: uid}).Return(&model.Channel{ID: cA, Type: model.ChannelTypePublic}, nil)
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
		RecordChannelEvents(gomock.Any(), gomock.Any()).
		Return(nil).AnyTimes()

	channels.EXPECT().GetThread(gomock.Any(), threadID).Return(&model.Thread{ChannelID: threadID}, nil)
	channels.EXPECT().
		IsChildPresent(gomock.Any(), "thread", cA).
		Return(false, nil)

	channels.EXPECT().
		CreateThread(gomock.Any(), gomock.Any(), model.Thread{MessageID: mid}).
		DoAndReturn(func(_ context.Context, ch model.Channel, th model.Thread) (*repository.CreatedThread, error) {
			if cm.tree.mu.TryRLock() {
				cm.tree.mu.RUnlock()
				t.Error("thread insert did not hold the Tree write lock")
			}
			close(inserting)
			<-proceed
			ch.ID = threadID
			ch.Type = model.ChannelTypeThread
			th.ChannelID, th.Channel = ch.ID, &ch
			return &repository.CreatedThread{Thread: &th}, nil
		})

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
		archiveDone <- cm.UpdateChannel(ctx, cA, UpdateChannelArgs{Visibility: optional.From(false), UpdaterID: uid})
	}

	go create()
	wait(inserting)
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
	assertCachedThreadCounts(t, cm.tree, cA, 0, 1)
}

func TestUsecase_IsThreadChannel(t *testing.T) {
	t.Parallel()

	t.Run("public in tree", func(t *testing.T) {
		t.Parallel()
		repo := mock_repository.NewMockChannelRepository(gomock.NewController(t))
		cm := newTestUsecase(t, repo)

		got, err := cm.IsThreadChannel(context.Background(), cA)
		require.NoError(t, err)
		assert.Equal(t, false, got)
	})

	t.Run("thread outside tree", func(t *testing.T) {
		t.Parallel()
		repo := mock_repository.NewMockChannelRepository(gomock.NewController(t))
		cm := newTestUsecase(t, repo)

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
		cm := newTestUsecase(t, repo)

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
		cm := newTestUsecase(t, repo)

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
		cm := newTestUsecase(t, repo)

		mockErr := errors.New("database unavailable")

		repo.EXPECT().
			GetChannel(gomock.Any(), cNotFound).
			Return(nil, mockErr)

		got, err := cm.IsThreadChannel(context.Background(), cNotFound)
		require.ErrorIs(t, err, mockErr)
		assert.Equal(t, false, got)
	})
}

func TestUsecase_GetThreadChannels(t *testing.T) {
	t.Parallel()

	repo := mock_repository.NewMockChannelRepository(gomock.NewController(t))
	cm := newTestUsecase(t, repo)
	query := ThreadChannelsQuery{
		ParentID:        mustGenerateUUID(),
		IncludeArchived: true,
		Limit:           10,
		Offset:          5,
		Sort:            ThreadChannelSortCreatedAtAsc,
	}
	_, err := cm.GetThreadChannels(t.Context(), query)
	require.ErrorIs(t, err, ErrInvalidParentChannel)

	query.ParentID = cEK
	repo.EXPECT().GetThreadChannels(gomock.Any(), repository.ThreadChannelsQuery{
		ParentID:        cEK,
		IncludeArchived: true,
		Limit:           10,
		Offset:          5,
		CreatedAtOrder:  repository.SortOrderAsc,
	}).Return(nil, context.Canceled)
	_, err = cm.GetThreadChannels(t.Context(), query)
	require.ErrorIs(t, err, context.Canceled)

	query.Sort = 0
	_, err = cm.GetThreadChannels(t.Context(), query)
	require.ErrorIs(t, err, ErrInvalidThreadSort)
}

func TestUsecase_UpdateChannel(t *testing.T) {
	t.Parallel()

	t.Run("ErrChannelNotFound", func(t *testing.T) {
		t.Parallel()
		ctrl := gomock.NewController(t)
		repo := mock_repository.NewMockChannelRepository(ctrl)
		cm := newTestUsecase(t, repo)

		repo.EXPECT().
			GetChannel(gomock.Any(), gomock.Any()).
			Do(func(context.Context, uuid.UUID) {
				if cm.tree.mu.TryRLock() {
					cm.tree.mu.RUnlock()
					t.Fatal("update must keep the write lock during DB access")
				}
			}).
			Return(nil, repository.ErrNotFound).
			AnyTimes()

		err := cm.UpdateChannel(context.TODO(), cNotFound, UpdateChannelArgs{Topic: optional.From("test")})
		assert.EqualError(t, err, ErrChannelNotFound.Error())
	})

	t.Run("ErrChannelNameConflicts", func(t *testing.T) {
		t.Parallel()
		ctrl := gomock.NewController(t)
		repo := mock_repository.NewMockChannelRepository(ctrl)
		cm := newTestUsecase(t, repo)

		err := cm.UpdateChannel(context.TODO(), cA, UpdateChannelArgs{Name: optional.From("e")})
		assert.EqualError(t, err, ErrChannelNameConflicts.Error())
	})

	t.Run("ErrChannelNameConflicts from repository", func(t *testing.T) {
		t.Parallel()
		ctrl := gomock.NewController(t)
		repo := mock_repository.NewMockChannelRepository(ctrl)
		cm := newTestUsecase(t, repo)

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
		cm := newTestUsecase(t, repo)

		err := cm.UpdateChannel(context.TODO(), cA, UpdateChannelArgs{Name: optional.From("あああ")})
		assert.EqualError(t, err, ErrInvalidChannelName.Error())
	})

	t.Run("ErrInvalidParentChannel", func(t *testing.T) {
		t.Parallel()
		ctrl := gomock.NewController(t)
		repo := mock_repository.NewMockChannelRepository(ctrl)
		cm := newTestUsecase(t, repo)

		err := cm.UpdateChannel(context.TODO(), cA, UpdateChannelArgs{Parent: optional.From(cNotFound)})
		assert.EqualError(t, err, ErrInvalidParentChannel.Error())
	})

	t.Run("ErrInvalidParentChannel (archived)", func(t *testing.T) {
		t.Parallel()
		ctrl := gomock.NewController(t)
		repo := mock_repository.NewMockChannelRepository(ctrl)
		cm := newTestUsecase(t, repo)

		err := cm.UpdateChannel(context.TODO(), cA, UpdateChannelArgs{Parent: optional.From(cABBC)})
		assert.EqualError(t, err, ErrInvalidParentChannel.Error())
	})

	t.Run("ErrTooDeepChannel (loop)", func(t *testing.T) {
		t.Parallel()
		ctrl := gomock.NewController(t)
		repo := mock_repository.NewMockChannelRepository(ctrl)
		cm := newTestUsecase(t, repo)

		err := cm.UpdateChannel(context.TODO(), cA, UpdateChannelArgs{Parent: optional.From(cABCE)})
		assert.EqualError(t, err, ErrTooDeepChannel.Error())
	})

	t.Run("ErrTooDeepChannel (limit exceeded)", func(t *testing.T) {
		t.Parallel()
		ctrl := gomock.NewController(t)
		repo := mock_repository.NewMockChannelRepository(ctrl)
		cm := newTestUsecase(t, repo)

		err := cm.UpdateChannel(context.TODO(), cA, UpdateChannelArgs{Parent: optional.From(cEF)})
		assert.EqualError(t, err, ErrTooDeepChannel.Error())
	})

	t.Run("repository error", func(t *testing.T) {
		t.Parallel()
		ctrl := gomock.NewController(t)
		repo := mock_repository.NewMockChannelRepository(ctrl)
		cm := newTestUsecase(t, repo)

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
						cm := newTestUsecase(t, repo)

						ch, err := cm.tree.lookupModel(c.ID)
						require.NoError(t, err)
						args := c.Args(uuidVersion)
						if args.Visibility.Valid && !args.Visibility.V {
							repo.EXPECT().ArchiveChannels(gomock.Any(), gomock.Any()).Return([]*model.Channel{{ID: c.ID, Type: model.ChannelTypePublic}}, nil)
						}
						newChan := *ch
						newChan.UpdaterID = args.UpdaterID
						newChan.UpdatedAt = time.Now()
						var history []repository.ChannelEventInput

						// トピックが同じだった場合、トピックの引数自体を無効化
						if ch.Topic == args.Topic.V {
							args.Topic = optional.New("", false)
						}
						if args.Topic.Valid {
							history = append(history, repository.ChannelEventInput{ChannelID: c.ID, EventType: model.ChannelEventTopicChanged, Detail: model.ChannelEventDetail{
								"userId": args.UpdaterID,
								"before": ch.Topic,
								"after":  args.Topic.V,
							}})
							newChan.Topic = args.Topic.V
						}
						if args.Visibility.Valid && ch.IsVisible != args.Visibility.V {
							history = append(history, repository.ChannelEventInput{ChannelID: c.ID, EventType: model.ChannelEventVisibilityChanged, Detail: model.ChannelEventDetail{
								"userId":     args.UpdaterID,
								"visibility": args.Visibility.V,
							}})
							newChan.IsVisible = args.Visibility.V
						}
						if args.ForcedNotification.Valid && ch.IsForced != args.ForcedNotification.V {
							history = append(history, repository.ChannelEventInput{ChannelID: c.ID, EventType: model.ChannelEventForcedNotificationChanged, Detail: model.ChannelEventDetail{
								"userId": args.UpdaterID,
								"force":  args.ForcedNotification.V,
							}})
							newChan.IsForced = args.ForcedNotification.V
						}
						if args.Name.Valid {
							history = append(history, repository.ChannelEventInput{ChannelID: c.ID, EventType: model.ChannelEventNameChanged, Detail: model.ChannelEventDetail{
								"userId": args.UpdaterID,
								"before": ch.Name,
								"after":  args.Name.V,
							}})
							newChan.Name = args.Name.V
						}
						if args.Parent.Valid {
							history = append(history, repository.ChannelEventInput{ChannelID: c.ID, EventType: model.ChannelEventParentChanged, Detail: model.ChannelEventDetail{
								"userId": args.UpdaterID,
								"before": ch.ParentID,
								"after":  args.Parent.V,
							}})
							newChan.ParentID = args.Parent.V
						}

						if len(history) > 0 {
							repo.EXPECT().RecordChannelEvents(gomock.Any(), gomock.InAnyOrder(history)).Return(nil)
						}
						repo.EXPECT().
							UpdateChannel(gomock.Any(), c.ID, repository.UpdateChannelArgs(args)).
							Return(&newChan, nil).
							Times(1)

						err = cm.UpdateChannel(context.TODO(), c.ID, args)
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
		cm := newTestUsecase(t, repo)
		cm.tree.nodes[cA].visibleThreadCount = 1
		cm.tree.nodes[cA].totalThreadCount = 2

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
			RecordChannelEvents(gomock.Any(), []repository.ChannelEventInput{
				{ChannelID: cA, EventType: model.ChannelEventTopicChanged, Detail: model.ChannelEventDetail{"userId": uuid.Nil, "before": "", "after": args.Topic.V}},
			}).
			Return(nil)

		err := cm.UpdateChannel(context.TODO(), cA, args)
		require.NoError(t, err)

		ch, err := cm.GetChannel(context.TODO(), cA)
		require.NoError(t, err)
		assert.Equal(t, args.Topic.V, ch.Topic)
		assert.EqualValues(t, 1, ch.VisibleThreadCount)
		assert.EqualValues(t, 2, ch.TotalThreadCount)
	})
}

func TestVisibilityHistoryWithDelayedPublish(t *testing.T) {
	t.Run("channel", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			repo := mock_repository.NewMockChannelRepository(gomock.NewController(t))
			hidden := &model.Channel{ID: cAD, ParentID: cA, Type: model.ChannelTypePublic}
			visible := &model.Channel{ID: cAD, ParentID: cA, Type: model.ChannelTypePublic, IsVisible: true}
			repo.EXPECT().ArchiveChannels(gomock.Any(), []uuid.UUID{cAD}).Return([]*model.Channel{hidden}, nil)
			repo.EXPECT().UpdateChannel(gomock.Any(), cAD, repository.UpdateChannelArgs{Visibility: optional.From(false)}).Return(hidden, nil)
			repo.EXPECT().UpdateChannel(gomock.Any(), cAD, repository.UpdateChannelArgs{Visibility: optional.From(true)}).Return(visible, nil)
			checkVisibilityHistory(t, repo, visible, func(cm *usecase, visible bool) error {
				return cm.UpdateChannel(t.Context(), cAD, UpdateChannelArgs{Visibility: optional.From(visible)})
			})
		})
	})

	t.Run("thread", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			repo := mock_repository.NewMockChannelRepository(gomock.NewController(t))
			hidden := &model.Channel{ID: cEKL, ParentID: cEK, Type: model.ChannelTypeThread}
			visible := &model.Channel{ID: cEKL, ParentID: cEK, Type: model.ChannelTypeThread, IsVisible: true}
			repo.EXPECT().GetChannel(gomock.Any(), cEK).Return(&model.Channel{ID: cEK, Type: model.ChannelTypePublic, IsVisible: true}, nil).Times(2)
			gomock.InOrder(
				repo.EXPECT().GetChannelForUpdate(gomock.Any(), cEKL).Return(visible, nil),
				repo.EXPECT().UpdateThread(gomock.Any(), cEKL, repository.UpdateThreadArgs{Visibility: optional.From(false)}).Return(&model.Thread{Channel: hidden}, nil),
				repo.EXPECT().GetChannelForUpdate(gomock.Any(), cEKL).Return(hidden, nil),
				repo.EXPECT().UpdateThread(gomock.Any(), cEKL, repository.UpdateThreadArgs{Visibility: optional.From(true)}).Return(&model.Thread{Channel: visible}, nil),
			)
			checkVisibilityHistory(t, repo, visible, func(cm *usecase, visible bool) error {
				return cm.UpdateThread(t.Context(), cEKL, UpdateThreadArgs{Visibility: optional.From(visible)})
			})
		})
	})
}

func checkVisibilityHistory(t *testing.T, repo *mock_repository.MockChannelRepository, ch *model.Channel, update func(*usecase, bool) error) {
	t.Helper()
	cm := newTestUsecase(t, repo)
	if ch.IsThread() {
		cm.tree.addThread(ch.ParentID)
	}
	// 同じ Tree を使い、アーカイブ側の通知だけをブロックする。
	delayed := &usecase{resolver: cm.resolver, tx: cm.tx, logger: cm.logger, hub: hub.New()}
	sub := delayed.hub.Subscribe(0, event.ChannelUpdated, event.ThreadUpdated)
	var visibility []bool
	repo.EXPECT().RecordChannelEvents(gomock.Any(), gomock.Any()).
		Do(func(_ context.Context, history []repository.ChannelEventInput) {
			for _, entry := range history {
				assert.Equal(t, ch.ID, entry.ChannelID)
				assert.Equal(t, model.ChannelEventVisibilityChanged, entry.EventType)
				visibility = append(visibility, entry.Detail["visibility"].(bool))
			}
		}).Times(2)

	done := make(chan error, 1)
	go func() { done <- update(delayed, false) }()
	synctest.Wait()
	require.Empty(t, done)
	require.True(t, cm.tree.mu.TryLock(), "publish must not hold the tree lock")
	cm.tree.mu.Unlock()
	require.Equal(t, []bool{false}, visibility)
	require.NoError(t, update(cm, true))
	require.Equal(t, []bool{false, true}, visibility)
	<-sub.Receiver
	require.NoError(t, <-done)
}

func TestUsecase_UpdateThread(t *testing.T) {
	t.Parallel()

	t.Run("unchanged thread skips update and history", func(t *testing.T) {
		t.Parallel()
		repo := mock_repository.NewMockChannelRepository(gomock.NewController(t))
		cm := newTestUsecase(t, repo)
		repo.EXPECT().GetChannel(gomock.Any(), cEK).Return(&model.Channel{ID: cEK, IsVisible: true, Type: model.ChannelTypePublic}, nil).Times(4)
		thread := &model.Channel{ID: cEKL, ParentID: cEK, Type: model.ChannelTypeThread, Name: "thread", IsVisible: true}
		for _, args := range []UpdateThreadArgs{
			{},
			{Name: optional.From(thread.Name)},
			{Visibility: optional.From(thread.IsVisible)},
			{Name: optional.From(thread.Name), Visibility: optional.From(thread.IsVisible)},
		} {
			repo.EXPECT().GetChannelForUpdate(gomock.Any(), cEKL).Return(thread, nil)
			require.NoError(t, cm.UpdateThread(t.Context(), cEKL, args))
		}
	})

	t.Run("thread not found", func(t *testing.T) {
		t.Parallel()
		repo := mock_repository.NewMockChannelRepository(gomock.NewController(t))
		cm := newTestUsecase(t, repo)
		repo.EXPECT().GetChannelForUpdate(gomock.Any(), cEKL).Return(nil, fmt.Errorf("lookup: %w", repository.ErrNotFound))

		err := cm.UpdateThread(t.Context(), cEKL, UpdateThreadArgs{})
		require.ErrorIs(t, err, ErrChannelNotFound)
	})

	t.Run("GetChannel database error", func(t *testing.T) {
		t.Parallel()
		repo := mock_repository.NewMockChannelRepository(gomock.NewController(t))
		cm := newTestUsecase(t, repo)
		dbErr := errors.New("database unavailable")
		repo.EXPECT().GetChannelForUpdate(gomock.Any(), cEKL).Return(nil, dbErr)

		err := cm.UpdateThread(t.Context(), cEKL, UpdateThreadArgs{})
		require.ErrorIs(t, err, dbErr)
		require.EqualError(t, err, "failed to GetChannel: database unavailable")
	})

	t.Run("invalid name", func(t *testing.T) {
		t.Parallel()
		ctrl := gomock.NewController(t)
		repo := mock_repository.NewMockChannelRepository(ctrl)
		cm := newTestUsecase(t, repo)
		args := UpdateThreadArgs{Name: optional.From("a/b")}

		err := cm.UpdateThread(context.Background(), cEKL, args)
		require.ErrorIs(t, err, ErrInvalidChannelName)
	})

	t.Run("duplicate name reported by repository", func(t *testing.T) {
		t.Parallel()
		ctrl := gomock.NewController(t)
		repo := mock_repository.NewMockChannelRepository(ctrl)
		cm := newTestUsecase(t, repo)
		repo.EXPECT().GetChannel(gomock.Any(), cEK).Return(&model.Channel{ID: cEK, IsVisible: true, Type: model.ChannelTypePublic}, nil).Times(1)
		args := UpdateThreadArgs{Name: optional.From("duplicate")}
		repo.EXPECT().UpdateThread(gomock.Any(), cEKL, repository.UpdateThreadArgs(args)).
			Return(nil, repository.ErrAlreadyExists)

		repo.EXPECT().
			GetChannelForUpdate(gomock.Any(), cEKL).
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
		cm := newTestUsecase(t, repo)
		parent, err := cm.tree.lookupModel(cEK)
		require.NoError(t, err)
		parent.IsVisible = false
		thread := &model.Channel{ID: cEKL, ParentID: cEK, Type: model.ChannelTypeThread, Name: "thread", IsVisible: false}
		cm.tree.mu.Lock()
		cm.tree.updateSingle(parent.ID, parent)
		cm.tree.mu.Unlock()

		args := UpdateThreadArgs{
			UpdaterID:  mustGenerateUUID(),
			Name:       optional.From("renamed"),
			Visibility: optional.From(true),
		}

		repo.EXPECT().
			GetChannelForUpdate(gomock.Any(), cEKL).
			Return(thread, nil)
		err = cm.UpdateThread(context.Background(), cEKL, args)
		require.ErrorIs(t, err, ErrInvalidParentChannel)
	})

	t.Run("success unarchive with active parent", func(t *testing.T) {
		t.Parallel()
		ctrl := gomock.NewController(t)
		repo := mock_repository.NewMockChannelRepository(ctrl)
		cm := newTestUsecase(t, repo)
		repo.EXPECT().GetChannel(gomock.Any(), cEK).Return(&model.Channel{ID: cEK, IsVisible: true, Type: model.ChannelTypePublic}, nil).Times(1)
		parent, err := cm.tree.lookupModel(cEK)
		require.NoError(t, err)
		parent.IsVisible = true
		thread := &model.Channel{ID: cEKL, ParentID: cEK, Type: model.ChannelTypeThread, Name: "thread", IsVisible: false}
		cm.tree.mu.Lock()
		cm.tree.updateSingle(parent.ID, parent)
		cm.tree.nodes[cEK].visibleThreadCount = 0
		cm.tree.nodes[cEK].totalThreadCount = 2
		cm.tree.mu.Unlock()

		args := UpdateThreadArgs{
			UpdaterID:  mustGenerateUUID(),
			Name:       optional.From("renamed"),
			Visibility: optional.From(true),
		}
		updated := *thread
		updated.IsVisible = args.Visibility.V
		repo.EXPECT().
			GetChannelForUpdate(gomock.Any(), cEKL).
			Return(thread, nil)
		repo.EXPECT().
			UpdateThread(gomock.Any(), cEKL, repository.UpdateThreadArgs(args)).
			Return(&model.Thread{Channel: &updated}, nil)
		repo.EXPECT().
			RecordChannelEvents(gomock.Any(), gomock.InAnyOrder([]repository.ChannelEventInput{
				{ChannelID: cEKL, EventType: model.ChannelEventNameChanged, Detail: model.ChannelEventDetail{"userId": args.UpdaterID, "before": thread.Name, "after": args.Name.V}},
				{ChannelID: cEKL, EventType: model.ChannelEventVisibilityChanged, Detail: model.ChannelEventDetail{"userId": args.UpdaterID, "visibility": args.Visibility.V}},
			})).
			Return(nil).
			Times(1)

		err = cm.UpdateThread(context.Background(), cEKL, args)
		require.NoError(t, err)
		assertCachedThreadCounts(t, cm.tree, cEK, 1, 2)
	})

	t.Run("archive with archived parent", func(t *testing.T) {
		t.Parallel()
		ctrl := gomock.NewController(t)
		repo := mock_repository.NewMockChannelRepository(ctrl)
		cm := newTestUsecase(t, repo)
		parent, err := cm.tree.lookupModel(cEK)
		require.NoError(t, err)
		parent.IsVisible = false
		thread := &model.Channel{ID: cEKL, ParentID: cEK, Type: model.ChannelTypeThread, Name: "thread", IsVisible: false}
		cm.tree.mu.Lock()
		cm.tree.updateSingle(parent.ID, parent)
		cm.tree.mu.Unlock()

		args := UpdateThreadArgs{
			UpdaterID:  mustGenerateUUID(),
			Name:       optional.From("renamed"),
			Visibility: optional.From(false),
		}

		repo.EXPECT().
			GetChannelForUpdate(gomock.Any(), cEKL).
			Return(thread, nil)
		err = cm.UpdateThread(context.Background(), cEKL, args)
		require.ErrorIs(t, err, ErrInvalidParentChannel)
	})

	t.Run("success archive with active parent", func(t *testing.T) {
		t.Parallel()
		ctrl := gomock.NewController(t)
		repo := mock_repository.NewMockChannelRepository(ctrl)
		cm := newTestUsecase(t, repo)
		repo.EXPECT().GetChannel(gomock.Any(), cEK).Return(&model.Channel{ID: cEK, IsVisible: true, Type: model.ChannelTypePublic}, nil).Times(1)
		parent, err := cm.tree.lookupModel(cEK)
		require.NoError(t, err)
		parent.IsVisible = true
		thread := &model.Channel{ID: cEKL, ParentID: cEK, Type: model.ChannelTypeThread, Name: "thread", IsVisible: true}
		cm.tree.mu.Lock()
		cm.tree.updateSingle(parent.ID, parent)
		cm.tree.nodes[cEK].visibleThreadCount = 1
		cm.tree.nodes[cEK].totalThreadCount = 2
		cm.tree.mu.Unlock()

		args := UpdateThreadArgs{
			UpdaterID:  mustGenerateUUID(),
			Name:       optional.From("renamed"),
			Visibility: optional.From(false),
		}
		updated := *thread
		updated.IsVisible = args.Visibility.V
		repo.EXPECT().
			GetChannelForUpdate(gomock.Any(), cEKL).
			Return(thread, nil)
		repo.EXPECT().
			UpdateThread(gomock.Any(), cEKL, repository.UpdateThreadArgs(args)).
			Return(&model.Thread{Channel: &updated}, nil)
		repo.EXPECT().
			RecordChannelEvents(gomock.Any(), gomock.InAnyOrder([]repository.ChannelEventInput{
				{ChannelID: cEKL, EventType: model.ChannelEventNameChanged, Detail: model.ChannelEventDetail{"userId": args.UpdaterID, "before": thread.Name, "after": args.Name.V}},
				{ChannelID: cEKL, EventType: model.ChannelEventVisibilityChanged, Detail: model.ChannelEventDetail{"userId": args.UpdaterID, "visibility": args.Visibility.V}},
			})).
			Return(nil).
			Times(1)

		err = cm.UpdateThread(context.Background(), cEKL, args)
		require.NoError(t, err)
		assertCachedThreadCounts(t, cm.tree, cEK, 0, 2)
	})

	t.Run("rename with archived parent", func(t *testing.T) {
		t.Parallel()
		ctrl := gomock.NewController(t)
		repo := mock_repository.NewMockChannelRepository(ctrl)
		cm := newTestUsecase(t, repo)
		parent, err := cm.tree.lookupModel(cEK)
		require.NoError(t, err)
		parent.IsVisible = false
		thread := &model.Channel{ID: cEKL, ParentID: cEK, Type: model.ChannelTypeThread, Name: "thread", IsVisible: false}
		cm.tree.mu.Lock()
		cm.tree.updateSingle(parent.ID, parent)
		cm.tree.mu.Unlock()

		args := UpdateThreadArgs{
			UpdaterID:  mustGenerateUUID(),
			Name:       optional.From("renamed"),
			Visibility: optional.Of[bool]{},
		}

		repo.EXPECT().
			GetChannelForUpdate(gomock.Any(), cEKL).
			Return(thread, nil)
		err = cm.UpdateThread(context.Background(), cEKL, args)
		require.ErrorIs(t, err, ErrInvalidParentChannel)
	})

	t.Run("success rename with active parent", func(t *testing.T) {
		t.Parallel()
		ctrl := gomock.NewController(t)
		repo := mock_repository.NewMockChannelRepository(ctrl)
		cm := newTestUsecase(t, repo)
		repo.EXPECT().GetChannel(gomock.Any(), cEK).Return(&model.Channel{ID: cEK, IsVisible: true, Type: model.ChannelTypePublic}, nil).Times(1)
		parent, err := cm.tree.lookupModel(cEK)
		require.NoError(t, err)
		parent.IsVisible = true
		thread := &model.Channel{ID: cEKL, ParentID: cEK, Type: model.ChannelTypeThread, Name: "thread", IsVisible: false}
		cm.tree.mu.Lock()
		cm.tree.updateSingle(parent.ID, parent)
		cm.tree.nodes[cEK].visibleThreadCount = 0
		cm.tree.nodes[cEK].totalThreadCount = 2
		cm.tree.mu.Unlock()

		args := UpdateThreadArgs{
			UpdaterID:  mustGenerateUUID(),
			Name:       optional.From("renamed"),
			Visibility: optional.Of[bool]{},
		}
		updated := *thread
		updated.Name = args.Name.V
		repo.EXPECT().
			GetChannelForUpdate(gomock.Any(), cEKL).
			Return(thread, nil)
		repo.EXPECT().
			UpdateThread(gomock.Any(), cEKL, repository.UpdateThreadArgs(args)).
			Return(&model.Thread{Channel: &updated}, nil)
		repo.EXPECT().
			RecordChannelEvents(gomock.Any(), gomock.InAnyOrder([]repository.ChannelEventInput{
				{ChannelID: cEKL, EventType: model.ChannelEventNameChanged, Detail: model.ChannelEventDetail{"userId": args.UpdaterID, "before": thread.Name, "after": args.Name.V}},
			})).
			Return(nil).
			Times(1)

		err = cm.UpdateThread(context.Background(), cEKL, args)
		require.NoError(t, err)
		assertCachedThreadCounts(t, cm.tree, cEK, 0, 2)
	})

	t.Run("success (concurrent archive)", func(t *testing.T) {
		t.Parallel()
		ctrl := gomock.NewController(t)
		repo := mock_repository.NewMockChannelRepository(ctrl)
		cm := newTestUsecase(t, repo)
		repo.EXPECT().GetChannel(gomock.Any(), cEK).Return(&model.Channel{ID: cEK, IsVisible: true, Type: model.ChannelTypePublic}, nil).Times(2)
		cm.tree.nodes[cEK].visibleThreadCount = 1
		cm.tree.nodes[cEK].totalThreadCount = 2

		thread := model.Channel{
			ID:        cEKL,
			ParentID:  cEK,
			Type:      model.ChannelTypeThread,
			IsVisible: true,
		}
		args := UpdateThreadArgs{Visibility: optional.From(false)}
		repo.EXPECT().
			GetChannelForUpdate(gomock.Any(), cEKL).
			DoAndReturn(func(context.Context, uuid.UUID) (*model.Channel, error) {
				current := thread
				return &current, nil
			}).
			Times(2)
		repo.EXPECT().
			UpdateThread(gomock.Any(), cEKL, repository.UpdateThreadArgs(args)).
			DoAndReturn(func(context.Context, uuid.UUID, repository.UpdateThreadArgs) (*model.Thread, error) {
				thread.IsVisible = false
				return &model.Thread{Channel: &thread}, nil
			})
		repo.EXPECT().
			RecordChannelEvents(gomock.Any(), []repository.ChannelEventInput{
				{ChannelID: cEKL, EventType: model.ChannelEventVisibilityChanged, Detail: model.ChannelEventDetail{"userId": uuid.Nil, "visibility": false}},
			}).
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
		require.NoError(t, firstErr)
		require.NoError(t, secondErr)
		assertCachedThreadCounts(t, cm.tree, cEK, 0, 2)
	})
}

func TestUsecase_SetChannelSubscription(t *testing.T) {
	t.Parallel()
	uid := mustGenerateUUID()
	for _, tc := range []struct {
		name string
		id   uuid.UUID
		kind model.ChannelType
		want error
	}{
		{"missing", cNotFound, "", ErrChannelNotFound},
		{"DM", mustGenerateUUID(), model.ChannelTypeDM, ErrInvalidChannel},
		{"thread", mustGenerateUUID(), model.ChannelTypeThread, ErrInvalidChannel},
		{"forced", cE, "", ErrForcedNotification},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := mock_repository.NewMockChannelRepository(gomock.NewController(t))
			cm := newTestUsecase(t, repo)
			if tc.id == cNotFound {
				repo.EXPECT().GetChannel(gomock.Any(), tc.id).Return(nil, repository.ErrNotFound)
			} else if tc.id != cE {
				repo.EXPECT().GetChannel(gomock.Any(), tc.id).Return(&model.Channel{ID: tc.id, Type: tc.kind}, nil)
			}
			require.ErrorIs(t, cm.SetChannelSubscription(t.Context(), uid, tc.id, model.ChannelSubscribeLevelMark), tc.want)
		})
	}
	failure := errors.New("write failed")
	for _, tc := range []struct {
		name    string
		level   model.ChannelSubscribeLevel
		on, off []uuid.UUID
		err     error
	}{
		{"notify", model.ChannelSubscribeLevelMarkAndNotify, []uuid.UUID{uid}, nil, nil},
		{"none", model.ChannelSubscribeLevelNone, nil, []uuid.UUID{uid}, nil},
		{"mark", model.ChannelSubscribeLevelMark, nil, nil, nil},
		{"failure", model.ChannelSubscribeLevelMark, nil, nil, failure},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := mock_repository.NewMockChannelRepository(gomock.NewController(t))
			cm := newTestUsecase(t, repo)
			repo.EXPECT().ChangeChannelSubscription(gomock.Any(), cA, repository.ChangeChannelSubscriptionArgs{Subscription: map[uuid.UUID]model.ChannelSubscribeLevel{uid: tc.level}}).Return(tc.on, tc.off, tc.err)
			if len(tc.on)+len(tc.off) > 0 {
				repo.EXPECT().RecordChannelEvents(gomock.Any(), []repository.ChannelEventInput{{
					ChannelID: cA, EventType: model.ChannelEventSubscribersChanged,
					Detail: model.ChannelEventDetail{"userId": uid, "on": tc.on, "off": tc.off},
				}}).Return(nil)
			}
			require.ErrorIs(t, cm.SetChannelSubscription(t.Context(), uid, cA, tc.level), tc.err)
		})
	}
}

func TestUsecase_ArchiveChannel(t *testing.T) {
	t.Parallel()

	t.Run("ErrChannelNotFound", func(t *testing.T) {
		t.Parallel()
		ctrl := gomock.NewController(t)
		repo := mock_repository.NewMockChannelRepository(ctrl)
		cm := newTestUsecase(t, repo)

		repo.EXPECT().
			GetChannel(gomock.Any(), gomock.Any()).
			Return(nil, repository.ErrNotFound).
			AnyTimes()

		err := cm.UpdateChannel(context.TODO(), cNotFound, UpdateChannelArgs{Visibility: optional.From(false)})
		assert.EqualError(t, err, ErrChannelNotFound.Error())
	})

	t.Run("ErrInvalidChannel", func(t *testing.T) {
		t.Parallel()
		ctrl := gomock.NewController(t)
		repo := mock_repository.NewMockChannelRepository(ctrl)
		cm := newTestUsecase(t, repo)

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

		err := cm.UpdateChannel(context.TODO(), dm1.ID, UpdateChannelArgs{Visibility: optional.From(false)})
		assert.EqualError(t, err, ErrInvalidChannel.Error())
	})

	t.Run("already archived", func(t *testing.T) {
		t.Parallel()
		ctrl := gomock.NewController(t)
		repo := mock_repository.NewMockChannelRepository(ctrl)
		cm := newTestUsecase(t, repo)

		repo.EXPECT().
			ArchiveChannels(gomock.Any(), gomock.InAnyOrder([]uuid.UUID{cABBC})).
			Return(nil, nil)

		repo.EXPECT().UpdateChannel(gomock.Any(), cABBC, repository.UpdateChannelArgs{Visibility: optional.From(false)}).Return(&model.Channel{ID: cABBC, Type: model.ChannelTypePublic}, nil)
		err := cm.UpdateChannel(context.TODO(), cABBC, UpdateChannelArgs{Visibility: optional.From(false)})
		assert.NoError(t, err)
	})

	t.Run("success", func(t *testing.T) {
		t.Parallel()
		ctrl := gomock.NewController(t)
		repo := mock_repository.NewMockChannelRepository(ctrl)
		cm := newTestUsecase(t, repo)

		cm.tree.nodes[cA].visibleThreadCount = 1
		cm.tree.nodes[cA].totalThreadCount = 1
		cm.tree.nodes[cAB].visibleThreadCount = 1
		cm.tree.nodes[cAB].totalThreadCount = 2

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
		var history []repository.ChannelEventInput
		for _, ch := range append(expects, archivedThreads...) {
			history = append(history, repository.ChannelEventInput{ChannelID: ch.ID, EventType: model.ChannelEventVisibilityChanged, Detail: model.ChannelEventDetail{"userId": uuid.Nil, "visibility": false}})
		}
		repo.EXPECT().RecordChannelEvents(gomock.Any(), gomock.InAnyOrder(history)).Return(nil)
		for _, ch := range archivedThreads {
			repo.EXPECT().GetThread(gomock.Any(), ch.ID).Return(&model.Thread{ChannelID: ch.ID}, nil)
		}

		repo.EXPECT().UpdateChannel(gomock.Any(), cA, repository.UpdateChannelArgs{Visibility: optional.From(false)}).Return(expects[0], nil)
		err := cm.UpdateChannel(context.TODO(), cA, UpdateChannelArgs{Visibility: optional.From(false)})
		if assert.NoError(t, err) {
			for _, expect := range expects {
				assert.True(t, cm.tree.isArchivedChannel(expect.ID))
			}
			assert.False(t, cm.tree.isArchivedChannel(cE))
			assertCachedThreadCounts(t, cm.tree, cA, 0, 1)
			assertCachedThreadCounts(t, cm.tree, cAB, 0, 2)
		}
	})
}

func TestUsecase_UnarchiveChannel(t *testing.T) {
	t.Parallel()

	t.Run("ErrChannelNotFound", func(t *testing.T) {
		t.Parallel()
		ctrl := gomock.NewController(t)
		repo := mock_repository.NewMockChannelRepository(ctrl)
		cm := newTestUsecase(t, repo)

		repo.EXPECT().
			GetChannel(gomock.Any(), gomock.Any()).
			Return(nil, repository.ErrNotFound).
			AnyTimes()

		err := cm.UpdateChannel(context.TODO(), cNotFound, UpdateChannelArgs{Visibility: optional.From(true)})
		assert.EqualError(t, err, ErrChannelNotFound.Error())
	})

	t.Run("already visible", func(t *testing.T) {
		t.Parallel()
		ctrl := gomock.NewController(t)
		repo := mock_repository.NewMockChannelRepository(ctrl)
		cm := newTestUsecase(t, repo)

		repo.EXPECT().UpdateChannel(gomock.Any(), cA, repository.UpdateChannelArgs{Visibility: optional.From(true)}).Return(&model.Channel{ID: cA, Type: model.ChannelTypePublic, IsVisible: true}, nil)
		err := cm.UpdateChannel(context.TODO(), cA, UpdateChannelArgs{Visibility: optional.From(true)})
		assert.NoError(t, err)
	})

	t.Run("ErrInvalidParentChannel", func(t *testing.T) {
		t.Parallel()
		ctrl := gomock.NewController(t)
		repo := mock_repository.NewMockChannelRepository(ctrl)
		cm := newTestUsecase(t, repo)

		err := cm.UpdateChannel(context.TODO(), cABBC, UpdateChannelArgs{Visibility: optional.From(true)})
		assert.EqualError(t, err, ErrInvalidParentChannel.Error())
	})

	t.Run("success", func(t *testing.T) {
		t.Parallel()
		ctrl := gomock.NewController(t)
		repo := mock_repository.NewMockChannelRepository(ctrl)
		cm := newTestUsecase(t, repo)

		cm.tree.nodes[cABB].totalThreadCount = 1

		repo.EXPECT().
			UpdateChannel(gomock.Any(), cABB, repository.UpdateChannelArgs{Visibility: optional.From(true)}).
			Return(&model.Channel{ID: cABB, Name: "b", ParentID: cAB, Topic: "", IsForced: false, Type: model.ChannelTypePublic, IsVisible: true}, nil).
			Times(1)
		repo.EXPECT().
			RecordChannelEvents(gomock.Any(), []repository.ChannelEventInput{
				{ChannelID: cABB, EventType: model.ChannelEventVisibilityChanged, Detail: model.ChannelEventDetail{"userId": uuid.Nil, "visibility": true}},
			}).
			Return(nil).
			Times(1)

		err := cm.UpdateChannel(context.TODO(), cABB, UpdateChannelArgs{Visibility: optional.From(true)})
		if assert.NoError(t, err) {
			assert.False(t, cm.tree.isArchivedChannel(cABB))
			assert.True(t, cm.tree.isArchivedChannel(cABBC))
			assertCachedThreadCounts(t, cm.tree, cABB, 0, 1)
		}
	})
}

func TestUsecase_GetDMChannel(t *testing.T) {
	t.Parallel()

	for _, uuidVersion := range []int{4, 7} {
		t.Run(fmt.Sprintf("UUIDv%d", uuidVersion), func(t *testing.T) {
			t.Parallel()
			t.Run("ErrChannelNotFound", func(t *testing.T) {
				t.Parallel()
				ctrl := gomock.NewController(t)
				repo := mock_repository.NewMockChannelRepository(ctrl)
				cm := newTestUsecase(t, repo)

				_, err := cm.GetDMChannel(context.TODO(), uuid.Nil, uuid.Nil)
				assert.EqualError(t, err, ErrChannelNotFound.Error())
				_, err = cm.GetDMChannel(context.TODO(), mustGenerateUUID(uuidVersion), uuid.Nil)
				assert.EqualError(t, err, ErrChannelNotFound.Error())
				_, err = cm.GetDMChannel(context.TODO(), uuid.Nil, mustGenerateUUID(uuidVersion))
				assert.EqualError(t, err, ErrChannelNotFound.Error())
			})

			t.Run("repository error", func(t *testing.T) {
				t.Parallel()
				ctrl := gomock.NewController(t)
				repo := mock_repository.NewMockChannelRepository(ctrl)
				cm := newTestUsecase(t, repo)

				mockErr := errors.New("mock error")
				repo.EXPECT().
					GetOrCreateDMChannel(gomock.Any(), gomock.Any(), gomock.Any()).
					Return(nil, false, mockErr).
					AnyTimes()

				_, err := cm.GetDMChannel(context.TODO(), mustGenerateUUID(uuidVersion), mustGenerateUUID(uuidVersion))
				if assert.Error(t, err) {
					assert.Equal(t, mockErr, errors.Unwrap(err))
				}
			})

			t.Run("pair conflict retries only once", func(t *testing.T) {
				repo := mock_repository.NewMockChannelRepository(gomock.NewController(t))
				cm := newTestUsecase(t, repo)
				events := cm.hub.Subscribe(2, event.ChannelCreated)
				repo.EXPECT().GetOrCreateDMChannel(gomock.Any(), gomock.Any(), gomock.Any()).Return(nil, false, repository.ErrDMPairConflict).Times(2)
				_, err := cm.GetDMChannel(t.Context(), mustGenerateUUID(uuidVersion), mustGenerateUUID(uuidVersion))
				require.ErrorIs(t, err, repository.ErrDMPairConflict)
				assert.Empty(t, events.Receiver)
			})

			t.Run("success (found)", func(t *testing.T) {
				t.Parallel()
				ctrl := gomock.NewController(t)
				repo := mock_repository.NewMockChannelRepository(ctrl)
				cm := newTestUsecase(t, repo)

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
					GetOrCreateDMChannel(gomock.Any(), uid1, uid2).Return(dm1, false, nil).
					Times(1)

				ch, err := cm.GetDMChannel(context.TODO(), uid1, uid2)
				if assert.NoError(t, err) {
					assert.EqualValues(t, dm1, ch)
				}
			})

			t.Run("success (create)", func(t *testing.T) {
				t.Parallel()
				ctrl := gomock.NewController(t)
				repo := mock_repository.NewMockChannelRepository(ctrl)
				cm := newTestUsecase(t, repo)

				uid1 := uuid.NewV3(uuid.Nil, "u1")
				uid2 := uuid.NewV3(uuid.Nil, "u2")
				repo.EXPECT().
					GetOrCreateDMChannel(gomock.Any(), uid1, uid2).Return(&model.Channel{
					ID:        uuid.NewV3(uuid.Nil, "c 1-1"),
					Name:      "dm_" + random.AlphaNumeric(17),
					ParentID:  dmChannelRootUUID,
					IsForced:  false,
					Type:      model.ChannelTypeDM,
					IsVisible: true,
				}, true, nil).
					Times(1)
				_, err := cm.GetDMChannel(context.TODO(), uid1, uid2)
				assert.NoError(t, err)
			})
		})
	}
}

func TestUsecase_GetDMChannelMembers(t *testing.T) {
	t.Parallel()

	for _, uuidVersion := range []int{4, 7} {
		t.Run(fmt.Sprintf("UUIDv%d", uuidVersion), func(t *testing.T) {
			t.Parallel()
			t.Run("success", func(t *testing.T) {
				t.Parallel()
				ctrl := gomock.NewController(t)
				repo := mock_repository.NewMockChannelRepository(ctrl)
				cm := newTestUsecase(t, repo)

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
				cm := newTestUsecase(t, repo)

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

func TestUsecase_GetDMChannelMapping(t *testing.T) {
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
		cm := newTestUsecase(t, repo)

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
		cm := newTestUsecase(t, repo)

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

func TestUsecase_IsChannelAccessibleToUser(t *testing.T) {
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
		cm := newTestUsecase(t, repo)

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
		cm := newTestUsecase(t, repo)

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

func TestUsecase_IsPublicChannel(t *testing.T) {
	t.Parallel()

	ctrl := gomock.NewController(t)
	repo := mock_repository.NewMockChannelRepository(ctrl)
	cm := newTestUsecase(t, repo)

	assert.True(t, cm.IsPublicChannel(context.TODO(), cA))
	assert.False(t, cm.IsPublicChannel(context.TODO(), cNotFound))
}

func TestUsecase_GetChannelSubscribers(t *testing.T) {
	t.Parallel()

	t.Run("Public channel", func(t *testing.T) {
		t.Parallel()

		repo := mock_repository.NewMockChannelRepository(gomock.NewController(t))
		cm := newTestUsecase(t, repo)
		id := mustGenerateUUID()

		repo.EXPECT().GetChannelSubscriptions(gomock.Any(), repository.ChannelSubscriptionQuery{}.SetChannel(cA).SetLevel(model.ChannelSubscribeLevelMarkAndNotify)).Return([]*model.UserSubscribeChannel{{UserID: id}}, nil)

		users, err := cm.GetChannelSubscribers(context.Background(), cA)
		require.NoError(t, err)
		assert.Equal(t, []uuid.UUID{id}, users)
	})

	t.Run("Empty subscribers", func(t *testing.T) {
		t.Parallel()

		repo := mock_repository.NewMockChannelRepository(gomock.NewController(t))
		cm := newTestUsecase(t, repo)

		repo.EXPECT().GetChannelSubscriptions(gomock.Any(), gomock.Any()).Return(nil, nil)

		users, err := cm.GetChannelSubscribers(context.Background(), cA)
		require.NoError(t, err)
		assert.NotNil(t, users)
		assert.Empty(t, users)
	})

	t.Run("Thread channel", func(t *testing.T) {
		t.Parallel()

		repo := mock_repository.NewMockChannelRepository(gomock.NewController(t))
		cm := newTestUsecase(t, repo)
		id := mustGenerateUUID()

		repo.EXPECT().GetChannel(gomock.Any(), cEKL).Return(&model.Channel{ID: cEKL, Type: model.ChannelTypeThread}, nil)
		repo.EXPECT().GetThreadSubscribers(gomock.Any(), cEKL).Return([]uuid.UUID{id}, nil)

		users, err := cm.GetChannelSubscribers(context.Background(), cEKL)
		require.NoError(t, err)
		assert.Equal(t, []uuid.UUID{id}, users)
	})

	t.Run("Not Found", func(t *testing.T) {
		t.Parallel()

		repo := mock_repository.NewMockChannelRepository(gomock.NewController(t))
		cm := newTestUsecase(t, repo)

		repo.EXPECT().GetChannel(gomock.Any(), cNotFound).Return(nil, repository.ErrNotFound)

		_, err := cm.GetChannelSubscribers(context.Background(), cNotFound)
		assert.ErrorIs(t, err, ErrChannelNotFound)
	})

	t.Run("Invalid channel", func(t *testing.T) {
		t.Parallel()

		repo := mock_repository.NewMockChannelRepository(gomock.NewController(t))
		cm := newTestUsecase(t, repo)

		repo.EXPECT().GetChannel(gomock.Any(), cNotFound).Return(&model.Channel{ID: cNotFound, Type: model.ChannelTypeDM}, nil)

		_, err := cm.GetChannelSubscribers(context.Background(), cNotFound)
		assert.ErrorIs(t, err, ErrInvalidChannel)
	})

	t.Run("Forced notification", func(t *testing.T) {
		t.Parallel()

		repo := mock_repository.NewMockChannelRepository(gomock.NewController(t))
		cm := newTestUsecase(t, repo)

		_, err := cm.GetChannelSubscribers(context.Background(), cE)
		assert.ErrorIs(t, err, ErrForcedNotification)
	})

	t.Run("Public repository error", func(t *testing.T) {
		t.Parallel()

		repo := mock_repository.NewMockChannelRepository(gomock.NewController(t))
		cm := newTestUsecase(t, repo)
		repoErr := errors.New("repository error")

		repo.EXPECT().GetChannelSubscriptions(gomock.Any(), gomock.Any()).Return(nil, repoErr)

		_, err := cm.GetChannelSubscribers(context.Background(), cA)
		assert.ErrorIs(t, err, repoErr)
	})

	t.Run("Thread repository error", func(t *testing.T) {
		t.Parallel()

		repo := mock_repository.NewMockChannelRepository(gomock.NewController(t))
		cm := newTestUsecase(t, repo)
		repoErr := errors.New("repository error")

		repo.EXPECT().GetChannel(gomock.Any(), cEKL).Return(&model.Channel{ID: cEKL, Type: model.ChannelTypeThread}, nil)
		repo.EXPECT().GetThreadSubscribers(gomock.Any(), cEKL).Return(nil, repoErr)

		_, err := cm.GetChannelSubscribers(context.Background(), cEKL)
		assert.ErrorIs(t, err, repoErr)
	})
}

func TestUsecase_SetChannelSubscribers(t *testing.T) {
	t.Parallel()

	t.Run("Public channel", func(t *testing.T) {
		t.Parallel()

		repo := mock_repository.NewMockChannelRepository(gomock.NewController(t))
		cm := newTestUsecase(t, repo)
		added := mustGenerateUUID()
		removed := mustGenerateUUID()
		updater := mustGenerateUUID()
		args := repository.ChangeChannelSubscriptionArgs{Subscription: map[uuid.UUID]model.ChannelSubscribeLevel{added: model.ChannelSubscribeLevelMarkAndNotify}, KeepOffLevel: true, Replace: true}

		repo.EXPECT().ChangeChannelSubscription(gomock.Any(), cA, args).Return([]uuid.UUID{added}, []uuid.UUID{removed}, nil)
		repo.EXPECT().RecordChannelEvents(gomock.Any(), []repository.ChannelEventInput{{
			ChannelID: cA, EventType: model.ChannelEventSubscribersChanged,
			Detail: model.ChannelEventDetail{"userId": updater, "on": []uuid.UUID{added}, "off": []uuid.UUID{removed}},
		}}).Return(nil)

		err := cm.SetChannelSubscribers(context.Background(), cA, []uuid.UUID{added}, updater)
		require.NoError(t, err)
	})

	t.Run("Thread channel", func(t *testing.T) {
		t.Parallel()

		repo := mock_repository.NewMockChannelRepository(gomock.NewController(t))
		cm := newTestUsecase(t, repo)
		added := mustGenerateUUID()
		removed := mustGenerateUUID()
		updater := mustGenerateUUID()
		args := repository.ChangeChannelSubscriptionArgs{Subscription: map[uuid.UUID]model.ChannelSubscribeLevel{added: model.ChannelSubscribeLevelMarkAndNotify}, KeepOffLevel: true, Replace: true}

		repo.EXPECT().GetChannel(gomock.Any(), cEKL).Return(&model.Channel{ID: cEKL, Type: model.ChannelTypeThread}, nil)
		repo.EXPECT().ChangeThreadSubscription(gomock.Any(), cEKL, args).Return([]uuid.UUID{added}, []uuid.UUID{removed}, []uuid.UUID{added, removed}, nil)
		repo.EXPECT().RecordChannelEvents(gomock.Any(), []repository.ChannelEventInput{{
			ChannelID: cEKL, EventType: model.ChannelEventSubscribersChanged,
			Detail: model.ChannelEventDetail{"userId": updater, "on": []uuid.UUID{added}, "off": []uuid.UUID{removed}},
		}}).Return(nil)

		err := cm.SetChannelSubscribers(context.Background(), cEKL, []uuid.UUID{added}, updater)
		require.NoError(t, err)
	})

	t.Run("Not Found", func(t *testing.T) {
		t.Parallel()

		repo := mock_repository.NewMockChannelRepository(gomock.NewController(t))
		cm := newTestUsecase(t, repo)

		repo.EXPECT().GetChannel(gomock.Any(), cNotFound).Return(nil, repository.ErrNotFound)

		err := cm.SetChannelSubscribers(context.Background(), cNotFound, nil, uuid.Nil)
		assert.ErrorIs(t, err, ErrChannelNotFound)
	})

	t.Run("DM", func(t *testing.T) {
		t.Parallel()

		repo := mock_repository.NewMockChannelRepository(gomock.NewController(t))
		cm := newTestUsecase(t, repo)

		repo.EXPECT().GetChannel(gomock.Any(), cNotFound).Return(&model.Channel{ID: cNotFound, Type: model.ChannelTypeDM}, nil)

		err := cm.SetChannelSubscribers(context.Background(), cNotFound, nil, uuid.Nil)
		assert.ErrorIs(t, err, ErrInvalidChannel)
	})

	t.Run("Forced notification", func(t *testing.T) {
		t.Parallel()

		repo := mock_repository.NewMockChannelRepository(gomock.NewController(t))
		cm := newTestUsecase(t, repo)

		err := cm.SetChannelSubscribers(context.Background(), cE, nil, uuid.Nil)
		assert.ErrorIs(t, err, ErrForcedNotification)
	})

	t.Run("Repository error", func(t *testing.T) {
		t.Parallel()

		repo := mock_repository.NewMockChannelRepository(gomock.NewController(t))
		cm := newTestUsecase(t, repo)
		repoErr := errors.New("repository error")

		repo.EXPECT().GetChannel(gomock.Any(), cEKL).Return(&model.Channel{ID: cEKL, Type: model.ChannelTypeThread}, nil)
		repo.EXPECT().ChangeThreadSubscription(gomock.Any(), cEKL, gomock.Any()).Return(nil, nil, nil, repoErr)

		err := cm.SetChannelSubscribers(context.Background(), cEKL, nil, uuid.Nil)
		assert.ErrorIs(t, err, repoErr)
	})
}

func TestUsecase_EditChannelSubscribers(t *testing.T) {
	t.Parallel()

	t.Run("Public channel", func(t *testing.T) {
		t.Parallel()

		repo := mock_repository.NewMockChannelRepository(gomock.NewController(t))
		cm := newTestUsecase(t, repo)
		added := mustGenerateUUID()
		removed := mustGenerateUUID()
		unchanged := mustGenerateUUID()
		updater := mustGenerateUUID()
		args := repository.ChangeChannelSubscriptionArgs{Subscription: map[uuid.UUID]model.ChannelSubscribeLevel{added: model.ChannelSubscribeLevelMarkAndNotify, removed: model.ChannelSubscribeLevelNone}, KeepOffLevel: true}

		repo.EXPECT().ChangeChannelSubscription(gomock.Any(), cA, args).Return([]uuid.UUID{added}, []uuid.UUID{removed}, nil)
		repo.EXPECT().RecordChannelEvents(gomock.Any(), []repository.ChannelEventInput{{
			ChannelID: cA, EventType: model.ChannelEventSubscribersChanged,
			Detail: model.ChannelEventDetail{"userId": updater, "on": []uuid.UUID{added}, "off": []uuid.UUID{removed}},
		}}).Return(nil)

		err := cm.EditChannelSubscribers(context.Background(), cA, []uuid.UUID{added, unchanged, added}, []uuid.UUID{removed, unchanged, removed}, updater)
		require.NoError(t, err)
	})

	t.Run("Thread channel", func(t *testing.T) {
		t.Parallel()

		repo := mock_repository.NewMockChannelRepository(gomock.NewController(t))
		cm := newTestUsecase(t, repo)
		added := mustGenerateUUID()
		removed := mustGenerateUUID()
		unchanged := mustGenerateUUID()
		updater := mustGenerateUUID()
		args := repository.ChangeChannelSubscriptionArgs{Subscription: map[uuid.UUID]model.ChannelSubscribeLevel{added: model.ChannelSubscribeLevelMarkAndNotify, removed: model.ChannelSubscribeLevelNone}, KeepOffLevel: true}

		repo.EXPECT().GetChannel(gomock.Any(), cEKL).Return(&model.Channel{ID: cEKL, Type: model.ChannelTypeThread}, nil)
		repo.EXPECT().ChangeThreadSubscription(gomock.Any(), cEKL, args).Return([]uuid.UUID{added}, []uuid.UUID{removed}, []uuid.UUID{added, removed}, nil)
		repo.EXPECT().RecordChannelEvents(gomock.Any(), []repository.ChannelEventInput{{
			ChannelID: cEKL, EventType: model.ChannelEventSubscribersChanged,
			Detail: model.ChannelEventDetail{"userId": updater, "on": []uuid.UUID{added}, "off": []uuid.UUID{removed}},
		}}).Return(nil)

		err := cm.EditChannelSubscribers(context.Background(), cEKL, []uuid.UUID{added, unchanged, added}, []uuid.UUID{removed, unchanged, removed}, updater)
		require.NoError(t, err)
	})

	t.Run("Not Found", func(t *testing.T) {
		t.Parallel()

		repo := mock_repository.NewMockChannelRepository(gomock.NewController(t))
		cm := newTestUsecase(t, repo)

		repo.EXPECT().GetChannel(gomock.Any(), cNotFound).Return(nil, repository.ErrNotFound)

		err := cm.EditChannelSubscribers(context.Background(), cNotFound, nil, nil, uuid.Nil)
		assert.ErrorIs(t, err, ErrChannelNotFound)
	})

	t.Run("DM", func(t *testing.T) {
		t.Parallel()

		repo := mock_repository.NewMockChannelRepository(gomock.NewController(t))
		cm := newTestUsecase(t, repo)

		repo.EXPECT().GetChannel(gomock.Any(), cNotFound).Return(&model.Channel{ID: cNotFound, Type: model.ChannelTypeDM}, nil)

		err := cm.EditChannelSubscribers(context.Background(), cNotFound, nil, nil, uuid.Nil)
		assert.ErrorIs(t, err, ErrInvalidChannel)
	})

	t.Run("Forced notification", func(t *testing.T) {
		t.Parallel()

		repo := mock_repository.NewMockChannelRepository(gomock.NewController(t))
		cm := newTestUsecase(t, repo)

		err := cm.EditChannelSubscribers(context.Background(), cE, nil, nil, uuid.Nil)
		assert.ErrorIs(t, err, ErrForcedNotification)
	})

	t.Run("Repository error", func(t *testing.T) {
		t.Parallel()

		repo := mock_repository.NewMockChannelRepository(gomock.NewController(t))
		cm := newTestUsecase(t, repo)
		repoErr := errors.New("repository error")

		repo.EXPECT().GetChannel(gomock.Any(), cEKL).Return(&model.Channel{ID: cEKL, Type: model.ChannelTypeThread}, nil)
		repo.EXPECT().ChangeThreadSubscription(gomock.Any(), cEKL, gomock.Any()).Return(nil, nil, nil, repoErr)

		err := cm.EditChannelSubscribers(context.Background(), cEKL, nil, nil, uuid.Nil)
		assert.ErrorIs(t, err, repoErr)
	})
}

func TestUsecase_GetChannelVisibility(t *testing.T) {
	t.Parallel()

	t.Run("Public channel", func(t *testing.T) {
		t.Parallel()

		repo := mock_repository.NewMockChannelRepository(gomock.NewController(t))
		cm := newTestUsecase(t, repo)

		ch, err := cm.GetChannel(context.Background(), cA)
		require.NoError(t, err)
		assert.False(t, ch.IsArchived())

		ch, err = cm.GetChannel(context.Background(), cABB)
		require.NoError(t, err)
		assert.True(t, ch.IsArchived())
	})

	t.Run("Thread channel", func(t *testing.T) {
		t.Parallel()

		repo := mock_repository.NewMockChannelRepository(gomock.NewController(t))
		cm := newTestUsecase(t, repo)
		id := mustGenerateUUID()

		repo.EXPECT().GetChannel(gomock.Any(), id).Return(&model.Channel{ID: id, Type: model.ChannelTypeThread, IsVisible: true}, nil)

		ch, err := cm.GetChannel(context.Background(), id)
		require.NoError(t, err)
		assert.False(t, ch.IsArchived())
	})

	t.Run("Archived thread channel", func(t *testing.T) {
		t.Parallel()

		repo := mock_repository.NewMockChannelRepository(gomock.NewController(t))
		cm := newTestUsecase(t, repo)
		id := mustGenerateUUID()

		repo.EXPECT().GetChannel(gomock.Any(), id).Return(&model.Channel{ID: id, Type: model.ChannelTypeThread, IsVisible: false}, nil)

		ch, err := cm.GetChannel(context.Background(), id)
		require.NoError(t, err)
		assert.True(t, ch.IsArchived())
	})

	t.Run("DM", func(t *testing.T) {
		t.Parallel()

		repo := mock_repository.NewMockChannelRepository(gomock.NewController(t))
		cm := newTestUsecase(t, repo)
		id := mustGenerateUUID()

		repo.EXPECT().GetChannel(gomock.Any(), id).Return(&model.Channel{ID: id, Type: model.ChannelTypeDM, IsVisible: true}, nil)

		ch, err := cm.GetChannel(context.Background(), id)
		require.NoError(t, err)
		assert.False(t, ch.IsArchived())
	})

	t.Run("Archived DM", func(t *testing.T) {
		t.Parallel()

		repo := mock_repository.NewMockChannelRepository(gomock.NewController(t))
		cm := newTestUsecase(t, repo)
		id := mustGenerateUUID()

		repo.EXPECT().GetChannel(gomock.Any(), id).Return(&model.Channel{ID: id, Type: model.ChannelTypeDM, IsVisible: false}, nil)

		ch, err := cm.GetChannel(context.Background(), id)
		require.NoError(t, err)
		assert.True(t, ch.IsArchived())
	})

	t.Run("Not Found", func(t *testing.T) {
		t.Parallel()

		repo := mock_repository.NewMockChannelRepository(gomock.NewController(t))
		cm := newTestUsecase(t, repo)

		repo.EXPECT().GetChannel(gomock.Any(), cNotFound).Return(nil, repository.ErrNotFound)

		_, err := cm.GetChannel(context.Background(), cNotFound)
		assert.ErrorIs(t, err, ErrChannelNotFound)
	})

	t.Run("Repository error", func(t *testing.T) {
		t.Parallel()

		repo := mock_repository.NewMockChannelRepository(gomock.NewController(t))
		cm := newTestUsecase(t, repo)
		repoErr := errors.New("repository error")

		repo.EXPECT().GetChannel(gomock.Any(), cNotFound).Return(nil, repoErr)

		_, err := cm.GetChannel(context.Background(), cNotFound)
		assert.ErrorIs(t, err, repoErr)
	})
}

func TestArchiveChannelTypes(t *testing.T) {
	t.Parallel()
	for _, kind := range []model.ChannelType{model.ChannelTypeDM, model.ChannelTypeThread} {
		t.Run(kind.String(), func(t *testing.T) {
			repo := mock_repository.NewMockChannelRepository(gomock.NewController(t))
			cm := newTestUsecase(t, repo)
			ctx := t.Context()
			id := mustGenerateUUID()
			repo.EXPECT().GetChannel(ctx, id).Return(&model.Channel{ID: id, Type: kind, IsVisible: true}, nil).Times(2)
			want := ErrInvalidChannel
			if kind == model.ChannelTypeThread {
				want = ErrInvalidChannelType
			}
			require.ErrorIs(t, cm.UpdateChannel(ctx, id, UpdateChannelArgs{Visibility: optional.From(false)}), want)
			require.ErrorIs(t, cm.UpdateChannel(ctx, id, UpdateChannelArgs{Visibility: optional.From(true)}), want)
			repo.EXPECT().GetChannel(ctx, id).Return(&model.Channel{ID: id, Type: kind}, nil)
			require.ErrorIs(t, cm.UpdateChannel(ctx, id, UpdateChannelArgs{Visibility: optional.From(true)}), want)
		})
	}
}

func TestThreadValidationBeforeLock(t *testing.T) {
	t.Parallel()
	cm := newTestUsecase(t, mock_repository.NewMockChannelRepository(gomock.NewController(t)))
	ctx := t.Context()
	done := make(chan error, 2)
	cm.tree.mu.Lock()
	defer cm.tree.mu.Unlock()
	go func() {
		_, err := cm.CreateThreadChannel(ctx, "a/b", cEKL, uuid.Nil)
		done <- err
	}()
	go func() { done <- cm.UpdateThread(ctx, cEKL, UpdateThreadArgs{Name: optional.From("a/b")}) }()
	for range 2 {
		select {
		case err := <-done:
			require.ErrorIs(t, err, ErrInvalidChannelName)
		case <-time.After(time.Second * 5):
			t.Fatal("invalid thread name waited on the tree")
		}
	}
}

func TestResolverTreeMissReleasesLock(t *testing.T) {
	t.Parallel()
	repo := mock_repository.NewMockChannelRepository(gomock.NewController(t))
	cm := newTestUsecase(t, repo)
	repo.EXPECT().GetChannel(t.Context(), cNotFound).DoAndReturn(func(context.Context, uuid.UUID) (*model.Channel, error) {
		if cm.tree.mu.TryLock() {
			cm.tree.mu.Unlock()
		} else {
			t.Error("tree locked during database lookup")
		}
		return nil, fmt.Errorf("lookup: %w", repository.ErrNotFound)
	})
	_, err := cm.GetChannel(t.Context(), cNotFound)
	require.ErrorIs(t, err, ErrChannelNotFound)
}
