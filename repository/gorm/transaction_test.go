package gorm

import (
	"context"
	"errors"
	"fmt"

	"testing"
	"time"

	"github.com/go-sql-driver/mysql"
	"github.com/gofrs/uuid"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/traPtitech/traQ/event"
	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/repository"
	"github.com/traPtitech/traQ/service/channel"
	"github.com/traPtitech/traQ/service/message"
	"github.com/traPtitech/traQ/utils/optional"
)

func isolatedEvents(t *testing.T) *eventRepo { return withEvents(t, repositories[common]) }

func TestTransactionScopeAndMessageCache(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	r, _, _, u, ch := setupWithUserAndChannel(t, common, false)
	tx := NewTxManager(getDB(r))
	_, err := r.CreateChannel(ctx, model.Channel{Name: "missing-tx"})
	require.ErrorIs(t, err, repository.ErrTxRequired)
	_, err = r.CreateMessage(ctx, u.GetID(), ch.ID, "missing-tx")
	require.ErrorIs(t, err, repository.ErrTxRequired)
	_, _, err = r.GetOrCreateDMChannel(ctx, u.GetID(), u.GetID())
	require.ErrorIs(t, err, repository.ErrTxRequired)
	msg := mustMakeMessage(t, r, u.GetID(), ch.ID)
	_, err = r.GetMessageForUpdate(ctx, msg.ID)
	require.ErrorIs(t, err, repository.ErrTxRequired)
	cached, err := r.GetMessageByID(ctx, msg.ID)
	require.NoError(t, err)
	abort := errors.New("abort")
	err = tx.WithinTransaction(ctx, func(inner context.Context) error {
		nested := tx.WithinTransaction(inner, func(context.Context) error {
			t.Fatal("nested transaction executed")
			return nil
		})
		require.ErrorIs(t, nested, repository.ErrNestedTx)
		_, err := r.UpdateMessage(inner, msg.ID, "uncommitted")
		require.NoError(t, err)
		dirty, err := r.GetMessageByID(inner, msg.ID)
		require.NoError(t, err)
		assert.Equal(t, "uncommitted", dirty.Text)
		outside, err := r.GetMessageByID(ctx, msg.ID)
		require.NoError(t, err)
		assert.Equal(t, cached.Text, outside.Text)
		return abort
	})
	require.ErrorIs(t, err, abort)
	fresh, err := r.GetMessageByID(ctx, msg.ID)
	require.NoError(t, err)
	assert.Equal(t, cached.Text, fresh.Text)
	require.NoError(t, writes(r).UpdateMessage(ctx, msg.ID, "committed"))
	fresh, err = r.GetMessageByID(ctx, msg.ID)
	require.NoError(t, err)
	assert.Equal(t, "committed", fresh.Text)
}

