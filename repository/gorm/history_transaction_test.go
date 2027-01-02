package gorm

import (
	"context"
	"errors"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/traPtitech/traQ/event"
	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/repository"
	"github.com/traPtitech/traQ/service/channel"
	"github.com/traPtitech/traQ/service/message"
	"github.com/traPtitech/traQ/utils/optional"
)

type failedHistory struct {
	repository.Repository
	err error
}

// Fail after the inserts so both the original change and its history must roll back.
func (r failedHistory) RecordChannelEvents(ctx context.Context, events []repository.ChannelEventInput) error {
	if err := r.Repository.RecordChannelEvents(ctx, events); err != nil {
		return err
	}
	return r.err
}

func TestHistoryFailureRollsBackChanges(t *testing.T) {
	ctx := t.Context()
	r := isolatedEvents(t)
	id := mustMakeUser(t, r, rand, false).GetID()
	parent := mustMakeChannel(t, r, rand)
	child, err := writes(r).CreateChannel(ctx, model.Channel{Name: "child", ParentID: parent.ID, IsVisible: true})
	require.NoError(t, err)
	thread := mustMakeThread(t, r, id, child.ID, "discussion", true)
	msg := mustMakeMessage(t, r, id, parent.ID)
	other := mustMakeUser(t, r, rand, false).GetID()
	failure := errors.New("history failed")
	failing := failedHistory{r, failure}
	tx := NewTxManager(r.db)
	cm, err := channel.NewUsecase(failing, tx, zap.NewNop(), r.hub)
	require.NoError(t, err)
	mm := message.NewUsecase(failing, tx, r.hub)
	sub := r.hub.Subscribe(32, event.ChannelCreated, event.ThreadCreated, event.MessageUpdated,
		event.ChannelUpdated, event.ThreadUpdated, event.ChannelTopicUpdated, event.ChannelSubscribersChanged,
		event.ThreadSubscribersChanged, event.MessagePinned, event.MessageUnpinned)

	_, err = cm.CreatePublicChannel(ctx, "newchild", parent.ID, id)
	require.ErrorIs(t, err, failure)
	_, err = cm.CreateThreadChannel(ctx, "newthread", msg.ID, id)
	require.ErrorIs(t, err, failure)
	for _, name := range []string{"newchild", "newthread"} {
		exists, err := r.IsChildPresent(ctx, name, parent.ID)
		require.NoError(t, err)
		require.False(t, exists)
	}
	current, err := cm.GetChannel(ctx, parent.ID)
	require.NoError(t, err)
	require.Equal(t, []uuid.UUID{child.ID}, current.ChildrenID)
	require.Zero(t, current.TotalThreadCount)
	fresh, err := r.GetMessageByID(ctx, msg.ID)
	require.NoError(t, err)
	require.Nil(t, fresh.Thread)

	require.ErrorIs(t, cm.UpdateThread(ctx, thread.ChannelID, channel.UpdateThreadArgs{
		UpdaterID: id, Name: optional.From("renamed"), Visibility: optional.From(false),
	}), failure)
	require.ErrorIs(t, cm.UpdateChannel(ctx, parent.ID, channel.UpdateChannelArgs{
		UpdaterID: id, Topic: optional.From("changed"), Visibility: optional.From(false),
	}), failure)
	for _, ch := range []*model.Channel{parent, child, thread.Channel} {
		stored, err := r.GetChannel(ctx, ch.ID)
		require.NoError(t, err)
		require.True(t, stored.IsVisible)
		require.Equal(t, ch.Name, stored.Name)
		require.Equal(t, ch.Topic, stored.Topic)
		cached, err := cm.GetChannel(ctx, ch.ID)
		require.NoError(t, err)
		require.True(t, cached.IsVisible)
		require.Equal(t, ch.Topic, cached.Topic)
		if ch.ID == child.ID {
			require.EqualValues(t, 1, cached.VisibleThreadCount)
		}
		require.ErrorIs(t, cm.EditChannelSubscribers(ctx, ch.ID, []uuid.UUID{other}, nil, id), failure)
		ids, err := cm.GetChannelSubscribers(ctx, ch.ID)
		require.NoError(t, err)
		require.NotContains(t, ids, other)
	}

	_, err = mm.Pin(ctx, msg.ID, id)
	require.ErrorIs(t, err, failure)
	pins, err := r.GetPinnedMessageByChannelID(ctx, parent.ID)
	require.NoError(t, err)
	require.Empty(t, pins)
	mustMakePin(t, r, msg.ID, id)
	require.ErrorIs(t, mm.Unpin(ctx, msg.ID, id), failure)
	pins, err = r.GetPinnedMessageByChannelID(ctx, parent.ID)
	require.NoError(t, err)
	require.Len(t, pins, 1)
	require.Empty(t, sub.Receiver)
	for _, cid := range []uuid.UUID{parent.ID, child.ID, thread.ChannelID} {
		events, _, err := r.GetChannelEvents(ctx, repository.ChannelEventsQuery{Channel: cid})
		require.NoError(t, err)
		require.Empty(t, events)
	}
}

func TestArchiveHistoryCommitsWithDescendants(t *testing.T) {
	ctx := t.Context()
	r := isolatedEvents(t)
	id := mustMakeUser(t, r, rand, false).GetID()
	parent := mustMakeChannel(t, r, rand)
	child, err := writes(r).CreateChannel(ctx, model.Channel{Name: "child", ParentID: parent.ID, IsVisible: true})
	require.NoError(t, err)
	thread := mustMakeThread(t, r, id, child.ID, "discussion", true)
	sub := r.hub.Subscribe(3, event.ChannelUpdated, event.ThreadUpdated)
	ids := []uuid.UUID{parent.ID, child.ID, thread.ChannelID}
	check := func(c context.Context, archived bool) {
		t.Helper()
		var first *model.ChannelEvent
		for _, cid := range ids {
			ch, err := r.GetChannel(c, cid)
			require.NoError(t, err)
			require.Equal(t, archived, ch.IsArchived())
			history, _, err := r.GetChannelEvents(c, repository.ChannelEventsQuery{Channel: cid})
			require.NoError(t, err)
			if !archived {
				require.Empty(t, history)
				continue
			}
			require.Len(t, history, 1)
			entry := history[0]
			require.Equal(t, model.ChannelEventVisibilityChanged, entry.EventType)
			require.Equal(t, false, entry.Detail["visibility"])
			require.False(t, entry.DateTime.IsZero())
			if first == nil {
				first = entry
			}
			require.Equal(t, first.DateTime, entry.DateTime)
		}
	}
	tx := observedTx{TxManager: NewTxManager(r.db), before: func(inner context.Context) error {
		check(inner, true)
		check(ctx, false)
		require.Empty(t, sub.Receiver)
		return nil
	}, after: func() {
		check(ctx, true)
		require.Empty(t, sub.Receiver)
	}}
	cm, err := channel.NewUsecase(r, tx, zap.NewNop(), r.hub)
	require.NoError(t, err)
	require.NoError(t, cm.UpdateChannel(ctx, parent.ID, channel.UpdateChannelArgs{Visibility: optional.From(false), UpdaterID: id}))
	require.Len(t, sub.Receiver, 3)
}
