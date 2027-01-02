package message

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"github.com/golang/mock/gomock"
	"github.com/leandro-lugaresi/hub"
	"github.com/stretchr/testify/assert"
	"go.uber.org/zap"

	"github.com/stretchr/testify/require"
	"github.com/traPtitech/traQ/event"
	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/repository"
	"github.com/traPtitech/traQ/service/channel"
	"github.com/traPtitech/traQ/testutils"
	"github.com/traPtitech/traQ/utils/optional"
)

func setupM(ctrl *gomock.Controller) (Usecase, *Repo) {
	repo := NewMockRepo(ctrl)
	m := NewUsecase(repo, testutils.TestTxManager{}, zap.NewNop(), hub.New())
	return m, repo
}

func TestUsecase_Get(t *testing.T) {
	t.Parallel()

	t.Run("nil id", func(t *testing.T) {
		t.Parallel()
		ctrl := gomock.NewController(t)
		m, _ := setupM(ctrl)

		_, err := m.Get(context.TODO(), uuid.Nil)
		assert.EqualError(t, err, ErrNotFound.Error())
	})

	t.Run("found", func(t *testing.T) {
		t.Parallel()
		ctrl := gomock.NewController(t)
		m, repo := setupM(ctrl)

		msg := &model.Message{
			ID:        uuid.NewV3(uuid.Nil, "m1"),
			UserID:    uuid.NewV3(uuid.Nil, "u1"),
			ChannelID: uuid.NewV3(uuid.Nil, "c1"),
			Text:      "test",
			CreatedAt: time.Now(),
			UpdatedAt: time.Now(),
			Stamps:    []model.MessageStamp{},
			Pin:       nil,
			Thread: &model.Thread{
				ChannelID: uuid.NewV3(uuid.Nil, "c2"),
				MessageID: uuid.NewV3(uuid.Nil, "m2"),
			},
		}
		repo.MockMessageRepository.
			EXPECT().
			GetMessageByID(gomock.Any(), msg.ID).
			Return(msg, nil).
			Times(1)

		result, err := m.Get(context.TODO(), msg.ID)
		if assert.NoError(t, err) {
			assert.EqualValues(t, msg.ID, result.ID)
			assert.EqualValues(t, msg.ChannelID, result.ChannelID)
			assert.EqualValues(t, msg.UserID, result.UserID)
			assert.EqualValues(t, msg.Text, result.Text)
			assert.EqualValues(t, msg.CreatedAt, result.CreatedAt)
			assert.EqualValues(t, msg.UpdatedAt, result.UpdatedAt)
			assert.EqualValues(t, msg.Pin, result.Pin)
			assert.EqualValues(t, msg.Stamps, result.Stamps)
		}

	})

	t.Run("not found", func(t *testing.T) {
		t.Parallel()
		ctrl := gomock.NewController(t)
		m, repo := setupM(ctrl)

		id := uuid.NewV3(uuid.Nil, "m1")
		repo.MockMessageRepository.
			EXPECT().
			GetMessageByID(gomock.Any(), id).
			Return(nil, repository.ErrNotFound).
			Times(1)

		_, err := m.Get(context.TODO(), id)
		assert.EqualError(t, err, ErrNotFound.Error())
	})
}

func TestUsecase_GetIn(t *testing.T) {
	t.Parallel()
	m, repo := setupM(gomock.NewController(t))

	empty, err := m.GetIn(t.Context(), nil, optional.Of[uuid.UUID]{})
	assert.NoError(t, err)
	assert.Equal(t, []*model.Message{}, empty)

	first := &model.Message{ID: uuid.NewV3(uuid.Nil, "first")}
	second := &model.Message{ID: uuid.NewV3(uuid.Nil, "second")}
	ids := []uuid.UUID{first.ID, uuid.NewV3(uuid.Nil, "missing"), second.ID, first.ID}
	repo.MockMessageRepository.EXPECT().
		GetMessages(gomock.Any(), repository.MessagesQuery{IDIn: optional.From(ids[:3])}).
		Return([]*model.Message{second, first}, false, nil)

	messages, err := m.GetIn(t.Context(), ids, optional.Of[uuid.UUID]{})
	if assert.NoError(t, err) && assert.Len(t, messages, 2) {
		assert.Equal(t, first.ID, messages[0].ID)
		assert.Equal(t, second.ID, messages[1].ID)
	}
}

