package gorm

import (
	"context"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"github.com/leandro-lugaresi/hub"
	"github.com/stretchr/testify/assert"

	"github.com/traPtitech/traQ/event"
	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/repository"
	"github.com/traPtitech/traQ/utils/optional"
)

func TestRepositoryImpl_CreateMessage(t *testing.T) {
	t.Parallel()
	repo, _, _, user, channel := setupWithUserAndChannel(t, common3, false)

	t.Run("failures 1", func(t *testing.T) {
		t.Parallel()

		_, err := repo.CreateMessage(context.TODO(), user.GetID(), uuid.Nil, "a")
		assert.Error(t, err)
	})

	t.Run("failures 2", func(t *testing.T) {
		t.Parallel()

		_, err := repo.CreateMessage(context.TODO(), uuid.Nil, channel.ID, "a")
		assert.Error(t, err)
	})

	t.Run("success 1", func(t *testing.T) {
		t.Parallel()
		assert := assert.New(t)

		m, err := repo.CreateMessage(context.TODO(), user.GetID(), channel.ID, "test")
		if assert.NoError(err) {
			assert.NotZero(m.ID)
			assert.Equal(user.GetID(), m.UserID)
			assert.Equal(channel.ID, m.ChannelID)
			assert.Equal("test", m.Text)
			assert.NotZero(m.CreatedAt)
			assert.NotZero(m.UpdatedAt)
			assert.False(m.DeletedAt.Valid)
		}

		m, err = repo.CreateMessage(context.TODO(), user.GetID(), channel.ID, "")
		if assert.NoError(err) {
			assert.NotZero(m.ID)
			assert.Equal(user.GetID(), m.UserID)
			assert.Equal(channel.ID, m.ChannelID)
			assert.Equal("", m.Text)
			assert.NotZero(m.CreatedAt)
			assert.NotZero(m.UpdatedAt)
			assert.False(m.DeletedAt.Valid)
		}
	})

	t.Run("success 2", func(t *testing.T) {
		t.Parallel()
		assert := assert.New(t)

		m, err := repo.CreateMessage(context.TODO(), user.GetID(), channel.ID, "")
		if assert.NoError(err) {
			assert.NotZero(m.ID)
			assert.Equal(user.GetID(), m.UserID)
			assert.Equal(channel.ID, m.ChannelID)
			assert.Equal("", m.Text)
			assert.NotZero(m.CreatedAt)
			assert.NotZero(m.UpdatedAt)
			assert.False(m.DeletedAt.Valid)
		}
	})
}

func TestRepositoryImpl_UpdateMessage(t *testing.T) {
	t.Parallel()
	repo, assert, _, user, channel := setupWithUserAndChannel(t, common3, false)

	m := mustMakeMessage(t, repo, user.GetID(), channel.ID)
	originalText := m.Text

	assert.EqualError(repo.UpdateMessage(context.TODO(), uuid.Must(uuid.NewV4()), "new message"), repository.ErrNotFound.Error())
	assert.EqualError(repo.UpdateMessage(context.TODO(), uuid.Must(uuid.NewV7()), "new message"), repository.ErrNotFound.Error())
	assert.EqualError(repo.UpdateMessage(context.TODO(), uuid.Nil, "new message"), repository.ErrNilID.Error())
	assert.NoError(repo.UpdateMessage(context.TODO(), m.ID, "new message"))

	m, err := repo.GetMessageByID(context.TODO(), m.ID)
	if assert.NoError(err) {
		assert.Equal("new message", m.Text)
		assert.Equal(1, count(t, getDB(repo).Model(&model.ArchivedMessage{}).Where(&model.ArchivedMessage{MessageID: m.ID, Text: originalText})))
	}
}

