package gorm

import (
	"bytes"
	"context"
	"database/sql"
	"log"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"github.com/golang/mock/gomock"
	"github.com/leandro-lugaresi/hub"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/traPtitech/traQ/event"
	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/repository"
	"github.com/traPtitech/traQ/service/channel/mock_channel"
	"github.com/traPtitech/traQ/service/message"
	messageutil "github.com/traPtitech/traQ/utils/message"
	"github.com/traPtitech/traQ/utils/optional"
	"github.com/traPtitech/traQ/utils/set"
)

func TestMessageService_ThreadParentNotification(t *testing.T) {
	t.Parallel()

	ctx := context.Background()

	setupThread := func(t *testing.T) (*Repository, model.UserInfo, *model.Thread, *model.Message) {
		t.Helper()

		// 並列テストで発行されるイベントと混ざらないようにHubを分離する。
		repo := *repositories[common]
		repo.hub = hub.New()
		t.Cleanup(repo.hub.Close)

		parent := mustMakeChannel(t, &repo, rand)
		user := mustMakeUser(t, &repo, rand, false)
		message := mustMakeMessage(t, &repo, user.GetID(), parent.ID)
		thread, err := createThreadInTx(ctx, &repo, model.Channel{
			Name: "notification", ParentID: parent.ID, CreatorID: user.GetID(), UpdaterID: user.GetID(),
		}, model.Thread{MessageID: message.ID})
		require.NoError(t, err)

		return &repo, user, thread, message
	}

	nextEvent := func(t *testing.T, receiver <-chan hub.Message) hub.Message {
		t.Helper()

		select {
		case ev := <-receiver:
			return ev
		case <-time.After(3 * time.Second):
			t.Fatal("message event was not published")
			return hub.Message{}
		}
	}

	t.Run("Only the first post includes the parent message", func(t *testing.T) {
		t.Parallel()

		repo, user, thread, parent := setupThread(t)
		mm := newMessageService(t, repo, repo.hub)
		sub := repo.hub.Subscribe(2, event.MessageCreated)

		_, err := mm.Create(ctx, thread.ChannelID, user.GetID(), "first")
		require.NoError(t, err)

		ev := nextEvent(t, sub.Receiver)
		assert.Equal(t, parent.ID, ev.Fields["thread_parent_message_id"])
		assert.Empty(t, ev.Fields["parse_result"].(*messageutil.ParseResult).Citation)

		_, err = mm.Create(ctx, thread.ChannelID, user.GetID(), "second")
		require.NoError(t, err)

		assert.Equal(t, uuid.Nil, nextEvent(t, sub.Receiver).Fields["thread_parent_message_id"])
	})

	t.Run("Reposting after deleting all posts notifies the parent again", func(t *testing.T) {
		t.Parallel()

		repo, user, thread, parent := setupThread(t)
		mm := newMessageService(t, repo, repo.hub)

		first, err := mm.Create(ctx, thread.ChannelID, user.GetID(), "first")
		require.NoError(t, err)
		require.NoError(t, mm.Delete(ctx, first.GetID()))

		sub := repo.hub.Subscribe(1, event.MessageCreated)

		_, err = mm.Create(ctx, thread.ChannelID, user.GetID(), "second")
		require.NoError(t, err)

		assert.Equal(t, parent.ID, nextEvent(t, sub.Receiver).Fields["thread_parent_message_id"])
	})

	t.Run("Deleting the first post while another remains does not notify again", func(t *testing.T) {
		t.Parallel()

		repo, user, thread, _ := setupThread(t)
		mm := newMessageService(t, repo, repo.hub)

		first, err := mm.Create(ctx, thread.ChannelID, user.GetID(), "first")
		require.NoError(t, err)
		_, err = mm.Create(ctx, thread.ChannelID, user.GetID(), "second")
		require.NoError(t, err)
		require.NoError(t, mm.Delete(ctx, first.GetID()))

		sub := repo.hub.Subscribe(1, event.MessageCreated)

		_, err = mm.Create(ctx, thread.ChannelID, user.GetID(), "third")
		require.NoError(t, err)

		assert.Equal(t, uuid.Nil, nextEvent(t, sub.Receiver).Fields["thread_parent_message_id"])
	})

	t.Run("Concurrent posts notify the parent only once", func(t *testing.T) {
		t.Parallel()

		repo, user, thread, parent := setupThread(t)
		mm := newMessageService(t, repo, repo.hub)
		sub := repo.hub.Subscribe(2, event.MessageCreated)

		start := make(chan struct{})
		results := make(chan error, 2)
		for range 2 {
			go func() {
				<-start
				_, err := mm.Create(ctx, thread.ChannelID, user.GetID(), "reply")
				results <- err
			}()
		}

		close(start)
		for range 2 {
			require.NoError(t, <-results)
		}

		ids := []uuid.UUID{
			nextEvent(t, sub.Receiver).Fields["thread_parent_message_id"].(uuid.UUID),
			nextEvent(t, sub.Receiver).Fields["thread_parent_message_id"].(uuid.UUID),
		}
		assert.ElementsMatch(t, []uuid.UUID{parent.ID, uuid.Nil}, ids)
	})

	checkPostWithoutThreadLock := func(t *testing.T, repo *Repository, userID, channelID uuid.UUID) {
		t.Helper()

		var queries bytes.Buffer
		repo.db = repo.db.Session(&gorm.Session{Logger: logger.New(log.New(&queries, "", 0), logger.Config{LogLevel: logger.Info})})
		sub := repo.hub.Subscribe(1, event.MessageCreated)

		_, err := newMessageService(t, repo, repo.hub).Create(ctx, channelID, userID, "message")
		require.NoError(t, err)

		assert.Equal(t, uuid.Nil, nextEvent(t, sub.Receiver).Fields["thread_parent_message_id"])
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
		dm, err := createChannelInTx(ctx, repo, model.Channel{Name: user.GetID().String()}, set.UUID{user.GetID(): struct{}{}}, model.ChannelTypeDM)
		require.NoError(t, err)

		checkPostWithoutThreadLock(t, repo, user.GetID(), dm.ID)
	})
}

