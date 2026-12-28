package stamp

import (
	"context"
	"errors"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/leandro-lugaresi/hub"
	"github.com/stretchr/testify/require"

	"github.com/traPtitech/traQ/event"
	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/repository"
	"github.com/traPtitech/traQ/testutils"
)

type stampStore struct {
	repository.StampRepository
	invalidations int
}

func (r *stampStore) CreateStamp(_ context.Context, args repository.CreateStampArgs) (*model.Stamp, error) {
	return &model.Stamp{ID: uuid.Must(uuid.NewV7()), Name: args.Name}, nil
}

func (r *stampStore) InvalidateStampCache() { r.invalidations++ }

func TestCreateAfterCommit(t *testing.T) {
	h := hub.New()
	defer h.Close()
	sub := h.Subscribe(2, event.StampCreated)
	tx := &testutils.TransactionManager{CommitErr: errors.New("commit failed")}
	r := &stampStore{}
	svc := NewService(r, tx, h)
	args := CreateArgs{Name: "example"}
	created, err := svc.Create(t.Context(), args)
	require.ErrorIs(t, err, tx.CommitErr)
	require.Nil(t, created)
	require.Empty(t, sub.Receiver)
	require.Zero(t, r.invalidations)

	tx.CommitErr = nil
	err = tx.WithinTransaction(t.Context(), func(inner context.Context) error {
		created, err := svc.Create(inner, args)
		require.NoError(t, err)
		created.Name = "mutated"
		require.Empty(t, sub.Receiver)
		require.Zero(t, r.invalidations)
		return nil
	})
	require.NoError(t, err)
	require.Equal(t, 1, r.invalidations)
	require.Len(t, sub.Receiver, 1)
	require.Equal(t, args.Name, event.MustPayload[event.StampCreatedPayload]((<-sub.Receiver).Fields).Stamp.Name)
}