func TestRepositoryImpl_UpdateMessageConcurrently(t *testing.T) {
	t.Parallel()
	repo, assert, require, user, channel := setupWithUserAndChannel(t, common3, false)
	m := mustMakeMessage(t, repo, user.GetID(), channel.ID)

	edits := []string{"first", "second", "third"}
	runConcurrently(len(edits), func(i int) {
		assert.NoError(repo.UpdateMessage(t.Context(), m.ID, edits[i]))
	})

	// 同時に編集しても、元の本文と各編集結果が履歴と現在の本文に1回ずつ残る。
	var history []string
	require.NoError(getDB(repo).Model(&model.ArchivedMessage{}).Where("message_id = ?", m.ID).Pluck("text", &history).Error)
	current, err := repo.GetMessageByID(t.Context(), m.ID)
	require.NoError(err)
	assert.ElementsMatch(append(edits, m.Text), append(history, current.Text))
}

func TestRepositoryImpl_DeleteMessage(t *testing.T) {
	t.Parallel()
	repo, assert, _, user, channel := setupWithUserAndChannel(t, common3, false)

	m := mustMakeMessage(t, repo, user.GetID(), channel.ID)

	assert.EqualError(repo.DeleteMessage(context.TODO(), uuid.Nil), repository.ErrNilID.Error())

	if assert.NoError(repo.DeleteMessage(context.TODO(), m.ID)) {
		_, err := repo.GetMessageByID(context.TODO(), m.ID)
		assert.EqualError(err, repository.ErrNotFound.Error())
	}
	assert.EqualError(repo.DeleteMessage(context.TODO(), m.ID), repository.ErrNotFound.Error())
}

func TestRepositoryImpl_DeleteMessagesConcurrently(t *testing.T) {
	t.Parallel()
	repo, assert, require, user, channel := setupWithUserAndChannel(t, common3, false)
	remaining := mustMakeMessage(t, repo, user.GetID(), channel.ID)
	var ids [3]uuid.UUID
	for i := range ids {
		ids[i] = mustMakeMessage(t, repo, user.GetID(), channel.ID).ID
	}
	runConcurrently(len(ids), func(i int) {
		assert.NoError(repo.DeleteMessage(t.Context(), ids[i]))
	})

	var latest model.ChannelLatestMessage
	require.NoError(getDB(repo).First(&latest, "channel_id = ?", channel.ID).Error)
	assert.Equal(remaining.ID, latest.MessageID)

	require.NoError(repo.DeleteMessage(t.Context(), remaining.ID))
	assert.Equal(0, count(t, getDB(repo).Model(&model.ChannelLatestMessage{}).Where("channel_id = ?", channel.ID)))
}

func TestRepositoryImpl_GetMessageByID(t *testing.T) {
	t.Parallel()
	repo, assert, _, user, channel := setupWithUserAndChannel(t, common3, false)

	m := mustMakeMessage(t, repo, user.GetID(), channel.ID)

	r, err := repo.GetMessageByID(context.TODO(), m.ID)
	if assert.NoError(err) {
		assert.Equal(m.Text, r.Text)
	}

	_, err = repo.GetMessageByID(context.TODO(), uuid.Nil)
	assert.Error(err)

	_, err = repo.GetMessageByID(context.TODO(), uuid.Must(uuid.NewV4()))
	assert.Error(err)

	_, err = repo.GetMessageByID(context.TODO(), uuid.Must(uuid.NewV7()))
	assert.Error(err)
}