func newMessageService(t *testing.T, repo repository.Repository, h *hub.Hub) message.Manager {
	t.Helper()
	cm := mock_channel.NewMockManager(gomock.NewController(t))
	cm.EXPECT().IsArchivedChannel(gomock.Any(), gomock.Any()).Return(false, nil).AnyTimes()
	mm, err := message.NewMessageManager(repo, cm, zap.NewNop(), NewTransactionManager(getDB(repo)), h, message.NewCache(repo))
	require.NoError(t, err)
	return mm
}

func TestMessageService_WritesAfterCommit(t *testing.T) {
	t.Parallel()
	repo, _, _, user, ch := setupWithUserAndChannel(t, common3, false)
	tx := NewTransactionManager(getDB(repo))
	h := hub.New()
	defer h.Close()
	events := h.Subscribe(10, event.MessageCreated, event.MessageCited, event.MessageUpdated, event.MessageDeleted).Receiver
	mm := newMessageService(t, repo, h)
	msg := mustMakeMessage(t, repo, user.GetID(), ch.ID)
	mustMakeMessageUnread(t, repo, user.GetID(), msg.ID)
	cached, err := mm.Get(t.Context(), msg.ID)
	require.NoError(t, err)
	content := `!{"raw":"","type":"message","id":"` + msg.ID.String() + `"}`
	var reply message.Message
	write := func(ctx context.Context) error {
		var err error
		reply, err = mm.Create(ctx, ch.ID, user.GetID(), content)
		require.NoError(t, err)
		require.NoError(t, mm.Edit(ctx, msg.ID, "edited"))
		edited, err := mm.Get(ctx, msg.ID)
		require.NoError(t, err)
		require.Equal(t, "edited", edited.GetText())
		require.NoError(t, mm.Delete(ctx, msg.ID))
		timeline, err := mm.GetTimeline(ctx, message.TimelineQuery{Channel: ch.ID})
		require.NoError(t, err)
		require.Len(t, timeline.Records(), 1)
		require.Equal(t, reply.GetID(), timeline.Records()[0].GetID())
		require.Empty(t, events)
		outside, err := mm.Get(t.Context(), msg.ID)
		require.NoError(t, err)
		require.Same(t, cached, outside)
		return nil
	}
	err = tx.WithinTransaction(t.Context(), func(ctx context.Context) error {
		require.NoError(t, write(ctx))
		return assert.AnError
	})
	require.ErrorIs(t, err, assert.AnError)
	require.Empty(t, events)
	_, err = mm.Get(t.Context(), reply.GetID())
	require.ErrorIs(t, err, message.ErrNotFound)
	got, err := mm.Get(t.Context(), msg.ID)
	require.NoError(t, err)
	require.Same(t, cached, got)

	require.NoError(t, tx.WithinTransaction(t.Context(), write))
	require.Len(t, events, 4)
	created := event.MustPayload[event.MessageCreatedPayload]((<-events).Fields)
	require.Equal(t, reply.GetID(), created.MessageID)
	require.Equal(t, []uuid.UUID{msg.ID}, created.ParseResult.Citation)
	cited := event.MustPayload[event.MessageCitedPayload]((<-events).Fields)
	require.Equal(t, created.MessageID, cited.MessageID)
	require.Equal(t, created.ParseResult.Citation, cited.CitedIDs)
	updated := event.MustPayload[event.MessageUpdatedPayload]((<-events).Fields)
	require.Equal(t, msg.Text, updated.OldMessage.Text)
	require.Equal(t, "edited", updated.Message.Text)
	deleted := event.MustPayload[event.MessageDeletedPayload]((<-events).Fields)
	require.Equal(t, msg.ID, deleted.MessageID)
	require.Equal(t, "edited", deleted.Message.Text)
	require.Len(t, deleted.DeletedUnreads, 1)
	require.Equal(t, user.GetID(), deleted.DeletedUnreads[0].UserID)
	_, err = mm.Get(t.Context(), msg.ID)
	require.ErrorIs(t, err, message.ErrNotFound)
}

