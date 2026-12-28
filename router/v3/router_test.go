package v3

import (
	"bytes"
	"context"
	"fmt"
	"image"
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

	driverMysql "github.com/go-sql-driver/mysql"

	"github.com/traPtitech/traQ/migration"
	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/repository"
	gorm2 "github.com/traPtitech/traQ/repository/gorm"
	"github.com/traPtitech/traQ/router/extension"
	"github.com/traPtitech/traQ/router/session"
	"github.com/traPtitech/traQ/service/bot"
	"github.com/traPtitech/traQ/service/channel"
	"github.com/traPtitech/traQ/service/clip"
	"github.com/traPtitech/traQ/service/fcm"
	"github.com/traPtitech/traQ/service/file"
	"github.com/traPtitech/traQ/service/imaging"
	"github.com/traPtitech/traQ/service/message"
	"github.com/traPtitech/traQ/service/oauth2"
	"github.com/traPtitech/traQ/service/oidc"
	"github.com/traPtitech/traQ/service/qall"
	"github.com/traPtitech/traQ/service/rbac"
	"github.com/traPtitech/traQ/service/rbac/role"
	"github.com/traPtitech/traQ/service/search"
	"github.com/traPtitech/traQ/service/stamp"
	"github.com/traPtitech/traQ/service/stamppalette"
	"github.com/traPtitech/traQ/service/star"
	"github.com/traPtitech/traQ/service/tag"
	userservice "github.com/traPtitech/traQ/service/user"
	"github.com/traPtitech/traQ/service/usergroup"
	"github.com/traPtitech/traQ/service/webhook"
	"github.com/traPtitech/traQ/utils/gormzap"
	mutil "github.com/traPtitech/traQ/utils/message"
	"github.com/traPtitech/traQ/utils/optional"
	"github.com/traPtitech/traQ/utils/random"
	"github.com/traPtitech/traQ/utils/storage"
)

const (
	dbPrefix = "traq-test-router-v3-"
	common1  = "common1"
	s1       = "s1"
	s2       = "s2"
	s3       = "s3"
	rand     = "random"
)

var envs = map[string]*Env{}