func TestRepositoryImpl_GetMessages(t *testing.T) {
	t.Parallel()
	repo, _, require, user := setupWithUser(t, ex3, false)
	ch1 := mustMakeChannel(t, repo, rand)
	ch2 := mustMakeChannel(t, repo, rand)

	_, _, err := repo.ChangeChannelSubscription(context.TODO(), ch1.ID, repository.ChangeChannelSubscriptionArgs{
		Subscription: map[uuid.UUID]model.ChannelSubscribeLevel{
			user.GetID(): model.ChannelSubscribeLevelMarkAndNotify,
		},
	})
	require.NoError(err)

	for range 5 {
		mustMakeMessage(t, repo, user.GetID(), ch1.ID)
	}
	m6 := mustMakeMessage(t, repo, user.GetID(), ch1.ID)
	latestCh1Msg := mustMakeMessage(t, repo, user.GetID(), ch1.ID)
	latestCh2Msg := mustMakeMessage(t, repo, user.GetID(), ch2.ID)

	messageEquals := func(t *testing.T, expected, actual *model.Message) {
		t.Helper()

		assert.EqualValues(t, expected.ID, actual.ID)
		assert.EqualValues(t, expected.Text, actual.Text)
		assert.EqualValues(t, expected.UserID, actual.UserID)
		assert.EqualValues(t, expected.ChannelID, actual.ChannelID)
		assert.NotEmpty(t, actual.CreatedAt)
		assert.NotEmpty(t, actual.UpdatedAt)
	}

	t.Run("id in", func(t *testing.T) {
		t.Parallel()

		messages, more, err := repo.GetMessages(context.TODO(), repository.MessagesQuery{
			IDIn: optional.From([]uuid.UUID{m6.ID, latestCh1Msg.ID}),
		})

		if assert.NoError(t, err) {
			assert.False(t, more)
			assert.EqualValues(t, 2, len(messages))
			messageEquals(t, latestCh1Msg, messages[0])
			messageEquals(t, m6, messages[1])
		}
	})
	t.Run("activity all", func(t *testing.T) {
		t.Parallel()

		messages, more, err := repo.GetMessages(context.TODO(), repository.MessagesQuery{
			Since:          optional.From(time.Now().Add(-7 * 24 * time.Hour)),
			Limit:          50,
			ExcludeDMs:     true,
			DisablePreload: true,
		})

		if assert.NoError(t, err) {
			assert.False(t, more)
			assert.EqualValues(t, 8, len(messages))
			messageEquals(t, latestCh2Msg, messages[0])
			messageEquals(t, latestCh1Msg, messages[1])
		}
	})

	t.Run("activity all with limit", func(t *testing.T) {
		t.Parallel()

		messages, more, err := repo.GetMessages(context.TODO(), repository.MessagesQuery{
			Since:          optional.From(time.Now().Add(-7 * 24 * time.Hour)),
			Limit:          5,
			ExcludeDMs:     true,
			DisablePreload: true,
		})

		if assert.NoError(t, err) {
			assert.True(t, more)
			assert.EqualValues(t, 5, len(messages))
			messageEquals(t, latestCh2Msg, messages[0])
			messageEquals(t, latestCh1Msg, messages[1])
		}
	})

	t.Run("activity subscription", func(t *testing.T) {
		t.Parallel()

		messages, more, err := repo.GetMessages(context.TODO(), repository.MessagesQuery{
			Since:                    optional.From(time.Now().Add(-7 * 24 * time.Hour)),
			Limit:                    50,
			ExcludeDMs:               true,
			DisablePreload:           true,
			ChannelsSubscribedByUser: user.GetID(),
		})

		if assert.NoError(t, err) {
			assert.False(t, more)
			assert.EqualValues(t, 7, len(messages))
			messageEquals(t, latestCh1Msg, messages[0])
		}
	})
}

