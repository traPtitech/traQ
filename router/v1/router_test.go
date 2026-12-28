package v1

import (
	"bytes"
	"context"
	"image"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/gavv/httpexpect/v2"
	"github.com/gofrs/uuid"
	"github.com/leandro-lugaresi/hub"
	"go.uber.org/zap"

	"github.com/traPtitech/traQ/router/extension"
	"github.com/traPtitech/traQ/router/session"
	"github.com/traPtitech/traQ/service/channel"
	"github.com/traPtitech/traQ/service/file"
	"github.com/traPtitech/traQ/service/imaging"
	"github.com/traPtitech/traQ/service/message"
	"github.com/traPtitech/traQ/service/oauth2"
	"github.com/traPtitech/traQ/service/rbac"
	"github.com/traPtitech/traQ/service/stamp"
	userservice "github.com/traPtitech/traQ/service/user"
	"github.com/traPtitech/traQ/testutils"
	"github.com/traPtitech/traQ/utils/random"
	"github.com/traPtitech/traQ/utils/storage"

	"github.com/stretchr/testify/assert"

	"github.com/labstack/echo/v5"
	"github.com/stretchr/testify/require"

	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/service/rbac/role"
)

const (
	rand    = "random"
	common1 = "common1"
	common2 = "common2"
)

var envs = map[string]*Env{}

func TestMain(m *testing.M) {
	// setup server
	repos := []string{
		common1,
		common2,
	}
	for _, key := range repos {
		env := &Env{}
		env.Repository = testutils.NewTestRepository()
		env.Hub = hub.New()

		env.SessStore = session.NewMemorySessionStore()
		env.RBAC = testutils.NewTestRBAC()
		tx := &testutils.TransactionManager{}
		cache := message.NewCache(env.Repository)
		env.ChannelManager, _ = channel.InitChannelManager(env.Repository, zap.NewNop(), tx, env.Hub, cache)
		env.MessageManager, _ = message.NewMessageManager(env.Repository, env.ChannelManager, zap.NewNop(), tx, env.Hub, cache)
		env.ImageProcessor = imaging.NewProcessor(imaging.Config{
			MaxPixels:        1000 * 1000,
			Concurrency:      1,
			ThumbnailMaxSize: image.Pt(360, 480),
		})
		env.FileManager, _ = file.InitFileManager(env.Repository, tx, storage.NewInMemoryFileStorage(), env.ImageProcessor, zap.NewNop())

		env.Users = userservice.NewService(env.Repository, tx, env.Hub)
		e := echo.New()
		e.JSONSerializer = extension.JSONSerializer{}
		e.HTTPErrorHandler = extension.ErrorHandler(zap.NewNop())
		e.Use(extension.Wrap(env.Users, env.ChannelManager))

		stamps := stamp.NewService(env.Repository, tx, env.Hub)
		handlers := &Handlers{
			OAuth2:       oauth2.NewService(env.Repository, tx, nil, oauth2.Config{}),
			Users:        env.Users,
			StampService: stamps,
			EmojiCache:   NewEmojiCache(stamps),
			RBAC:         env.RBAC,

			Hub:            env.Hub,
			Logger:         zap.NewNop(),
			ChannelManager: env.ChannelManager,
			MessageManager: env.MessageManager,
			FileManager:    env.FileManager,
			SessStore:      env.SessStore,
		}
		handlers.Setup(e.Group("/api"))
		env.Server = httptest.NewServer(e)
		envs[key] = env
	}

	code := m.Run()

	for _, env := range envs {
		env.Server.Close()
		env.Hub.Close()
	}
	os.Exit(code)
}

type Env struct {
	Users          *userservice.Service
	Server         *httptest.Server
	Repository     *testutils.TestRepository
	Hub            *hub.Hub
	SessStore      session.Store
	RBAC           rbac.RBAC
	ChannelManager channel.Manager
	MessageManager message.Manager
	FileManager    file.Manager
	ImageProcessor imaging.Processor
}

func setup(t *testing.T, server string) (*Env, *assert.Assertions, *require.Assertions, string, string) {
	t.Helper()
	env, ok := envs[server]
	if !ok {
		t.FailNow()
	}
	assert, require := assertAndRequire(t)
	repo := env.Repository
	testUser := env.mustMakeUser(t, rand)
	adminUser, err := repo.GetUserByName(context.TODO(), "traq", true)
	require.NoError(err)
	return env, assert, require, env.generateSession(t, testUser.GetID()), env.generateSession(t, adminUser.GetID())
}

func assertAndRequire(t *testing.T) (*assert.Assertions, *require.Assertions) {
	return assert.New(t), require.New(t)
}

func (env *Env) generateSession(t *testing.T, userID uuid.UUID) string {
	t.Helper()
	sess, err := env.SessStore.IssueSession(context.TODO(), userID, nil)
	require.NoError(t, err)
	return sess.Token()
}

func (env *Env) makeExp(t *testing.T) *httpexpect.Expect {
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
			Timeout: 10 * time.Second,
			CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
				return http.ErrUseLastResponse // リダイレクトを自動処理しない
			},
		},
	})
}

func (env *Env) mustMakeUser(t *testing.T, userName string) model.UserInfo {
	t.Helper()
	if userName == rand {
		userName = random.AlphaNumeric(32)
	}
	// パスワード無し・アイコンファイルは実際には存在しないことに注意
	u, err := env.Users.Create(context.TODO(), userservice.CreateArgs{Name: userName, Role: role.User, IconFileID: uuid.Must(uuid.NewV4())})
	require.NoError(t, err)
	return u
}

func (env *Env) mustMakeFile(t *testing.T) model.File {
	t.Helper()
	buf := bytes.NewBufferString("test message")
	f, err := env.FileManager.Save(context.TODO(), file.SaveArgs{
		FileName: "test.txt",
		FileSize: int64(buf.Len()),
		FileType: model.FileTypeUserFile,
		Src:      buf,
	})
	require.NoError(t, err)
	return f
}
