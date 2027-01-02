package gorm

import (
	"context"
	"database/sql"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/traPtitech/traQ/repository"
	"github.com/traPtitech/traQ/service/session"
)

// Inspect both sides of the real commit before control returns to the usecase.
type observedTx struct {
	repository.TxManager
	before func(context.Context) error
	after  func()
}

func (o observedTx) WithinTransaction(ctx context.Context, fn func(context.Context) error, opts ...*sql.TxOptions) error {
	err := o.TxManager.WithinTransaction(ctx, func(inner context.Context) error {
		if err := fn(inner); err != nil {
			return err
		}
		return o.before(inner)
	}, opts...)
	o.after()
	return err
}

func TestSessionTransactionBoundary(t *testing.T) {
	ctx := t.Context()
	r := isolatedEvents(t)
	tx := NewTxManager(r.db)
	repo := r.Repository
	uc := session.NewUsecase(repo, tx)
	s, err := uc.IssueSession(ctx, mustMakeUser(t, r, rand, false).GetID(), map[string]any{"key": "before"})
	require.NoError(t, err)
	_, err = repo.GetSessionByTokenForUpdate(ctx, s.Token())
	require.ErrorIs(t, err, repository.ErrTxRequired)
	require.ErrorIs(t, repo.DeleteSessionByToken(ctx, s.Token()), repository.ErrTxRequired)
	abort := errors.New("abort")
	failing := session.NewUsecase(repo, observedTx{TxManager: tx, before: func(inner context.Context) error {
		v, err := s.Get(inner, "key")
		require.NoError(t, err)
		require.Equal(t, "after", v)
		return abort
	}, after: func() {}})
	other, err := failing.GetSessionByToken(ctx, s.Token())
	require.NoError(t, err)
	require.ErrorIs(t, other.Set(ctx, "key", "after"), abort)
	v, err := other.Get(ctx, "key")
	require.NoError(t, err)
	require.Equal(t, "before", v)
	require.ErrorIs(t, tx.WithinTransaction(ctx, func(inner context.Context) error { return s.Delete(inner, "key") }), repository.ErrNestedTx)
	require.NoError(t, s.Set(ctx, "key", "after"))
	reloaded, err := uc.GetSessionByToken(ctx, s.Token())
	require.NoError(t, err)
	v, err = reloaded.Get(ctx, "key")
	require.NoError(t, err)
	require.Equal(t, "after", v)
	require.NoError(t, uc.RevokeSessionsByUserID(ctx, s.UserID()))
	_, err = uc.GetSessionByToken(ctx, s.Token())
	require.ErrorIs(t, err, session.ErrSessionNotFound)
}
