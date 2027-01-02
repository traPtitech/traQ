package gorm

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"github.com/stretchr/testify/require"

	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/repository"
	"github.com/traPtitech/traQ/service/session"
)

// Fail during the second write, after the first has reached MariaDB.
type failedSessionWrite struct {
	repository.Repository
	err error
}

func (f failedSessionWrite) CreateSession(context.Context, *model.SessionRecord) error { return f.err }
func TestSessionRenewal(t *testing.T) {
	ctx := t.Context()
	r := isolatedEvents(t)
	tx := NewTxManager(r.db)
	id := mustMakeUser(t, r, rand, false).GetID()
	uc := session.NewUsecase(r, tx)
	old, err := uc.IssueSession(ctx, id, map[string]any{"k": "old"})
	require.NoError(t, err)
	record, err := r.GetSessionByToken(ctx, old.Token())
	require.NoError(t, err)
	record.Data[0]++
	record.UserID = uuid.Nil
	rollback := errors.New("create failed")
	next, err := session.NewUsecase(failedSessionWrite{r, rollback}, tx).RenewSession(ctx, old.Token(), id)
	require.ErrorIs(t, err, rollback)
	require.Nil(t, next)
	_, cached := r.sessions.GetIfExists(old.Token())
	require.True(t, cached, "rollback must preserve the cache")
	current, err := uc.GetSessionByToken(ctx, old.Token())
	require.NoError(t, err)
	require.Equal(t, id, current.UserID())
	value, err := current.Get(ctx, "k")
	require.NoError(t, err)
	require.Equal(t, "old", value)
	records, err := uc.GetSessionsByUserID(ctx, id)
	require.NoError(t, err)
	require.Len(t, records, 1)
	require.Equal(t, old.Token(), records[0].Token())

	start := make(chan struct{})
	results := make(chan error, 2)
	for range 2 {
		go func() {
			<-start
			_, err := uc.RenewSession(ctx, old.Token(), id)
			results <- err
		}()
	}
	close(start)
	first, second := <-results, <-results
	if first != nil {
		first, second = second, first
	}
	require.NoError(t, first)
	require.ErrorIs(t, second, session.ErrSessionNotFound)
	_, cached = r.sessions.GetIfExists(old.Token())
	require.False(t, cached, "commit must evict the old token")
	_, err = uc.GetSessionByToken(ctx, old.Token())
	require.ErrorIs(t, err, session.ErrSessionNotFound)
	records, err = uc.GetSessionsByUserID(ctx, id)
	require.NoError(t, err)
	require.Len(t, records, 1)
	require.NotEqual(t, old.Token(), records[0].Token())
}

func TestConcurrentSessionDataUpdates(t *testing.T) {
	ctx := t.Context()
	r := isolatedEvents(t)
	uc := session.NewUsecase(r, NewTxManager(r.db))
	first, err := uc.IssueSession(ctx, mustMakeUser(t, r, rand, false).GetID(), nil)
	require.NoError(t, err)
	second, err := uc.GetSessionByToken(ctx, first.Token())
	require.NoError(t, err)
	start := make(chan struct{})
	done := make(chan error, 2)
	for key, s := range map[string]*session.Session{"a": first, "b": second} {
		go func() {
			<-start
			done <- s.Set(ctx, key, map[string]any{"value": key})
		}()
	}
	close(start)
	for range 2 {
		require.NoError(t, <-done)
	}
	for _, key := range []string{"a", "b"} {
		v, err := first.Get(ctx, key)
		require.NoError(t, err)
		require.Equal(t, map[string]any{"value": key}, v)
		v.(map[string]any)["value"] = "modified"
		v, err = second.Get(ctx, key)
		require.NoError(t, err)
		require.Equal(t, map[string]any{"value": key}, v)
	}
}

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