func TestMessageService_ReadChannelUntil(t *testing.T) {
	t.Parallel()
	repo, assert, require, user, channel := setupWithUserAndChannel(t, common3, false)
	ctx := t.Context()
	h := hub.New()
	t.Cleanup(h.Close)
	sub := h.Subscribe(4, event.ChannelRead)
	mm := newMessageService(t, repo, h)

	createdAt := time.Date(2026, 1, 1, 0, 0, 0, 123456000, time.UTC)
	add := func(id byte, at time.Time, noticeable bool) uuid.UUID {
		t.Helper()
		messageID := channel.ID
		messageID[15] = id
		msg := model.Message{ID: messageID, UserID: user.GetID(), ChannelID: channel.ID, CreatedAt: at}
		require.NoError(getDB(repo).Create(&msg).Error)
		require.NoError(mm.SetMessageUnreads(ctx, map[uuid.UUID]bool{user.GetID(): noticeable}, msg.ID))
		return msg.ID
	}

	older := add(4, createdAt.Add(-time.Microsecond), false)
	boundary := add(2, createdAt, true)
	next := add(3, createdAt, false)
	add(1, createdAt.Add(time.Microsecond), false)

	query := message.ReadChannelQuery{UserID: user.GetID(), ChannelID: channel.ID, Until: optional.From(boundary)}
	require.NoError(mm.ReadChannel(ctx, query))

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

	require.NoError(mm.ReadChannel(ctx, query))
	query.Until = optional.From(older)
	require.NoError(mm.ReadChannel(ctx, query))

	select {
	case ev := <-sub.Receiver:
		t.Fatalf("unexpected event: %v", ev)
	default:
	}

	remaining, err := mm.GetUserUnreadChannels(ctx, user.GetID())
	require.NoError(err)
	require.Len(remaining, 1)
	assert.Equal(2, remaining[0].Count)
	assert.Equal(next, remaining[0].OldestMessageID)
	assert.False(remaining[0].Noticeable)
}