func TestUsecase_ListResult(t *testing.T) {
	t.Parallel()
	m, repo := setupM(gomock.NewController(t))
	channelID := uuid.NewV3(uuid.Nil, "channel")
	webhook := &model.WebhookBot{BotUserID: uuid.NewV3(uuid.Nil, "webhook")}
	messages := []*model.Message{{ChannelID: channelID, UserID: webhook.BotUserID}}
	opts := ListOptions{Limit: 1}

	repo.MockMessageRepository.EXPECT().
		GetMessages(gomock.Any(), repository.MessagesQuery{Channel: channelID, Limit: 1}).
		Return(messages, true, nil)
	result, err := m.ListByChannel(t.Context(), channelID, opts)
	require.NoError(t, err)
	assert.Equal(t, ListResult{Messages: messages, HasMore: true}, result)

	repo.MockMessageRepository.EXPECT().
		GetMessages(gomock.Any(), repository.MessagesQuery{User: webhook.BotUserID, Limit: 1}).
		Return(messages, false, nil)
	result, err = m.ListByWebhook(t.Context(), webhook, opts)
	require.NoError(t, err)
	assert.Equal(t, ListResult{Messages: messages, HasMore: false}, result)
}

func TestUsecase_ListRequiresScope(t *testing.T) {
	t.Parallel()
	m, _ := setupM(gomock.NewController(t))

	// repository では空の ID が絞り込みなしを意味するため、取得前に拒否する。
	_, err := m.ListByChannel(t.Context(), uuid.Nil, ListOptions{})
	assert.ErrorIs(t, err, ErrNotFound)
	_, err = m.ListByWebhook(t.Context(), &model.WebhookBot{}, ListOptions{})
	assert.ErrorIs(t, err, ErrNotFound)
	_, err = m.ListActivity(t.Context(), uuid.Nil, ActivityOptions{})
	assert.ErrorIs(t, err, ErrNotFound)
}

func TestUsecase_Create(t *testing.T) {
	t.Parallel()
	const content = "content"

	t.Run("channel lookup error", func(t *testing.T) {
		t.Parallel()
		ctrl := gomock.NewController(t)
		m, repo := setupM(ctrl)

		cid := uuid.NewV3(uuid.Nil, "channel")
		repo.MockChannelRepository.EXPECT().GetChannelForShare(gomock.Any(), cid).Return(nil, assert.AnError)

		_, err := m.Create(context.TODO(), cid, uuid.Nil, content)
		assert.ErrorIs(t, err, assert.AnError)
	})

	t.Run("channel archived", func(t *testing.T) {
		t.Parallel()
		ctrl := gomock.NewController(t)
		m, repo := setupM(ctrl)

		cid := uuid.NewV3(uuid.Nil, "c1")
		repo.MockChannelRepository.EXPECT().GetChannelForShare(gomock.Any(), cid).Return(&model.Channel{ID: cid}, nil).Times(1)

		_, err := m.Create(context.TODO(), cid, uuid.NewV3(uuid.Nil, "u1"), content)
		assert.EqualError(t, err, ErrChannelArchived.Error())
	})

	t.Run("success", func(t *testing.T) {
		t.Parallel()
		ctrl := gomock.NewController(t)
		m, repo := setupM(ctrl)

		cid := uuid.NewV3(uuid.Nil, "c1")
		uid := uuid.NewV3(uuid.Nil, "u1")
		repo.MockChannelRepository.EXPECT().GetChannelForShare(gomock.Any(), cid).Return(&model.Channel{ID: cid, IsVisible: true}, nil).Times(1)
		repo.MockMessageRepository.
			EXPECT().
			CreateMessage(gomock.Any(), uid, cid, content).
			Return(&repository.CreatedMessage{Message: &model.Message{ID: uuid.NewV3(uuid.Nil, "m1"), UserID: uid, ChannelID: cid, Text: content}}, nil).
			Times(1)

		msg, err := m.Create(context.TODO(), cid, uid, content)
		if assert.NoError(t, err) {
			assert.EqualValues(t, cid, msg.ChannelID)
			assert.EqualValues(t, uid, msg.UserID)
			assert.EqualValues(t, content, msg.Text)
		}

		// 保存したメッセージを取得
		repo.MockMessageRepository.
			EXPECT().
			GetMessageByID(gomock.Any(), msg.ID).
			Return(msg, nil).
			Times(1)
		result, err := m.Get(context.TODO(), msg.ID)
		if assert.NoError(t, err) {
			assert.EqualValues(t, msg.ID, result.ID)
			assert.EqualValues(t, cid, result.ChannelID)
			assert.EqualValues(t, uid, result.UserID)
			assert.EqualValues(t, content, result.Text)
		}

	})
}