func TestRepositoryImpl_SetMessageUnreads(t *testing.T) {
	t.Parallel()
	repo, assert, _, user1, channel := setupWithUserAndChannel(t, common3, false)
	user2 := mustMakeUser(t, repo, rand, false)
	user3 := mustMakeUser(t, repo, rand, false)

	m := mustMakeMessage(t, repo, user1.GetID(), channel.ID)

	assert.NoError(repo.SetMessageUnreads(context.TODO(), nil, m.ID))
	assert.Error(repo.SetMessageUnreads(context.TODO(), map[uuid.UUID]bool{uuid.Nil: true}, uuid.Nil))
	if assert.NoError(repo.SetMessageUnreads(context.TODO(), map[uuid.UUID]bool{user1.GetID(): true, user2.GetID(): false}, m.ID)) {
		assert.Equal(1, count(t, getDB(repo).Model(model.Unread{}).Where(model.Unread{UserID: user1.GetID()})))
		assert.Equal(1, count(t, getDB(repo).Model(model.Unread{}).Where(model.Unread{UserID: user2.GetID()})))
		var messageCreatedAt time.Time
		assert.NoError(getDB(repo).Model(model.Unread{}).Where(model.Unread{UserID: user1.GetID()}).Select("message_created_at").Row().Scan(&messageCreatedAt))
		assert.Equal(true, m.CreatedAt.Equal(messageCreatedAt))
		assert.NoError(getDB(repo).Model(model.Unread{}).Where(model.Unread{UserID: user2.GetID()}).Select("message_created_at").Row().Scan(&messageCreatedAt))
		assert.Equal(true, m.CreatedAt.Equal(messageCreatedAt))
		var noticeable bool
		assert.NoError(getDB(repo).Model(model.Unread{}).Where(model.Unread{UserID: user1.GetID()}).Select("noticeable").Row().Scan(&noticeable))
		assert.Equal(true, noticeable)
		assert.NoError(getDB(repo).Model(model.Unread{}).Where(model.Unread{UserID: user2.GetID()}).Select("noticeable").Row().Scan(&noticeable))
		assert.Equal(false, noticeable)

	}
	if assert.NoError(repo.SetMessageUnreads(context.TODO(), map[uuid.UUID]bool{user1.GetID(): false, user2.GetID(): true, user3.GetID(): false}, m.ID)) {
		var noticeable bool
		assert.NoError(getDB(repo).Model(model.Unread{}).Where(model.Unread{UserID: user1.GetID()}).Select("noticeable").Row().Scan(&noticeable))
		assert.Equal(false, noticeable)
		assert.NoError(getDB(repo).Model(model.Unread{}).Where(model.Unread{UserID: user2.GetID()}).Select("noticeable").Row().Scan(&noticeable))
		assert.Equal(true, noticeable)
		assert.NoError(getDB(repo).Model(model.Unread{}).Where(model.Unread{UserID: user3.GetID()}).Select("noticeable").Row().Scan(&noticeable))
		assert.Equal(false, noticeable)
	}
}

func TestRepositoryImpl_SetMessageUnreadsConcurrently(t *testing.T) {
	t.Parallel()
	repo, assert, require, user, channel := setupWithUserAndChannel(t, common3, false)
	first := mustMakeMessage(t, repo, user.GetID(), channel.ID)
	second := mustMakeMessage(t, repo, user.GetID(), channel.ID)
	ids := []uuid.UUID{first.ID, second.ID}
	runConcurrently(len(ids), func(i int) {
		assert.NoError(repo.SetMessageUnreads(t.Context(), map[uuid.UUID]bool{user.GetID(): true}, ids[i]))
	})

	require.NoError(repo.SetMessageUnreads(t.Context(), map[uuid.UUID]bool{user.GetID(): false}, first.ID))
	var other model.Unread
	require.NoError(getDB(repo).Where("message_id = ? AND user_id = ?", second.ID, user.GetID()).First(&other).Error)
	assert.True(other.Noticeable)
}

func TestRepositoryImpl_GetUnreadMessagesByUserID(t *testing.T) {
	t.Parallel()
	repo, assert, _, user, channel := setupWithUserAndChannel(t, common3, false)

	for range 10 {
		mustMakeMessageUnread(t, repo, user.GetID(), mustMakeMessage(t, repo, user.GetID(), channel.ID).ID)
	}

	if unreads, err := repo.GetUnreadMessagesByUserID(context.TODO(), user.GetID()); assert.NoError(err) {
		assert.Len(unreads, 10)
	}
	if unreads, err := repo.GetUnreadMessagesByUserID(context.TODO(), uuid.Nil); assert.NoError(err) {
		assert.Len(unreads, 0)
	}
}

func TestRepositoryImpl_GetUserUnreadChannels(t *testing.T) {
	t.Parallel()
	repo, assert, _, user, channel := setupWithUserAndChannel(t, common3, false)

	messages := make([]*model.Message, 10)
	for i := range 10 {
		m := mustMakeMessage(t, repo, user.GetID(), channel.ID)
		mustMakeMessageUnread(t, repo, user.GetID(), m.ID)
		messages[i] = m
	}

	t.Run("nil id", func(t *testing.T) {
		t.Parallel()

		unreads, err := repo.GetUserUnreadChannels(context.TODO(), uuid.Nil)
		assert.NoError(err)
		assert.Len(unreads, 0)
	})

	t.Run("success", func(t *testing.T) {
		t.Parallel()

		unreads, err := repo.GetUserUnreadChannels(context.TODO(), user.GetID())
		assert.NoError(err)
		assert.Len(unreads, 1)

		unread := unreads[0]
		assert.Equal(channel.ID, unread.ChannelID)
		assert.Equal(10, unread.Count)
		assert.Equal(true, messages[0].CreatedAt.Equal(unread.Since))
		assert.Equal(true, messages[9].CreatedAt.Equal(unread.UpdatedAt))
		assert.Equal(messages[0].ID, unread.OldestMessageID)
		assert.Equal(messages[9].ID, unread.LatestMessageID)
	})
}

