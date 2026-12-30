package session

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/labstack/echo/v5"
	"github.com/stretchr/testify/require"
)

func TestRenewSessionSetsSecureCookieFromConfig(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name   string
		secure bool
	}{
		{name: "https origin", secure: true},
		{name: "http origin", secure: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			store := NewMemorySessionStore(tc.secure)
			e := echo.New()
			req := httptest.NewRequest(http.MethodGet, "/", nil)
			rec := httptest.NewRecorder()
			c := e.NewContext(req, rec)

			_, err := store.RenewSession(c, uuid.Nil)
			require.NoError(t, err)

			cookies := rec.Result().Cookies()
			require.Len(t, cookies, 1)
			require.Equal(t, CookieName, cookies[0].Name)
			require.Equal(t, tc.secure, cookies[0].Secure)
		})
	}
}