func TestThreadCommitInvalidatesParentAndCopiesRelations(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	r := isolatedEvents(t)
	u := mustMakeUser(t, r, rand, false).GetID()
	parent := mustMakeChannel(t, r, rand)
	msg := mustMakeMessage(t, r, u, parent.ID)
	stamp := mustMakeStamp(t, r, rand, u)
	mustAddMessageStamp(t, r, msg.ID, stamp.ID, u)
	mustMakePin(t, r, msg.ID, u)
	mm := messagesForTest(t, r)
	cm := channelsForTest(t, r)
	old, err := r.GetMessageByID(ctx, msg.ID)
	require.NoError(t, err)
	require.Nil(t, old.Thread)
	// Block publication of the second event while a subscriber to the first
	// reads the message and tree. This catches unlock/invalidation on return.
	sub := r.hub.Subscribe(0, event.ThreadCreated, event.MessageUpdated)
	var th *model.Thread
	done := make(chan error, 1)
	go func() {
		var err error
		th, err = cm.CreateThreadChannel(ctx, "discussion", msg.ID, u)
		done <- err
	}()
	var created event.ThreadCreatedPayload
	select {
	case ev := <-sub.Receiver:
		assert.Equal(t, event.ThreadCreated, ev.Name)
		created = event.MustPayload[event.ThreadCreatedPayload](ev.Fields)
	case err := <-done:
		t.Fatalf("no thread event: %v", err)
	case <-time.After(10 * time.Second):
		t.Fatal("thread creation blocked")
	}
	observed := make(chan error, 1)
	go func() {
		fresh, err := mm.Get(ctx, msg.ID)
		if err != nil {
			observed <- err
			return
		}
		if fresh.Thread == nil || fresh.Thread.ChannelID != created.ChannelID {
			observed <- errors.New("stale parent at ThreadCreated")
			return
		}
		ch, err := cm.GetChannel(ctx, parent.ID)
		if err == nil && (ch.VisibleThreadCount != 1 || ch.TotalThreadCount != 1) {
			err = errors.New("stale thread counts at ThreadCreated")
		}
		observed <- err
	}()
	select {
	case err := <-observed:
		assert.NoError(t, err)
	case <-time.After(5 * time.Second):
		t.Error("tree still locked during ThreadCreated")
	}
	var update event.MessageUpdatedPayload
	select {
	case ev := <-sub.Receiver:
		update = event.MustPayload[event.MessageUpdatedPayload](ev.Fields)
	case <-time.After(5 * time.Second):
		t.Fatal("missing MessageUpdated")
	}
	require.NoError(t, <-done)
	require.NotNil(t, th.Message.Thread)
	require.Equal(t, th.ChannelID, th.Message.Thread.ChannelID)
	require.Nil(t, update.OldMessage.Thread)
	require.NotNil(t, update.OldMessage.Pin)
	require.Len(t, update.OldMessage.Stamps, 1)
	require.Equal(t, created.ChannelID, update.Message.Thread.ChannelID)
	th.Channel.Name = "caller"
	th.Message.Thread.ChannelID = uuid.Nil
	th.Message.Pin.UserID = uuid.Nil
	th.Message.Stamps[0].Count = 999
	assert.Equal(t, "discussion", created.Thread.Channel.Name)
	assert.Equal(t, created.ChannelID, update.Message.Thread.ChannelID)
	assert.Equal(t, u, update.Message.Pin.UserID)
	assert.Equal(t, 1, update.Message.Stamps[0].Count)
	first, err := r.GetMessageByID(ctx, msg.ID)
	require.NoError(t, err)
	require.NotNil(t, first.Pin)
	require.Len(t, first.Stamps, 1)
	first.Text = "modified"
	first.Pin.UserID = uuid.Nil
	first.Thread.ChannelID = uuid.Nil
	first.Stamps[0].Count = 999
	again, err := r.GetMessageByID(ctx, msg.ID)
	require.NoError(t, err)
	assert.Equal(t, msg.Text, again.Text)
	assert.Equal(t, u, again.Pin.UserID)
	assert.Equal(t, created.ChannelID, again.Thread.ChannelID)
	assert.Equal(t, 1, again.Stamps[0].Count)
}

type interleavedDelete struct {
	repository.Repository
	beforeDelete func()
}

func (r interleavedDelete) DeleteMessage(ctx context.Context, id uuid.UUID) (*repository.DeletedMessage, error) {
	r.beforeDelete()
	return r.Repository.DeleteMessage(ctx, id)
}