func TestRepositoryImpl_ReadChannel(t *testing.T) {
	t.Parallel()
	repo, assert, require, user, channel := setupWithUserAndChannel(t, common3, false)
	ctx := t.Context()
	creator := mustMakeUser(t, repo, rand, false)
	other := mustMakeChannel(t, repo, rand)
	m := mustMakeMessage(t, repo, creator.GetID(), channel.ID)
	excluded := mustMakeMessage(t, repo, creator.GetID(), other.ID)
	mustMakeMessageUnread(t, repo, user.GetID(), m.ID)
	mustMakeMessageUnread(t, repo, user.GetID(), excluded.ID)
	mustMakeMessageUnread(t, repo, creator.GetID(), m.ID)

	query := repository.ReadChannelQuery{UserID: user.GetID(), ChannelID: channel.ID}
	assert.ErrorIs(repo.ReadChannel(ctx, repository.ReadChannelQuery{ChannelID: channel.ID}), repository.ErrNilID)
	assert.ErrorIs(repo.ReadChannel(ctx, repository.ReadChannelQuery{UserID: user.GetID()}), repository.ErrNilID)

	invalid := query
	invalid.Until = optional.From(uuid.Nil)
	assert.ErrorIs(repo.ReadChannel(ctx, invalid), repository.ErrNilID)
	invalid.Until = optional.From(excluded.ID)
	assert.ErrorIs(repo.ReadChannel(ctx, invalid), repository.ErrNotFound)
	assert.Equal(2, count(t, getDB(repo).Model(model.Unread{}).Where(&model.Unread{UserID: user.GetID()})))

	require.NoError(repo.ReadChannel(ctx, query))
	remaining, err := repo.GetUnreadMessagesByUserID(ctx, user.GetID())
	require.NoError(err)
	require.Len(remaining, 1)
	assert.Equal(excluded.ID, remaining[0].ID)
	assert.Equal(1, count(t, getDB(repo).Model(model.Unread{}).Where(&model.Unread{UserID: creator.GetID()})))
}

func TestRepositoryImpl_ReadChannelUntil(t *testing.T) {
	t.Parallel()
	repo, assert, require, user, channel := setupWithUserAndChannel(t, common3, false)
	ctx := t.Context()
	h := hub.New()
	t.Cleanup(h.Close)
	sub := h.Subscribe(4, event.ChannelRead)
	r := &Repository{db: getDB(repo), hub: h}

	createdAt := time.Date(2026, 1, 1, 0, 0, 0, 123456000, time.UTC)
	add := func(id byte, at time.Time, noticeable bool) uuid.UUID {
		t.Helper()
		messageID := channel.ID
		messageID[15] = id
		msg := model.Message{ID: messageID, UserID: user.GetID(), ChannelID: channel.ID, CreatedAt: at}
		require.NoError(r.db.Create(&msg).Error)
		require.NoError(repo.SetMessageUnreads(ctx, map[uuid.UUID]bool{user.GetID(): noticeable}, msg.ID))
		return msg.ID
	}

	older := add(4, createdAt.Add(-time.Microsecond), false)
	boundary := add(2, createdAt, true)
	next := add(3, createdAt, false)

	unreads, err := repo.GetUserUnreadChannels(ctx, user.GetID())
	require.NoError(err)
	require.Len(unreads, 1)
	assert.Equal(next, unreads[0].LatestMessageID)

	latest := add(1, createdAt.Add(time.Microsecond), false)

	query := repository.ReadChannelQuery{UserID: user.GetID(), ChannelID: channel.ID, Until: optional.From(boundary)}
	require.NoError(r.ReadChannel(ctx, query))

	select {
	case ev := <-sub.Receiver:
		p := event.MustPayload[event.ChannelReadPayload](ev.Fields)
		assert.Equal(2, p.ReadMessagesNum)
		require.True(p.Until.Valid)
		assert.Equal(boundary, p.Until.V.ID)
		assert.True(createdAt.Equal(p.Until.V.CreatedAt))
	default:
		t.Fatal("missing channel read event")
	}

	require.NoError(r.ReadChannel(ctx, query))
	query.Until = optional.From(older)
	require.NoError(r.ReadChannel(ctx, query))

	select {
	case ev := <-sub.Receiver:
		t.Fatalf("unexpected event: %v", ev)
	default:
	}

	remaining, err := repo.GetUserUnreadChannels(ctx, user.GetID())
	require.NoError(err)
	require.Len(remaining, 1)
	assert.Equal(2, remaining[0].Count)
	assert.Equal(next, remaining[0].OldestMessageID)
	assert.Equal(latest, remaining[0].LatestMessageID)
	assert.False(remaining[0].Noticeable)
}

