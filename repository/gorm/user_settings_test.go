package gorm

import (
	"context"
	"errors"
	"testing"

	"github.com/leandro-lugaresi/hub"
	"github.com/stretchr/testify/require"

	"github.com/traPtitech/traQ/repository"
	"github.com/traPtitech/traQ/service/user"
)

func TestUserSettingsTransaction(t *testing.T) {
	t.Parallel()
	r, _, _, u := setupWithUser(t, common3, false)
	tx := NewTxManager(getDB(r))
	h := hub.New()
	defer h.Close()
	users := user.NewUsecase(r, tx, h)
	ctx, id := t.Context(), u.GetID()
	require.ErrorIs(t, r.UpdateNotifyCitation(ctx, id, true), repository.ErrTxRequired)

	check := func(ctx context.Context, want bool) {
		t.Helper()
		settings, err := users.GetSettings(ctx, id)
		require.NoError(t, err)
		require.Equal(t, want, settings.NotifyCitation)
		enabled, err := users.GetNotifyCitation(ctx, id)
		require.NoError(t, err)
		require.Equal(t, want, enabled)
	}

	check(ctx, false)
	rollback := errors.New("rollback")
	err := tx.WithinTransaction(ctx, func(inner context.Context) error {
		require.ErrorIs(t, users.UpdateNotifyCitation(inner, id, true), repository.ErrNestedTx)
		require.NoError(t, r.UpdateNotifyCitation(inner, id, true))
		check(inner, true)
		check(ctx, false)
		return rollback
	})
	require.ErrorIs(t, err, rollback)
	check(ctx, false)
	require.NoError(t, users.UpdateNotifyCitation(ctx, id, true))
	check(ctx, true)
	require.NoError(t, users.UpdateNotifyCitation(ctx, id, false))
	check(ctx, false)
}