func TestDeleteMessageSeesConcurrentCommit(t *testing.T) {
	t.Parallel()
	r := isolatedEvents(t)
	uid := mustMakeUser(t, r, rand, false).GetID()
	other := messagesForTest(t, r)

	// Commit a separate request after the usecase has read and checked the
	// target, but before DeleteMessage locks the channel's latest row.
	deleteWith := func(t *testing.T, id uuid.UUID, beforeDelete func()) {
		t.Helper()
		mm := message.NewUsecase(interleavedDelete{r, beforeDelete}, NewTxManager(r.db), zap.NewNop(), r.hub)
		sub := r.hub.Subscribe(2, event.MessageDeleted)
		defer r.hub.Unsubscribe(sub)
		require.NoError(t, mm.Delete(t.Context(), id))
		var deleted *model.Message
		for len(sub.Receiver) > 0 {
			p := event.MustPayload[event.MessageDeletedPayload]((<-sub.Receiver).Fields)
			if p.MessageID == id {
				deleted = p.Message
			}
		}
		require.NotNil(t, deleted)
		require.True(t, deleted.DeletedAt.Valid)
		var stored model.Message
		require.NoError(t, r.db.Unscoped().Take(&stored, "id = ?", id).Error)
		require.True(t, deleted.DeletedAt.Time.Equal(stored.DeletedAt.Time))
		_, err := r.GetMessageByID(t.Context(), id)
		require.ErrorIs(t, err, repository.ErrNotFound)
	}

	t.Run("new post remains latest", func(t *testing.T) {
		ch := mustMakeChannel(t, r, rand)
		target := mustMakeMessage(t, r, uid, ch.ID)
		var posted *model.Message
		deleteWith(t, target.ID, func() {
			var err error
			posted, err = other.Create(t.Context(), ch.ID, uid, "new post")
			require.NoError(t, err)
		})

		var latest model.ChannelLatestMessage
		require.NoError(t, r.db.First(&latest, "channel_id = ?", ch.ID).Error)
		assert.Equal(t, posted.ID, latest.MessageID)
	})

	t.Run("deleted predecessor stays deleted", func(t *testing.T) {
		ch := mustMakeChannel(t, r, rand)
		previous := mustMakeMessage(t, r, uid, ch.ID)
		target := mustMakeMessage(t, r, uid, ch.ID)
		deleteWith(t, target.ID, func() {
			require.NoError(t, other.Delete(t.Context(), previous.ID))
		})

		assert.Zero(t, count(t, r.db.Model(&model.ChannelLatestMessage{}).Where("channel_id = ?", ch.ID)))
	})
}

type failingDMPost struct {
	repository.Repository
	channelID uuid.UUID
}

func (r *failingDMPost) CreateMessage(ctx context.Context, uid, cid uuid.UUID, text string) (*repository.CreatedMessage, error) {
	r.channelID = cid
	if _, err := r.Repository.CreateMessage(ctx, uid, cid, text); err != nil {
		return nil, err
	}
	return nil, assert.AnError
}

func TestFirstDMPostRollback(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	r := isolatedEvents(t)
	from, to := mustMakeUser(t, r, rand, false).GetID(), mustMakeUser(t, r, rand, false).GetID()
	failed := &failingDMPost{Repository: r}
	mm := message.NewUsecase(failed, NewTxManager(r.db), zap.NewNop(), r.hub)
	sub := r.hub.Subscribe(4, event.ChannelCreated, event.MessageCreated)
	_, err := mm.CreateDM(ctx, from, to, "first")
	require.ErrorIs(t, err, assert.AnError)
	require.NotEqual(t, uuid.Nil, failed.channelID)
	require.Empty(t, sub.Receiver)
	_, err = r.GetDirectMessageChannel(ctx, from, to)
	require.ErrorIs(t, err, repository.ErrNotFound)
	_, err = r.GetChannel(ctx, failed.channelID)
	require.ErrorIs(t, err, repository.ErrNotFound)
	members, err := r.GetPrivateChannelMemberIDs(ctx, failed.channelID)
	require.NoError(t, err)
	require.Empty(t, members)

	msg, err := messagesForTest(t, r).CreateDM(ctx, from, to, "retry")
	require.NoError(t, err)
	ch, err := channelsForTest(t, r).GetDMChannel(ctx, to, from)
	require.NoError(t, err)
	require.Equal(t, msg.ChannelID, ch.ID)
	require.Len(t, sub.Receiver, 2)
	created := event.MustPayload[event.ChannelCreatedPayload]((<-sub.Receiver).Fields)
	assert.Equal(t, ch.ID, created.ChannelID)
	assert.True(t, created.Private)
	assert.Equal(t, event.MessageCreated, (<-sub.Receiver).Name)
}

