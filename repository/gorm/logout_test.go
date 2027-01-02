package gorm

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/go-sql-driver/mysql"
	"github.com/gofrs/uuid"
	"github.com/labstack/echo/v5"
	"github.com/stretchr/testify/require"

	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/repository"
	routersession "github.com/traPtitech/traQ/router/session"
	"github.com/traPtitech/traQ/router/v3"
	"github.com/traPtitech/traQ/service/session"
)

type logoutRepository struct {
	repository.SessionRepository
	afterRead func()
	created   int
}

func (r *logoutRepository) GetSessionByToken(ctx context.Context, token string) (*model.SessionRecord, error) {
	record, err := r.SessionRepository.GetSessionByToken(ctx, token)
	if err == nil && r.afterRead != nil {
		r.afterRead()
	}
	return record, err
}

func (r *logoutRepository) CreateSession(ctx context.Context, record *model.SessionRecord) error {
	r.created++
	return r.SessionRepository.CreateSession(ctx, record)
}

func logoutRequest(ctx context.Context, token string) (*echo.Context, *httptest.ResponseRecorder) {
	req := httptest.NewRequestWithContext(ctx, http.MethodPost, "/api/v3/logout?all=true", nil)
	req.AddCookie(&http.Cookie{Name: routersession.CookieName, Value: token})
	w := httptest.NewRecorder()
	return echo.New().NewContext(req, w), w
}

func TestLogoutTransaction(t *testing.T) {
	for _, tc := range []struct {
		name          string
		all, rollback bool
	}{
		{"single", false, false},
		{"all", true, false},
		{"rollback", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			r := isolatedEvents(t)
			tx := NewTxManager(r.db)
			store := session.NewUsecase(r, tx)
			id := mustMakeUser(t, r, rand, false).GetID()
			old, err := store.IssueSession(ctx, id, nil)
			require.NoError(t, err)
			require.NoError(t, r.db.Model(&model.SessionRecord{}).Where("token = ?", old.Token()).Update("created", time.Now().Add(-15*24*time.Hour)).Error)
			other, err := store.IssueSession(ctx, id, nil)
			require.NoError(t, err)
			_, err = store.GetSessionByToken(ctx, old.Token())
			require.NoError(t, err)

			requestCtx, cancel := context.WithCancel(ctx)
			defer cancel()
			c, w := logoutRequest(requestCtx, old.Token())
			abort := errors.New("abort logout")
			attempts := 0
			repo := &logoutRepository{SessionRepository: r}
			logout := session.NewUsecase(repo, observedTx{TxManager: tx, before: func(inner context.Context) error {
				if tc.rollback {
					rows, err := r.GetSessionsByUserID(inner, id)
					require.NoError(t, err)
					require.Empty(t, rows)
					return abort
				}
				return nil
			}, after: func() {
				attempts++
				cancel() // No second transaction can finish the logout.
			}})
			err = routersession.Logout(c, logout, tc.all)
			rows, readErr := r.GetSessionsByUserID(ctx, id)
			require.NoError(t, readErr)
			require.Equal(t, 1, attempts)
			require.Zero(t, repo.created)
			if tc.rollback {
				require.ErrorIs(t, err, abort)
				require.Empty(t, w.Result().Cookies())
				require.Len(t, rows, 2)
				_, cached := r.sessions.GetIfExists(old.Token())
				require.True(t, cached)
				return
			}
			require.NoError(t, err)
			cookies := w.Result().Cookies()
			require.Len(t, cookies, 1)
			require.Equal(t, -1, cookies[0].MaxAge)
			_, err = store.GetSessionByToken(ctx, old.Token())
			require.ErrorIs(t, err, session.ErrSessionNotFound)
			if tc.all {
				require.Empty(t, rows)
			} else {
				require.Len(t, rows, 1)
				require.Equal(t, other.Token(), rows[0].Token)
			}
		})
	}
}

func TestLogoutAllDuringRenewal(t *testing.T) {
	ctx := t.Context()
	r := isolatedEvents(t)
	tx := NewTxManager(r.db)
	store := session.NewUsecase(r, tx)
	id := mustMakeUser(t, r, rand, false).GetID()
	old, err := store.IssueSession(ctx, id, nil)
	require.NoError(t, err)
	require.NoError(t, r.db.Model(&model.SessionRecord{}).Where("token = ?", old.Token()).Update("created", time.Now().Add(-15*24*time.Hour)).Error)
	other, err := store.IssueSession(ctx, id, nil)
	require.NoError(t, err)
	_, err = store.GetSessionByToken(ctx, other.Token())
	require.NoError(t, err)

	// Commit a renewal on another connection between identification and revocation.
	var fresh *session.Session
	repo := &logoutRepository{SessionRepository: r, afterRead: func() {
		req, _ := logoutRequest(ctx, old.Token())
		var err error
		fresh, err = routersession.Get(req, store)
		require.NoError(t, err)
		require.NotNil(t, fresh)
		require.NotEqual(t, old.Token(), fresh.Token())
		_, err = store.GetSessionByToken(ctx, fresh.Token())
		require.NoError(t, err)
	}}
	h := v3.Handlers{Sessions: session.NewUsecase(repo, tx)}
	c, w := logoutRequest(ctx, old.Token())
	require.NoError(t, h.Logout(c))
	require.Equal(t, http.StatusNoContent, w.Code)
	require.NotNil(t, fresh)
	rows, err := r.GetSessionsByUserID(ctx, id)
	require.NoError(t, err)
	require.Empty(t, rows)
	// Even if the renewal response arrives last, its cookie cannot authenticate.
	for _, s := range []*session.Session{old, other, fresh} {
		_, err := store.GetSessionByToken(ctx, s.Token())
		require.ErrorIs(t, err, session.ErrSessionNotFound)
	}
}

