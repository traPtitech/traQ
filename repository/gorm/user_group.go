package gorm

import (
	"context"
	"time"

	"github.com/gofrs/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/repository"
	"github.com/traPtitech/traQ/utils/gormutil"
)

// CreateUserGroup implements UserGroupRepository interface.
func (repo *Repository) CreateUserGroup(ctx context.Context, name, description, gType string, adminID, iconFileID uuid.UUID) (*model.UserGroup, error) {
	g := &model.UserGroup{
		ID:          uuid.Must(uuid.NewV7()),
		Name:        name,
		Description: description,
		Icon:        iconFileID,
		Type:        gType,
	}
	tx, err := repo.requireTx(ctx)
	if err != nil {
		return nil, err
	}
	if err := tx.Create(g).Error; err != nil {
		if gormutil.IsMySQLDuplicatedRecordErr(err) {
			return nil, repository.ErrAlreadyExists
		}
		return nil, err
	}
	admin := &model.UserGroupAdmin{GroupID: g.ID, UserID: adminID}
	if err := tx.Create(admin).Error; err != nil {
		return nil, err
	}
	g.Members = make([]*model.UserGroupMember, 0)
	g.Admins = []*model.UserGroupAdmin{admin}
	return g, nil
}

// UpdateUserGroup implements UserGroupRepository interface.
func (repo *Repository) UpdateUserGroup(ctx context.Context, id uuid.UUID, args repository.UpdateUserGroupArgs) (updated bool, err error) {
	if id == uuid.Nil {
		return false, repository.ErrNilID
	}
	tx, err := repo.requireTx(ctx)
	if err != nil {
		return false, err
	}
	var g model.UserGroup
	if err := forUpdate(tx).First(&g, &model.UserGroup{ID: id}).Error; err != nil {
		return false, convertError(err)
	}

	changes := map[string]interface{}{}
	if args.Name.Valid {
		changes["name"] = args.Name.V
	}
	if args.Description.Valid {
		changes["description"] = args.Description.V
	}
	if args.Type.Valid {
		changes["type"] = args.Type.V
	}
	if args.Icon.Valid {
		changes["icon"] = args.Icon.V
	}

	if len(changes) == 0 {
		return false, nil
	}

	err = tx.Model(&g).Updates(changes).Error
	if gormutil.IsMySQLDuplicatedRecordErr(err) {
		return false, repository.ErrAlreadyExists
	}
	return err == nil, err
}

// DeleteUserGroup implements UserGroupRepository interface.
func (repo *Repository) DeleteUserGroup(ctx context.Context, id uuid.UUID) error {
	if id == uuid.Nil {
		return repository.ErrNilID
	}
	tx, err := repo.requireTx(ctx)
	if err != nil {
		return err
	}
	if err := forUpdate(tx).Select("id").First(&model.UserGroup{ID: id}).Error; err != nil {
		return convertError(err)
	}
	if err := tx.Where(&model.UserGroupMember{GroupID: id}).Delete(&model.UserGroupMember{}).Error; err != nil {
		return err
	}
	if err := tx.Where(&model.UserGroupAdmin{GroupID: id}).Delete(&model.UserGroupAdmin{}).Error; err != nil {
		return err
	}
	result := tx.Delete(&model.UserGroup{ID: id})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return repository.ErrNotFound
	}
	return nil
}

// GetUserGroup implements UserGroupRepository interface.
func (repo *Repository) GetUserGroup(ctx context.Context, id uuid.UUID) (*model.UserGroup, error) {
	if id == uuid.Nil {
		return nil, repository.ErrNotFound
	}
	var g model.UserGroup
	if err := repo.dbFor(ctx).Scopes(userGroupPreloads).First(&g, &model.UserGroup{ID: id}).Error; err != nil {
		return nil, convertError(err)
	}
	return &g, nil
}

