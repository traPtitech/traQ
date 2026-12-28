package oauth2

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/gavv/httpexpect/v2"
	"github.com/gofrs/uuid"
	"github.com/labstack/echo/v5"
	"github.com/leandro-lugaresi/hub"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	driverMysql "github.com/go-sql-driver/mysql"
	"github.com/traPtitech/traQ/migration"
	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/repository"
	gorm2 "github.com/traPtitech/traQ/repository/gorm"
	"github.com/traPtitech/traQ/router/extension"
	"github.com/traPtitech/traQ/router/middlewares"
	"github.com/traPtitech/traQ/router/session"
	"github.com/traPtitech/traQ/service/oauth2"
	"github.com/traPtitech/traQ/service/oidc"
	"github.com/traPtitech/traQ/service/rbac/role"
	userservice "github.com/traPtitech/traQ/service/user"
	"github.com/traPtitech/traQ/testutils"
	"github.com/traPtitech/traQ/utils/random"
)

const (
	dbPrefix = "traq-test-router-oauth2-"
	db1      = "db1"
	db2      = "db2"
	rand     = "random"
)

var envs = map[string]*Env{}

func TestMain(m *testing.M) {
	user := getEnvOrDefault("MARIADB_USERNAME", "root")
	pass := getEnvOrDefault("MARIADB_PASSWORD", "password")
	host := getEnvOrDefault("MARIADB_HOSTNAME", "127.0.0.1")
	port := getEnvOrDefault("MARIADB_PORT", "3306")
	dbs := []string{
		db1,
		db2,
	}
	config := &driverMysql.Config{
		User:                 user,
		Passwd:               pass,
		Net:                  "tcp",
		Addr:                 fmt.Sprintf("%s:%s", host, port),
		Collation:            "utf8mb4_general_ci",
		ParseTime:            true,
		AllowNativePasswords: true,
	}
	if err := migration.CreateDatabasesIfNotExists("mysql", config.FormatDSN(), dbPrefix, dbs...); err != nil {
		panic(err)
	}

	for _, key := range dbs {
		env := &Env{}
		dbConfig := *config
		dbConfig.DBName = fmt.Sprintf("%s%s", dbPrefix, key)

		// テスト用データベース接続
		engine, err := gorm.Open(mysql.New(mysql.Config{
			DSNConfig: &dbConfig,
		}))
		if err != nil {
			panic(err)
		}
		db, err := engine.DB()
		if err != nil {
			panic(err)
		}
		db.SetMaxOpenConns(20)
		engine.Logger = logger.New(log.New(os.Stdout, "\r\n", log.LstdFlags), logger.Config{
			SlowThreshold:             200 * time.Millisecond,
			LogLevel:                  logger.Warn,
			Colorful:                  true,
			IgnoreRecordNotFoundError: true,
		})
		if err := migration.DropAll(engine); err != nil {
			panic(err)
		}

		env.DB = engine
		env.Hub = hub.New()
		env.SessStore = session.NewMemorySessionStore()

		// テスト用リポジトリ作成
		repo, _, err := gorm2.NewGormRepository(engine, env.Hub, zap.NewNop(), true)
		if err != nil {
			panic(err)
		}
		env.Repository = repo
		env.Users = userservice.NewService(repo, gorm2.NewTransactionManager(engine), env.Hub)

		// テスト用サーバー作成
		e := echo.New()
		e.JSONSerializer = extension.JSONSerializer{}
		e.HTTPErrorHandler = extension.ErrorHandler(zap.NewNop())
		e.Use(extension.Wrap(env.Users, nil))

		env.TX = gorm2.NewTransactionManager(engine)
		env.OAuth2 = oauth2.NewService(repo, env.TX, oidc.NewOIDCService(repo, "", testutils.NewTestRBAC()), oauth2.Config{
			AccessTokenExp:   1000,
			IsRefreshEnabled: true,
		})
		config := &Handler{
			OAuth2:    env.OAuth2,
			SessStore: env.SessStore,
			Logger:    zap.NewNop(),
		}
		config.Setup(e.Group("/oauth2"), middlewares.UserAuthenticate(env.Users, env.OAuth2, env.SessStore))
		env.Server = httptest.NewServer(e)

		envs[key] = env
	}

	// テスト実行
	code := m.Run()

	// 後始末
	for _, env := range envs {
		env.Server.Close()
		db, _ := env.DB.DB()
		_ = db.Close()
		env.Hub.Close()
	}
	os.Exit(code)
}

type Env struct {
	Users      *userservice.Service
	TX         repository.TransactionManager
	OAuth2     *oauth2.Service
	Server     *httptest.Server
	DB         *gorm.DB
	Repository repository.Repository
	Hub        *hub.Hub
	SessStore  session.Store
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
	s, err := env.SessStore.IssueSession(context.TODO(), userID, nil)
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

func getEnvOrDefault(env string, def string) string {
	s := os.Getenv(env)
	if len(s) == 0 {
		return def
	}
	return s
}
