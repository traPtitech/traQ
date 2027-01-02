package gorm

import (
	"context"
	"fmt"
	"log"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"github.com/leandro-lugaresi/hub"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	driverMysql "github.com/go-sql-driver/mysql"
	"github.com/traPtitech/traQ/migration"
	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/repository"
	"github.com/traPtitech/traQ/service/rbac/role"
	"github.com/traPtitech/traQ/utils/random"
)

const (
	dbPrefix = "traq-test-repo-"
	common   = "common"
	common2  = "common2"
	common3  = "common3"
	ex1      = "ex1"
	ex2      = "ex2"
	ex3      = "ex3"
	rand     = "random"
)

var (
	repositories = map[string]*Repository{}
)

func mustGenerateUUID(useUUIDV4 bool) uuid.UUID {
	if useUUIDV4 {
		return uuid.Must(uuid.NewV4())
	}
	return uuid.Must(uuid.NewV7())
}

func TestMain(m *testing.M) {
	user := getEnvOrDefault("MARIADB_USERNAME", "root")
	pass := getEnvOrDefault("MARIADB_PASSWORD", "password")
	host := getEnvOrDefault("MARIADB_HOSTNAME", "127.0.0.1")
	port := getEnvOrDefault("MARIADB_PORT", "3306")
	dbs := []string{
		common,
		ex1,
		ex2,
		ex3,
		common2,
		common3,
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
		dbConfig := *config
		dbConfig.DBName = fmt.Sprintf("%s%s", dbPrefix, key)
		engine, err := gorm.Open(mysql.New(mysql.Config{
			DSNConfig: &dbConfig,
		}), &gorm.Config{
			NowFunc: func() time.Time {
				return time.Now().Truncate(time.Microsecond)
			},
		})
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

		repo, _, err := NewGormRepository(engine, zap.NewNop(), true)
		if err != nil {
			panic(err)
		}

		repositories[key] = repo.(*Repository)
	}

	// Execute tests
	code := m.Run()

	for _, v := range repositories {
		db, _ := v.db.DB()
		_ = db.Close()

	}
	os.Exit(code)
}

func setup(t *testing.T, repo string) (repository.Repository, *assert.Assertions, *require.Assertions) {
	t.Helper()
	r, ok := repositories[repo]
	if !ok {
		t.FailNow()
	}
	assert, require := assertAndRequire(t)
	return r, assert, require
}

func setupWithUserAndChannel(t *testing.T, repo string, useUUIDv4 bool) (repository.Repository, *assert.Assertions, *require.Assertions, model.UserInfo, *model.Channel) {
	t.Helper()
	r, assert, require := setup(t, repo)

	return r, assert, require, mustMakeUser(t, r, rand, useUUIDv4), mustMakeChannel(t, r, rand)
}

func setupWithUser(t *testing.T, repo string, useUUIDv4 bool) (repository.Repository, *assert.Assertions, *require.Assertions, model.UserInfo) {
	t.Helper()
	r, assert, require := setup(t, repo)
	return r, assert, require, mustMakeUser(t, r, rand, useUUIDv4)
}

func getEnvOrDefault(env string, def string) string {
	s := os.Getenv(env)
	if len(s) == 0 {
		return def
	}
	return s
}

func runConcurrently(n int, run func(int)) {
	start := make(chan struct{})
	var ready, wg sync.WaitGroup
	ready.Add(n)
	for i := range n {
		wg.Go(func() {
			ready.Done()
			<-start
			run(i)
		})
	}
	ready.Wait()
	close(start)
	wg.Wait()
}

func getDB(repo repository.Repository) *gorm.DB {
	if r, ok := repo.(*eventRepo); ok {
		return r.db
	}
	return repo.(*Repository).db
}

func assertAndRequire(t *testing.T) (*assert.Assertions, *require.Assertions) {
	return assert.New(t), require.New(t)
}

func mustMakeChannel(t *testing.T, repo repository.Repository, name string) *model.Channel {
	t.Helper()
	if name == rand {
		name = random.AlphaNumeric(20)
	}
	ch, err := writes(repo).CreateChannel(context.TODO(), model.Channel{
		Name:      name,
		IsForced:  false,
		IsVisible: true,
	})
	require.NoError(t, err)
	return ch
}