func TestRepositoryImpl_DeleteDeactivatedUserUnreads(t *testing.T) {
	t.Parallel()
	// Use a dedicated database because the deletion operates across all users.
	repo, assert, require, active, channel := setupWithUserAndChannel(t, ex4, false)
	sub := repo.(*Repository).hub.Subscribe(8, event.UnreadsDeleted)
	defer repo.(*Repository).hub.Unsubscribe(sub)
	deactivated := []model.UserInfo{
		mustMakeUser(t, repo, rand, false),
		mustMakeUser(t, repo, rand, true),
	}
	suspended := mustMakeUser(t, repo, rand, false)
	channel2 := mustMakeChannel(t, repo, rand)
	db := getDB(repo)

	for i := range 5 {
		ch := channel
		if i%2 != 0 {
			ch = channel2
		}
		msg := mustMakeMessage(t, repo, active.GetID(), ch.ID)
		require.NoError(repo.SetMessageUnreads(t.Context(), map[uuid.UUID]bool{
			deactivated[i%2].GetID(): i%2 == 0,
			active.GetID():           false,
			suspended.GetID():        true,
		}, msg.ID))
	}
	for _, user := range deactivated {
		require.NoError(db.Model(&model.User{}).Where("id = ?", user.GetID()).Update("status", model.UserAccountStatusDeactivated).Error)
	}
	require.NoError(db.Model(&model.User{}).Where("id = ?", active.GetID()).Update("status", model.UserAccountStatusActive).Error)
	require.NoError(db.Model(&model.User{}).Where("id = ?", suspended.GetID()).Update("status", model.UserAccountStatusSuspended).Error)

	remaining := func() int {
		return count(t, db.Model(&model.Unread{}).Where("user_id IN ?", []uuid.UUID{deactivated[0].GetID(), deactivated[1].GetID()}))
	}
	for _, limit := range []int{0, -1} {
		deleted, err := repo.DeleteDeactivatedUserUnreads(t.Context(), limit)
		assert.Zero(deleted)
		assert.True(repository.IsArgError(err), "expected ArgError, got %v", err)
		assert.Equal(5, remaining())
	}

	for i, expected := range []int{2, 2, 1, 0} {
		deleted, err := repo.DeleteDeactivatedUserUnreads(t.Context(), 2)
		require.NoError(err)
		assert.Equal(expected, deleted)
		if expected > 0 {
			select {
			case ev := <-sub.Receiver:
				unreads := event.MustPayload[event.UnreadsDeletedPayload](ev.Fields).DeletedUnreads
				require.Len(unreads, deleted)
				for _, unread := range unreads {
					assert.Contains([]uuid.UUID{deactivated[0].GetID(), deactivated[1].GetID()}, unread.UserID)
				}
			case <-time.After(time.Second):
				t.Fatal("missing unread deletion event")
			}
		}
		assert.Equal(max(5-(i+1)*2, 0), remaining())
		assert.Equal(5, count(t, db.Model(&model.Unread{}).Where("user_id = ?", active.GetID())))
		assert.Equal(5, count(t, db.Model(&model.Unread{}).Where("user_id = ?", suspended.GetID())))
	}

	deleted, err := repo.DeleteDeactivatedUserUnreads(t.Context(), 10)
	require.NoError(err)
	assert.Zero(deleted)
	select {
	case <-sub.Receiver:
		t.Fatal("unexpected unread deletion event for an empty batch")
	default:
	}

	// バッチの合間に凍結を解除したユーザーの残りの未読は削除しない。
	id := deactivated[0].GetID()
	for range 2 {
		msg := mustMakeMessage(t, repo, active.GetID(), channel.ID)
		mustMakeMessageUnread(t, repo, id, msg.ID)
	}
	deleted, err = repo.DeleteDeactivatedUserUnreads(t.Context(), 1)
	require.NoError(err)
	require.Equal(1, deleted)
	require.NoError(db.Model(&model.User{}).Where("id = ?", id).Update("status", model.UserAccountStatusActive).Error)
	deleted, err = repo.DeleteDeactivatedUserUnreads(t.Context(), 1)
	require.NoError(err)
	assert.Zero(deleted)
	assert.Equal(1, remaining())
}

