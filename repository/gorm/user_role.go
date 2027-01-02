package gorm

import (
	"context"

	"github.com/traPtitech/traQ/model"
)

// CreateUserRoles implements UserRoleRepository interface.
func (repo *Repository) CreateUserRoles(ctx context.Context, roles ...*model.UserRole) error {
	tx, err := repo.requireTx(ctx)
	if err != nil {
		return err
	}
	return tx.Create(roles).Error
}

// GetAllUserRoles implements UserRoleRepository interface.
func (repo *Repository) GetAllUserRoles(ctx context.Context) ([]*model.UserRole, error) {
	var roles []*model.UserRole
	err := repo.dbFor(ctx).Preload("Inheritances").Preload("Permissions").Find(&roles).Error
	return roles, err
}
