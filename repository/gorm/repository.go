package gorm

import (
	"github.com/motoki317/sc"
	"go.uber.org/zap"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/traPtitech/traQ/migration"
	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/repository"
)

// Repository リポジトリ実装
type Repository struct {
	db       *gorm.DB
	messages *messageCache
	sessions *sessionCache
	users    *sc.Cache[getUserArg, model.UserInfo]
	logger   *zap.Logger
	*stampRepository
}

// forUpdate は更新対象をトランザクション内で読み取るときに使う。
func forUpdate(tx *gorm.DB) *gorm.DB {
	return tx.Clauses(clause.Locking{Strength: clause.LockingStrengthUpdate})
}

// forShare はトランザクション内で参照先の行に共有ロックを取得するときに使う。
func forShare(tx *gorm.DB) *gorm.DB {
	return tx.Clauses(clause.Locking{Strength: clause.LockingStrengthShare})
}

// NewGormRepository リポジトリ実装を初期化して生成します。
// スキーマが初期化された場合、init: true を返します。
func NewGormRepository(db *gorm.DB, logger *zap.Logger, doMigration bool) (repo repository.Repository, init bool, err error) {
	r := &Repository{
		db:     db,
		logger: logger.Named("repository"),
	}
	r.stampRepository = makeStampRepository(r)
	r.initUserCache()
	r.sessions = newSessionCache(r)
	r.messages = newMessageCache(r)
	repo = r
	if doMigration {
		if init, err = migration.Migrate(db); err != nil {
			return nil, false, err
		}
	}
	return
}
