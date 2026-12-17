package session

import (
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	driverMysql "github.com/go-sql-driver/mysql"

	"github.com/traPtitech/traQ/migration"
	"github.com/traPtitech/traQ/model"
)

const (
	testDBPrefix = "traq-test-session-"
	testDBName   = "db"
)

func getEnvOrDefault(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func newTestGormStore(t *testing.T, secure bool) (Store, *gorm.DB) {
	t.Helper()

	user := getEnvOrDefault("MARIADB_USERNAME", "root")
	pass := getEnvOrDefault("MARIADB_PASSWORD", "password")
	host := getEnvOrDefault("MARIADB_HOSTNAME", "127.0.0.1")
	port := getEnvOrDefault("MARIADB_PORT", "3306")
	config := &driverMysql.Config{
		User:                 user,
		Passwd:               pass,
		Net:                  "tcp",
		Addr:                 fmt.Sprintf("%s:%s", host, port),
		Collation:            "utf8mb4_general_ci",
		ParseTime:            true,
		AllowNativePasswords: true,
		Timeout:              2 * time.Second,
		ReadTimeout:          2 * time.Second,
		WriteTimeout:         2 * time.Second,
	}
	if err := migration.CreateDatabasesIfNotExists("mysql", config.FormatDSN(), testDBPrefix, testDBName); err != nil {
		t.Skipf("MariaDB is not available: %v", err)
	}

	dbConfig := *config
	dbConfig.DBName = testDBPrefix + testDBName
	engine, err := gorm.Open(mysql.New(mysql.Config{
		DSNConfig: &dbConfig,
	}), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	require.NoError(t, err)

	sqlDB, err := engine.DB()
	require.NoError(t, err)
	t.Cleanup(func() {
		_ = sqlDB.Close()
	})
	require.NoError(t, engine.Migrator().DropTable(&model.SessionRecord{}))
	require.NoError(t, engine.AutoMigrate(&model.SessionRecord{}))

	return NewGormStore(engine, secure), engine
}

func TestGormStore_SecureCookie(t *testing.T) {
	for _, tc := range []struct {
		name   string
		secure bool
	}{
		{name: "https origin", secure: true},
		{name: "http origin", secure: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store, _ := newTestGormStore(t, tc.secure)
			assertRenewSessionCookie(t, store, tc.secure)

			s, err := store.IssueSession(t.Context(), uuid.Nil, nil)
			require.NoError(t, err)
			assertRevokeSessionCookie(t, store, s.Token(), tc.secure)
		})
	}
}