func mustMakeMessage(t *testing.T, repo repository.Repository, userID, channelID uuid.UUID) *model.Message {
	t.Helper()
	m, err := writes(repo).CreateMessage(context.TODO(), userID, channelID, "popopo")
	require.NoError(t, err)
	return m
}

func mustMakeMessageUnread(t *testing.T, repo repository.Repository, userID, messageID uuid.UUID) {
	t.Helper()
	require.NoError(t, messagesForTest(t, repo).SetMessageUnreads(context.TODO(), map[uuid.UUID]bool{userID: false}, messageID))
}

func mustMakeUser(t *testing.T, repo repository.Repository, userName string, useUUIDv4 bool) model.UserInfo {
	t.Helper()

	if userName == rand {
		userName = random.AlphaNumeric(32)
	}
	// パスワード無し・アイコンファイルは実際には存在しないことに注意
	iconUUID := mustGenerateUUID(useUUIDv4)
	var u *model.User
	err := NewTxManager(getDB(repo)).WithinTransaction(t.Context(), func(ctx context.Context) error {
		var err error
		u, err = repo.CreateUser(ctx, repository.CreateUserArgs{Name: userName, Role: role.User, IconFileID: iconUUID})
		return err
	})
	require.NoError(t, err)
	return u
}

func mustMakeTag(t *testing.T, repo repository.Repository, name string) *model.Tag {
	t.Helper()
	if name == rand {
		name = random.AlphaNumeric(20)
	}
	tag, err := runInTx(t, repo, func(ctx context.Context) (*model.Tag, error) { return repo.GetOrCreateTag(ctx, name) })
	require.NoError(t, err)
	return tag
}

func mustAddTagToUser(t *testing.T, repo repository.Repository, userID, tagID uuid.UUID) {
	t.Helper()
	require.NoError(t, NewTxManager(getDB(repo)).WithinTransaction(t.Context(), func(ctx context.Context) error {
		return repo.AddUserTag(ctx, userID, tagID)
	}))
}

func mustMakePin(t *testing.T, repo repository.Repository, messageID, userID uuid.UUID) {
	t.Helper()
	_, err := writes(repo).PinMessage(context.TODO(), messageID, userID)
	require.NoError(t, err)
}

func mustMakeUserGroup(t *testing.T, repo repository.Repository, name string, adminID uuid.UUID) *model.UserGroup {
	t.Helper()
	if name == rand {
		name = random.AlphaNumeric(20)
	}
	icon := mustMakeDummyFile(t, repo, false)
	g, err := runInTx(t, repo, func(ctx context.Context) (*model.UserGroup, error) {
		return repo.CreateUserGroup(ctx, name, "", "", adminID, icon.ID)
	})
	require.NoError(t, err)
	return g
}

func mustAddUserToGroup(t *testing.T, repo repository.Repository, userID, groupID uuid.UUID) {
	t.Helper()
	require.NoError(t, NewTxManager(getDB(repo)).WithinTransaction(t.Context(), func(ctx context.Context) error {
		_, err := repo.AddUserToGroup(ctx, userID, groupID, "")
		return err
	}))
}

func mustMakeDummyFile(t *testing.T, repo repository.Repository, useUUIDv4 bool) *model.FileMeta {
	t.Helper()

	fileID := mustGenerateUUID(useUUIDv4)

	meta := &model.FileMeta{
		ID:   fileID,
		Name: "dummy",
		Mime: "application/octet-stream",
		Size: 10,
		Hash: "d41d8cd98f00b204e9800998ecf8427e",
		Type: model.FileTypeUserFile,
		Thumbnails: []model.FileThumbnail{
			{
				Type:   model.ThumbnailTypeImage,
				Mime:   "image/png",
				Width:  100,
				Height: 100,
			},
		},
	}
	err := saveFileMeta(t, repo, meta, []*model.FileACLEntry{
		{UserID: uuid.Nil, Allow: true},
	})
	require.NoError(t, err)
	return meta
}

