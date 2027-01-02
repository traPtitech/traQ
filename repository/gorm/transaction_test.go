package gorm

import (
	"context"
	"errors"

	"testing"
	"time"

	"github.com/gofrs/uuid"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/traPtitech/traQ/event"
	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/repository"
	"github.com/traPtitech/traQ/service/channel"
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
	_, err := r.GetChannelForUpdate(ctx, id)
	check(err)
	_, err = r.GetChannelForShare(ctx, id)
	check(err)
	_, err = r.UpdateChannel(ctx, id, repository.UpdateChannelArgs{})
	check(err)
	_, err = r.ArchiveChannels(ctx, []uuid.UUID{id})
	check(err)
	_, err = r.ReadChannel(ctx, repository.ReadChannelQuery{UserID: id, ChannelID: id})
	check(err)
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