func TestUsecase_CreateDM(t *testing.T) {
	t.Parallel()
	const content = "content"

	t.Run("success", func(t *testing.T) {
		t.Parallel()
		ctrl := gomock.NewController(t)
		m, repo := setupM(ctrl)

		cid := uuid.NewV3(uuid.Nil, "c1")
		from := uuid.NewV3(uuid.Nil, "u1")
		to := uuid.NewV3(uuid.Nil, "u2")
		repo.MockChannelRepository.EXPECT().GetOrCreateDMChannel(gomock.Any(), from, to).Return(&model.Channel{ID: cid}, true, nil).Times(1)
		repo.MockMessageRepository.
			EXPECT().
			CreateMessage(gomock.Any(), from, cid, content).
			Return(&repository.CreatedMessage{Message: &model.Message{ID: uuid.NewV3(uuid.Nil, "m1"), UserID: from, ChannelID: cid, Text: content}}, nil).
			Times(1)

		msg, err := m.CreateDM(context.TODO(), from, to, content)
		if assert.NoError(t, err) {
			assert.EqualValues(t, cid, msg.ChannelID)
			assert.EqualValues(t, from, msg.UserID)
			assert.EqualValues(t, content, msg.Text)
		}

		// 保存したメッセージを取得
		repo.MockMessageRepository.
			EXPECT().
			GetMessageByID(gomock.Any(), msg.ID).
			Return(msg, nil).
			Times(1)
		result, err := m.Get(context.TODO(), msg.ID)
		if assert.NoError(t, err) {
			assert.EqualValues(t, msg.ID, result.ID)
			assert.EqualValues(t, cid, result.ChannelID)
			assert.EqualValues(t, from, result.UserID)
			assert.EqualValues(t, content, result.Text)
		}

	})
}

func TestUsecase_Edit(t *testing.T) {
	t.Parallel()
	const newContent = "new message"

	t.Run("message not found", func(t *testing.T) {
		t.Parallel()
		ctrl := gomock.NewController(t)
		m, repo := setupM(ctrl)

		id := uuid.NewV3(uuid.Nil, "m1")
		repo.MockMessageRepository.
			EXPECT().
			GetMessageForUpdate(gomock.Any(), id).
			Return(nil, repository.ErrNotFound).
			Times(1)

		err := m.Edit(context.TODO(), id, newContent)
		assert.EqualError(t, err, ErrNotFound.Error())
	})

	t.Run("channel archived", func(t *testing.T) {
		t.Parallel()
		ctrl := gomock.NewController(t)
		m, repo := setupM(ctrl)

		id := uuid.NewV3(uuid.Nil, "m1")
		cid := uuid.NewV3(uuid.Nil, "c1")
		repo.MockMessageRepository.
			EXPECT().
			GetMessageForUpdate(gomock.Any(), id).
			Return(&model.Message{ID: id, ChannelID: cid}, nil).
			Times(1)
		repo.MockChannelRepository.EXPECT().GetChannelForShare(gomock.Any(), cid).Return(&model.Channel{ID: cid}, nil).Times(1)

		err := m.Edit(context.TODO(), id, newContent)
		assert.EqualError(t, err, ErrChannelArchived.Error())
	})

	t.Run("success", func(t *testing.T) {
		t.Parallel()
		ctrl := gomock.NewController(t)
		m, repo := setupM(ctrl)

		id := uuid.NewV3(uuid.Nil, "m1")
		cid := uuid.NewV3(uuid.Nil, "c1")
		repo.MockMessageRepository.
			EXPECT().
			GetMessageForUpdate(gomock.Any(), id).
			Return(&model.Message{ID: id, ChannelID: cid}, nil).
			Times(1)
		repo.MockChannelRepository.EXPECT().GetChannelForShare(gomock.Any(), cid).Return(&model.Channel{ID: cid, IsVisible: true}, nil).Times(1)
		repo.MockMessageRepository.
			EXPECT().
			UpdateMessage(gomock.Any(), id, newContent).
			Return(nil, nil).
			Times(1)

		err := m.Edit(context.TODO(), id, newContent)
		assert.NoError(t, err)
	})
}

