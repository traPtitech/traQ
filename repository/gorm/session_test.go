package gorm

import (
	"context"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"github.com/stretchr/testify/require"

	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/repository"
)

func TestSessionTokenMatchesCacheKey(t *testing.T) {
	ctx := t.Context()
	r := isolatedEvents(t)
	tx := NewTxManager(r.db)
	token := "S" + uuid.Must(uuid.NewV7()).String()
	other := "s" + token[1:]
	record := &model.SessionRecord{Token: token, ReferenceID: uuid.Must(uuid.NewV7()), UserID: mustMakeUser(t, r, rand, false).GetID(), Created: time.Now()}
	record.SetData(map[string]any{"value": "original"})
	require.NoError(t, tx.WithinTransaction(ctx, func(inner context.Context) error { return r.CreateSession(inner, record) }))
	_, err := r.GetSessionByToken(ctx, token)
	require.NoError(t, err)
	_, err = r.GetSessionByToken(ctx, other)
	require.ErrorIs(t, err, repository.ErrNotFound)
	require.NoError(t, tx.WithinTransaction(ctx, func(inner context.Context) error {
		_, err := r.GetSessionByTokenForUpdate(inner, other)
		require.ErrorIs(t, err, repository.ErrNotFound)
		require.NoError(t, r.DeleteSessionByToken(inner, other))
		_, err = r.GetSessionByToken(inner, token)
		return err
	}))
}
