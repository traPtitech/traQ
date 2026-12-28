package oauth2

import (
	"context"
	"net/http"
	"net/url"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/router/session"
	userservice "github.com/traPtitech/traQ/service/user"
	"github.com/traPtitech/traQ/utils/optional"
	"github.com/traPtitech/traQ/utils/random"
)

func TestResponseType_valid(t *testing.T) {
	t.Parallel()

	cases := [][5]bool{
		{false, false, false, false},
		{true, false, false, true},
		{false, true, false, true},
		{false, false, true, true},
		{true, true, false, true},
		{true, false, true, false},
		{false, true, true, false},
		{true, true, true, false},
	}
	for _, v := range cases {
		rt := responseType{
			Code:  v[0],
			Token: v[1],
			None:  v[2],
		}
		assert.Equal(t, v[3], rt.valid())
	}
}

func TestHandlers_AuthorizationEndpointHandler(t *testing.T) {
	t.Parallel()
	t.Run("UUIDv4", func(tt *testing.T) {
		tt.Parallel()
		runAuthorizationEndpointTests(tt, true)
	})

	t.Run("UUIDv7", func(tt *testing.T) {
		tt.Parallel()
		runAuthorizationEndpointTests(tt, false)
	})
}

func runAuthorizationEndpointTests(t *testing.T, useUUIDV4 bool) {
	env := Setup(t, db2)
	defaultUser := env.CreateUser(t, rand, useUUIDV4)
	s := env.S(t, defaultUser.GetID())

	scopesRead := model.AccessScopes{}
	scopesRead.Add("read")

	var creatorID uuid.UUID
	if useUUIDV4 {
		creatorID = uuid.Must(uuid.NewV4())
	} else {
		creatorID = uuid.Must(uuid.NewV7())
	}

	client := &model.OAuth2Client{
		ID:           random.AlphaNumeric(36),
		Name:         "test client",
		Confidential: false,
		CreatorID:    creatorID,
		Secret:       random.AlphaNumeric(36),
		RedirectURI:  "http://example.com",
		Scopes:       scopesRead,
	}
	require.NoError(t, env.Repository.SaveClient(context.TODO(), client))

	t.Run("Success (prompt=none)", func(t *testing.T) {
		t.Parallel()
		assert := assert.New(t)
		user := env.CreateUser(t, rand, useUUIDV4)
		env.IssueToken(t, client, user.GetID(), false)
		e := env.R(t)
		res := e.POST("/oauth2/authorize").
			WithFormField("client_id", client.ID).
			WithFormField("response_type", "code").
			WithFormField("state", "state").
			WithFormField("prompt", "none").
			WithFormField("scope", "read").
			WithFormField("nonce", "nonce").
			WithCookie(session.CookieName, env.S(t, user.GetID())).
			Expect()

		res.Status(http.StatusFound)
		res.Header("Cache-Control").IsEqual("no-store")
		res.Header("Pragma").IsEqual("no-cache")
		loc, err := res.Raw().Location()
		if assert.NoError(err) {
			assert.Equal("state", loc.Query().Get("state"))
			assert.NotEmpty(loc.Query().Get("code"))
		}

		a, err := env.Repository.GetAuthorize(context.TODO(), loc.Query().Get("code"))
		if assert.NoError(err) {
			assert.Equal("nonce", a.Nonce)
		}
	})

	t.Run("Success (code)", func(t *testing.T) {
		t.Parallel()
		assert := assert.New(t)
		user := env.CreateUser(t, rand, useUUIDV4)
		env.IssueToken(t, client, user.GetID(), false)
		s := env.S(t, user.GetID())
		e := env.R(t)
		res := e.POST("/oauth2/authorize").
			WithFormField("client_id", client.ID).
			WithFormField("response_type", "code").
			WithFormField("state", "state").
			WithFormField("scope", "read write").
			WithFormField("nonce", "nonce").
			WithCookie(session.CookieName, s).
			Expect()

		res.Status(http.StatusFound)
		res.Header("Cache-Control").IsEqual("no-store")
		res.Header("Pragma").IsEqual("no-cache")
		loc, err := res.Raw().Location()
		if assert.NoError(err) {
			assert.Equal("state", loc.Query().Get("state"))
			assert.Equal(client.ID, loc.Query().Get("client_id"))
			assert.Equal("read", loc.Query().Get("scopes"))
		}

		se, err := env.SessStore.GetSessionByToken(context.TODO(), s)
		if assert.NoError(err) {
			v, err := se.Get(context.TODO(), oauth2ContextSession)
			assert.NoError(err)
			assert.Equal("state", v.(authorizeRequest).State)
		}
	})

	t.Run("Success (GET)", func(t *testing.T) {
		t.Parallel()
		assert := assert.New(t)
		user := env.CreateUser(t, rand, useUUIDV4)
		env.IssueToken(t, client, user.GetID(), false)
		s := env.S(t, user.GetID())
		e := env.R(t)
		res := e.GET("/oauth2/authorize").
			WithQuery("client_id", client.ID).
			WithQuery("response_type", "code").
			WithQuery("state", "state").
			WithQuery("scope", "read write").
			WithQuery("nonce", "nonce").
			WithCookie(session.CookieName, s).
			Expect()

		res.Status(http.StatusFound)
		res.Header("Cache-Control").IsEqual("no-store")
		res.Header("Pragma").IsEqual("no-cache")
		loc, err := res.Raw().Location()
		if assert.NoError(err) {
			assert.Equal("state", loc.Query().Get("state"))
			assert.Equal(client.ID, loc.Query().Get("client_id"))
			assert.Equal("read", loc.Query().Get("scopes"))
		}

		se, err := env.SessStore.GetSessionByToken(context.TODO(), s)
		if assert.NoError(err) {
			v, err := se.Get(context.TODO(), oauth2ContextSession)
			assert.NoError(err)
			assert.Equal("state", v.(authorizeRequest).State)
		}
	})

	t.Run("Success With PKCE", func(t *testing.T) {
		t.Parallel()
		assert := assert.New(t)
		user := env.CreateUser(t, rand, useUUIDV4)
		env.IssueToken(t, client, user.GetID(), false)
		s := env.S(t, user.GetID())
		e := env.R(t)
		res := e.POST("/oauth2/authorize").
			WithFormField("client_id", client.ID).
			WithFormField("response_type", "code").
			WithFormField("state", "state").
			WithFormField("nonce", "nonce").
			WithFormField("scope", "read write").
			WithFormField("code_challenge_method", "S256").
			WithFormField("code_challenge", "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM").
			WithCookie(session.CookieName, s).
			Expect()

		res.Status(http.StatusFound)
		res.Header("Cache-Control").IsEqual("no-store")
		res.Header("Pragma").IsEqual("no-cache")
		loc, err := res.Raw().Location()
		if assert.NoError(err) {
			assert.Equal("state", loc.Query().Get("state"))
			assert.Equal(client.ID, loc.Query().Get("client_id"))
			assert.Equal("read", loc.Query().Get("scopes"))
		}

		se, err := env.SessStore.GetSessionByToken(context.TODO(), s)
		if assert.NoError(err) {
			v, err := se.Get(context.TODO(), oauth2ContextSession)
			assert.NoError(err)
			assert.Equal("state", v.(authorizeRequest).State)
			assert.Equal("E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM", v.(authorizeRequest).CodeChallenge)
		}
	})

	t.Run("Success with arbitrary loopback redirect port", func(t *testing.T) {
		t.Parallel()
		user := env.CreateUser(t, rand, useUUIDV4)
		loopbackClient := &model.OAuth2Client{
			ID:           random.AlphaNumeric(36),
			Name:         "loopback client",
			Confidential: false,
			CreatorID:    creatorID,
			Secret:       random.AlphaNumeric(36),
			RedirectURI:  "http://127.0.0.1/callback",
			Scopes:       scopesRead,
		}
		require.NoError(t, env.Repository.SaveClient(context.TODO(), loopbackClient))
		env.IssueToken(t, loopbackClient, user.GetID(), false)

		const requestedRedirectURI = "http://127.0.0.1:49152/callback"
		e := env.R(t)
		res := e.POST("/oauth2/authorize").
			WithFormField("client_id", loopbackClient.ID).
			WithFormField("response_type", "code").
			WithFormField("redirect_uri", requestedRedirectURI).
			WithFormField("prompt", "none").
			WithCookie(session.CookieName, env.S(t, user.GetID())).
			Expect()

		res.Status(http.StatusFound)
		loc, err := res.Raw().Location()
		require.NoError(t, err)
		assert.Equal(t, "127.0.0.1:49152", loc.Host)
		assert.Equal(t, "/callback", loc.Path)
		assert.NotEmpty(t, loc.Query().Get("code"))

		authorize, err := env.Repository.GetAuthorize(context.TODO(), loc.Query().Get("code"))
		require.NoError(t, err)
		assert.Equal(t, requestedRedirectURI, authorize.RedirectURI)
	})

	t.Run("Success with private-use URI scheme redirect and PKCE", func(t *testing.T) {
		t.Parallel()
		user := env.CreateUser(t, rand, useUUIDV4)
		nativeClient := &model.OAuth2Client{
			ID:           random.AlphaNumeric(36),
			Name:         "native client",
			Confidential: false,
			CreatorID:    creatorID,
			Secret:       random.AlphaNumeric(36),
			RedirectURI:  "com.example.app:/oauth2redirect",
			Scopes:       scopesRead,
		}
		require.NoError(t, env.Repository.SaveClient(context.TODO(), nativeClient))

		e := env.R(t)
		res := e.POST("/oauth2/authorize").
			WithFormField("client_id", nativeClient.ID).
			WithFormField("response_type", "code").
			WithFormField("redirect_uri", nativeClient.RedirectURI).
			WithFormField("state", "state").
			WithFormField("code_challenge_method", "S256").
			WithFormField("code_challenge", "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM").
			WithCookie(session.CookieName, env.S(t, user.GetID())).
			Expect()

		res.Status(http.StatusFound)
		loc, err := res.Raw().Location()
		require.NoError(t, err)
		assert.Equal(t, "/consent", loc.Path)
		assert.Equal(t, nativeClient.ID, loc.Query().Get("client_id"))
	})

	t.Run("Found (private-use URI scheme redirect without PKCE)", func(t *testing.T) {
		t.Parallel()
		nativeClient := &model.OAuth2Client{
			ID:           random.AlphaNumeric(36),
			Name:         "native client",
			Confidential: false,
			CreatorID:    creatorID,
			Secret:       random.AlphaNumeric(36),
			RedirectURI:  "com.example.app:/oauth2redirect",
			Scopes:       scopesRead,
		}
		require.NoError(t, env.Repository.SaveClient(context.TODO(), nativeClient))

		for name, form := range map[string]map[string]string{
			"no code challenge": {},
			"plain method":      {"code_challenge_method": "plain", "code_challenge": "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM"},
			"no method":         {"code_challenge": "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM"},
		} {
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				e := env.R(t)
				req := e.POST("/oauth2/authorize").
					WithFormField("client_id", nativeClient.ID).
					WithFormField("response_type", "code").
					WithFormField("state", "state").
					WithCookie(session.CookieName, s)
				for k, v := range form {
					req = req.WithFormField(k, v)
				}
				res := req.Expect()

				res.Status(http.StatusFound)
				loc, err := res.Raw().Location()
				require.NoError(t, err)
				assert.Equal(t, "com.example.app", loc.Scheme)
				assert.Equal(t, "/oauth2redirect", loc.Path)
				assert.Equal(t, errInvalidRequest, loc.Query().Get("error"))
				assert.Equal(t, "state", loc.Query().Get("state"))
				assert.Empty(t, loc.Query().Get("code"))
			})
		}
	})

	t.Run("Found (legacy non reverse domain scheme redirect without PKCE)", func(t *testing.T) {
		t.Parallel()
		legacyClient := &model.OAuth2Client{
			ID:           random.AlphaNumeric(36),
			Name:         "legacy native client",
			Confidential: false,
			CreatorID:    creatorID,
			Secret:       random.AlphaNumeric(36),
			RedirectURI:  "myapp:1234",
			Scopes:       scopesRead,
		}
		require.NoError(t, env.Repository.SaveClient(context.TODO(), legacyClient))

		e := env.R(t)
		res := e.POST("/oauth2/authorize").
			WithFormField("client_id", legacyClient.ID).
			WithFormField("response_type", "code").
			WithCookie(session.CookieName, s).
			Expect()

		res.Status(http.StatusFound)
		loc, err := res.Raw().Location()
		require.NoError(t, err)
		assert.Equal(t, "myapp", loc.Scheme)
		assert.Equal(t, errInvalidRequest, loc.Query().Get("error"))
		assert.Empty(t, loc.Query().Get("code"))
	})

	t.Run("Found (prompt=none with private-use URI scheme redirect)", func(t *testing.T) {
		t.Parallel()
		user := env.CreateUser(t, rand, useUUIDV4)
		nativeClient := &model.OAuth2Client{
			ID:           random.AlphaNumeric(36),
			Name:         "native client",
			Confidential: false,
			CreatorID:    creatorID,
			Secret:       random.AlphaNumeric(36),
			RedirectURI:  "com.example.app:/oauth2redirect",
			Scopes:       scopesRead,
		}
		require.NoError(t, env.Repository.SaveClient(context.TODO(), nativeClient))
		// 過去に同意済みでも自動で認可しない
		env.IssueToken(t, nativeClient, user.GetID(), false)

		e := env.R(t)
		res := e.POST("/oauth2/authorize").
			WithFormField("client_id", nativeClient.ID).
			WithFormField("response_type", "code").
			WithFormField("prompt", "none").
			WithFormField("scope", "read").
			WithFormField("code_challenge_method", "S256").
			WithFormField("code_challenge", "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM").
			WithCookie(session.CookieName, env.S(t, user.GetID())).
			Expect()

		res.Status(http.StatusFound)
		loc, err := res.Raw().Location()
		require.NoError(t, err)
		assert.Equal(t, "com.example.app", loc.Scheme)
		assert.Equal(t, errConsentRequired, loc.Query().Get("error"))
		assert.Empty(t, loc.Query().Get("code"))
	})

	t.Run("Bad Request", func(t *testing.T) {
		t.Parallel()
		e := env.R(t)
		res := e.POST("/oauth2/authorize").
			WithForm(map[string]interface{}{}).
			WithCookie(session.CookieName, s).
			Expect()
		res.Status(http.StatusBadRequest)
		res.Header("Cache-Control").IsEqual("no-store")
		res.Header("Pragma").IsEqual("no-cache")
	})

	t.Run("Bad Request (no client)", func(t *testing.T) {
		t.Parallel()
		e := env.R(t)
		res := e.POST("/oauth2/authorize").
			WithFormField("client_id", "").
			WithCookie(session.CookieName, s).
			Expect()
		res.Status(http.StatusBadRequest)
		res.Header("Cache-Control").IsEqual("no-store")
		res.Header("Pragma").IsEqual("no-cache")
	})

	t.Run("Bad Request (unknown client)", func(t *testing.T) {
		t.Parallel()
		e := env.R(t)
		res := e.POST("/oauth2/authorize").
			WithFormField("client_id", "unknown").
			WithCookie(session.CookieName, s).
			Expect()
		res.Status(http.StatusBadRequest)
		res.Header("Cache-Control").IsEqual("no-store")
		res.Header("Pragma").IsEqual("no-cache")
	})

	t.Run("Bad Request (different redirect uri)", func(t *testing.T) {
		t.Parallel()
		e := env.R(t)
		res := e.POST("/oauth2/authorize").
			WithFormField("client_id", client.ID).
			WithFormField("redirect_uri", "http://example2.com").
			WithCookie(session.CookieName, s).
			Expect()
		res.Status(http.StatusBadRequest)
		res.Header("Cache-Control").IsEqual("no-store")
		res.Header("Pragma").IsEqual("no-cache")
	})

	t.Run("Found (invalid pkce method)", func(t *testing.T) {
		t.Parallel()
		assert := assert.New(t)
		e := env.R(t)
		res := e.POST("/oauth2/authorize").
			WithFormField("client_id", client.ID).
			WithFormField("code_challenge_method", "S256").
			WithFormField("code_challenge", "ああああ").
			WithCookie(session.CookieName, s).
			Expect()
		res.Status(http.StatusFound)
		res.Header("Cache-Control").IsEqual("no-store")
		res.Header("Pragma").IsEqual("no-cache")
		loc, err := res.Raw().Location()
		if assert.NoError(err) {
			assert.Equal(errInvalidRequest, loc.Query().Get("error"))
		}
	})

	t.Run("Found (invalid scope)", func(t *testing.T) {
		t.Parallel()
		assert := assert.New(t)
		e := env.R(t)
		res := e.POST("/oauth2/authorize").
			WithFormField("client_id", client.ID).
			WithFormField("scope", "あいうえお").
			WithCookie(session.CookieName, s).
			Expect()
		res.Status(http.StatusFound)
		res.Header("Cache-Control").IsEqual("no-store")
		res.Header("Pragma").IsEqual("no-cache")
		loc, err := res.Raw().Location()
		if assert.NoError(err) {
			assert.Equal(errInvalidScope, loc.Query().Get("error"))
		}
	})

	t.Run("Found (no valid scope)", func(t *testing.T) {
		t.Parallel()
		assert := assert.New(t)
		e := env.R(t)
		res := e.POST("/oauth2/authorize").
			WithFormField("client_id", client.ID).
			WithFormField("scope", "write").
			WithCookie(session.CookieName, s).
			Expect()
		res.Status(http.StatusFound)
		res.Header("Cache-Control").IsEqual("no-store")
		res.Header("Pragma").IsEqual("no-cache")
		loc, err := res.Raw().Location()
		if assert.NoError(err) {
			assert.Equal(errInvalidScope, loc.Query().Get("error"))
		}
	})

	t.Run("Found (unknown response_type)", func(t *testing.T) {
		t.Parallel()
		assert := assert.New(t)
		e := env.R(t)
		res := e.POST("/oauth2/authorize").
			WithFormField("client_id", client.ID).
			WithFormField("response_type", "aiueo").
			WithCookie(session.CookieName, s).
			Expect()
		res.Status(http.StatusFound)
		res.Header("Cache-Control").IsEqual("no-store")
		res.Header("Pragma").IsEqual("no-cache")
		loc, err := res.Raw().Location()
		if assert.NoError(err) {
			assert.Equal(errUnsupportedResponseType, loc.Query().Get("error"))
		}
	})

	t.Run("Found (invalid response_type)", func(t *testing.T) {
		t.Parallel()
		assert := assert.New(t)
		e := env.R(t)
		res := e.POST("/oauth2/authorize").
			WithFormField("client_id", client.ID).
			WithFormField("response_type", "code token none").
			WithCookie(session.CookieName, s).
			Expect()
		res.Status(http.StatusFound)
		res.Header("Cache-Control").IsEqual("no-store")
		res.Header("Pragma").IsEqual("no-cache")
		loc, err := res.Raw().Location()
		if assert.NoError(err) {
			assert.Equal(errUnsupportedResponseType, loc.Query().Get("error"))
		}
	})

	t.Run("Found (GET, code with no session)", func(t *testing.T) {
		t.Parallel()
		assert := assert.New(t)
		e := env.R(t)
		res := e.GET("/oauth2/authorize").
			WithQuery("client_id", client.ID).
			WithQuery("response_type", "code").
			WithQuery("state", "state").
			WithQuery("scope", "read write").
			WithQuery("nonce", "nonce").
			Expect()

		res.Status(http.StatusFound)
		res.Header("Cache-Control").IsEqual("no-store")
		res.Header("Pragma").IsEqual("no-cache")
		loc, err := res.Raw().Location()
		if assert.NoError(err) {
			assert.Equal("/login", loc.Path)
			redirectURL, err := url.Parse(loc.Query().Get("redirect"))
			if assert.NoError(err) {
				assert.Equal("/oauth2/authorize", redirectURL.Path)
				assert.Equal(client.ID, redirectURL.Query().Get("client_id"))
				assert.Equal("code", redirectURL.Query().Get("response_type"))
				assert.Equal("state", redirectURL.Query().Get("state"))
				assert.Equal("read write", redirectURL.Query().Get("scope"))
				assert.Equal("nonce", redirectURL.Query().Get("nonce"))
			}
		}
	})

	t.Run("Found (code with no session)", func(t *testing.T) {
		t.Parallel()
		assert := assert.New(t)
		e := env.R(t)
		res := e.POST("/oauth2/authorize").
			WithFormField("client_id", client.ID).
			WithFormField("response_type", "code").
			WithFormField("state", "state").
			WithFormField("scope", "read write").
			WithFormField("nonce", "nonce").
			Expect()

		res.Status(http.StatusFound)
		res.Header("Cache-Control").IsEqual("no-store")
		res.Header("Pragma").IsEqual("no-cache")
		loc, err := res.Raw().Location()
		if assert.NoError(err) {
			assert.Equal("/login", loc.Path)
			redirectURL, err := url.Parse(loc.Query().Get("redirect"))
			if assert.NoError(err) {
				assert.Equal("/oauth2/authorize", redirectURL.Path)
				assert.Equal(client.ID, redirectURL.Query().Get("client_id"))
				assert.Equal("code", redirectURL.Query().Get("response_type"))
				assert.Equal("state", redirectURL.Query().Get("state"))
				assert.Equal("read write", redirectURL.Query().Get("scope"))
				assert.Equal("nonce", redirectURL.Query().Get("nonce"))
			}
		}
	})

	t.Run("Found (prompt=none with no session)", func(t *testing.T) {
		t.Parallel()
		assert := assert.New(t)
		e := env.R(t)
		res := e.POST("/oauth2/authorize").
			WithFormField("client_id", client.ID).
			WithFormField("response_type", "code").
			WithFormField("prompt", "none").
			Expect()
		res.Status(http.StatusFound)
		res.Header("Cache-Control").IsEqual("no-store")
		res.Header("Pragma").IsEqual("no-cache")
		loc, err := res.Raw().Location()
		if assert.NoError(err) {
			assert.Equal(errLoginRequired, loc.Query().Get("error"))
		}
	})

	t.Run("Found (prompt=none without consent)", func(t *testing.T) {
		t.Parallel()
		assert := assert.New(t)
		e := env.R(t)
		res := e.POST("/oauth2/authorize").
			WithFormField("client_id", client.ID).
			WithFormField("response_type", "code").
			WithFormField("prompt", "none").
			WithCookie(session.CookieName, s).
			Expect()
		res.Status(http.StatusFound)
		res.Header("Cache-Control").IsEqual("no-store")
		res.Header("Pragma").IsEqual("no-cache")
		loc, err := res.Raw().Location()
		if assert.NoError(err) {
			assert.Equal(errConsentRequired, loc.Query().Get("error"))
		}
	})

	t.Run("Found (prompt=none with empty scope and partial consent)", func(t *testing.T) {
		t.Parallel()
		assert := assert.New(t)
		user := env.CreateUser(t, rand, useUUIDV4)
		scopesReadWrite := model.AccessScopes{}
		scopesReadWrite.Add("read", "write")
		clientReadWrite := &model.OAuth2Client{
			ID:           random.AlphaNumeric(36),
			Name:         "test client",
			Confidential: false,
			CreatorID:    creatorID,
			Secret:       random.AlphaNumeric(36),
			RedirectURI:  "http://example.com",
			Scopes:       scopesReadWrite,
		}
		require.NoError(t, env.Repository.SaveClient(context.TODO(), clientReadWrite))
		_, err := env.Repository.IssueToken(context.TODO(), clientReadWrite, user.GetID(), clientReadWrite.RedirectURI, scopesRead, 1000, false)
		require.NoError(t, err)

		e := env.R(t)
		res := e.POST("/oauth2/authorize").
			WithFormField("client_id", clientReadWrite.ID).
			WithFormField("response_type", "code").
			WithFormField("prompt", "none").
			WithFormField("scope", "").
			WithCookie(session.CookieName, env.S(t, user.GetID())).
			Expect()
		res.Status(http.StatusFound)
		res.Header("Cache-Control").IsEqual("no-store")
		res.Header("Pragma").IsEqual("no-cache")
		loc, err := res.Raw().Location()
		if assert.NoError(err) {
			assert.Equal(errConsentRequired, loc.Query().Get("error"))
		}
	})

	t.Run("Found (invalid prompt)", func(t *testing.T) {
		t.Parallel()
		assert := assert.New(t)
		e := env.R(t)
		res := e.POST("/oauth2/authorize").
			WithFormField("client_id", client.ID).
			WithFormField("response_type", "code").
			WithFormField("prompt", "ああああ").
			WithCookie(session.CookieName, s).
			Expect()
		res.Status(http.StatusFound)
		res.Header("Cache-Control").IsEqual("no-store")
		res.Header("Pragma").IsEqual("no-cache")
		loc, err := res.Raw().Location()
		if assert.NoError(err) {
			assert.Equal(errInvalidRequest, loc.Query().Get("error"))
		}
	})

	t.Run("Found (prompt=none with broader scope)", func(t *testing.T) {
		t.Parallel()
		assert := assert.New(t)
		user := env.CreateUser(t, rand, useUUIDV4)
		_, err := env.Repository.IssueToken(context.TODO(), client, user.GetID(), client.RedirectURI, scopesRead, 1000, false)
		require.NoError(t, err)
		e := env.R(t)
		res := e.POST("/oauth2/authorize").
			WithFormField("client_id", client.ID).
			WithFormField("response_type", "code").
			WithFormField("prompt", "none").
			WithFormField("scope", "read write").
			WithCookie(session.CookieName, env.S(t, user.GetID())).
			Expect()
		res.Status(http.StatusFound)
		res.Header("Cache-Control").IsEqual("no-store")
		res.Header("Pragma").IsEqual("no-cache")
		loc, err := res.Raw().Location()
		if assert.NoError(err) {
			assert.Equal(errConsentRequired, loc.Query().Get("error"))
		}
	})

	t.Run("Forbidden (client without redirect uri)", func(t *testing.T) {
		t.Parallel()

		var creatorID uuid.UUID
		if useUUIDV4 {
			creatorID = uuid.Must(uuid.NewV4())
		} else {
			creatorID = uuid.Must(uuid.NewV7())
		}

		scopes := model.AccessScopes{}
		scopes.Add("read", "write")
		client := &model.OAuth2Client{
			ID:           random.AlphaNumeric(36),
			Name:         "test client",
			Confidential: false,
			CreatorID:    creatorID,
			Secret:       random.AlphaNumeric(36),
			Scopes:       scopes,
		}
		require.NoError(t, env.Repository.SaveClient(context.TODO(), client))

		e := env.R(t)
		res := e.POST("/oauth2/authorize").
			WithFormField("client_id", client.ID).
			WithCookie(session.CookieName, s).
			Expect()
		res.Status(http.StatusForbidden)
		res.Header("Cache-Control").IsEqual("no-store")
		res.Header("Pragma").IsEqual("no-cache")
	})

	t.Run("Found (valid session but deactivated account)", func(t *testing.T) {
		t.Parallel()
		assert := assert.New(t)
		user := env.CreateUser(t, rand, useUUIDV4)
		err := env.Users.Update(context.TODO(), user.GetID(), userservice.UpdateArgs{UserState: optional.From(model.UserAccountStatusDeactivated)})
		require.NoError(t, err)

		env.IssueToken(t, client, user.GetID(), false)
		s := env.S(t, user.GetID())
		e := env.R(t)
		res := e.GET("/oauth2/authorize").
			WithQuery("client_id", client.ID).
			WithQuery("response_type", "code").
			WithQuery("state", "state").
			WithQuery("scope", "read write").
			WithQuery("nonce", "nonce").
			WithCookie(session.CookieName, s).
			Expect()
		res.Status(http.StatusFound)
		res.Header("Cache-Control").IsEqual("no-store")
		res.Header("Pragma").IsEqual("no-cache")
		loc, err := res.Raw().Location()
		if assert.NoError(err) {
			assert.Equal(errAccessDenied, loc.Query().Get("error"))
		}
	})
}