// Establish a repeatable-read snapshot, then let another request win the pair
// on a separate connection. Only a new transaction can see the winning row.
type competingDM struct {
	repository.Repository
	winner   channel.Usecase
	attempts []*transaction
	winnerID uuid.UUID
}

func (r *competingDM) GetOrCreateDMChannel(ctx context.Context, a, b uuid.UUID) (*model.Channel, bool, error) {
	r.attempts = append(r.attempts, currentTx(ctx))
	if len(r.attempts) == 1 {
		if _, err := r.GetDirectMessageChannel(ctx, a, b); !errors.Is(err, repository.ErrNotFound) {
			return nil, false, err
		}
		ch, err := r.winner.GetDMChannel(context.Background(), b, a)
		if err != nil {
			return nil, false, err
		}
		r.winnerID = ch.ID
	}
	return r.Repository.GetOrCreateDMChannel(ctx, a, b)
}

func TestDMPairConflictRetriesInNewTransaction(t *testing.T) {
	t.Parallel()
	r := isolatedEvents(t)
	from, to := mustMakeUser(t, r, rand, false).GetID(), mustMakeUser(t, r, rand, false).GetID()
	competing := &competingDM{Repository: r, winner: channelsForTest(t, r)}
	mm := message.NewUsecase(competing, NewTxManager(r.db), zap.NewNop(), r.hub)
	sub := r.hub.Subscribe(4, event.ChannelCreated, event.MessageCreated)
	msg, err := mm.CreateDM(t.Context(), from, to, "first")
	require.NoError(t, err)
	require.Len(t, competing.attempts, 2)
	assert.NotSame(t, competing.attempts[0], competing.attempts[1])
	assert.Equal(t, competing.winnerID, msg.ChannelID)
	require.Len(t, sub.Receiver, 2)
	assert.Equal(t, event.ChannelCreated, (<-sub.Receiver).Name)
	assert.Equal(t, event.MessageCreated, (<-sub.Receiver).Name)
}

func TestChannelPatchRollsBackArchiveOnThreadNameConflict(t *testing.T) {
	t.Parallel()
	r := isolatedEvents(t)
	ctx := t.Context()
	uid := mustMakeUser(t, r, rand, false).GetID()
	parent := mustMakeChannel(t, r, rand)
	cm := channelsForTest(t, r)
	child, err := cm.CreatePublicChannel(ctx, "child", parent.ID, uid)
	require.NoError(t, err)
	msg := mustMakeMessage(t, r, uid, parent.ID)
	_, err = cm.CreateThreadChannel(ctx, "taken", msg.ID, uid)
	require.NoError(t, err)
	reply := mustMakeMessage(t, r, uid, child.ID)
	thread, err := cm.CreateThreadChannel(ctx, "child-thread", reply.ID, uid)
	require.NoError(t, err)
	sub := r.hub.Subscribe(4, event.ChannelUpdated, event.ThreadUpdated)
	// A thread is absent from the public tree, so this conflict is detected
	// by the database only after the archive statements have run.
	args := channel.UpdateChannelArgs{UpdaterID: uid, Name: optional.From("taken"), Visibility: optional.From(false)}
	require.ErrorIs(t, cm.UpdateChannel(ctx, child.ID, args), channel.ErrChannelNameConflicts)
	assert.Empty(t, sub.Receiver)
	for _, id := range []uuid.UUID{child.ID, thread.ChannelID} {
		ch, err := r.GetChannel(ctx, id)
		require.NoError(t, err)
		assert.True(t, ch.IsVisible)
	}
	cached, err := cm.GetChannel(ctx, child.ID)
	require.NoError(t, err)
	assert.True(t, cached.IsVisible)
	assert.EqualValues(t, 1, cached.VisibleThreadCount)
	args.Name = optional.From("renamed")
	require.NoError(t, cm.UpdateChannel(ctx, child.ID, args))
	require.Len(t, sub.Receiver, 2)
	cached, err = cm.GetChannel(ctx, child.ID)
	require.NoError(t, err)
	assert.False(t, cached.IsVisible)
	assert.Equal(t, "renamed", cached.Name)
	assert.EqualValues(t, 0, cached.VisibleThreadCount)
}

