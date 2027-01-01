package session

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"github.com/labstack/echo/v5"
	"github.com/stretchr/testify/require"
)

func assertRenewSessionCookie(t *testing.T, store Store, secure bool) {
	t.Helper()

	e := echo.New()
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	rec := httptest.NewRecorder()
	c := e.NewContext(req, rec)

	s, err := store.RenewSession(c, uuid.Nil)
	require.NoError(t, err)
	require.NotNil(t, s)

	cookies := rec.Result().Cookies()
	require.Len(t, cookies, 1)
	cookie := cookies[0]

	require.Equal(t, CookieName, cookie.Name)
	require.Equal(t, s.Token(), cookie.Value)
	require.Equal(t, "/", cookie.Path)
	require.True(t, cookie.HttpOnly)
	require.Equal(t, http.SameSiteLaxMode, cookie.SameSite)
	require.Equal(t, sessionMaxAge+sessionKeepAge, cookie.MaxAge)
	require.WithinDuration(t, time.Now().Add(time.Duration(sessionMaxAge+sessionKeepAge)*time.Second), cookie.Expires, time.Minute)
	require.Equal(t, secure, cookie.Secure)
}

func assertRevokeSessionCookie(t *testing.T, store Store, token string, secure bool) {
	t.Helper()

	e := echo.New()
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.AddCookie(&http.Cookie{Name: CookieName, Value: token})
	rec := httptest.NewRecorder()
	c := e.NewContext(req, rec)

	require.NoError(t, store.RevokeSession(c))

	cookies := rec.Result().Cookies()
	require.Len(t, cookies, 1)
	cookie := cookies[0]

	require.Equal(t, CookieName, cookie.Name)
	require.Empty(t, cookie.Value)
	require.Equal(t, -1, cookie.MaxAge)
	require.True(t, cookie.Expires.Before(time.Unix(1, 0)))
	require.Equal(t, secure, cookie.Secure)
}

func TestMemorySessionStore_SecureCookie(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name   string
		secure bool
	}{
		{name: "https origin", secure: true},
		{name: "http origin", secure: false},
	} {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			store := NewMemorySessionStore(tc.secure)
			assertRenewSessionCookie(t, store, tc.secure)

			s, err := store.IssueSession(t.Context(), uuid.Nil, nil)
			require.NoError(t, err)
			assertRevokeSessionCookie(t, store, s.Token(), tc.secure)
		})
	}
}
