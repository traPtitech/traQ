package gorm

import (
	"bytes"
	"context"
	"log"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"github.com/leandro-lugaresi/hub"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/traPtitech/traQ/event"
	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/repository"
	channelservice "github.com/traPtitech/traQ/service/channel"
	"github.com/traPtitech/traQ/utils/optional"
)

func TestRepositoryImpl_CreateMessage(t *testing.T) {
	t.Parallel()
	repo, _, _, user, channel := setupWithUserAndChannel(t, common3, false)

	t.Run("failures 1", func(t *testing.T) {
		t.Parallel()

		_, err := writes(repo).CreateMessage(context.TODO(), user.GetID(), uuid.Nil, "a")
		assert.Error(t, err)
	})

	t.Run("failures 2", func(t *testing.T) {
		t.Parallel()

		_, err := writes(repo).CreateMessage(context.TODO(), uuid.Nil, channel.ID, "a")
		assert.Error(t, err)
	})

	t.Run("success 1", func(t *testing.T) {
		t.Parallel()
		assert := assert.New(t)

		m, err := writes(repo).CreateMessage(context.TODO(), user.GetID(), channel.ID, "test")
		if assert.NoError(err) {
			assert.NotZero(m.ID)
			assert.Equal(user.GetID(), m.UserID)
			assert.Equal(channel.ID, m.ChannelID)
			assert.Equal("test", m.Text)
			assert.NotZero(m.CreatedAt)
			assert.NotZero(m.UpdatedAt)
			assert.False(m.DeletedAt.Valid)
		}

		m, err = writes(repo).CreateMessage(context.TODO(), user.GetID(), channel.ID, "")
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

		m, err := writes(repo).CreateMessage(context.TODO(), user.GetID(), channel.ID, "")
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

	assert.EqualError(writes(repo).UpdateMessage(context.TODO(), uuid.Must(uuid.NewV4()), "new message"), repository.ErrNotFound.Error())
	assert.EqualError(writes(repo).UpdateMessage(context.TODO(), uuid.Must(uuid.NewV7()), "new message"), repository.ErrNotFound.Error())
	assert.EqualError(writes(repo).UpdateMessage(context.TODO(), uuid.Nil, "new message"), repository.ErrNilID.Error())
	assert.NoError(writes(repo).UpdateMessage(context.TODO(), m.ID, "new message"))

	m, err := repo.GetMessageByID(context.TODO(), m.ID)
	if assert.NoError(err) {
		assert.Equal("new message", m.Text)
		assert.Equal(1, count(t, getDB(repo).Model(&model.ArchivedMessage{}).Where(&model.ArchivedMessage{MessageID: m.ID, Text: originalText})))
	}
}

func TestRepositoryImpl_ThreadParentMessageUpdated(t *testing.T) {
	t.Parallel()
	base, _, _, user, parent := setupWithUserAndChannel(t, common3, false)
	repo := withEvents(t, base)

	m := mustMakeMessage(t, repo, user.GetID(), parent.ID)
	sub := repo.hub.Subscribe(2, event.MessageUpdated)
	th, err := channelsForTest(t, repo).CreateThreadChannel(t.Context(), "thread", m.ID, user.GetID())
	require.NoError(t, err)
	checkUpdate := func(text string) {
		t.Helper()
		select {
		case ev := <-sub.Receiver:
			updated := event.MustPayload[event.MessageUpdatedPayload](ev.Fields).Message
			assert.Equal(t, m.ID, updated.ID)
			assert.Equal(t, text, updated.Text)
			require.NotNil(t, updated.Thread)
			assert.Equal(t, th.ChannelID, updated.Thread.ChannelID)
		default:
			t.Fatal("message update was not published")
		}
	}
	checkUpdate(m.Text)
	require.NoError(t, messagesForTest(t, repo).Edit(t.Context(), m.ID, "edited"))
	checkUpdate("edited")
}

func TestRepositoryImpl_UpdateMessageConcurrently(t *testing.T) {
	t.Parallel()
	repo, assert, require, user, channel := setupWithUserAndChannel(t, common3, false)
	m := mustMakeMessage(t, repo, user.GetID(), channel.ID)

	edits := []string{"first", "second", "third"}
	runConcurrently(len(edits), func(i int) {
		assert.NoError(writes(repo).UpdateMessage(t.Context(), m.ID, edits[i]))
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

	assert.EqualError(writes(repo).DeleteMessage(context.TODO(), uuid.Nil), repository.ErrNilID.Error())

	if assert.NoError(writes(repo).DeleteMessage(context.TODO(), m.ID)) {
		_, err := repo.GetMessageByID(context.TODO(), m.ID)
		assert.EqualError(err, repository.ErrNotFound.Error())
	}
	assert.EqualError(writes(repo).DeleteMessage(context.TODO(), m.ID), repository.ErrNotFound.Error())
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
		assert.NoError(writes(repo).DeleteMessage(t.Context(), ids[i]))
	})

	var latest model.ChannelLatestMessage
	require.NoError(getDB(repo).First(&latest, "channel_id = ?", channel.ID).Error)
	assert.Equal(remaining.ID, latest.MessageID)

	require.NoError(writes(repo).DeleteMessage(t.Context(), remaining.ID))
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

	_, _, err := writes(repo).ChangeChannelSubscription(context.TODO(), ch1.ID, repository.ChangeChannelSubscriptionArgs{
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
	t.Run("thread subscriptions", func(t *testing.T) {
		t.Parallel()

		repo, _, require := setup(t, common)
		ctx := context.Background()
		user := mustMakeUser(t, repo, rand, false)
		id := user.GetID()
		parent := mustMakeChannel(t, repo, rand)
		require.NoError(channelsForTest(t, repo).SetThreadSubscriptionDefault(ctx, id, parent.ID, 1))

		createReply := func(t *testing.T, name string, level model.ChannelSubscribeLevel) *model.Message {
			t.Helper()

			root := mustMakeMessage(t, repo, id, parent.ID)
			thread, err := writes(repo).CreateThread(ctx, model.Channel{
				Name: name, ParentID: parent.ID,
				CreatorID: id, UpdaterID: id,
			}, model.Thread{MessageID: root.ID})
			require.NoError(err)
			require.NoError(channelsForTest(t, repo).SetThreadSubscription(ctx, id, thread.ChannelID, level))

			return mustMakeMessage(t, repo, id, thread.ChannelID)
		}

		inherited := createReply(t, "inherited", -1)
		excluded := createReply(t, "excluded", 0)

		checkMessages := func(t *testing.T, messages []*model.Message, all bool) {
			t.Helper()

			ids := make([]uuid.UUID, len(messages))
			for i, message := range messages {
				ids[i] = message.ID
			}

			assert.Contains(t, ids, inherited.ID)
			if all {
				assert.Contains(t, ids, excluded.ID)
			} else {
				assert.NotContains(t, ids, excluded.ID)
			}
		}

		t.Run("GetMessages subscribed", func(t *testing.T) {
			t.Parallel()
			_, require := assertAndRequire(t)

			messages, _, err := repo.GetMessages(ctx, repository.MessagesQuery{
				User: id, ChannelsSubscribedByUser: id, ExcludeDMs: true, DisablePreload: true,
			})
			require.NoError(err)

			checkMessages(t, messages, false)
		})

		t.Run("GetMessages all", func(t *testing.T) {
			t.Parallel()
			_, require := assertAndRequire(t)

			messages, _, err := repo.GetMessages(ctx, repository.MessagesQuery{
				User: id, ExcludeDMs: true, DisablePreload: true,
			})
			require.NoError(err)

			checkMessages(t, messages, true)
		})
	})
}

func TestRepositoryImpl_SetMessageUnreads(t *testing.T) {
	t.Parallel()
	repo, assert, _, user1, channel := setupWithUserAndChannel(t, common3, false)
	user2 := mustMakeUser(t, repo, rand, false)
	user3 := mustMakeUser(t, repo, rand, false)

	m := mustMakeMessage(t, repo, user1.GetID(), channel.ID)

	assert.NoError(messagesForTest(t, repo).SetMessageUnreads(context.TODO(), nil, m.ID))
	assert.Error(messagesForTest(t, repo).SetMessageUnreads(context.TODO(), map[uuid.UUID]bool{uuid.Nil: true}, uuid.Nil))
	if assert.NoError(messagesForTest(t, repo).SetMessageUnreads(context.TODO(), map[uuid.UUID]bool{user1.GetID(): true, user2.GetID(): false}, m.ID)) {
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
	if assert.NoError(messagesForTest(t, repo).SetMessageUnreads(context.TODO(), map[uuid.UUID]bool{user1.GetID(): false, user2.GetID(): true, user3.GetID(): false}, m.ID)) {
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
		assert.NoError(messagesForTest(t, repo).SetMessageUnreads(t.Context(), map[uuid.UUID]bool{user.GetID(): true}, ids[i]))
	})

	require.NoError(messagesForTest(t, repo).SetMessageUnreads(t.Context(), map[uuid.UUID]bool{user.GetID(): false}, first.ID))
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
	repo, _, _, user, channel := setupWithUserAndChannel(t, common3, false)

	subchannel, err := writes(repo).CreateChannel(context.TODO(), model.Channel{
		Name:      channel.Name + "-child",
		ParentID:  channel.ID,
		IsVisible: true,
	})
	require.NoError(t, err)
	otherUser := mustMakeUser(t, repo, rand, false)
	dm, err := channelsForTest(t, repo).GetDMChannel(t.Context(), user.GetID(), otherUser.GetID())
	require.NoError(t, err)
	for _, ch := range []*model.Channel{subchannel, dm} {
		m := mustMakeMessage(t, repo, otherUser.GetID(), ch.ID)
		mustMakeMessageUnread(t, repo, user.GetID(), m.ID)
	}

	messages := make([]*model.Message, 10)
	for i := range 10 {
		m := mustMakeMessage(t, repo, user.GetID(), channel.ID)
		mustMakeMessageUnread(t, repo, user.GetID(), m.ID)
		messages[i] = m
	}

	t.Run("nil id", func(t *testing.T) {
		t.Parallel()

		unreads, err := repo.GetUserUnreadChannels(context.TODO(), uuid.Nil)
		require.NoError(t, err)
		assert.Empty(t, unreads)
	})

	t.Run("success", func(t *testing.T) {
		t.Parallel()

		unreads, err := repo.GetUserUnreadChannels(context.TODO(), user.GetID())
		require.NoError(t, err)
		require.Len(t, unreads, 3)
		byID := make(map[uuid.UUID]*model.UserUnreadChannel, len(unreads))
		for _, unread := range unreads {
			byID[unread.ChannelID] = unread
		}

		rootUnread := byID[channel.ID]
		require.NotNil(t, rootUnread)
		assert.Equal(t, channel.Name, rootUnread.Name)
		assert.Equal(t, uuid.Nil, rootUnread.ParentID)
		assert.Equal(t, 10, rootUnread.Count)
		assert.True(t, messages[0].CreatedAt.Equal(rootUnread.Since))
		assert.True(t, messages[9].CreatedAt.Equal(rootUnread.UpdatedAt))
		assert.Equal(t, messages[0].ID, rootUnread.OldestMessageID)
		assert.Equal(t, messages[9].ID, rootUnread.LatestMessageID)

		subchannelUnread := byID[subchannel.ID]
		require.NotNil(t, subchannelUnread)
		assert.Equal(t, subchannel.Name, subchannelUnread.Name)
		assert.Equal(t, channel.ID, subchannelUnread.ParentID)

		dmUnread := byID[dm.ID]
		require.NotNil(t, dmUnread)
		assert.Equal(t, dm.Name, dmUnread.Name)
		assert.Equal(t, uuid.Must(uuid.FromString(model.DirectMessageChannelRootID)), dmUnread.ParentID)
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
	assert.ErrorIs(writes(repo).ReadChannel(ctx, repository.ReadChannelQuery{ChannelID: channel.ID}), repository.ErrNilID)
	assert.ErrorIs(writes(repo).ReadChannel(ctx, repository.ReadChannelQuery{UserID: user.GetID()}), repository.ErrNilID)

	invalid := query
	invalid.Until = optional.From(uuid.Nil)
	assert.ErrorIs(writes(repo).ReadChannel(ctx, invalid), repository.ErrNilID)
	invalid.Until = optional.From(excluded.ID)
	assert.ErrorIs(writes(repo).ReadChannel(ctx, invalid), repository.ErrNotFound)
	assert.Equal(2, count(t, getDB(repo).Model(model.Unread{}).Where(&model.Unread{UserID: user.GetID()})))

	require.NoError(writes(repo).ReadChannel(ctx, query))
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
	r := &eventRepo{Repository: repo.(*Repository), hub: h}
	cm := channelsForTest(t, r)

	createdAt := time.Date(2026, 1, 1, 0, 0, 0, 123456000, time.UTC)
	add := func(id byte, at time.Time, noticeable bool) uuid.UUID {
		t.Helper()
		messageID := channel.ID
		messageID[15] = id
		msg := model.Message{ID: messageID, UserID: user.GetID(), ChannelID: channel.ID, CreatedAt: at}
		require.NoError(r.db.Create(&msg).Error)
		require.NoError(messagesForTest(t, repo).SetMessageUnreads(ctx, map[uuid.UUID]bool{user.GetID(): noticeable}, msg.ID))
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
	require.NoError(cm.ReadChannel(ctx, channelservice.ReadChannelQuery(query)))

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

	require.NoError(cm.ReadChannel(ctx, channelservice.ReadChannelQuery(query)))
	query.Until = optional.From(older)
	require.NoError(cm.ReadChannel(ctx, channelservice.ReadChannelQuery(query)))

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
	t.Run("thread subscriptions", func(t *testing.T) {
		t.Parallel()

		repo, _, require := setup(t, common)
		ctx := context.Background()
		user := mustMakeUser(t, repo, rand, false)
		id := user.GetID()
		parent := mustMakeChannel(t, repo, rand)
		require.NoError(channelsForTest(t, repo).SetThreadSubscriptionDefault(ctx, id, parent.ID, 1))

		createReply := func(t *testing.T, name string, level model.ChannelSubscribeLevel) *model.Message {
			t.Helper()

			root := mustMakeMessage(t, repo, id, parent.ID)
			thread, err := writes(repo).CreateThread(ctx, model.Channel{
				Name: name, ParentID: parent.ID,
				CreatorID: id, UpdaterID: id,
			}, model.Thread{MessageID: root.ID})
			require.NoError(err)
			require.NoError(channelsForTest(t, repo).SetThreadSubscription(ctx, id, thread.ChannelID, level))

			return mustMakeMessage(t, repo, id, thread.ChannelID)
		}

		inherited := createReply(t, "inherited", -1)
		excluded := createReply(t, "excluded", 0)

		checkMessages := func(t *testing.T, messages []*model.Message, all bool) {
			t.Helper()

			ids := make([]uuid.UUID, len(messages))
			for i, message := range messages {
				ids[i] = message.ID
			}

			assert.Contains(t, ids, inherited.ID)
			if all {
				assert.Contains(t, ids, excluded.ID)
			} else {
				assert.NotContains(t, ids, excluded.ID)
			}
		}

		t.Run("GetChannelLatestMessages subscribed", func(t *testing.T) {
			t.Parallel()
			_, require := assertAndRequire(t)

			messages, err := repo.GetChannelLatestMessages(ctx, repository.ChannelLatestMessagesQuery{
				SubscribedByUser: optional.From(id),
			})
			require.NoError(err)

			checkMessages(t, messages, false)
		})

		t.Run("GetChannelLatestMessages all", func(t *testing.T) {
			t.Parallel()
			_, require := assertAndRequire(t)

			messages, err := repo.GetChannelLatestMessages(ctx, repository.ChannelLatestMessagesQuery{})
			require.NoError(err)

			checkMessages(t, messages, true)
		})
	})
}

func TestRepositoryImpl_AddStampToMessage(t *testing.T) {
	t.Parallel()
	repo, _, _, user, channel := setupWithUserAndChannel(t, common3, false)

	message := mustMakeMessage(t, repo, user.GetID(), channel.ID)
	stamp := mustMakeStamp(t, repo, rand, uuid.Nil)

	t.Run("Nil id", func(t *testing.T) {
		t.Parallel()

		_, err := writes(repo).AddStampToMessage(context.TODO(), uuid.Nil, uuid.Nil, uuid.Nil, 1)
		assert.EqualError(t, err, repository.ErrNilID.Error())
	})

	t.Run("Success", func(t *testing.T) {
		t.Parallel()
		assert := assert.New(t)
		{
			ms, err := writes(repo).AddStampToMessage(context.TODO(), message.ID, stamp.ID, user.GetID(), 1)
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
			ms, err := writes(repo).AddStampToMessage(context.TODO(), message.ID, stamp.ID, user.GetID(), 1)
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
			ms, err := writes(repo).AddStampToMessage(context.TODO(), message.ID, stamp.ID, user.GetID(), 3)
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
		assert.EqualError(t, writes(repo).RemoveStampsFromMessage(context.TODO(), message.ID, stamp.ID, nil), repository.ErrNilID.Error())
		assert.EqualError(t, writes(repo).RemoveStampsFromMessage(context.TODO(), message.ID, stamp.ID, []uuid.UUID{uuid.Nil}), repository.ErrNilID.Error())
		assert.EqualError(t, writes(repo).RemoveStampsFromMessage(context.TODO(), message.ID, uuid.Nil, []uuid.UUID{user.GetID()}), repository.ErrNilID.Error())
		assert.EqualError(t, writes(repo).RemoveStampsFromMessage(context.TODO(), uuid.Nil, stamp.ID, []uuid.UUID{user.GetID()}), repository.ErrNilID.Error())
	})

	t.Run("Success", func(t *testing.T) {
		t.Parallel()
		mustAddMessageStamp(t, repo, message.ID, stamp.ID, user.GetID())
		mustAddMessageStamp(t, repo, message.ID, stamp.ID, user2.GetID())
		mustAddMessageStamp(t, repo, message.ID, stamp.ID, user3.GetID())
		mustAddMessageStamp(t, repo, message.ID, otherStamp.ID, user2.GetID())

		if assert.NoError(t, writes(repo).RemoveStampsFromMessage(context.TODO(), message.ID, stamp.ID, []uuid.UUID{user.GetID(), user2.GetID()})) {
			assert.Equal(t, 0, count(t, getDB(repo).Model(&model.MessageStamp{}).
				Where("message_id = ? AND stamp_id = ? AND user_id IN (?)", message.ID, stamp.ID, []uuid.UUID{user.GetID(), user2.GetID()})))
			assert.Equal(t, 1, count(t, getDB(repo).Model(&model.MessageStamp{}).
				Where(&model.MessageStamp{MessageID: message.ID, StampID: stamp.ID, UserID: user3.GetID()})))
			assert.Equal(t, 1, count(t, getDB(repo).Model(&model.MessageStamp{}).
				Where(&model.MessageStamp{MessageID: message.ID, StampID: otherStamp.ID, UserID: user2.GetID()})))
		}
	})
}

func TestRepositoryImpl_CreateMessage_ThreadParentNotification(t *testing.T) {
	t.Parallel()

	ctx := context.Background()

	setupThread := func(t *testing.T) (*eventRepo, model.UserInfo, *model.Thread, *model.Message) {
		t.Helper()

		// 並列テストで発行されるイベントと混ざらないようにHubを分離する。
		repo := withEvents(t, repositories[common])

		parent := mustMakeChannel(t, repo, rand)
		user := mustMakeUser(t, repo, rand, false)
		message := mustMakeMessage(t, repo, user.GetID(), parent.ID)
		thread, err := writes(repo).CreateThread(ctx, model.Channel{
			Name: "notification", IsVisible: true, ParentID: parent.ID, CreatorID: user.GetID(), UpdaterID: user.GetID(),
		}, model.Thread{MessageID: message.ID})
		require.NoError(t, err)

		return repo, user, thread, message
	}

	nextEvent := func(t *testing.T, receiver <-chan hub.Message) event.MessageCreatedPayload {
		t.Helper()

		select {
		case ev := <-receiver:
			return event.MustPayload[event.MessageCreatedPayload](ev.Fields)
		case <-time.After(3 * time.Second):
			t.Fatal("message event was not published")
			return event.MessageCreatedPayload{}
		}
	}

	t.Run("Every post includes the thread but only the first notifies the parent", func(t *testing.T) {
		t.Parallel()

		repo, user, thread, parent := setupThread(t)
		sub := repo.hub.Subscribe(2, event.MessageCreated)

		for _, wantFirst := range []bool{true, false} {
			_, err := messagesForTest(t, repo).Create(ctx, thread.ChannelID, user.GetID(), "reply")
			require.NoError(t, err)

			p := nextEvent(t, sub.Receiver)
			require.NotNil(t, p.Thread)
			require.NotNil(t, p.Thread.Channel)
			assert.Equal(t, thread.ChannelID, p.Thread.Channel.ID)
			assert.Equal(t, parent.ID, p.Thread.MessageID)
			assert.Nil(t, p.Message.Thread)
			assert.Equal(t, wantFirst, p.IsFirstThreadMessage)
			assert.Empty(t, p.ParseResult.Citation)
		}
	})

	t.Run("Reposting after deleting all posts notifies the parent again", func(t *testing.T) {
		t.Parallel()

		repo, user, thread, parent := setupThread(t)

		first, err := messagesForTest(t, repo).Create(ctx, thread.ChannelID, user.GetID(), "first")
		require.NoError(t, err)
		require.NoError(t, writes(repo).DeleteMessage(ctx, first.ID))

		sub := repo.hub.Subscribe(1, event.MessageCreated)

		_, err = messagesForTest(t, repo).Create(ctx, thread.ChannelID, user.GetID(), "second")
		require.NoError(t, err)

		p := nextEvent(t, sub.Receiver)
		assert.True(t, p.IsFirstThreadMessage)
		require.NotNil(t, p.Thread)
		assert.Equal(t, parent.ID, p.Thread.MessageID)
	})

	t.Run("Deleting the first post while another remains does not notify again", func(t *testing.T) {
		t.Parallel()

		repo, user, thread, _ := setupThread(t)

		first, err := messagesForTest(t, repo).Create(ctx, thread.ChannelID, user.GetID(), "first")
		require.NoError(t, err)
		_, err = messagesForTest(t, repo).Create(ctx, thread.ChannelID, user.GetID(), "second")
		require.NoError(t, err)
		require.NoError(t, writes(repo).DeleteMessage(ctx, first.ID))

		sub := repo.hub.Subscribe(1, event.MessageCreated)

		_, err = messagesForTest(t, repo).Create(ctx, thread.ChannelID, user.GetID(), "third")
		require.NoError(t, err)

		assert.False(t, nextEvent(t, sub.Receiver).IsFirstThreadMessage)
	})

	t.Run("Concurrent posts notify the parent only once", func(t *testing.T) {
		t.Parallel()

		repo, user, thread, _ := setupThread(t)
		sub := repo.hub.Subscribe(2, event.MessageCreated)

		start := make(chan struct{})
		results := make(chan error, 2)
		for range 2 {
			go func() {
				<-start
				_, err := messagesForTest(t, repo).Create(ctx, thread.ChannelID, user.GetID(), "reply")
				results <- err
			}()
		}

		close(start)
		for range 2 {
			require.NoError(t, <-results)
		}

		a := nextEvent(t, sub.Receiver)
		b := nextEvent(t, sub.Receiver)
		assert.NotEqual(t, a.IsFirstThreadMessage, b.IsFirstThreadMessage)
	})

	checkPostWithoutThreadLock := func(t *testing.T, repo *eventRepo, userID, channelID uuid.UUID) {
		t.Helper()

		var queries bytes.Buffer
		repo.db = repo.db.Session(&gorm.Session{Logger: logger.New(log.New(&queries, "", 0), logger.Config{LogLevel: logger.Info})})
		sub := repo.hub.Subscribe(1, event.MessageCreated)

		_, err := messagesForTest(t, repo).Create(ctx, channelID, userID, "message")
		require.NoError(t, err)

		p := nextEvent(t, sub.Receiver)
		assert.Nil(t, p.Thread)
		assert.False(t, p.IsFirstThreadMessage)
		assert.NotContains(t, queries.String(), "FOR UPDATE")
		assert.NotContains(t, queries.String(), "FROM `threads`")
	}

	t.Run("Public channel posts do not lock threads", func(t *testing.T) {
		t.Parallel()

		repo, user, _, parent := setupThread(t)
		checkPostWithoutThreadLock(t, repo, user.GetID(), parent.ChannelID)
	})

	t.Run("DM posts do not lock threads", func(t *testing.T) {
		t.Parallel()

		repo, user, _, _ := setupThread(t)
		dm, err := channelsForTest(t, repo).GetDMChannel(ctx, user.GetID(), user.GetID())
		require.NoError(t, err)

		checkPostWithoutThreadLock(t, repo, user.GetID(), dm.ID)
	})
}
