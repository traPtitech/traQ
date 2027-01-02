// Package testdb は HTTP 結合テストの DB 構築と永続化結果の検査を担当する。
package testdb

import (
	"context"
	"net"
	"os"
	"testing"
	"time"

	driver "github.com/go-sql-driver/mysql"
	"github.com/gofrs/uuid"
	"github.com/leandro-lugaresi/hub"
	"github.com/stretchr/testify/assert"
	"go.uber.org/zap"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"

	"github.com/traPtitech/traQ/migration"
	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/repository"
	store "github.com/traPtitech/traQ/repository/gorm"
	"github.com/traPtitech/traQ/utils/gormzap"
	"github.com/traPtitech/traQ/utils/optional"
)

type Fixture struct {
	Repository repository.Repository
	TX         repository.TxManager
	Hub        *hub.Hub
	DB         *gorm.DB
}

func env(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

// OpenRouter は指定したテスト専用スキーマを作り直す。
func OpenRouter(name string) *Fixture {
	const prefix = "traq-test-router-"
	cfg := driver.NewConfig()
	cfg.User = env("MARIADB_USERNAME", "root")
	cfg.Passwd = env("MARIADB_PASSWORD", "password")
	cfg.Net = "tcp"
	cfg.Addr = net.JoinHostPort(env("MARIADB_HOSTNAME", "127.0.0.1"), env("MARIADB_PORT", "3306"))
	cfg.Collation = "utf8mb4_general_ci"
	cfg.ParseTime = true
	if err := migration.CreateDatabasesIfNotExists("mysql", cfg.FormatDSN(), prefix, name); err != nil {
		panic(err)
	}
	cfg.DBName = prefix + name
	db, err := gorm.Open(mysql.New(mysql.Config{DSNConfig: cfg}), &gorm.Config{NowFunc: func() time.Time { return time.Now().Truncate(time.Microsecond) }})
	if err != nil {
		panic(err)
	}
	pool, err := db.DB()
	if err != nil {
		panic(err)
	}
	pool.SetMaxOpenConns(20)
	logger := zap.NewNop()
	db.Logger = gormzap.New(logger)
	if err := migration.DropAll(db); err != nil {
		panic(err)
	}
	h := hub.New()
	repo, _, err := store.NewGormRepository(db, logger, true)
	if err != nil {
		panic(err)
	}
	return &Fixture{Repository: repo, TX: store.NewTxManager(db), Hub: h, DB: db}
}

func (f *Fixture) Close() {
	f.Hub.Close()
	pool, err := f.DB.DB()
	if err != nil {
		panic(err)
	}
	if err := pool.Close(); err != nil {
		panic(err)
	}
}

func (f *Fixture) CountChildren(ctx context.Context, id uuid.UUID) (int64, error) {
	var count int64
	err := f.DB.WithContext(ctx).Model(&model.Channel{}).Where("parent_id = ?", id).Count(&count).Error
	return count, err
}

func (f *Fixture) Subscriptions(ctx context.Context, id uuid.UUID) ([]*model.UserSubscribeChannel, error) {
	return f.Repository.GetChannelSubscriptions(ctx, repository.ChannelSubscriptionQuery{ChannelID: optional.From(id)})
}

func AssertNotFound(t *testing.T, err error) {
	t.Helper()
	assert.ErrorIs(t, err, repository.ErrNotFound)
}