func TestRepositoryImpl_GetChannelLatestMessages(t *testing.T) {
	t.Parallel()
	repo, _, _, user := setupWithUser(t, ex1, false)

	var latests []uuid.UUID
	for i := range 10 {
		ch := mustMakeChannel(t, repo, rand)
		if i < 5 {
			mustChangeChannelSubscription(t, repo, ch.ID, user.GetID())
		}
		for range 10 {
			mustMakeMessage(t, repo, user.GetID(), ch.ID)
		}
		latests = append(latests, mustMakeMessage(t, repo, user.GetID(), ch.ID).ID)
	}

	t.Run("SubTest1", func(t *testing.T) {
		t.Parallel()
		assert := assert.New(t)

		arr, err := repo.GetChannelLatestMessages(context.TODO(), repository.ChannelLatestMessagesQuery{})
		derefs := make([]uuid.UUID, len(arr))
		for i := range arr {
			derefs[i] = arr[i].ID
		}
		if assert.NoError(err) {
			assert.ElementsMatch(derefs, latests)
		}
	})

	t.Run("SubTest2", func(t *testing.T) {
		t.Parallel()
		assert := assert.New(t)

		arr, err := repo.GetChannelLatestMessages(context.TODO(), repository.ChannelLatestMessagesQuery{SubscribedByUser: optional.From(user.GetID())})
		derefs := make([]uuid.UUID, len(arr))
		for i := range arr {
			derefs[i] = arr[i].ID
		}
		if assert.NoError(err) {
			assert.ElementsMatch(derefs, latests[:5])
		}
	})

	t.Run("SubTest3", func(t *testing.T) {
		t.Parallel()
		assert := assert.New(t)

		arr, err := repo.GetChannelLatestMessages(context.TODO(), repository.ChannelLatestMessagesQuery{Limit: 5})
		derefs := make([]uuid.UUID, len(arr))
		for i := range arr {
			derefs[i] = arr[i].ID
		}
		if assert.NoError(err) {
			assert.ElementsMatch(derefs, latests[5:])
		}
	})
}

