package gorm

import (
	"github.com/leandro-lugaresi/hub"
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
	DBProvider
	hub    *hub.Hub
	logger *zap.Logger
	repository.StampRepository
	users *sc.Cache[getUserArg, model.UserInfo]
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
func NewGormRepository(db *gorm.DB, hub *hub.Hub, logger *zap.Logger, doMigration bool) (repo repository.Repository, init bool, err error) {
	r := &Repository{
		DBProvider: NewDBProvider(db),
		hub:        hub,
		logger:     logger.Named("repository"),
	}
	r.StampRepository = makeStampRepository(r)
	r.initUserCache()
	repo = r
	if doMigration {
		if init, err = migration.Migrate(db); err != nil {
			return nil, false, err
		}
	}
	return
}