func TestMessageService_UnreadsAfterCommit(t *testing.T) {
	t.Parallel()
	repo, _, _, user, ch := setupWithUserAndChannel(t, common3, false)
	tx := NewTransactionManager(getDB(repo))
	h := hub.New()
	defer h.Close()
	events := h.Subscribe(6, event.MessageUnread, event.ChannelRead).Receiver
	mm := newMessageService(t, repo, h)
	msg := mustMakeMessage(t, repo, user.GetID(), ch.ID)
	write := func(ctx context.Context) error {
		require.NoError(t, mm.SetMessageUnreads(ctx, map[uuid.UUID]bool{user.GetID(): true}, msg.ID))
		require.NoError(t, mm.SetMessageUnreads(ctx, map[uuid.UUID]bool{user.GetID(): false}, msg.ID))
		unreads, err := mm.GetUserUnreadChannels(ctx, user.GetID())
		require.NoError(t, err)
		require.Len(t, unreads, 1)
		require.False(t, unreads[0].Noticeable)
		require.NoError(t, mm.ReadChannel(ctx, message.ReadChannelQuery{UserID: user.GetID(), ChannelID: ch.ID}))
		require.Empty(t, events)
		return nil
	}
	err := tx.WithinTransaction(t.Context(), func(ctx context.Context) error {
		return mm.SetMessageUnreads(ctx, map[uuid.UUID]bool{user.GetID(): true}, msg.ID)
	})
	require.ErrorContains(t, err, "isolation")
	isolation := repository.WithIsolation(sql.LevelReadCommitted)
	err = tx.WithinTransaction(t.Context(), func(ctx context.Context) error {
		require.NoError(t, write(ctx))
		return assert.AnError
	}, isolation)
	require.ErrorIs(t, err, assert.AnError)
	require.Empty(t, events)
	require.NoError(t, tx.WithinTransaction(t.Context(), write, isolation))
	require.Len(t, events, 2)
	require.Equal(t, event.MessageUnreadPayload{MessageID: msg.ID, UserID: user.GetID(), Noticeable: true}, event.MustPayload[event.MessageUnreadPayload]((<-events).Fields))
	require.Equal(t, event.ChannelReadPayload{UserID: user.GetID(), ChannelID: ch.ID, ReadMessagesNum: 1}, event.MustPayload[event.ChannelReadPayload]((<-events).Fields))
}

func TestMessageService_StampsAfterCommit(t *testing.T) {
	t.Parallel()
	repo, _, _, user, ch := setupWithUserAndChannel(t, common3, false)
	tx := NewTransactionManager(getDB(repo))
	h := hub.New()
	defer h.Close()
	events := h.Subscribe(6, event.MessageStamped, event.MessageUnstamped).Receiver
	mm := newMessageService(t, repo, h)
	msg := mustMakeMessage(t, repo, user.GetID(), ch.ID)
	stamp := mustMakeStamp(t, repo, rand, uuid.Nil)
	mustAddMessageStamp(t, repo, msg.ID, stamp.ID, user.GetID())
	cached, err := mm.Get(t.Context(), msg.ID)
	require.NoError(t, err)
	require.Len(t, cached.GetStamps(), 1)
	write := func(ctx context.Context) error {
		added, err := mm.AddStamps(ctx, msg.ID, stamp.ID, user.GetID(), 3)
		require.NoError(t, err)
		require.Equal(t, 4, added.Count)
		*added = model.MessageStamp{}
		for range 2 {
			require.NoError(t, mm.RemoveStamps(ctx, msg.ID, stamp.ID, user.GetID(), nil))
		}
		got, err := mm.Get(ctx, msg.ID)
		require.NoError(t, err)
		require.Empty(t, got.GetStamps())
		require.Empty(t, events)
		outside, err := mm.Get(t.Context(), msg.ID)
		require.NoError(t, err)
		require.Same(t, cached, outside)
		return nil
	}
	err = tx.WithinTransaction(t.Context(), func(ctx context.Context) error {
		require.NoError(t, write(ctx))
		return assert.AnError
	})
	require.ErrorIs(t, err, assert.AnError)
	require.Empty(t, events)
	got, err := mm.Get(t.Context(), msg.ID)
	require.NoError(t, err)
	require.Same(t, cached, got)
	require.NoError(t, tx.WithinTransaction(t.Context(), write))
	require.Len(t, events, 2)
	require.Equal(t, event.MessageStampedPayload{
		MessageID: msg.ID, StampID: stamp.ID, UserID: user.GetID(), Count: 4, CreatedAt: cached.GetStamps()[0].CreatedAt,
	}, event.MustPayload[event.MessageStampedPayload]((<-events).Fields))
	require.Equal(t, event.MessageUnstampedPayload{
		MessageID: msg.ID, StampID: stamp.ID, UserID: user.GetID(),
	}, event.MustPayload[event.MessageUnstampedPayload]((<-events).Fields))
	got, err = mm.Get(t.Context(), msg.ID)
	require.NoError(t, err)
	require.Empty(t, got.GetStamps())
}