func TestUsecase_Delete(t *testing.T) {
	t.Parallel()

	t.Run("message not found", func(t *testing.T) {
		t.Parallel()
		ctrl := gomock.NewController(t)
		m, repo := setupM(ctrl)

		id := uuid.NewV3(uuid.Nil, "m1")
		repo.MockMessageRepository.
			EXPECT().
			GetMessageForUpdate(gomock.Any(), id).
			Return(nil, repository.ErrNotFound).
			Times(1)

		err := m.Delete(context.TODO(), id)
		assert.EqualError(t, err, ErrNotFound.Error())
	})

	t.Run("channel archived", func(t *testing.T) {
		t.Parallel()
		ctrl := gomock.NewController(t)
		m, repo := setupM(ctrl)

		id := uuid.NewV3(uuid.Nil, "m1")
		cid := uuid.NewV3(uuid.Nil, "c1")
		repo.MockMessageRepository.
			EXPECT().
			GetMessageForUpdate(gomock.Any(), id).
			Return(&model.Message{ID: id, ChannelID: cid}, nil).
			Times(1)
		repo.MockChannelRepository.EXPECT().GetChannelForShare(gomock.Any(), cid).Return(&model.Channel{ID: cid}, nil).Times(1)

		err := m.Delete(context.TODO(), id)
		assert.EqualError(t, err, ErrChannelArchived.Error())
	})

	t.Run("success", func(t *testing.T) {
		t.Parallel()
		ctrl := gomock.NewController(t)
		m, repo := setupM(ctrl)

		id := uuid.NewV3(uuid.Nil, "m1")
		cid := uuid.NewV3(uuid.Nil, "c1")
		repo.MockMessageRepository.
			EXPECT().
			GetMessageForUpdate(gomock.Any(), id).
			Return(&model.Message{ID: id, ChannelID: cid}, nil).
			Times(1)
		repo.MockChannelRepository.EXPECT().GetChannelForShare(gomock.Any(), cid).Return(&model.Channel{ID: cid, IsVisible: true}, nil).Times(1)
		repo.MockMessageRepository.
			EXPECT().
			DeleteMessage(gomock.Any(), id).
			Return(&repository.DeletedMessage{Message: &model.Message{ID: id, ChannelID: cid}}, nil).
			Times(1)

		err := m.Delete(context.TODO(), id)
		assert.NoError(t, err)
	})
}

func TestUsecase_AddStamps(t *testing.T) {
	t.Parallel()

	t.Run("message not found", func(t *testing.T) {
		t.Parallel()
		ctrl := gomock.NewController(t)
		m, repo := setupM(ctrl)

		id := uuid.NewV3(uuid.Nil, "m1")
		repo.MockMessageRepository.
			EXPECT().
			GetMessageForUpdate(gomock.Any(), id).
			Return(nil, repository.ErrNotFound).
			Times(1)

		_, err := m.AddStamps(context.TODO(), id, uuid.NewV3(uuid.Nil, "s1"), uuid.NewV3(uuid.Nil, "u1"), 1)
		assert.EqualError(t, err, ErrNotFound.Error())
	})

	t.Run("channel archived", func(t *testing.T) {
		t.Parallel()
		ctrl := gomock.NewController(t)
		m, repo := setupM(ctrl)

		id := uuid.NewV3(uuid.Nil, "m1")
		cid := uuid.NewV3(uuid.Nil, "c1")
		repo.MockMessageRepository.
			EXPECT().
			GetMessageForUpdate(gomock.Any(), id).
			Return(&model.Message{ID: id, ChannelID: cid}, nil).
			Times(1)
		repo.MockChannelRepository.EXPECT().GetChannelForShare(gomock.Any(), cid).Return(&model.Channel{ID: cid}, nil).Times(1)

		_, err := m.AddStamps(context.TODO(), id, uuid.NewV3(uuid.Nil, "s1"), uuid.NewV3(uuid.Nil, "u1"), 1)
		assert.EqualError(t, err, ErrChannelArchived.Error())
	})

	t.Run("success", func(t *testing.T) {
		t.Parallel()
		ctrl := gomock.NewController(t)
		m, repo := setupM(ctrl)

		id := uuid.NewV3(uuid.Nil, "m1")
		cid := uuid.NewV3(uuid.Nil, "c1")
		sid := uuid.NewV3(uuid.Nil, "s1")
		sid2 := uuid.NewV3(uuid.Nil, "s2")
		uid := uuid.NewV3(uuid.Nil, "u1")
		repo.MockMessageRepository.
			EXPECT().
			GetMessageForUpdate(gomock.Any(), id).
			Return(&model.Message{ID: id, ChannelID: cid, Stamps: []model.MessageStamp{{
				MessageID: id,
				StampID:   sid2,
				UserID:    uid,
				Count:     10,
			}}}, nil).
			Times(1)
		repo.MockMessageRepository.
			EXPECT().
			GetMessageByID(gomock.Any(), id).
			Return(&model.Message{ID: id, ChannelID: cid, Stamps: []model.MessageStamp{
				{
					MessageID: id,
					StampID:   sid,
					UserID:    uid,
					Count:     1,
				},
				{
					MessageID: id,
					StampID:   sid2,
					UserID:    uid,
					Count:     10,
				},
			}}, nil).
			Times(1)
		repo.MockChannelRepository.EXPECT().GetChannelForShare(gomock.Any(), cid).Return(&model.Channel{ID: cid, IsVisible: true}, nil).Times(1)
		repo.MockMessageRepository.
			EXPECT().
			AddStampToMessage(gomock.Any(), id, sid, uid, 1).
			Return(&model.MessageStamp{
				MessageID: id,
				StampID:   sid,
				UserID:    uid,
				Count:     1,
			}, nil).
			Times(1)

		_, err := m.AddStamps(context.TODO(), id, sid, uid, 1)
		if assert.NoError(t, err) {
			msg, err := m.Get(context.TODO(), id)
			if assert.NoError(t, err) {
				assert.ElementsMatch(t, []model.MessageStamp{
					{
						MessageID: id,
						StampID:   sid,
						UserID:    uid,
						Count:     1,
					},
					{
						MessageID: id,
						StampID:   sid2,
						UserID:    uid,
						Count:     10,
					},
				}, msg.Stamps)
			}
		}
	})
}

