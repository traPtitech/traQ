package tag

import (
	"context"
	"errors"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/leandro-lugaresi/hub"
	"github.com/stretchr/testify/require"

	"github.com/traPtitech/traQ/event"
	"github.com/traPtitech/traQ/testutils"
)

func TestUserTagEvents(t *testing.T) {
	t.Parallel()
	h := hub.New()
	defer h.Close()
	sub := h.Subscribe(12, event.UserTagAdded, event.UserTagUpdated, event.UserTagRemoved)
	tx := &testutils.TransactionManager{}
	tags := NewService(testutils.NewTestRepository(), tx, h)
	user := uuid.Must(uuid.NewV7())
	var id uuid.UUID
	err := tx.WithinTransaction(t.Context(), func(ctx context.Context) error {
		ut, err := tags.Add(ctx, user, "tag")
		require.NoError(t, err)
		id = ut.GetTagID()
		require.Equal(t, "tag", ut.GetTag())
		_, err = tags.Add(ctx, user, "tag")
		require.ErrorIs(t, err, ErrAlreadyExists)
		require.NoError(t, tags.ChangeLock(ctx, user, id, true))
		require.ErrorIs(t, tags.Remove(ctx, user, id), ErrLocked)
		require.NoError(t, tags.ChangeLock(ctx, user, id, false))
		require.NoError(t, tags.Remove(ctx, user, id))
		require.NoError(t, tags.Remove(ctx, user, id))
		require.ErrorIs(t, tags.ChangeLock(ctx, user, id, true), ErrNotFound)
		require.Empty(t, sub.Receiver)
		return nil
	})
	require.NoError(t, err)
	want := []event.Payload{
		event.UserTagAddedPayload{UserID: user, TagID: id},
		event.UserTagUpdatedPayload{UserID: user, TagID: id},
		event.UserTagUpdatedPayload{UserID: user, TagID: id},
		event.UserTagRemovedPayload{UserID: user, TagID: id},
	}
	require.Len(t, sub.Receiver, len(want))
	for _, payload := range want {
		msg := <-sub.Receiver
		require.Equal(t, payload.TopicName(), msg.Name)
		require.Equal(t, event.FieldsOf(payload), msg.Fields)
	}
}

func TestAddCommitFailure(t *testing.T) {
	t.Parallel()
	h := hub.New()
	defer h.Close()
	sub := h.Subscribe(2, event.UserTagAdded)
	tx := &testutils.TransactionManager{CommitErr: errors.New("commit failed")}
	tags := NewService(testutils.NewTestRepository(), tx, h)
	ut, err := tags.Add(t.Context(), uuid.Must(uuid.NewV7()), "tag")
	require.ErrorIs(t, err, tx.CommitErr)
	require.Nil(t, ut)
	require.Empty(t, sub.Receiver)
}
