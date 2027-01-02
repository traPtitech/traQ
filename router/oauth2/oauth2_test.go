package oauth2

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/gavv/httpexpect/v2"
	"github.com/gofrs/uuid"
	"github.com/labstack/echo/v5"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/router/extension"
	"github.com/traPtitech/traQ/router/middlewares"
	"github.com/traPtitech/traQ/service/oauth2"
	"github.com/traPtitech/traQ/service/oidc"
	"github.com/traPtitech/traQ/service/rbac/role"
	sessionservice "github.com/traPtitech/traQ/service/session"
	userservice "github.com/traPtitech/traQ/service/user"
	"github.com/traPtitech/traQ/testutils"
	"github.com/traPtitech/traQ/testutils/testdb"
	"github.com/traPtitech/traQ/utils/random"
)

const (
	db1  = "db1"
	db2  = "db2"
	rand = "random"
)

var envs = map[string]*Env{}

func TestMain(m *testing.M) {
	dbs := []string{
		db1,
		db2,
	}
	for _, key := range dbs {
		env := &Env{Fixture: testdb.OpenRouter("oauth2-" + key)}

		repo, tx := env.Repository, env.TX
		env.Sessions = sessionservice.NewUsecase(repo, tx)
		env.Users = userservice.NewUsecase(repo, tx, env.Hub)

		// テスト用サーバー作成
		e := echo.New()
		e.JSONSerializer = extension.JSONSerializer{}
		e.HTTPErrorHandler = extension.ErrorHandler(zap.NewNop())
		e.Use(extension.Wrap(env.Users, nil))

		env.OAuth2 = oauth2.NewUsecase(repo, env.TX, oidc.NewOIDCService(repo, "", testutils.NewTestRBAC()), oauth2.Config{
			AccessTokenExp:   1000,
			IsRefreshEnabled: true,
		})
		config := &Handler{
			Users:    env.Users,
			OAuth2:   env.OAuth2,
			Sessions: env.Sessions,
			Logger:   zap.NewNop(),
		}
		config.Setup(e.Group("/oauth2"), middlewares.UserAuthenticate(env.Users, env.OAuth2, env.Sessions))
		env.Server = httptest.NewServer(e)

		envs[key] = env
	}

	// テスト実行
	code := m.Run()

	// 後始末
	for _, env := range envs {
		env.Server.Close()
		env.Close()
	}
	os.Exit(code)
}

type Env struct {
	*testdb.Fixture
	Users    *userservice.Usecase
	OAuth2   *oauth2.Usecase
	Server   *httptest.Server
	Sessions *sessionservice.Usecase
}

// Setup テストセットアップ
func Setup(t *testing.T, server string) *Env {
	t.Helper()
	env, ok := envs[server]
	if !ok {
		t.FailNow()
	}
	return env
}

// S 指定ユーザーのAPIセッショントークンを発行
func (env *Env) S(t *testing.T, userID uuid.UUID) string {
	t.Helper()
	s, err := env.Sessions.IssueSession(context.TODO(), userID, nil)
	require.NoError(t, err)
	return s.Token()
}

// R リクエストテスターを作成
func (env *Env) R(t *testing.T) *httpexpect.Expect {
	t.Helper()
	return httpexpect.WithConfig(httpexpect.Config{
		BaseURL:  env.Server.URL,
		Reporter: httpexpect.NewAssertReporter(t),
		Printers: []httpexpect.Printer{
			httpexpect.NewCurlPrinter(t),
			httpexpect.NewDebugPrinter(t, true),
		},
		Client: &http.Client{
			Jar:     nil, // クッキーは保持しない
			Timeout: time.Second * 30,
			CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
				return http.ErrUseLastResponse // リダイレクトを自動処理しない
			},
		},
	})
}

// CreateUser ユーザーを必ず作成します
func (env *Env) CreateUser(t *testing.T, userName string, useUUIDV4 bool) model.UserInfo {
	t.Helper()
	if userName == rand {
		userName = random.AlphaNumeric(32)
	}

	var iconFileID uuid.UUID
	if useUUIDV4 {
		iconFileID = uuid.Must(uuid.NewV4())
	} else {
		iconFileID = uuid.Must(uuid.NewV7())
	}

	u, err := env.Users.Create(context.TODO(), userservice.CreateArgs{Name: userName, Password: "!test_test@test-", Role: role.User, IconFileID: iconFileID})
	require.NoError(t, err)
	return u
}

func (env *Env) SaveClient(t *testing.T, client *model.OAuth2Client) {
	t.Helper()
	require.NoError(t, env.TX.WithinTransaction(t.Context(), func(ctx context.Context) error {
		return env.Repository.SaveClient(ctx, client)
	}))
}

func (env *Env) SaveAuthorize(t *testing.T, authorize *model.OAuth2Authorize) {
	t.Helper()
	require.NoError(t, env.TX.WithinTransaction(t.Context(), func(ctx context.Context) error {
		return env.Repository.SaveAuthorize(ctx, authorize)
	}))
}

func (env *Env) IssueToken(t *testing.T, client *model.OAuth2Client, userID uuid.UUID, refresh bool) *model.OAuth2Token {
	t.Helper()
	return env.issueToken(t, client, userID, client.Scopes, 1000, refresh)
}

func (env *Env) issueToken(t *testing.T, client *model.OAuth2Client, userID uuid.UUID, scopes model.AccessScopes, expire int, refresh bool) *model.OAuth2Token {
	t.Helper()
	var uri string
	if client != nil {
		uri = client.RedirectURI
	}
	var token *model.OAuth2Token
	require.NoError(t, env.TX.WithinTransaction(t.Context(), func(ctx context.Context) error {
		var err error
		token, err = env.Repository.IssueToken(ctx, client, userID, uri, scopes, expire, refresh)
		return err
	}))
	return token
}

func (env *Env) MakeAuthorizeData(t *testing.T, clientID string, userID uuid.UUID) *model.OAuth2Authorize {
	t.Helper()
	scopes := model.AccessScopes{}
	scopes.Add("read")
	authorize := &model.OAuth2Authorize{
		Code:           random.AlphaNumeric(36),
		ClientID:       clientID,
		UserID:         userID,
		CreatedAt:      time.Now(),
		ExpiresIn:      1000,
		RedirectURI:    "http://example.com",
		Scopes:         scopes,
		OriginalScopes: scopes,
		Nonce:          "nonce",
	}
	env.SaveAuthorize(t, authorize)
	return authorize
}
