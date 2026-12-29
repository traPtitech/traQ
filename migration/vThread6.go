package migration

import (
	"github.com/go-gormigrate/gormigrate/v2"
	"gorm.io/gorm"
)

func vThread6() *gormigrate.Migration {
	return &gormigrate.Migration{
		ID: "thread6",
		Migrate: func(db *gorm.DB) error {
			return db.Exec(`
				INSERT INTO user_role_permissions (role, permission)
				SELECT name, 'edit_thread' FROM user_roles
				WHERE system = TRUE AND name IN ('user', 'write', 'bot')
				  AND name NOT IN (SELECT role FROM user_role_permissions WHERE permission = 'edit_thread')
			`).Error
		},
		Rollback: func(db *gorm.DB) error {
			return db.Exec(`
				DELETE FROM user_role_permissions
				WHERE permission = 'edit_thread'
				  AND role IN (SELECT name FROM user_roles WHERE system = TRUE AND name IN ('user', 'write', 'bot'))
			`).Error
		},
	}
}
