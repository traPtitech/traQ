package fcm

import (
	"context"
	"errors"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/stretchr/testify/require"

	"github.com/traPtitech/traQ/repository"
	"github.com/traPtitech/traQ/testutils"
)

type deviceRepo struct {
	repository.DeviceRepository
	registerErr error
}

func (r *deviceRepo) RegisterDevice(context.Context, uuid.UUID, string) error {
	return r.registerErr
}

func TestRegisterDevice(t *testing.T) {
	t.Parallel()
	repo := &deviceRepo{}
	tx := &testutils.TransactionManager{}
	devices := NewDeviceUsecase(repo, tx)
	id := uuid.Must(uuid.NewV7())
	register := func() error { return devices.RegisterDevice(t.Context(), id, "token") }

	require.NoError(t, register())
	tx.CommitErr = errors.New("commit failed")
	require.ErrorIs(t, register(), tx.CommitErr)
	tx.CommitErr = nil

	repo.registerErr = context.Canceled
	require.ErrorIs(t, register(), context.Canceled)
	repo.registerErr = repository.ArgError("Token", "already registered")
	err := register()
	require.ErrorAs(t, err, new(*InvalidTokenError))
	require.EqualError(t, err, "already registered")
}
