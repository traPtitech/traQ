package gorm

import (
	"context"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"github.com/leandro-lugaresi/hub"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/traPtitech/traQ/event"
	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/repository"
	"github.com/traPtitech/traQ/service/channel"
	"github.com/traPtitech/traQ/service/message"
)

// Delay the first operation after its commit or during publication, until
// the second operation has committed and written its history.
func interleaveHistory(t *testing.T, r *eventRepo, delay, topic string, first func(repository.TxManager) error, second func() error) {
	t.Helper()
	committed, resume := make(chan struct{}), make(chan struct{})
	tx := observedTx{TxManager: NewTxManager(r.db), before: func(context.Context) error { return nil }, after: func() {
		close(committed)
		if delay == "commit" {
			<-resume
		}
	}}
	var sub hub.Subscription
	if delay == "notification" {
		sub = r.hub.Subscribe(0, topic)
	}
	done := make(chan error, 1)
	go func() { done <- first(tx) }()
	select {
	case <-committed:
	case err := <-done:
		t.Fatalf("first operation returned before commit: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("first operation did not commit")
	}
	err := second()
	close(resume)
	if delay == "notification" {
		select {
		case <-sub.Receiver:
		case err := <-done:
			t.Fatalf("first operation returned without notification: %v", err)
		case <-time.After(5 * time.Second):
			t.Fatal("missing notification")
		}
	}
	require.NoError(t, <-done)
	require.NoError(t, err)
}

func TestPinHistoryOrder(t *testing.T) {
	for _, delay := range []string{"notification", "commit"} {
		t.Run(delay, func(t *testing.T) {
			ctx := t.Context()
			r := isolatedEvents(t)
			id := mustMakeUser(t, r, rand, false).GetID()
			cid := mustMakeChannel(t, r, rand).ID
			mid := mustMakeMessage(t, r, id, cid).ID
			mm := messagesForTest(t, r)
			initial, err := mm.Pin(ctx, mid, id)
			require.NoError(t, err)
			var final *model.Pin
			interleaveHistory(t, r, delay, event.MessageUnpinned, func(tx repository.TxManager) error {
				first := message.NewUsecase(r, tx, r.hub)
				return first.Unpin(ctx, mid, id)
			}, func() error {
				var err error
				final, err = mm.Pin(ctx, mid, id)
				return err
			})
			msg, err := r.GetMessageByID(ctx, mid)
			require.NoError(t, err)
			require.NotNil(t, msg.Pin)
			require.Equal(t, final.ID, msg.Pin.ID)
			events, _, err := r.GetChannelEvents(ctx, repository.ChannelEventsQuery{Channel: cid, Asc: true})
			require.NoError(t, err)
			require.Len(t, events, 3)
			require.Equal(t, model.ChannelEventPinAdded, events[0].EventType)
			require.Equal(t, model.ChannelEventPinRemoved, events[1].EventType)
			require.Equal(t, model.ChannelEventPinAdded, events[2].EventType)
			require.False(t, events[0].DateTime.Before(initial.CreatedAt))
			require.False(t, events[2].DateTime.Before(final.CreatedAt))
			require.True(t, events[1].DateTime.After(events[0].DateTime))
			require.True(t, events[1].DateTime.Before(final.CreatedAt))
		})
	}
}

func TestSubscriptionHistoryOrder(t *testing.T) {
	for _, delay := range []string{"notification", "commit"} {
		for _, order := range [][2]string{{"on", "off"}, {"off", "on"}} {
			t.Run(delay+"/"+order[0], func(t *testing.T) {
				ctx := t.Context()
				r := isolatedEvents(t)
				id := mustMakeUser(t, r, rand, false).GetID()
				cid := mustMakeChannel(t, r, rand).ID
				on, off := []uuid.UUID{id}, []uuid.UUID{}
				if order[0] == "off" {
					mustChangeChannelSubscription(t, r, cid, id)
					on, off = off, on
				}
				// The second notification must not wait on the first subscriber.
				h := hub.New()
				defer h.Close()
				second, err := channel.NewUsecase(r, NewTxManager(r.db), zap.NewNop(), h)
				require.NoError(t, err)
				interleaveHistory(t, r, delay, event.ChannelSubscribersChanged, func(tx repository.TxManager) error {
					first, err := channel.NewUsecase(r, tx, zap.NewNop(), r.hub)
					if err != nil {
						return err
					}
					return first.EditChannelSubscribers(ctx, cid, on, off, id)
				}, func() error {
					return second.EditChannelSubscribers(ctx, cid, off, on, id)
				})
				ids, err := second.GetChannelSubscribers(ctx, cid)
				require.NoError(t, err)
				require.ElementsMatch(t, off, ids)
				events, _, err := r.GetChannelEvents(ctx, repository.ChannelEventsQuery{Channel: cid, Asc: true})
				require.NoError(t, err)
				require.Len(t, events, 2)
				for i, key := range order {
					require.Equal(t, model.ChannelEventSubscribersChanged, events[i].EventType)
					require.Equal(t, []any{id.String()}, events[i].Detail[key])
				}
				require.True(t, events[0].DateTime.Before(events[1].DateTime))
			})
		}
	}
}
