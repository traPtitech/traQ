package migration

import (
	"github.com/go-gormigrate/gormigrate/v2"
	"gorm.io/gorm"
)

func vThread5() *gormigrate.Migration {
	return &gormigrate.Migration{
		ID: "thread5",
		Migrate: func(db *gorm.DB) error {
			return db.Exec(`
				ALTER TABLE channels
					ADD COLUMN name_lower TEXT CHARACTER SET utf8mb4 COLLATE utf8mb4_bin
						GENERATED ALWAYS AS (LOWER(name)) VIRTUAL AFTER name,
					DROP INDEX name_parent,
					ADD UNIQUE KEY name_parent (name_lower(191), parent_id)
			`).Error
		},
		Rollback: func(db *gorm.DB) error {
			return db.Exec(`
				ALTER TABLE channels
					DROP INDEX name_parent,
					DROP COLUMN name_lower,
					ADD UNIQUE KEY name_parent (name(191), parent_id)
			`).Error
		},
	}
}