// Stop between locking the message and locking its channel. Both requests
// use real connections, so a premature consistent read fixes a stale RR view.
type afterMessageLock struct {
	repository.Repository
	locked chan struct{}
	resume chan struct{}
}

func (r afterMessageLock) GetMessageForUpdate(ctx context.Context, id uuid.UUID) (*model.Message, error) {
	m, err := r.Repository.GetMessageForUpdate(ctx, id)
	r.locked <- struct{}{}
	<-r.resume
	return m, err
}

func TestThreadInitialSubscriptionAfterConcurrentDefault(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	r := isolatedEvents(t)
	uid := mustMakeUser(t, r, rand, false).GetID()
	parent := mustMakeChannel(t, r, rand)
	msg := mustMakeMessage(t, r, uid, parent.ID)
	gate := afterMessageLock{r, make(chan struct{}), make(chan struct{})}
	cm, err := channel.NewUsecase(gate, NewTxManager(r.db), zap.NewNop(), r.hub)
	require.NoError(t, err)
	defer cm.Wait()
	var th *model.Thread
	done := make(chan error, 1)
	err = writes(r).run(ctx, func(txCtx context.Context) error {
		if _, err := r.SetThreadSubscriptionDefault(txCtx, uid, parent.ID, model.ChannelSubscribeLevelMarkAndNotify); err != nil {
			return err
		}
		go func() {
			var createErr error
			th, createErr = cm.CreateThreadChannel(ctx, "discussion", msg.ID, uid)
			done <- createErr
		}()
		select {
		case <-gate.locked:
			return nil // Commit the default before the parent channel lock.
		case err := <-done:
			t.Fatalf("creation returned before locking the parent message: %v", err)
			return err
		}
	})
	close(gate.resume)
	require.NoError(t, err)
	require.NoError(t, <-done)
	setting, err := r.GetThreadSubscription(ctx, uid, th.ChannelID)
	assert.ErrorIs(t, err, repository.ErrNotFound, "expected inheritance, got %+v", setting)
	users, err := r.GetThreadSubscribers(ctx, th.ChannelID)
	require.NoError(t, err)
	assert.Contains(t, users, uid)
}

func TestConcurrentPinsAtLimit(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	r := isolatedEvents(t)
	uid := mustMakeUser(t, r, rand, false).GetID()
	ch := mustMakeChannel(t, r, rand)
	for range message.PinLimit - 1 {
		mustMakePin(t, r, mustMakeMessage(t, r, uid, ch.ID).ID, uid)
	}
	gate := afterMessageLock{r, make(chan struct{}), make(chan struct{})}
	mm := message.NewUsecase(gate, NewTxManager(r.db), zap.NewNop(), r.hub)
	done := make(chan error, 2)
	for range 2 {
		msg := mustMakeMessage(t, r, uid, ch.ID)
		go func() {
			_, err := mm.Pin(ctx, msg.ID, uid)
			done <- err
		}()
	}
	for range 2 {
		select {
		case <-gate.locked:
		case err := <-done:
			close(gate.resume)
			t.Fatalf("pin returned before locking the message: %v", err)
		}
	}
	close(gate.resume)
	assert.ElementsMatch(t, []error{nil, message.ErrPinLimitExceeded}, []error{<-done, <-done})
	mm.Wait()
	pins, err := r.GetPinnedMessageByChannelID(ctx, ch.ID)
	require.NoError(t, err)
	assert.Equal(t, message.PinLimit, len(pins))
}