func TestUsecase_RemoveStamps(t *testing.T) {
	t.Parallel()

	t.Run("message not found", func(t *testing.T) {
		t.Parallel()
		ctrl := gomock.NewController(t)
		m, repo := setupM(ctrl)

		id := uuid.NewV3(uuid.Nil, "m1")
		repo.MockMessageRepository.
			EXPECT().
			GetMessageForUpdate(gomock.Any(), id).
			Return(nil, repository.ErrNotFound).
			Times(1)

		err := m.RemoveStamps(context.TODO(), id, uuid.NewV3(uuid.Nil, "s1"), uuid.NewV3(uuid.Nil, "u1"), nil)
		assert.EqualError(t, err, ErrNotFound.Error())
	})

	t.Run("channel archived", func(t *testing.T) {
		t.Parallel()
		ctrl := gomock.NewController(t)
		m, repo := setupM(ctrl)

		id := uuid.NewV3(uuid.Nil, "m1")
		cid := uuid.NewV3(uuid.Nil, "c1")
		repo.MockMessageRepository.
			EXPECT().
			GetMessageForUpdate(gomock.Any(), id).
			Return(&model.Message{ID: id, ChannelID: cid}, nil).
			Times(1)
		repo.MockChannelRepository.EXPECT().GetChannelForShare(gomock.Any(), cid).Return(&model.Channel{ID: cid}, nil).Times(1)

		err := m.RemoveStamps(context.TODO(), id, uuid.NewV3(uuid.Nil, "s1"), uuid.NewV3(uuid.Nil, "u1"), nil)
		assert.EqualError(t, err, ErrChannelArchived.Error())
	})

	t.Run("omitted user IDs removes only the requester's stamp", func(t *testing.T) {
		t.Parallel()
		ctrl := gomock.NewController(t)
		m, repo := setupM(ctrl)

		id := uuid.NewV3(uuid.Nil, "m1")
		cid := uuid.NewV3(uuid.Nil, "c1")
		sid := uuid.NewV3(uuid.Nil, "s1")
		sid2 := uuid.NewV3(uuid.Nil, "s2")
		uid := uuid.NewV3(uuid.Nil, "u1")
		repo.MockMessageRepository.
			EXPECT().
			GetMessageForUpdate(gomock.Any(), id).
			Return(&model.Message{ID: id, ChannelID: cid, Stamps: []model.MessageStamp{
				{
					MessageID: id,
					StampID:   sid,
					UserID:    uid,
					Count:     1,
				},
				{
					MessageID: id,
					StampID:   sid2,
					UserID:    uid,
					Count:     10,
				},
			}}, nil).
			Times(1)
		repo.MockMessageRepository.
			EXPECT().
			GetMessageByID(gomock.Any(), id).
			Return(&model.Message{ID: id, ChannelID: cid, Stamps: []model.MessageStamp{
				{
					MessageID: id,
					StampID:   sid2,
					UserID:    uid,
					Count:     10,
				},
			}}, nil).
			Times(1)
		repo.MockChannelRepository.EXPECT().GetChannelForShare(gomock.Any(), cid).Return(&model.Channel{ID: cid, IsVisible: true}, nil).Times(1)
		repo.MockMessageRepository.
			EXPECT().
			RemoveStampsFromMessage(gomock.Any(), id, sid, []uuid.UUID{uid}).
			Return(nil, nil).
			Times(1)

		err := m.RemoveStamps(context.TODO(), id, sid, uid, nil)
		if assert.NoError(t, err) {
			msg, err := m.Get(context.TODO(), id)
			if assert.NoError(t, err) {
				assert.ElementsMatch(t, []model.MessageStamp{
					{
						MessageID: id,
						StampID:   sid2,
						UserID:    uid,
						Count:     10,
					},
				}, msg.Stamps)
			}
		}
	})

	for _, tc := range []struct {
		name       string
		ownMessage bool
		duplicate  bool
	}{
		{name: "own message", ownMessage: true},
		{name: "another user's message"},
		{name: "duplicate requester IDs", duplicate: true},
	} {
		t.Run("explicit requester ID on "+tc.name, func(t *testing.T) {
			t.Parallel()
			ctrl := gomock.NewController(t)

			repo := NewMockRepo(ctrl)
			m := NewUsecase(repo, testutils.TestTxManager{}, zap.NewNop(), hub.New())
			ctx := context.Background()

			id := uuid.NewV3(uuid.Nil, "m1")
			cid := uuid.NewV3(uuid.Nil, "c1")
			sid := uuid.NewV3(uuid.Nil, "s1")
			uid := uuid.NewV3(uuid.Nil, "u1")
			ownerID := uuid.NewV3(uuid.Nil, "u2")
			if tc.ownMessage {
				ownerID = uid
			}
			userIDs := []uuid.UUID{uid}
			if tc.duplicate {
				userIDs = append(userIDs, uid)
			}
			repo.MockMessageRepository.EXPECT().GetMessageForUpdate(gomock.Any(), id).
				Return(&model.Message{ID: id, ChannelID: cid, UserID: ownerID}, nil)
			repo.MockChannelRepository.EXPECT().GetChannelForShare(ctx, cid).Return(&model.Channel{ID: cid, IsVisible: true}, nil)
			repo.MockMessageRepository.EXPECT().RemoveStampsFromMessage(ctx, id, sid, userIDs).Return(nil, nil)

			assert.NoError(t, m.RemoveStamps(ctx, id, sid, uid, userIDs))
		})
	}

	for _, mixed := range []bool{false, true} {
		name := "other user IDs are forbidden for a non-bot"
		if mixed {
			name = "mixed requester and other user IDs are forbidden for a non-bot"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ctrl := gomock.NewController(t)
			m, repo := setupM(ctrl)

			id := uuid.NewV3(uuid.Nil, "m1")
			cid := uuid.NewV3(uuid.Nil, "c1")
			sid := uuid.NewV3(uuid.Nil, "s1")
			uid := uuid.NewV3(uuid.Nil, "u1")
			repo.MockMessageRepository.
				EXPECT().
				GetMessageForUpdate(gomock.Any(), id).
				Return(&model.Message{ID: id, ChannelID: cid, UserID: uid}, nil).
				Times(1)
			repo.MockChannelRepository.EXPECT().GetChannelForShare(gomock.Any(), cid).Return(&model.Channel{ID: cid, IsVisible: true}, nil).Times(1)
			repo.MockUserRepository.
				EXPECT().
				GetUser(gomock.Any(), uid, false).
				Return(&model.User{Bot: false}, nil).
				Times(1)

			userIDs := []uuid.UUID{uuid.NewV3(uuid.Nil, "u2")}
			if mixed {
				userIDs = append([]uuid.UUID{uid}, userIDs...)
			}
			err := m.RemoveStamps(context.TODO(), id, sid, uid, userIDs)
			assert.ErrorIs(t, err, ErrForbiddenRemoveStamp)
		})
	}

	t.Run("a bot cannot target users on another user's message", func(t *testing.T) {
		t.Parallel()
		ctrl := gomock.NewController(t)
		m, repo := setupM(ctrl)

		id := uuid.NewV3(uuid.Nil, "m1")
		cid := uuid.NewV3(uuid.Nil, "c1")
		sid := uuid.NewV3(uuid.Nil, "s1")
		msgOwnerID := uuid.NewV3(uuid.Nil, "u2")
		uid := uuid.NewV3(uuid.Nil, "u1")
		repo.MockMessageRepository.
			EXPECT().
			GetMessageForUpdate(gomock.Any(), id).
			Return(&model.Message{ID: id, ChannelID: cid, UserID: msgOwnerID}, nil).
			Times(1)
		repo.MockChannelRepository.EXPECT().GetChannelForShare(gomock.Any(), cid).Return(&model.Channel{ID: cid, IsVisible: true}, nil).Times(1)
		repo.MockUserRepository.
			EXPECT().
			GetUser(gomock.Any(), uid, false).
			Return(&model.User{Bot: true}, nil).
			Times(1)

		err := m.RemoveStamps(context.TODO(), id, sid, uid, []uuid.UUID{msgOwnerID})
		assert.ErrorIs(t, err, ErrForbiddenRemoveStamp)
	})

	t.Run("a bot can remove the exact target users' stamps from its own message", func(t *testing.T) {
		t.Parallel()
		ctrl := gomock.NewController(t)
		m, repo := setupM(ctrl)

		id := uuid.NewV3(uuid.Nil, "m1")
		cid := uuid.NewV3(uuid.Nil, "c1")
		sid := uuid.NewV3(uuid.Nil, "s1")
		uid := uuid.NewV3(uuid.Nil, "u1")
		target1 := uuid.NewV3(uuid.Nil, "u2")
		target2 := uuid.NewV3(uuid.Nil, "u3")
		userIDs := []uuid.UUID{target1, target2}
		repo.MockMessageRepository.
			EXPECT().
			GetMessageForUpdate(gomock.Any(), id).
			Return(&model.Message{ID: id, ChannelID: cid, UserID: uid}, nil).
			Times(1)
		repo.MockChannelRepository.EXPECT().GetChannelForShare(gomock.Any(), cid).Return(&model.Channel{ID: cid, IsVisible: true}, nil).Times(1)
		repo.MockUserRepository.
			EXPECT().
			GetUser(gomock.Any(), uid, false).
			Return(&model.User{Bot: true}, nil).
			Times(1)
		repo.MockMessageRepository.
			EXPECT().
			RemoveStampsFromMessage(gomock.Any(), id, sid, userIDs).
			Return(nil, nil).
			Times(1)

		err := m.RemoveStamps(context.TODO(), id, sid, uid, userIDs)
		assert.NoError(t, err)
	})

	t.Run("GetUser error is propagated for explicit user IDs", func(t *testing.T) {
		t.Parallel()
		ctrl := gomock.NewController(t)
		m, repo := setupM(ctrl)

		id := uuid.NewV3(uuid.Nil, "m1")
		cid := uuid.NewV3(uuid.Nil, "c1")
		sid := uuid.NewV3(uuid.Nil, "s1")
		msgOwnerID := uuid.NewV3(uuid.Nil, "u2")
		uid := uuid.NewV3(uuid.Nil, "u1")
		repo.MockMessageRepository.
			EXPECT().
			GetMessageForUpdate(gomock.Any(), id).
			Return(&model.Message{ID: id, ChannelID: cid, UserID: msgOwnerID}, nil).
			Times(1)
		repo.MockChannelRepository.EXPECT().GetChannelForShare(gomock.Any(), cid).Return(&model.Channel{ID: cid, IsVisible: true}, nil).Times(1)
		repo.MockUserRepository.
			EXPECT().
			GetUser(gomock.Any(), uid, false).
			Return(nil, repository.ErrNotFound).
			Times(1)

		err := m.RemoveStamps(context.TODO(), id, sid, uid, []uuid.UUID{msgOwnerID})
		assert.ErrorContains(t, err, "failed to GetUser")
	})

	t.Run("repository error is propagated", func(t *testing.T) {
		t.Parallel()
		ctrl := gomock.NewController(t)
		m, repo := setupM(ctrl)

		id := uuid.NewV3(uuid.Nil, "m1")
		cid := uuid.NewV3(uuid.Nil, "c1")
		sid := uuid.NewV3(uuid.Nil, "s1")
		uid := uuid.NewV3(uuid.Nil, "u1")
		repo.MockMessageRepository.
			EXPECT().
			GetMessageForUpdate(gomock.Any(), id).
			Return(&model.Message{ID: id, ChannelID: cid, UserID: uid}, nil).
			Times(1)
		repo.MockChannelRepository.EXPECT().GetChannelForShare(gomock.Any(), cid).Return(&model.Channel{ID: cid, IsVisible: true}, nil).Times(1)
		repo.MockMessageRepository.
			EXPECT().
			RemoveStampsFromMessage(gomock.Any(), id, sid, []uuid.UUID{uid}).
			Return(nil, assert.AnError).
			Times(1)

		err := m.RemoveStamps(context.TODO(), id, sid, uid, nil)
		assert.ErrorContains(t, err, "failed to RemoveStampsFromMessage")
	})
}

