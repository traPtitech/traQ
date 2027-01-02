package session

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/synctest"
	"time"

	"github.com/gofrs/uuid"
	"github.com/labstack/echo/v5"
	"github.com/stretchr/testify/require"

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