func TestTransactionRejectsForeignAndExpiredContexts(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	r := isolatedEvents(t)
	uid := mustMakeUser(t, r, rand, false).GetID()
	ch := mustMakeChannel(t, r, rand)
	msg := mustMakeMessage(t, r, uid, ch.ID)
	_, err := r.GetMessageByID(ctx, msg.ID)
	require.NoError(t, err)
	check := func(inner context.Context) {
		t.Helper()
		_, err := r.GetMessageByID(inner, msg.ID)
		require.ErrorIs(t, err, repository.ErrTxRequired)
		_, err = r.GetUser(inner, uid, false)
		require.ErrorIs(t, err, repository.ErrTxRequired)
		_, err = r.GetStamp(inner, msg.ID)
		require.ErrorIs(t, err, repository.ErrTxRequired)
		_, err = r.GetAllStampsWithThumbnail(inner, repository.StampTypeAll)
		require.ErrorIs(t, err, repository.ErrTxRequired)
		_, err = r.GetChannel(inner, ch.ID)
		require.ErrorIs(t, err, repository.ErrTxRequired)
		_, err = r.UpdateMessage(inner, msg.ID, "invalid")
		require.ErrorIs(t, err, repository.ErrTxRequired)
	}
	require.NoError(t, NewTxManager(repositories[common2].db).WithinTransaction(ctx, func(inner context.Context) error {
		check(inner)
		return nil
	}))
	var expired context.Context
	require.NoError(t, NewTxManager(r.db).WithinTransaction(ctx, func(inner context.Context) error {
		expired = inner
		return nil
	}))
	check(expired)
	again, err := r.GetMessageByID(ctx, msg.ID)
	require.NoError(t, err)
	assert.Equal(t, msg.Text, again.Text)
}

func TestChannelAndMessageWritesRequireTransaction(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	r := isolatedEvents(t)
	id := uuid.Must(uuid.NewV7())
	check := func(err error) {
		t.Helper()
		require.ErrorIs(t, err, repository.ErrTxRequired)
	}
	check(r.RecordChannelEvent(ctx, id, model.ChannelEventPinAdded, nil, time.Now()))
	_, err := r.SetMessageUnreads(ctx, map[uuid.UUID]bool{id: true}, id)
	check(err)
	_, err = r.GetChannelForUpdate(ctx, id)
	check(err)
	_, err = r.GetChannelForShare(ctx, id)
	check(err)
	_, err = r.UpdateChannel(ctx, id, repository.UpdateChannelArgs{})
	check(err)
	_, err = r.ArchiveChannels(ctx, []uuid.UUID{id})
	check(err)
	_, err = r.CreateThread(ctx, model.Channel{}, model.Thread{MessageID: id})
	check(err)
	_, err = r.UpdateThread(ctx, id, repository.UpdateThreadArgs{})
	check(err)
	_, _, err = r.ChangeChannelSubscription(ctx, id, repository.ChangeChannelSubscriptionArgs{})
	check(err)
	_, _, _, err = r.ChangeThreadSubscription(ctx, id, repository.ChangeChannelSubscriptionArgs{})
	check(err)
	_, err = r.SetThreadSubscription(ctx, id, id, 1)
	check(err)
	_, err = r.SetThreadSubscriptionDefault(ctx, id, id, 1)
	check(err)
	_, err = r.UpdateMessage(ctx, id, "invalid")
	check(err)
	_, err = r.DeleteMessage(ctx, id)
	check(err)
	_, err = r.PinMessage(ctx, id, id)
	check(err)
	_, err = r.UnpinMessage(ctx, id)
	check(err)
	_, err = r.AddStampToMessage(ctx, id, id, id, 1)
	check(err)
	_, err = r.RemoveStampsFromMessage(ctx, id, id, []uuid.UUID{id})
	check(err)
	_, err = r.ReadChannel(ctx, repository.ReadChannelQuery{UserID: id, ChannelID: id})
	check(err)
}

type rejectedDM struct {
	repository.Repository
	attempts []*transaction
	err      error
}