func TestUsecaseErrorCompatibility(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	m, repo := setupM(gomock.NewController(t))
	uid, cid, mid := uuid.Must(uuid.NewV7()), uuid.Must(uuid.NewV7()), uuid.Must(uuid.NewV7())
	missing := fmt.Errorf("lookup: %w", repository.ErrNotFound)
	repo.MockChannelRepository.EXPECT().GetChannelForShare(ctx, cid).Return(nil, missing)
	_, err := m.Create(ctx, cid, uid, "hello")
	assert.ErrorIs(t, err, channel.ErrChannelNotFound)
	for _, pair := range [][2]uuid.UUID{{uid, uuid.Nil}, {uuid.Nil, uid}} {
		_, err = m.CreateDM(ctx, pair[0], pair[1], "hello")
		assert.ErrorIs(t, err, channel.ErrChannelNotFound)
	}
	repo.MockMessageRepository.EXPECT().GetMessageByID(ctx, mid).Return(nil, missing)
	_, err = m.Get(ctx, mid)
	assert.ErrorIs(t, err, ErrNotFound)
	repo.MockMessageRepository.EXPECT().GetMessageForUpdate(ctx, mid).Return(&model.Message{ID: mid, ChannelID: cid}, nil).Times(3)
	repo.MockChannelRepository.EXPECT().GetChannelForShare(ctx, cid).Return(&model.Channel{ID: cid, IsVisible: true}, nil).Times(2)
	repo.MockMessageRepository.EXPECT().UpdateMessage(ctx, mid, "edited").Return(nil, missing)
	assert.ErrorIs(t, m.Edit(ctx, mid, "edited"), ErrNotFound)
	repo.MockMessageRepository.EXPECT().DeleteMessage(ctx, mid).Return(nil, missing)
	assert.ErrorIs(t, m.Delete(ctx, mid), ErrNotFound)
	repo.MockChannelRepository.EXPECT().GetChannelForUpdate(ctx, cid).Return(&model.Channel{ID: cid, IsVisible: true}, nil)
	repo.MockPinRepository.EXPECT().GetPinnedMessageIDs(ctx, cid).Return(nil, nil)
	repo.MockPinRepository.EXPECT().PinMessage(ctx, mid, uid).Return(nil, fmt.Errorf("insert: %w", repository.ErrAlreadyExists))
	_, err = m.Pin(ctx, mid, uid)
	assert.ErrorIs(t, err, ErrAlreadyExists)
}