func mustMakeStamp(t *testing.T, repo repository.Repository, name string, userID uuid.UUID) *model.Stamp {
	t.Helper()
	if name == rand {
		// スタンプ名は禁止されている "0x" で始まらないようにする
		name = "stamp_" + random.AlphaNumeric(20)
	}
	fid := mustMakeDummyFile(t, repo, false).ID
	s, err := createStampInTx(t, repo, repository.CreateStampArgs{Name: name, FileID: fid, CreatorID: userID})
	require.NoError(t, err)
	return s
}

func mustAddMessageStamp(t *testing.T, repo repository.Repository, messageID, stampID, userID uuid.UUID) {
	t.Helper()
	_, err := writes(repo).AddStampToMessage(context.TODO(), messageID, stampID, userID, 1)
	require.NoError(t, err)
}

func mustMakeStampPalette(t *testing.T, repo repository.Repository, name, description string, stamps []uuid.UUID, userID uuid.UUID) *model.StampPalette {
	t.Helper()
	if name == rand {
		name = random.AlphaNumeric(20)
	}
	if description == rand {
		description = random.AlphaNumeric(100)
	}
	sp, err := createStampPaletteInTx(t, repo, name, description, stamps, userID)
	require.NoError(t, err)
	return sp
}

func mustMakeWebhook(t *testing.T, repo repository.Repository, name string, channelID, creatorID uuid.UUID, secret string) model.Webhook {
	t.Helper()
	if name == rand {
		name = random.AlphaNumeric(20)
	}
	w, err := createWebhookInTx(t, repo, name, "", channelID, mustMakeDummyFile(t, repo, false).ID, creatorID, secret)
	require.NoError(t, err)
	return w
}

func mustChangeChannelSubscription(t *testing.T, repo repository.Repository, channelID, userID uuid.UUID) {
	t.Helper()
	_, _, err := writes(repo).ChangeChannelSubscription(context.TODO(), channelID, repository.ChangeChannelSubscriptionArgs{Subscription: map[uuid.UUID]model.ChannelSubscribeLevel{userID: model.ChannelSubscribeLevelMarkAndNotify}})
	require.NoError(t, err)
}

func mustMakeClipFolder(t *testing.T, repo repository.Repository, userID uuid.UUID, name, description string) *model.ClipFolder {
	t.Helper()
	if name == rand {
		name = random.AlphaNumeric(20)
	}
	if description == rand {
		description = random.AlphaNumeric(100)
	}
	cf, err := createClipFolderInTx(t, repo, userID, name, description)
	require.NoError(t, err)
	return cf
}

func mustMakeClipFolderMessage(t *testing.T, repo repository.Repository, folderID, messageID uuid.UUID) *model.ClipFolderMessage {
	t.Helper()
	cfm, err := addClipFolderMessageInTx(t, repo, folderID, messageID)
	require.NoError(t, err)
	return cfm
}

func count(t *testing.T, where *gorm.DB) int {
	t.Helper()
	var c int64
	require.NoError(t, where.Count(&c).Error)
	return int(c)
}

func runInTx[T any](t *testing.T, repo repository.Repository, fn func(context.Context) (T, error)) (T, error) {
	t.Helper()
	var result T
	err := NewTxManager(getDB(repo)).WithinTransaction(t.Context(), func(ctx context.Context) error {
		var err error
		result, err = fn(ctx)
		return err
	})
	return result, err
}

type eventRepo struct {
	*Repository
	hub *hub.Hub
}

func withEvents(t *testing.T, r repository.Repository) *eventRepo {
	t.Helper()
	h := hub.New()
	t.Cleanup(h.Close)
	isolated := *r.(*Repository)
	return &eventRepo{Repository: &isolated, hub: h}
}

func eventBus(t *testing.T, r repository.Repository) *hub.Hub {
	t.Helper()
	if repo, ok := r.(*eventRepo); ok {
		return repo.hub
	}
	h := hub.New()
	t.Cleanup(h.Close)
	return h
}