func (r *rejectedDM) GetOrCreateDMChannel(ctx context.Context, _, _ uuid.UUID) (*model.Channel, bool, error) {
	r.attempts = append(r.attempts, currentTx(ctx))
	return nil, false, fmt.Errorf("wrapped: %w", r.err)
}

func TestDMRetryBound(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		err  error
		want int
	}{
		{"pair", repository.ErrDMPairConflict, 2},
		{"other duplicate", repository.ErrAlreadyExists, 1},
		{"database", assert.AnError, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := isolatedEvents(t)
			tx := NewTxManager(r.db)
			reject := &rejectedDM{Repository: r, err: tc.err}
			cm, err := channel.NewUsecase(reject, tx, zap.NewNop(), r.hub)
			require.NoError(t, err)
			mm := message.NewUsecase(reject, tx, zap.NewNop(), r.hub)
			sub := r.hub.Subscribe(4, event.ChannelCreated, event.MessageCreated)
			a, b := uuid.Must(uuid.NewV7()), uuid.Must(uuid.NewV7())
			for _, run := range []func() error{
				func() error { _, err := cm.GetDMChannel(t.Context(), a, b); return err },
				func() error { _, err := mm.CreateDM(t.Context(), a, b, "test"); return err },
			} {
				reject.attempts = nil
				require.ErrorIs(t, run(), tc.err)
				require.Len(t, reject.attempts, tc.want)
				if tc.want == 2 {
					assert.NotSame(t, reject.attempts[0], reject.attempts[1])
				}
				assert.Empty(t, sub.Receiver)
			}
		})
	}
}

func TestArchivedParentPreventsThreadUpdate(t *testing.T) {
	t.Parallel()
	r := isolatedEvents(t)
	ctx := t.Context()
	uid := mustMakeUser(t, r, rand, false).GetID()
	parent := mustMakeChannel(t, r, rand)
	thread := mustMakeThread(t, r, uid, parent.ID, "discussion", true)
	cm := channelsForTest(t, r)
	other := channelsForTest(t, r)
	require.NoError(t, other.UpdateChannel(ctx, parent.ID, channel.UpdateChannelArgs{Visibility: optional.From(false), UpdaterID: uid}))
	sub := r.hub.Subscribe(1, event.ThreadUpdated)
	err := cm.UpdateThread(ctx, thread.ChannelID, channel.UpdateThreadArgs{UpdaterID: uid, Visibility: optional.From(true)})
	require.ErrorIs(t, err, channel.ErrInvalidParentChannel)
	assert.Empty(t, sub.Receiver)
	current, err := r.GetChannel(ctx, thread.ChannelID)
	require.NoError(t, err)
	assert.True(t, current.IsArchived())
}

func TestSubscriptionChannelTypes(t *testing.T) {
	t.Parallel()
	r := isolatedEvents(t)
	ctx := t.Context()
	uid := mustMakeUser(t, r, rand, false).GetID()
	parent := mustMakeChannel(t, r, rand)
	thread := mustMakeThread(t, r, uid, parent.ID, "discussion", true)
	cm := channelsForTest(t, r)
	dm, err := cm.GetDMChannel(ctx, uid, uid)
	require.NoError(t, err)
	sub := r.hub.Subscribe(4, event.ThreadSubscribersChanged, event.ThreadDefaultSubscribersChanged)
	for _, id := range []uuid.UUID{parent.ID, dm.ID} {
		require.ErrorIs(t, cm.SetThreadSubscription(ctx, uid, id, 2), channel.ErrInvalidChannelType)
	}
	for _, id := range []uuid.UUID{thread.ChannelID, dm.ID} {
		require.ErrorIs(t, cm.SetThreadSubscriptionDefault(ctx, uid, id, 2), channel.ErrInvalidChannelType)
	}
	require.Empty(t, sub.Receiver)
}

type beforePost struct {
	repository.Repository
	before func()
}

func (r beforePost) CreateMessage(ctx context.Context, uid, cid uuid.UUID, text string) (*repository.CreatedMessage, error) {
	r.before()
	return r.Repository.CreateMessage(ctx, uid, cid, text)
}