func TestMain(m *testing.M) {
	user := getEnvOrDefault("MARIADB_USERNAME", "root")
	pass := getEnvOrDefault("MARIADB_PASSWORD", "password")
	host := getEnvOrDefault("MARIADB_HOSTNAME", "127.0.0.1")
	port := getEnvOrDefault("MARIADB_PORT", "3306")
	dbs := []string{
		common1,
		s1,
		s2,
		s3,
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
	if err := migration.CreateDatabasesIfNotExists("mysql", fmt.Sprintf("%s:%s@tcp(%s:%s)/?charset=utf8mb4&parseTime=true", user, pass, host, port), dbPrefix, dbs...); err != nil {
		panic(err)
	}

	for _, key := range dbs {
		env := &Env{}
		dbConfig := *config
		dbConfig.DBName = fmt.Sprintf("%s%s", dbPrefix, key)
		l := zap.NewNop()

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
		engine.Logger = gormzap.New(l)
		if err := migration.DropAll(engine); err != nil {
			panic(err)
		}

		env.DB = engine
		env.Hub = hub.New()
		env.SessStore = session.NewMemorySessionStore()

		// テスト用リポジトリ作成
		repo, init, err := gorm2.NewGormRepository(engine, env.Hub, l.Named("repository"), true)
		if err != nil {
			panic(err)
		}
		if init {
			// システムユーザーロール投入
			if err := repo.CreateUserRoles(context.TODO(), role.SystemRoleModels()...); err != nil {
				panic(err)
			}
		}
		env.Repository = repo
		tx := gorm2.NewTransactionManager(engine)
		env.Users = userservice.NewService(repo, tx, env.Hub)
		cache := message.NewCache(repo)
		env.CM, _ = channel.InitChannelManager(repo, l.Named("CM"), tx, env.Hub, cache)
		env.MM, _ = message.NewMessageManager(repo, env.CM, l.Named("MM"), tx, env.Hub, cache)
		env.StampPaletteService = stamppalette.NewService(repo, tx, env.Hub)
		env.StampService = stamp.NewService(repo, tx, env.Hub)
		env.ClipService = clip.NewService(repo, tx, env.Hub)
		env.StarService = star.NewService(repo, tx, env.Hub)
		env.BotManager = bot.NewManager(repo, tx, env.Hub)
		env.WebhookService = webhook.NewService(repo, tx, env.Hub)
		env.UserGroups = usergroup.NewService(repo, tx, env.Hub)
		env.Tags = tag.NewService(repo, tx, env.Hub)
		env.TX = tx
		env.IP = imaging.NewProcessor(imaging.Config{
			MaxPixels:        1000 * 1000,
			Concurrency:      1,
			ThumbnailMaxSize: image.Pt(360, 480),
		})
		env.FM, _ = file.InitFileManager(repo, tx, storage.NewInMemoryFileStorage(), env.IP, l.Named("FM"))
		env.FCMDevices = fcm.NewDeviceManager(repo, tx)

		// テスト用サーバー作成
		e := echo.New()
		e.JSONSerializer = extension.JSONSerializer{}
		e.HTTPErrorHandler = extension.ErrorHandler(l)
		e.Use(extension.Wrap(env.Users, env.CM))

		r, err := rbac.New(repo)
		if err != nil {
			panic(err)
		}
		soundboard, err := qall.NewSoundboardManager(repo, storage.NewInMemoryFileStorage(), l, env.Hub)
		if err != nil {
			panic(err)
		}
		handlers := &Handlers{
			Soundboard:          soundboard,
			Users:               env.Users,
			StampService:        env.StampService,
			ClipService:         env.ClipService,
			StarService:         env.StarService,
			StampPaletteService: env.StampPaletteService,
			RBAC:                r,

			BotManager:     env.BotManager,
			SessStore:      env.SessStore,
			ChannelManager: env.CM,
			MessageManager: env.MM,
			Replacer:       mutil.NewReplacer(message.NewReplaceMapper(repo, env.CM)),
			FCMDevices:     env.FCMDevices,
			FileManager:    env.FM,
			Logger:         l,
			Imaging:        env.IP,
			WebhookService: env.WebhookService,
			UserGroups:     env.UserGroups,
			Tags:           env.Tags,
			OAuth2:         oauth2.NewService(repo, env.TX, oidc.NewOIDCService(repo, "", r), oauth2.Config{}),
			Config: Config{
				Version:         "version",
				Revision:        "revision",
				SkyWaySecretKey: "dummy.secret.key",
				AllowSignUp:     false,
				EnabledExternalAccountProviders: map[string]bool{
					"traq": true,
				},
			},
		}
		handlers.Setup(e.Group("/api"))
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
	Users               *userservice.Service
	ClipService         *clip.Service
	Server              *httptest.Server
	DB                  *gorm.DB
	Repository          repository.Repository
	CM                  channel.Manager
	MM                  message.Manager
	FM                  file.Manager
	IP                  imaging.Processor
	SE                  search.Engine
	Hub                 *hub.Hub
	SessStore           session.Store
	StarService         *star.Service
	FCMDevices          *fcm.DeviceManager
	StampService        *stamp.Service
	BotManager          *bot.Manager
	StampPaletteService *stamppalette.Service
	WebhookService      *webhook.Service
	UserGroups          *usergroup.Service
	Tags                *tag.Service
	TX                  repository.TransactionManager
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
func (env *Env) CreateUser(t *testing.T, userName string) model.UserInfo {
	t.Helper()
	if userName == rand {
		userName = random.AlphaNumeric(32)
	}
	u, err := env.Users.Create(context.TODO(), userservice.CreateArgs{Name: userName, Password: "!test_test@test-", Role: role.User, IconFileID: uuid.Must(uuid.NewV7())})
	require.NoError(t, err)
	return u
}

// CreateAdmin Adminユーザーを必ず作成します
func (env *Env) CreateAdmin(t *testing.T, userName string) model.UserInfo {
	t.Helper()
	if userName == rand {
		userName = random.AlphaNumeric(32)
	}
	u, err := env.Users.Create(context.TODO(), userservice.CreateArgs{Name: userName, Password: "!test_test@test-", Role: role.Admin, IconFileID: uuid.Must(uuid.NewV4())})
	require.NoError(t, err)
	return u
}

// AddTag ユーザーに必ずタグを追加します
func (env *Env) AddTag(t *testing.T, name string, userID uuid.UUID) model.UserTag {
	t.Helper()
	if name == rand {
		name = random.AlphaNumeric(20)
	}

	ut, err := env.Tags.Add(t.Context(), userID, name)
	require.NoError(t, err)
	return ut
}

// CreateUserGroup ユーザーグループを必ず作成します
func (env *Env) CreateUserGroup(t *testing.T, name, description, groupType string, adminID uuid.UUID) *model.UserGroup {
	t.Helper()
	if name == rand {
		name = random.AlphaNumeric(20)
	}
	icon := env.CreateFile(t, uuid.Nil, uuid.Nil)
	ug, err := env.UserGroups.Create(t.Context(), name, description, groupType, adminID, icon.GetID())
	require.NoError(t, err)
	return ug
}

// AddUserToUserGroup ユーザーをユーザーグループに必ず追加します
func (env *Env) AddUserToUserGroup(t *testing.T, userID, groupID uuid.UUID, role string) {
	t.Helper()
	require.NoError(t, env.UserGroups.AddMember(t.Context(), groupID, userID, role))
}

// CreateChannel チャンネルを必ず作成します
func (env *Env) CreateChannel(t *testing.T, name string) *model.Channel {
	t.Helper()
	if name == rand {
		name = random.AlphaNumeric(20)
	}
	ch, err := env.CM.CreatePublicChannel(context.TODO(), name, uuid.Nil, uuid.Nil)
	require.NoError(t, err)
	return ch
}

// CreateSubchannel 子チャンネルを必ず作成します
func (env *Env) CreateSubchannel(t *testing.T, parent *model.Channel, name string) *model.Channel {
	t.Helper()
	if name == rand {
		name = random.AlphaNumeric(20)
	}
	ch, err := env.CM.CreatePublicChannel(context.TODO(), name, parent.ID, uuid.Nil)
	require.NoError(t, err)
	// parent.ChildrenId が更新されるので, 代入しなおす
	newParent, err := env.CM.GetChannel(context.TODO(), parent.ID)
	require.NoError(t, err)
	*parent = *newParent
	return ch
}

// CreateThread 指定したチャンネルのメッセージからスレッドを作成します
func (env *Env) CreateThread(t *testing.T, userID, channelID uuid.UUID) *model.Thread {
	t.Helper()
	parentMessage := env.CreateMessage(t, userID, channelID, rand)
	thread, err := env.CM.CreateThreadChannel(context.TODO(), random.AlphaNumeric(20), parentMessage.GetID(), userID)
	require.NoError(t, err)
	return thread
}

// AddStar 指定したチャンネルをスターします
func (env *Env) AddStar(t *testing.T, userID, channelID uuid.UUID) {
	t.Helper()
	require.NoError(t, env.StarService.Add(context.TODO(), userID, channelID))
}

// CreateDMChannel DMチャンネルを必ず作成します
func (env *Env) CreateDMChannel(t *testing.T, user1, user2 uuid.UUID) *model.Channel {
	dm, err := env.CM.GetDMChannel(context.TODO(), user1, user2)
	require.NoError(t, err)
	return dm
}

// CreateMessage メッセージを必ず作成します
func (env *Env) CreateMessage(t *testing.T, userID, channelID uuid.UUID, text string) message.Message {
	t.Helper()
	if text == rand {
		text = random.AlphaNumeric(20)
	}
	m, err := env.MM.Create(context.TODO(), channelID, userID, text)
	require.NoError(t, err)
	return m
}

// DeleteMessage メッセージを必ず削除します
func (env *Env) DeleteMessage(t *testing.T, messageID uuid.UUID) {
	t.Helper()
	require.NoError(t, env.MM.Delete(context.TODO(), messageID))
}

// MakeMessageUnread 指定したメッセージを未読にします
func (env *Env) MakeMessageUnread(t *testing.T, userID, messageID uuid.UUID) {
	t.Helper()
	require.NoError(t, env.MM.SetMessageUnreads(context.TODO(), map[uuid.UUID]bool{userID: false}, messageID))
}

// CreateStamp スタンプを必ず作成します
func (env *Env) CreateStamp(t *testing.T, creator uuid.UUID, name string) *model.Stamp {
	t.Helper()
	if name == rand {
		// スタンプ名は禁止されている "0x" で始まらないようにする
		name = "stamp_" + random.AlphaNumeric(20)
	}
	f := env.CreateFile(t, creator, uuid.Nil)
	s, err := env.StampService.Create(context.TODO(), stamp.CreateArgs{
		Name:      name,
		FileID:    f.GetID(),
		CreatorID: creator,
	})
	require.NoError(t, err)
	return s
}

// CreateStampPalette スタンプパレットを必ず作成します
func (env *Env) CreateStampPalette(t *testing.T, creator uuid.UUID, name string, stamps model.UUIDs) *model.StampPalette {
	t.Helper()
	if name == rand {
		name = random.AlphaNumeric(20)
	}
	sp, err := env.StampPaletteService.Create(context.TODO(), name, "desc", stamps, creator)
	require.NoError(t, err)
	return sp
}

// AddStampToMessage メッセージにスタンプを必ず押します
func (env *Env) AddStampToMessage(t *testing.T, messageID, stampID, userID uuid.UUID) {
	t.Helper()
	_, err := env.MM.AddStamps(context.TODO(), messageID, stampID, userID, 1)
	require.NoError(t, err)
}

// CreateFile ファイルを必ず作成します
func (env *Env) CreateFile(t *testing.T, creatorID, channelID uuid.UUID) model.File {
	return env.CreateFileWithName(t, creatorID, channelID, "test.txt")
}

// CreateFileWithName ファイルを必ず作成します
func (env *Env) CreateFileWithName(t *testing.T, creatorID, channelID uuid.UUID, filename string) model.File {
	t.Helper()

	var cr, ch optional.Of[uuid.UUID]
	if creatorID != uuid.Nil {
		cr = optional.From(creatorID)
	}
	if channelID != uuid.Nil {
		ch = optional.From(channelID)
	}

	buf := bytes.NewBufferString("test message")
	args := file.SaveArgs{
		FileName:  filename,
		FileSize:  int64(buf.Len()),
		FileType:  model.FileTypeUserFile,
		CreatorID: cr,
		ChannelID: ch,
		Src:       buf,
	}

	members, err := env.CM.GetDMChannelMembers(context.TODO(), channelID)
	require.NoError(t, err)
	for _, member := range members {
		args.ACLAllow(member)
	}

	f, err := env.FM.Save(context.TODO(), args)
	require.NoError(t, err)
	return f
}

// CreateBot BOTを必ず作成します
func (env *Env) CreateBot(t *testing.T, name string, creatorID uuid.UUID) *model.Bot {
	t.Helper()
	if name == rand {
		name = random.AlphaNumeric(20)
	}
	f := env.CreateFile(t, creatorID, uuid.Nil)
	b, _, err := env.BotManager.Create(t.Context(), bot.CreateArgs{Name: name, DisplayName: "po", Description: "totally a desc", IconFileID: f.GetID(), CreatorID: creatorID, Mode: model.BotModeHTTP, WebhookURL: "https://example.com"})
	require.NoError(t, err)
	return b
}

// CreateWebhook Webhookを必ず作成します
func (env *Env) CreateWebhook(t *testing.T, name string, creatorID, channelID uuid.UUID) model.Webhook {
	t.Helper()
	if name == rand {
		name = random.AlphaNumeric(20)
	}
	f := env.CreateFile(t, creatorID, uuid.Nil)
	w, err := env.WebhookService.Create(t.Context(), webhook.CreateArgs{Name: name, Description: "po", ChannelID: channelID, IconFileID: f.GetID(), CreatorID: creatorID, Secret: random.SecureAlphaNumeric(20)})
	require.NoError(t, err)
	return w
}

// OAuth2ClientOption represents a functional option for OAuth2Client
type OAuth2ClientOption func(*model.OAuth2Client)

// WithConfidential sets the confidentiality of the OAuth2Client
func WithConfidential(confidential bool) OAuth2ClientOption {
	return func(c *model.OAuth2Client) {
		c.Confidential = confidential
	}
}

// CreateOAuth2Client OAuth2クライアントを必ず作成します
func (env *Env) CreateOAuth2Client(t *testing.T, name string, creatorID uuid.UUID, opts ...OAuth2ClientOption) *model.OAuth2Client {
	t.Helper()
	if name == rand {
		name = random.AlphaNumeric(20)
	}
	client := &model.OAuth2Client{
		ID:           random.SecureAlphaNumeric(36),
		Name:         name,
		Description:  "desc",
		Confidential: false,
		CreatorID:    creatorID,
		RedirectURI:  "https://example.com",
		Secret:       random.SecureAlphaNumeric(36),
		Scopes:       model.AccessScopes{"read": {}},
	}
	for _, opt := range opts {
		opt(client)
	}
	require.NoError(t, env.TX.WithinTransaction(t.Context(), func(ctx context.Context) error {
		return env.Repository.SaveClient(ctx, client)
	}))
	return client
}

// IssueToken OAuth2トークンを必ず発行します
func (env *Env) IssueToken(t *testing.T, client *model.OAuth2Client, userID uuid.UUID) *model.OAuth2Token {
	t.Helper()
	return env.issueTokenWithScopes(t, client, userID, model.AccessScopes{"read": {}})
}

func (env *Env) issueTokenWithScopes(t *testing.T, client *model.OAuth2Client, userID uuid.UUID, scopes model.AccessScopes) *model.OAuth2Token {
	t.Helper()
	var tok *model.OAuth2Token
	require.NoError(t, env.TX.WithinTransaction(t.Context(), func(ctx context.Context) error {
		var err error
		tok, err = env.Repository.IssueToken(ctx, client, userID, client.RedirectURI, scopes, 86400, false)
		return err
	}))
	return tok
}

// CreateClipFolder クリップフォルダを必ず作成します
func (env *Env) CreateClipFolder(t *testing.T, name, desc string, creatorID uuid.UUID) *model.ClipFolder {
	t.Helper()
	if name == rand {
		name = random.AlphaNumeric(20)
	}
	if desc == rand {
		desc = random.AlphaNumeric(20)
	}
	cf, err := env.ClipService.CreateFolder(context.TODO(), creatorID, name, desc)
	require.NoError(t, err)
	return cf
}

func getEnvOrDefault(env string, def string) string {
	s := os.Getenv(env)
	if len(s) == 0 {
		return def
	}
	return s
}