func TestCreatedMessageOwnership(t *testing.T) {
	t.Parallel()
	h := hub.New()
	defer h.Close()
	sub := h.Subscribe(2, event.MessageCreated, event.MessageCited)
	id := uuid.Must(uuid.NewV7())
	m := &model.Message{Text: fmt.Sprintf(`!{"raw":"","type":"message","id":"%s"}`, id), Thread: &model.Thread{ChannelID: id}, Pin: &model.Pin{UserID: id}, Stamps: []model.MessageStamp{{Count: 1}}}
	u := &usecase{hub: h}
	result := u.publishCreated(&repository.CreatedMessage{Message: m})
	result.Text = ""
	result.Pin.UserID = uuid.Nil
	result.Thread.ChannelID = uuid.Nil
	result.Stamps[0].Count = 0
	receive := func() hub.Fields {
		select {
		case ev := <-sub.Receiver:
			return ev.Fields
		case <-time.After(3 * time.Second):
			t.Fatal("missing event")
			return nil
		}
	}
	created := event.MustPayload[event.MessageCreatedPayload](receive())
	cited := event.MustPayload[event.MessageCitedPayload](receive())
	require.NotEmpty(t, created.Message.Text)
	require.Equal(t, id, created.Message.Pin.UserID)
	require.Equal(t, id, created.Message.Thread.ChannelID)
	require.Equal(t, 1, created.Message.Stamps[0].Count)
	created.Message.Stamps[0].Count = 2
	created.ParseResult.Citation[0] = uuid.Nil
	require.Equal(t, 1, cited.Message.Stamps[0].Count)
	require.Equal(t, []uuid.UUID{id}, cited.CitedIDs)
	require.Nil(t, (&model.Message{}).Clone().Stamps)
	require.NotNil(t, (&model.Message{Stamps: []model.MessageStamp{}}).Clone().Stamps)
}
