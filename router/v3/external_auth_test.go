package v3

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/labstack/echo/v5"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/traPtitech/traQ/router/auth"
	"github.com/traPtitech/traQ/router/session"
	"github.com/traPtitech/traQ/utils/random"
)

// 外部 traQ の応答だけを代替し、登録・再ログインと既存アカウントへの関連付けを確認する。
func TestExternalAuthCallback(t *testing.T) {
	t.Parallel()
	env := Setup(t, common1)
	externalID, name := random.AlphaNumeric(20), random.AlphaNumeric(16)
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v3/oauth2/token":
			fmt.Fprint(w, `{"access_token":"test","token_type":"Bearer"}`)
		case "/api/v3/users/me":
			fmt.Fprintf(w, `{"id":%q,"name":%q}`, externalID, name)
		default:
			http.NotFound(w, r)
		}
	}))
	defer remote.Close()
	p := auth.NewTraQProvider(env.Users, env.FM, zap.NewNop(), env.SessStore, auth.TraQProviderConfig{
		Origin: remote.URL, ClientID: "test", ClientSecret: "test", RegisterUserIfNotFound: true,
	})
	e := echo.New()
	e.GET("/login", p.LoginHandler)
	e.GET("/callback", p.CallbackHandler)
	callback := func(token string) *http.Response {
		t.Helper()
		login := httptest.NewRequest(http.MethodGet, "/login", nil)
		if token != "" {
			login.URL.RawQuery = "link=true"
			login.AddCookie(&http.Cookie{Name: session.CookieName, Value: token})
		}
		rr := httptest.NewRecorder()
		e.ServeHTTP(rr, login)
		require.Equal(t, http.StatusFound, rr.Code)
		location, err := rr.Result().Location()
		require.NoError(t, err)
		req := httptest.NewRequest(http.MethodGet, "/callback?code=test&state="+location.Query().Get("state"), nil)
		for _, c := range append(login.Cookies(), rr.Result().Cookies()...) {
			req.AddCookie(c)
		}
		rr = httptest.NewRecorder()
		e.ServeHTTP(rr, req)
		require.Equal(t, http.StatusFound, rr.Code, rr.Body.String())
		return rr.Result()
	}

	for range 2 {
		resp := callback("")
		linked, err := env.Users.GetByExternalID(t.Context(), auth.TraQProviderName, externalID)
		require.NoError(t, err)
		require.Equal(t, name, linked.GetName())
		require.Len(t, resp.Cookies(), 1)
		sess, err := env.SessStore.GetSessionByToken(t.Context(), resp.Cookies()[0].Value)
		require.NoError(t, err)
		require.Equal(t, linked.GetID(), sess.UserID())
	}
	linked, err := env.Users.GetByName(t.Context(), name)
	require.NoError(t, err)
	require.NoError(t, env.Users.UnlinkAccount(t.Context(), linked.GetID(), auth.TraQProviderName))
	existing := env.CreateUser(t, rand)
	callback(env.S(t, existing.GetID()))
	linked, err = env.Users.GetByExternalID(t.Context(), auth.TraQProviderName, externalID)
	require.NoError(t, err)
	require.Equal(t, existing.GetID(), linked.GetID())
}