// GetUserGroupMemberIDs implements UserGroupRepository interface.
func (repo *Repository) GetUserGroupMemberIDs(ctx context.Context, groupIDs []uuid.UUID) (map[uuid.UUID][]uuid.UUID, error) {
	members := make(map[uuid.UUID][]uuid.UUID)

	if len(groupIDs) == 0 {
		return members, nil
	}

	var rows []struct {
		GroupID uuid.UUID
		UserID  uuid.NullUUID
	}

	if err := repo.dbFor(ctx).
		Table("user_groups AS g").
		Select("g.id AS group_id, m.user_id").
		Joins("LEFT JOIN user_group_members AS m ON m.group_id = g.id").
		Where("g.id IN ?", groupIDs).
		Scan(&rows).Error; err != nil {
		return nil, err
	}

	for _, row := range rows {
		if _, ok := members[row.GroupID]; !ok {
			members[row.GroupID] = []uuid.UUID{}
		}

		if row.UserID.Valid {
			members[row.GroupID] = append(members[row.GroupID], row.UserID.UUID)
		}
	}

	return members, nil
}

// GetUserGroupByName implements UserGroupRepository interface.
func (repo *Repository) GetUserGroupByName(ctx context.Context, name string) (*model.UserGroup, error) {
	if len(name) == 0 {
		return nil, repository.ErrNotFound
	}
	var g model.UserGroup
	if err := repo.dbFor(ctx).Scopes(userGroupPreloads).First(&g, &model.UserGroup{Name: name}).Error; err != nil {
		return nil, convertError(err)
	}
	return &g, nil
}

// GetUserBelongingGroupIDs implements UserGroupRepository interface.
func (repo *Repository) GetUserBelongingGroupIDs(ctx context.Context, userID uuid.UUID) ([]uuid.UUID, error) {
	groups := make([]uuid.UUID, 0)
	if userID == uuid.Nil {
		return groups, nil
	}
	err := repo.dbFor(ctx).
		Model(&model.UserGroupMember{}).
		Where(&model.UserGroupMember{UserID: userID}).
		Pluck("group_id", &groups).
		Error
	return groups, err
}

// GetAllUserGroups implements UserGroupRepository interface.
func (repo *Repository) GetAllUserGroups(ctx context.Context) ([]*model.UserGroup, error) {
	groups := make([]*model.UserGroup, 0)
	err := repo.dbFor(ctx).Scopes(userGroupPreloads).Find(&groups).Error
	return groups, err
}

// GetUserGroupsWithoutIcon implements UserGroupRepository interface.
func (repo *Repository) GetUserGroupsWithoutIcon(ctx context.Context) ([]*model.UserGroup, error) {
	var groups []*model.UserGroup
	err := repo.dbFor(ctx).Where("icon IS NULL").Find(&groups).Error
	return groups, err
}

// AddUserToGroup implements UserGroupRepository interface.
func (repo *Repository) AddUserToGroup(ctx context.Context, userID, groupID uuid.UUID, role string) (added bool, err error) {
	if userID == uuid.Nil || groupID == uuid.Nil {
		return false, repository.ErrNilID
	}
	tx, err := repo.requireTx(ctx)
	if err != nil {
		return false, err
	}
	var g model.UserGroup
	if err := forUpdate(tx).Preload("Members").First(&g, &model.UserGroup{ID: groupID}).Error; err != nil {
		return false, convertError(err)
	}

	if g.IsMember(userID) {
		if err := tx.Model(&model.UserGroupMember{UserID: userID, GroupID: groupID}).Update("role", role).Error; err != nil {
			return false, err
		}
	} else {
		if err := tx.Create(&model.UserGroupMember{UserID: userID, GroupID: groupID, Role: role}).Error; err != nil {
			return false, err
		}
		added = true
	}
	err = tx.Model(&g).UpdateColumn("updated_at", time.Now()).Error
	return added, err
}

// AddUsersToGroup implements UserGroupRepository interface.
func (repo *Repository) AddUsersToGroup(ctx context.Context, users []model.UserGroupMember, groupID uuid.UUID) (before *model.UserGroup, err error) {
	if groupID == uuid.Nil {
		return nil, repository.ErrNilID
	}
	tx, err := repo.requireTx(ctx)
	if err != nil {
		return nil, err
	}
	var g model.UserGroup
	if err := forUpdate(tx).Preload("Members").First(&g, &model.UserGroup{ID: groupID}).Error; err != nil {
		return nil, convertError(err)
	}
	if err := tx.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "group_id"}, {Name: "user_id"}},
		DoUpdates: clause.AssignmentColumns([]string{"role"}),
	}).Create(&users).Error; err != nil {
		return nil, convertError(err)
	}

	if err := tx.Model(&g).UpdateColumn("updated_at", time.Now()).Error; err != nil {
		return nil, err
	}
	return &g, nil
}