func TestRenewalAndLogoutAllLockSameOwner(t *testing.T) {
	ctx := t.Context()
	r := isolatedEvents(t)
	tx := NewTxManager(r.db)
	id := mustMakeUser(t, r, rand, false).GetID()
	old, err := session.NewUsecase(r, tx).IssueSession(ctx, id, nil)
	require.NoError(t, err)
	// If revocation waits on a token halfway through an index scan, a
	// concurrent renewal can insert a new token behind the scan cursor.
	store := session.NewUsecase(r, observedTx{TxManager: tx, before: func(context.Context) error {
		err := tx.WithinTransaction(ctx, func(other context.Context) error {
			return r.dbFor(other).Exec("SELECT id FROM users WHERE id = ? FOR UPDATE NOWAIT", id).Error
		})
		var mysqlErr *mysql.MySQLError
		require.ErrorAs(t, err, &mysqlErr)
		require.EqualValues(t, 1205, mysqlErr.Number)
		return nil
	}, after: func() {}})
	fresh, err := store.RenewSession(ctx, old.Token(), id)
	require.NoError(t, err)
	require.NoError(t, store.Logout(ctx, fresh.Token(), true))
}

func TestConcurrentLogoutAll(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	r := isolatedEvents(t)
	id := mustMakeUser(t, r, rand, false).GetID()
	ready := make(chan struct{}, 2)
	start := make(chan struct{})
	repo := &logoutRepository{SessionRepository: r, afterRead: func() {
		ready <- struct{}{}
		select {
		case <-start:
		case <-ctx.Done():
		}
	}}
	store := session.NewUsecase(repo, NewTxManager(r.db))
	done := make(chan error, 2)
	for range 2 {
		s, err := store.IssueSession(ctx, id, nil)
		require.NoError(t, err)
		go func() { done <- store.Logout(ctx, s.Token(), true) }()
	}
	for range 2 {
		select {
		case <-ready:
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	close(start)
	for range 2 {
		require.NoError(t, <-done)
	}
	rows, err := r.GetSessionsByUserID(ctx, id)
	require.NoError(t, err)
	require.Empty(t, rows)
}

func TestLogoutAllRequiresActiveSession(t *testing.T) {
	ctx := t.Context()
	r := isolatedEvents(t)
	store := session.NewUsecase(r, NewTxManager(r.db))
	id := mustMakeUser(t, r, rand, false).GetID()
	other, err := store.IssueSession(ctx, id, nil)
	require.NoError(t, err)
	anonymous, err := store.IssueSession(ctx, uuid.Nil, nil)
	require.NoError(t, err)
	stale, err := store.IssueSession(ctx, id, nil)
	require.NoError(t, err)
	expired, err := store.IssueSession(ctx, id, nil)
	require.NoError(t, err)
	// Simulate a cache that still contains active records after external writes.
	for _, s := range []*session.Session{stale, expired} {
		_, err := store.GetSessionByToken(ctx, s.Token())
		require.NoError(t, err)
	}
	require.NoError(t, r.db.Delete(&model.SessionRecord{}, "token = ?", stale.Token()).Error)
	require.NoError(t, r.db.Model(&model.SessionRecord{}).Where("token = ?", expired.Token()).Update("created", time.Now().Add(-29*24*time.Hour)).Error)
	for _, s := range []*session.Session{anonymous, stale, expired} {
		c, w := logoutRequest(ctx, s.Token())
		require.NoError(t, routersession.Logout(c, store, true))
		require.Len(t, w.Result().Cookies(), 1)
		require.Equal(t, -1, w.Result().Cookies()[0].MaxAge)
		current, err := routersession.Get(c, store)
		require.NoError(t, err)
		require.Nil(t, current)
	}
	rows, err := r.GetSessionsByUserID(ctx, id)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	require.Equal(t, other.Token(), rows[0].Token)
	_, err = store.GetSessionByToken(ctx, anonymous.Token())
	require.ErrorIs(t, err, session.ErrSessionNotFound)
}