func TestHandlers_AuthorizationDecideHandler(t *testing.T) {
	t.Parallel()
	t.Run("UUIDv4", func(tt *testing.T) {
		tt.Parallel()
		runAuthorizationDecideHandlerTests(tt, true)
	})

	t.Run("UUIDv7", func(tt *testing.T) {
		tt.Parallel()
		runAuthorizationDecideHandlerTests(tt, false)
	})
}

func runAuthorizationDecideHandlerTests(t *testing.T, useUUIDV4 bool) {
	env := Setup(t, db2)
	user := env.CreateUser(t, rand, useUUIDV4)
	s := env.S(t, user.GetID())

	scopesRead := model.AccessScopes{}
	scopesRead.Add("read")
	scopesReadWrite := model.AccessScopes{}
	scopesReadWrite.Add("read", "write")

	var creatorID uuid.UUID
	if useUUIDV4 {
		creatorID = uuid.Must(uuid.NewV4())
	} else {
		creatorID = uuid.Must(uuid.NewV7())
	}

	client := &model.OAuth2Client{
		ID:           random.AlphaNumeric(36),
		Name:         "test client",
		Confidential: true,
		CreatorID:    creatorID,
		Secret:       random.AlphaNumeric(36),
		RedirectURI:  "http://example.com",
		Scopes:       scopesRead,
	}
	require.NoError(t, env.Repository.SaveClient(context.TODO(), client))

	MakeDecideSession := func(t *testing.T, uid uuid.UUID, client *model.OAuth2Client, opts ...func(*authorizeRequest)) string {
		req := authorizeRequest{
			ResponseType: "code",
			ClientID:     client.ID,
			RedirectURI:  client.RedirectURI,
			Scopes:       scopesReadWrite,
			ValidScopes:  scopesRead,
			State:        "state",
			Types:        responseType{Code: true},
			AccessTime:   time.Now(),
			Nonce:        "nonce",
		}
		for _, opt := range opts {
			opt(&req)
		}
		s, err := env.SessStore.IssueSession(context.TODO(), uid, map[string]interface{}{
			oauth2ContextSession: req,
		})
		require.NoError(t, err)

		return s.Token()
	}

	t.Run("Success", func(t *testing.T) {
		t.Parallel()
		assert := assert.New(t)
		e := env.R(t)
		res := e.POST("/oauth2/authorize/decide").
			WithFormField("submit", "approve").
			WithCookie(session.CookieName, MakeDecideSession(t, user.GetID(), client)).
			Expect()

		res.Status(http.StatusFound)
		res.Header("Cache-Control").IsEqual("no-store")
		res.Header("Pragma").IsEqual("no-cache")
		loc, err := res.Raw().Location()
		if assert.NoError(err) {
			assert.Equal("state", loc.Query().Get("state"))
			assert.NotEmpty(loc.Query().Get("code"))
		}

		a, err := env.Repository.GetAuthorize(context.TODO(), loc.Query().Get("code"))
		if assert.NoError(err) {
			assert.Equal("nonce", a.Nonce)
		}
	})

	t.Run("Success with arbitrary loopback redirect port", func(t *testing.T) {
		t.Parallel()
		loopbackClient := &model.OAuth2Client{
			ID:           random.AlphaNumeric(36),
			Name:         "loopback client",
			Confidential: false,
			CreatorID:    creatorID,
			Secret:       random.AlphaNumeric(36),
			RedirectURI:  "http://[::1]/callback",
			Scopes:       scopesRead,
		}
		require.NoError(t, env.Repository.SaveClient(context.TODO(), loopbackClient))

		const requestedRedirectURI = "http://[::1]:49152/callback"
		decideSession, err := env.SessStore.IssueSession(context.TODO(), user.GetID(), map[string]interface{}{
			oauth2ContextSession: authorizeRequest{
				ResponseType: "code",
				ClientID:     loopbackClient.ID,
				RedirectURI:  requestedRedirectURI,
				Scopes:       scopesRead,
				ValidScopes:  scopesRead,
				State:        "state",
				Types:        responseType{Code: true},
				AccessTime:   time.Now(),
			},
		})
		require.NoError(t, err)

		e := env.R(t)
		res := e.POST("/oauth2/authorize/decide").
			WithFormField("submit", "approve").
			WithCookie(session.CookieName, decideSession.Token()).
			Expect()

		res.Status(http.StatusFound)
		loc, err := res.Raw().Location()
		require.NoError(t, err)
		assert.Equal(t, "[::1]:49152", loc.Host)
		assert.Equal(t, "/callback", loc.Path)
		assert.NotEmpty(t, loc.Query().Get("code"))

		authorize, err := env.Repository.GetAuthorize(context.TODO(), loc.Query().Get("code"))
		require.NoError(t, err)
		assert.Equal(t, requestedRedirectURI, authorize.RedirectURI)
	})

	t.Run("Success with private-use URI scheme redirect", func(t *testing.T) {
		t.Parallel()
		nativeClient := &model.OAuth2Client{
			ID:           random.AlphaNumeric(36),
			Name:         "native client",
			Confidential: false,
			CreatorID:    creatorID,
			Secret:       random.AlphaNumeric(36),
			RedirectURI:  "com.example.app:/oauth2redirect",
			Scopes:       scopesRead,
		}
		require.NoError(t, env.Repository.SaveClient(context.TODO(), nativeClient))

		e := env.R(t)
		res := e.POST("/oauth2/authorize/decide").
			WithFormField("submit", "approve").
			WithCookie(session.CookieName, MakeDecideSession(t, user.GetID(), nativeClient, func(req *authorizeRequest) {
				req.CodeChallenge = "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM"
				req.CodeChallengeMethod = "S256"
			})).
			Expect()

		res.Status(http.StatusFound)
		loc, err := res.Raw().Location()
		require.NoError(t, err)
		assert.Equal(t, "com.example.app", loc.Scheme)
		assert.Equal(t, "/oauth2redirect", loc.Path)
		assert.Equal(t, "state", loc.Query().Get("state"))
		assert.NotEmpty(t, loc.Query().Get("code"))
	})

	t.Run("Found (private-use URI scheme redirect without PKCE)", func(t *testing.T) {
		t.Parallel()
		nativeClient := &model.OAuth2Client{
			ID:           random.AlphaNumeric(36),
			Name:         "native client",
			Confidential: false,
			CreatorID:    creatorID,
			Secret:       random.AlphaNumeric(36),
			RedirectURI:  "com.example.app:/oauth2redirect",
			Scopes:       scopesRead,
		}
		require.NoError(t, env.Repository.SaveClient(context.TODO(), nativeClient))

		// redirect_uriを省略した認可リクエストの後に、コールバックURLが独自スキームに変更された場合
		e := env.R(t)
		res := e.POST("/oauth2/authorize/decide").
			WithFormField("submit", "approve").
			WithCookie(session.CookieName, MakeDecideSession(t, user.GetID(), nativeClient, func(req *authorizeRequest) {
				req.RedirectURI = ""
			})).
			Expect()

		res.Status(http.StatusFound)
		loc, err := res.Raw().Location()
		require.NoError(t, err)
		assert.Equal(t, "com.example.app", loc.Scheme)
		assert.Equal(t, errInvalidRequest, loc.Query().Get("error"))
		assert.Empty(t, loc.Query().Get("code"))
	})

	t.Run("Bad Request (No form)", func(t *testing.T) {
		t.Parallel()
		e := env.R(t)
		res := e.POST("/oauth2/authorize/decide").
			WithForm(map[string]interface{}{}).
			WithCookie(session.CookieName, MakeDecideSession(t, user.GetID(), client)).
			Expect()

		res.Status(http.StatusBadRequest)
		res.Header("Cache-Control").IsEqual("no-store")
		res.Header("Pragma").IsEqual("no-cache")
	})

	t.Run("Forbidden (No oauth2ContextSession)", func(t *testing.T) {
		t.Parallel()
		e := env.R(t)
		res := e.POST("/oauth2/authorize/decide").
			WithFormField("submit", "approve").
			WithCookie(session.CookieName, s).
			Expect()

		res.Status(http.StatusForbidden)
		res.Header("Cache-Control").IsEqual("no-store")
		res.Header("Pragma").IsEqual("no-cache")
	})

	t.Run("Bad Request (client not found)", func(t *testing.T) {
		t.Parallel()
		e := env.R(t)
		res := e.POST("/oauth2/authorize/decide").
			WithFormField("submit", "approve").
			WithCookie(session.CookieName, MakeDecideSession(t, user.GetID(), &model.OAuth2Client{ID: "aaaa"})).
			Expect()

		res.Status(http.StatusBadRequest)
		res.Header("Cache-Control").IsEqual("no-store")
		res.Header("Pragma").IsEqual("no-cache")
	})

	t.Run("Forbidden (client without redirect uri", func(t *testing.T) {
		t.Parallel()

		var creatorID uuid.UUID
		if useUUIDV4 {
			creatorID = uuid.Must(uuid.NewV4())
		} else {
			creatorID = uuid.Must(uuid.NewV7())
		}

		client := &model.OAuth2Client{
			ID:           random.AlphaNumeric(36),
			Name:         "test client",
			Confidential: true,
			CreatorID:    creatorID,
			Secret:       random.AlphaNumeric(36),
			Scopes:       scopesRead,
		}
		require.NoError(t, env.Repository.SaveClient(context.TODO(), client))
		e := env.R(t)
		res := e.POST("/oauth2/authorize/decide").
			WithFormField("submit", "approve").
			WithCookie(session.CookieName, MakeDecideSession(t, user.GetID(), client)).
			Expect()

		res.Status(http.StatusForbidden)
		res.Header("Cache-Control").IsEqual("no-store")
		res.Header("Pragma").IsEqual("no-cache")
	})

	t.Run("Found (deny)", func(t *testing.T) {
		t.Parallel()
		assert := assert.New(t)
		e := env.R(t)
		res := e.POST("/oauth2/authorize/decide").
			WithFormField("submit", "deny").
			WithCookie(session.CookieName, MakeDecideSession(t, user.GetID(), client)).
			Expect()

		res.Status(http.StatusFound)
		res.Header("Cache-Control").IsEqual("no-store")
		res.Header("Pragma").IsEqual("no-cache")
		loc, err := res.Raw().Location()
		if assert.NoError(err) {
			assert.Equal(errAccessDenied, loc.Query().Get("error"))
		}
	})

	t.Run("Found (unsupported response type)", func(t *testing.T) {
		t.Parallel()
		assert := assert.New(t)
		s, err := env.SessStore.IssueSession(context.TODO(), user.GetID(), map[string]interface{}{
			oauth2ContextSession: authorizeRequest{
				ResponseType: "code",
				ClientID:     client.ID,
				RedirectURI:  client.RedirectURI,
				Scopes:       scopesReadWrite,
				ValidScopes:  scopesRead,
				State:        "state",
				AccessTime:   time.Now(),
			},
		})
		require.NoError(t, err)

		e := env.R(t)
		res := e.POST("/oauth2/authorize/decide").
			WithFormField("submit", "approve").
			WithCookie(session.CookieName, s.Token()).
			Expect()

		res.Status(http.StatusFound)
		res.Header("Cache-Control").IsEqual("no-store")
		res.Header("Pragma").IsEqual("no-cache")
		loc, err := res.Raw().Location()
		if assert.NoError(err) {
			assert.Equal(errUnsupportedResponseType, loc.Query().Get("error"))
		}
	})

	t.Run("Found (timeout)", func(t *testing.T) {
		t.Parallel()
		assert := assert.New(t)
		s, err := env.SessStore.IssueSession(context.TODO(), user.GetID(), map[string]interface{}{
			oauth2ContextSession: authorizeRequest{
				ResponseType: "code",
				ClientID:     client.ID,
				RedirectURI:  client.RedirectURI,
				Scopes:       scopesReadWrite,
				ValidScopes:  scopesRead,
				State:        "state",
				AccessTime:   time.Now().Add(-6 * time.Minute),
			},
		})
		require.NoError(t, err)

		e := env.R(t)
		res := e.POST("/oauth2/authorize/decide").
			WithFormField("submit", "approve").
			WithCookie(session.CookieName, s.Token()).
			Expect()

		res.Status(http.StatusFound)
		res.Header("Cache-Control").IsEqual("no-store")
		res.Header("Pragma").IsEqual("no-cache")
		loc, err := res.Raw().Location()
		if assert.NoError(err) {
			assert.Equal(errAccessDenied, loc.Query().Get("error"))
		}
	})
}