// RemoveUserFromGroup implements UserGroupRepository interface.
func (repo *Repository) RemoveUserFromGroup(ctx context.Context, userID, groupID uuid.UUID) (removed bool, err error) {
	if userID == uuid.Nil || groupID == uuid.Nil {
		return false, repository.ErrNilID
	}
	tx, err := repo.requireTx(ctx)
	if err != nil {
		return false, err
	}
	var g model.UserGroup
	if err := forUpdate(tx).Scopes(userGroupPreloads).First(&g, &model.UserGroup{ID: groupID}).Error; err != nil {
		return false, convertError(err)
	}

	result := tx.Delete(&model.UserGroupMember{}, &model.UserGroupMember{UserID: userID, GroupID: groupID})
	if result.Error != nil {
		return false, result.Error
	}
	if result.RowsAffected > 0 {
		err = tx.Model(&model.UserGroup{ID: groupID}).UpdateColumn("updated_at", time.Now()).Error
		return err == nil, err
	}
	return false, nil
}

// RemoveUsersFromGroup implements UserGroupRepository interface.
func (repo *Repository) RemoveUsersFromGroup(ctx context.Context, groupID uuid.UUID) (removed []model.UserGroupMember, err error) {
	if groupID == uuid.Nil {
		return nil, repository.ErrNilID
	}
	tx, err := repo.requireTx(ctx)
	if err != nil {
		return nil, err
	}
	// メンバーの追加・削除と同じ順序でグループを先にロックする。
	if err := forUpdate(tx).Select("id").First(&model.UserGroup{ID: groupID}).Error; err != nil {
		if err == gorm.ErrRecordNotFound {
			return nil, nil
		}
		return nil, err
	}
	if err := tx.Where("group_id = ?", groupID).Find(&removed).Error; err != nil {
		return nil, err
	}
	err = tx.Where("group_id = ?", groupID).Delete(&model.UserGroupMember{}).Error
	return removed, err
}

// AddUserToGroupAdmin implements UserGroupRepository interface.
func (repo *Repository) AddUserToGroupAdmin(ctx context.Context, userID, groupID uuid.UUID) (added bool, err error) {
	if userID == uuid.Nil || groupID == uuid.Nil {
		return false, repository.ErrNilID
	}
	tx, err := repo.requireTx(ctx)
	if err != nil {
		return false, err
	}
	var g model.UserGroup
	if err := forUpdate(tx).First(&g, &model.UserGroup{ID: groupID}).Error; err != nil {
		return false, convertError(err)
	}

	if err := tx.Create(&model.UserGroupAdmin{UserID: userID, GroupID: groupID}).Error; err != nil {
		if gormutil.IsMySQLDuplicatedRecordErr(err) {
			return false, nil
		}
		return false, err
	}
	err = tx.Model(&g).UpdateColumn("updated_at", time.Now()).Error
	return err == nil, err
}

// RemoveUserFromGroupAdmin implements UserGroupRepository interface.
func (repo *Repository) RemoveUserFromGroupAdmin(ctx context.Context, userID, groupID uuid.UUID) (removed bool, err error) {
	if userID == uuid.Nil || groupID == uuid.Nil {
		return false, repository.ErrNilID
	}
	tx, err := repo.requireTx(ctx)
	if err != nil {
		return false, err
	}
	var g model.UserGroup
	// 外側の TX が古いスナップショットを持っていても、グループをロックした時点の管理者数で判定する。
	if err := forUpdate(tx).Preload("Admins", forUpdate).First(&g, &model.UserGroup{ID: groupID}).Error; err != nil {
		return false, convertError(err)
	}

	if !g.IsAdmin(userID) {
		return false, nil
	}
	if len(g.Admins) <= 1 {
		// Adminは必ず一人以上存在している必要がある
		return false, repository.ErrForbidden
	}

	if err := tx.Delete(&model.UserGroupAdmin{}, &model.UserGroupAdmin{UserID: userID, GroupID: groupID}).Error; err != nil {
		return false, err
	}
	err = tx.Model(&model.UserGroup{ID: groupID}).UpdateColumn("updated_at", time.Now()).Error
	return err == nil, err
}

func userGroupPreloads(db *gorm.DB) *gorm.DB {
	return db.
		Preload("Admins").
		Preload("Members")
}