func TestPostLocksChannelBeforeFirstThreadSnapshot(t *testing.T) {
	t.Parallel()
	r := isolatedEvents(t)
	ctx := t.Context()
	uid := mustMakeUser(t, r, rand, false).GetID()
	parent := mustMakeChannel(t, r, rand)
	thread := mustMakeThread(t, r, uid, parent.ID, "discussion", true)
	other := messagesForTest(t, r)
	sub := r.hub.Subscribe(2, event.MessageCreated)
	// Interleave the first committed reply after the archive check. A
	// consistent channel read here would cause both posts to report "first".
	hook := beforePost{r, func() {
		err := writes(r).run(ctx, func(other context.Context) error {
			db, err := r.requireTx(other)
			if err != nil {
				return err
			}
			return db.Exec("SELECT id FROM channels WHERE id = ? FOR UPDATE NOWAIT", thread.ChannelID).Error
		})
		var mysqlErr *mysql.MySQLError
		require.ErrorAs(t, err, &mysqlErr)
		require.EqualValues(t, 1205, mysqlErr.Number)
		_, err = other.Create(ctx, thread.ChannelID, uid, "first")
		require.NoError(t, err)
	}}
	mm := message.NewUsecase(hook, NewTxManager(r.db), zap.NewNop(), r.hub)
	_, err := mm.Create(ctx, thread.ChannelID, uid, "second")
	require.NoError(t, err)
	require.Len(t, sub.Receiver, 2)
	assert.True(t, event.MustPayload[event.MessageCreatedPayload]((<-sub.Receiver).Fields).IsFirstThreadMessage)
	assert.False(t, event.MustPayload[event.MessageCreatedPayload]((<-sub.Receiver).Fields).IsFirstThreadMessage)
}

func TestOrdinaryTransactionReadsDoNotLock(t *testing.T) {
	t.Parallel()
	r := isolatedEvents(t)
	ctx := t.Context()
	uid := mustMakeUser(t, r, rand, false).GetID()
	ch := mustMakeChannel(t, r, rand)
	msg := mustMakeMessage(t, r, uid, ch.ID)
	require.NoError(t, writes(r).run(ctx, func(inner context.Context) error {
		_, err := r.GetMessageByID(inner, msg.ID)
		require.NoError(t, err)
		_, err = r.GetChannel(inner, ch.ID)
		require.NoError(t, err)
		return writes(r).run(ctx, func(other context.Context) error {
			db, err := r.requireTx(other)
			if err != nil {
				return err
			}
			if err := db.Exec("SELECT id FROM channels WHERE id = ? FOR UPDATE NOWAIT", ch.ID).Error; err != nil {
				return err
			}
			return db.Exec("SELECT id FROM messages WHERE id = ? FOR UPDATE NOWAIT", msg.ID).Error
		})
	}))
}

func TestOtherWritesRequireTransaction(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	r := isolatedEvents(t)
	id := uuid.Must(uuid.NewV7())
	check := func(err error) {
		t.Helper()
		require.ErrorIs(t, err, repository.ErrTxRequired)
	}
	_, err := r.CreateStamp(ctx, repository.CreateStampArgs{Name: "uncommitted", FileID: id})
	check(err)
	check(r.DeleteStamp(ctx, id))
	check(r.CreateUserRoles(ctx, &model.UserRole{}))
	check(r.CreateMessageReport(ctx, id, id, "reason"))
	check(r.CreateSoundboardItem(ctx, repository.CreateSoundboardItemArgs{SoundID: id, CreatorID: id}))
	check(r.UpdateSoundboardCreatorID(ctx, id, id))
	check(r.DeleteSoundboardItem(ctx, id))
	_, err = r.CreateOgpCache(ctx, "https://example.com", nil, time.Minute)
	check(err)
	check(r.DeleteOgpCache(ctx, "https://example.com"))
	check(r.DeleteStaleOgpCache(ctx))
}
