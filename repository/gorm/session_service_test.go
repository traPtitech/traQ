package gorm

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/traPtitech/traQ/repository"
	"github.com/traPtitech/traQ/service/session"
)

func TestSessionServiceTransaction(t *testing.T) {
	t.Parallel()
	db := repositories[common].db
	tx := NewTransactionManager(db)
	repo := NewSessionRepository(db)
	service := session.NewService(repo, tx)
	ctx := t.Context()
	id := mustGenerateUUID(false)
	issued, err := service.IssueSession(ctx, id, map[string]any{"value": "old"})
	require.NoError(t, err)
	token := issued.Token()
	require.ErrorIs(t, repo.DeleteByToken(ctx, token), repository.ErrTransactionRequired)
	cached, err := service.GetSessionByToken(ctx, token)
	require.NoError(t, err)
	check := func(ctx context.Context, want string) {
		t.Helper()
		got, err := cached.Get(ctx, "value")
		require.NoError(t, err)
		require.Equal(t, want, got)
	}
	err = tx.WithinTransaction(ctx, func(inner context.Context) error {
		require.NoError(t, cached.Set(inner, "value", "new"))
		check(inner, "new")
		check(ctx, "old")
		require.NoError(t, service.RevokeSessionByRefID(inner, cached.RefID()))
		_, err := service.GetSessionByToken(inner, token)
		require.ErrorIs(t, err, session.ErrSessionNotFound)
		return context.Canceled
	})
	require.ErrorIs(t, err, context.Canceled)
	current, err := service.GetSessionByToken(ctx, token)
	require.NoError(t, err)
	require.Same(t, cached, current)
	check(ctx, "old")
	require.NoError(t, cached.Set(ctx, "value", "committed"))
	check(ctx, "committed")
	current, err = service.GetSessionByToken(ctx, token)
	require.NoError(t, err)
	require.NotSame(t, cached, current)
	require.NoError(t, service.RevokeSessionsByUserID(ctx, id))
	_, err = service.GetSessionByToken(ctx, token)
	require.ErrorIs(t, err, session.ErrSessionNotFound)
}