func TestRedirectURIMatches(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		registered string
		requested  string
		want       bool
	}{
		{
			name:       "exact match",
			registered: "https://example.com/callback",
			requested:  "https://example.com/callback",
			want:       true,
		},
		{
			name:       "IPv4 loopback with arbitrary port",
			registered: "http://127.0.0.1/callback",
			requested:  "http://127.0.0.1:49152/callback",
			want:       true,
		},
		{
			name:       "IPv6 loopback with arbitrary port",
			registered: "http://[::1]:8080/callback",
			requested:  "http://[::1]:49152/callback",
			want:       true,
		},
		{
			name:       "different loopback IP",
			registered: "http://127.0.0.1/callback",
			requested:  "http://127.0.0.2:49152/callback",
			want:       false,
		},
		{
			name:       "localhost is not an IP literal",
			registered: "http://localhost/callback",
			requested:  "http://localhost:49152/callback",
			want:       false,
		},
		{
			name:       "non-loopback host",
			registered: "http://example.com:8080/callback",
			requested:  "http://example.com:49152/callback",
			want:       false,
		},
		{
			name:       "HTTPS loopback URI",
			registered: "https://127.0.0.1/callback",
			requested:  "https://127.0.0.1:49152/callback",
			want:       false,
		},
		{
			name:       "different path",
			registered: "http://127.0.0.1/callback",
			requested:  "http://127.0.0.1:49152/other",
			want:       false,
		},
		{
			name:       "different query",
			registered: "http://127.0.0.1/callback?source=app",
			requested:  "http://127.0.0.1:49152/callback?source=other",
			want:       false,
		},
		{
			name:       "invalid requested port",
			registered: "http://127.0.0.1/callback",
			requested:  "http://127.0.0.1:not-a-port/callback",
			want:       false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := redirectURIMatches(tt.registered, tt.requested); got != tt.want {
				t.Errorf("redirectURIMatches(%q, %q) = %v, want %v", tt.registered, tt.requested, got, tt.want)
			}
		})
	}
}
