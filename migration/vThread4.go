package migration

import (
	"github.com/go-gormigrate/gormigrate/v2"
	"gorm.io/gorm"
)

func vThread4() *gormigrate.Migration {
	return &gormigrate.Migration{
		ID: "thread4",
		Migrate: func(db *gorm.DB) error {
			return db.Exec("CREATE INDEX IF NOT EXISTS idx_channels_parent_id_type ON channels (parent_id, type)").Error
		},
		Rollback: func(db *gorm.DB) error {
			return db.Exec("DROP INDEX IF EXISTS idx_channels_parent_id_type ON channels").Error
		},
	}
}
