package session

import (
	"context"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"testing"
	"testing/synctest"
	"time"

	"github.com/gofrs/uuid"
	"github.com/labstack/echo/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/repository"
	"github.com/traPtitech/traQ/service/session"
	"github.com/traPtitech/traQ/testutils"
)

func request(token string) (*echo.Context, *httptest.ResponseRecorder) {
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	if token != "" {
		req.AddCookie(&http.Cookie{Name: CookieName, Value: token})
	}
	res := httptest.NewRecorder()
	return echo.New().NewContext(req, res), res
}

type delayedSessionRead struct {
	repository.SessionRepository
	beforeLock bool
	resume     chan struct{}
}

func (r delayedSessionRead) GetSessionByToken(ctx context.Context, token string) (*model.SessionRecord, error) {
	if !r.beforeLock {
		<-r.resume
	}
	record, err := r.SessionRepository.GetSessionByToken(ctx, token)
	if r.beforeLock {
		<-r.resume
	}
	return record, err
}

func TestConcurrentSessionRenewal(t *testing.T) {
	for _, tc := range []struct {
		name       string
		beforeLock bool
	}{
		{"missing on lookup", false},
		{"missing on lock", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				repo := testutils.NewTestRepository()
				tx := &testutils.TransactionManager{}
				store := session.NewUsecase(repo, tx)
				userID := uuid.Must(uuid.NewV7())
				old, err := store.IssueSession(t.Context(), userID, nil)
				require.NoError(t, err)
				time.Sleep(15 * 24 * time.Hour)

				winner, success := request(old.Token())
				loser, stale := request(old.Token())
				resume := make(chan struct{})
				delayed := session.NewUsecase(delayedSessionRead{repo, tc.beforeLock, resume}, tx)
				go func() {
					current, err := Get(loser, delayed)
					assert.NoError(t, err)
					assert.Nil(t, current)
				}()
				synctest.Wait()
				current, err := Get(winner, store)
				close(resume)
				synctest.Wait()
				require.NoError(t, err)
				require.NotNil(t, current)
				require.NotEqual(t, old.Token(), current.Token())
				require.Empty(t, token(loser))

				u := &url.URL{Scheme: "https", Host: "example.com", Path: "/"}
				for _, order := range [][]*http.Response{
					{stale.Result(), success.Result()},
					{success.Result(), stale.Result()},
				} {
					jar, err := cookiejar.New(nil)
					require.NoError(t, err)
					jar.SetCookies(u, winner.Request().Cookies())
					for _, response := range order {
						jar.SetCookies(u, response.Cookies())
					}
					cookies := jar.Cookies(u)
					require.Len(t, cookies, 1)
					require.Equal(t, current.Token(), cookies[0].Value)
					next, _ := request(cookies[0].Value)
					active, err := Get(next, store)
					require.NoError(t, err)
					require.NotNil(t, active)
					require.Equal(t, userID, active.UserID())
				}
				require.Empty(t, stale.Result().Cookies())
			})
		})
	}
}

func TestLoginWithStaleCookie(t *testing.T) {
	for _, lookup := range []bool{false, true} {
		store := session.NewUsecase(testutils.NewTestRepository(), &testutils.TransactionManager{})
		c, res := request("stale")
		if lookup {
			current, err := Get(c, store)
			require.NoError(t, err)
			require.Nil(t, current)
			require.Empty(t, token(c))
			require.Empty(t, res.Header().Values("Set-Cookie"))
		}
		userID := uuid.Must(uuid.NewV7())
		require.NoError(t, Renew(c, store, userID))
		cookies := res.Result().Cookies()
		require.Len(t, cookies, 1)
		require.NotEmpty(t, cookies[0].Value)
		require.NotEqual(t, "stale", cookies[0].Value)
		require.Equal(t, token(c), cookies[0].Value)
		current, err := Get(c, store)
		require.NoError(t, err)
		require.NotNil(t, current)
		require.Equal(t, userID, current.UserID())
	}
}

func TestSessionCookie(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store := session.NewUsecase(testutils.NewTestRepository(), &testutils.TransactionManager{})
		userID := uuid.Must(uuid.NewV7())
		c, res := request("")
		current, err := Get(c, store)
		require.NoError(t, err)
		require.Nil(t, current)
		require.Empty(t, res.Result().Cookies())

		old, err := store.IssueSession(t.Context(), userID, map[string]any{"key": "value"})
		require.NoError(t, err)
		time.Sleep(14 * 24 * time.Hour)
		c, res = request(old.Token())
		current, err = Get(c, store)
		require.NoError(t, err)
		require.Equal(t, old.Token(), current.Token())
		require.Empty(t, res.Result().Cookies())

		time.Sleep(14 * 24 * time.Hour)
		c, res = request(old.Token())
		current, err = Get(c, store)
		require.NoError(t, err)
		require.Equal(t, userID, current.UserID())
		require.NotEqual(t, old.Token(), current.Token())
		again, err := Get(c, store)
		require.NoError(t, err)
		require.Equal(t, current.Token(), again.Token())
		_, err = store.GetSessionByToken(t.Context(), old.Token())
		require.ErrorIs(t, err, session.ErrSessionNotFound)
		value, err := current.Get(t.Context(), "key")
		require.NoError(t, err)
		require.Nil(t, value)
		cookies := res.Result().Cookies()
		require.Len(t, cookies, 1)
		cookie := cookies[0]
		require.Equal(t, "r_session", cookie.Name)
		require.Equal(t, current.Token(), cookie.Value)
		require.Equal(t, "/", cookie.Path)
		require.True(t, cookie.HttpOnly)
		require.Equal(t, http.SameSiteLaxMode, cookie.SameSite)
		require.Equal(t, 28*24*60*60, cookie.MaxAge)
		require.WithinDuration(t, time.Now().Add(28*24*time.Hour), cookie.Expires, time.Second)

		time.Sleep(28*24*time.Hour + time.Nanosecond)
		c, res = request(current.Token())
		expired, err := Get(c, store)
		require.NoError(t, err)
		require.Nil(t, expired)
		_, err = store.GetSessionByToken(t.Context(), current.Token())
		require.ErrorIs(t, err, session.ErrSessionNotFound)
		cookies = res.Result().Cookies()
		require.Len(t, cookies, 1)
		require.Empty(t, cookies[0].Value)
		require.Equal(t, -1, cookies[0].MaxAge)
		require.True(t, cookies[0].Expires.Equal(time.Unix(0, 0)))
	})
}