func TestRepositoryImpl_AddStampToMessage(t *testing.T) {
	t.Parallel()
	repo, _, _, user, channel := setupWithUserAndChannel(t, common3, false)

	message := mustMakeMessage(t, repo, user.GetID(), channel.ID)
	stamp := mustMakeStamp(t, repo, rand, uuid.Nil)

	t.Run("Nil id", func(t *testing.T) {
		t.Parallel()

		_, err := repo.AddStampToMessage(context.TODO(), uuid.Nil, uuid.Nil, uuid.Nil, 1)
		assert.EqualError(t, err, repository.ErrNilID.Error())
	})

	t.Run("Success", func(t *testing.T) {
		t.Parallel()
		assert := assert.New(t)
		{
			ms, err := repo.AddStampToMessage(context.TODO(), message.ID, stamp.ID, user.GetID(), 1)
			if assert.NoError(err) {
				assert.Equal(message.ID, ms.MessageID)
				assert.Equal(stamp.ID, ms.StampID)
				assert.Equal(user.GetID(), ms.UserID)
				assert.Equal(1, ms.Count)
				assert.NotEmpty(ms.CreatedAt)
				assert.NotEmpty(ms.UpdatedAt)
			}
		}
		{
			ms, err := repo.AddStampToMessage(context.TODO(), message.ID, stamp.ID, user.GetID(), 1)
			if assert.NoError(err) {
				assert.Equal(message.ID, ms.MessageID)
				assert.Equal(stamp.ID, ms.StampID)
				assert.Equal(user.GetID(), ms.UserID)
				assert.Equal(2, ms.Count)
				assert.NotEmpty(ms.CreatedAt)
				assert.NotEmpty(ms.UpdatedAt)
			}
		}
		{
			ms, err := repo.AddStampToMessage(context.TODO(), message.ID, stamp.ID, user.GetID(), 3)
			if assert.NoError(err) {
				assert.Equal(message.ID, ms.MessageID)
				assert.Equal(stamp.ID, ms.StampID)
				assert.Equal(user.GetID(), ms.UserID)
				assert.Equal(5, ms.Count)
				assert.NotEmpty(ms.CreatedAt)
				assert.NotEmpty(ms.UpdatedAt)
			}
		}
	})
}

func TestRepositoryImpl_RemoveStampsFromMessage(t *testing.T) {
	t.Parallel()
	repo, _, _, user, channel := setupWithUserAndChannel(t, common3, false)

	message := mustMakeMessage(t, repo, user.GetID(), channel.ID)
	stamp := mustMakeStamp(t, repo, rand, uuid.Nil)
	otherStamp := mustMakeStamp(t, repo, rand, uuid.Nil)
	user2 := mustMakeUser(t, repo, rand, false)
	user3 := mustMakeUser(t, repo, rand, false)

	t.Run("Nil id", func(t *testing.T) {
		t.Parallel()
		assert.EqualError(t, repo.RemoveStampsFromMessage(context.TODO(), message.ID, stamp.ID, nil), repository.ErrNilID.Error())
		assert.EqualError(t, repo.RemoveStampsFromMessage(context.TODO(), message.ID, stamp.ID, []uuid.UUID{uuid.Nil}), repository.ErrNilID.Error())
		assert.EqualError(t, repo.RemoveStampsFromMessage(context.TODO(), message.ID, uuid.Nil, []uuid.UUID{user.GetID()}), repository.ErrNilID.Error())
		assert.EqualError(t, repo.RemoveStampsFromMessage(context.TODO(), uuid.Nil, stamp.ID, []uuid.UUID{user.GetID()}), repository.ErrNilID.Error())
	})

	t.Run("Success", func(t *testing.T) {
		t.Parallel()
		mustAddMessageStamp(t, repo, message.ID, stamp.ID, user.GetID())
		mustAddMessageStamp(t, repo, message.ID, stamp.ID, user2.GetID())
		mustAddMessageStamp(t, repo, message.ID, stamp.ID, user3.GetID())
		mustAddMessageStamp(t, repo, message.ID, otherStamp.ID, user2.GetID())

		if assert.NoError(t, repo.RemoveStampsFromMessage(context.TODO(), message.ID, stamp.ID, []uuid.UUID{user.GetID(), user2.GetID()})) {
			assert.Equal(t, 0, count(t, getDB(repo).Model(&model.MessageStamp{}).
				Where("message_id = ? AND stamp_id = ? AND user_id IN (?)", message.ID, stamp.ID, []uuid.UUID{user.GetID(), user2.GetID()})))
			assert.Equal(t, 1, count(t, getDB(repo).Model(&model.MessageStamp{}).
				Where(&model.MessageStamp{MessageID: message.ID, StampID: stamp.ID, UserID: user3.GetID()})))
			assert.Equal(t, 1, count(t, getDB(repo).Model(&model.MessageStamp{}).
				Where(&model.MessageStamp{MessageID: message.ID, StampID: otherStamp.ID, UserID: user2.GetID()})))
		}
	})
}
