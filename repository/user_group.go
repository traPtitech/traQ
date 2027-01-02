package repository

import (
	"context"

	"github.com/gofrs/uuid"

	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/utils/optional"
)

// UpdateUserGroupArgs ユーザーグループ更新引数
type UpdateUserGroupArgs struct {
	Name        optional.Of[string]
	Description optional.Of[string]
	Type        optional.Of[string]
	Icon        optional.Of[uuid.UUID]
}

// UserGroupRepository ユーザーグループリポジトリ。更新系はトランザクション内で呼び出します。
type UserGroupRepository interface {
	// CreateUserGroup ユーザーグループを作成します
	//
	// 成功した場合、ユーザーグループとnilを返します。
	// 既にNameが使われている場合、ErrAlreadyExistsを返します。
	// DBによるエラーを返すことがあります。
	CreateUserGroup(ctx context.Context, name, description, gType string, adminID, iconFileID uuid.UUID) (*model.UserGroup, error)
	// UpdateUserGroup 指定したユーザーグループを更新します
	//
	// 更新項目が指定され、更新に成功したときに true を返します。
	// 存在しないグループの場合、ErrNotFoundを返します。
	// 引数にuuid.Nilを指定した場合、ErrNilIDを返します。
	// 既にNameが使われている場合、ErrAlreadyExistsを返します。
	// DBによるエラーを返すことがあります。
	UpdateUserGroup(ctx context.Context, id uuid.UUID, args UpdateUserGroupArgs) (updated bool, err error)
	// DeleteUserGroup 指定したユーザーグループを削除します
	//
	// 成功した場合、nilを返します。
	// 引数にuuid.Nilを指定した場合、ErrNilIDを返します。
	// 存在しないグループの場合、ErrNotFoundを返します。
	// DBによるエラーを返すことがあります。
	DeleteUserGroup(ctx context.Context, id uuid.UUID) error
	// GetUserGroup 指定したIDのユーザーグループを取得します
	//
	// 成功した場合、ユーザーグループとnilを返します。
	// 存在しないグループの場合、ErrNotFoundを返します。
	// DBによるエラーを返すことがあります。
	GetUserGroup(ctx context.Context, id uuid.UUID) (*model.UserGroup, error)
	// GetUserGroupMemberIDs 指定したグループのメンバーのUUIDを一括取得します。
	//
	// グループUUIDをキー、メンバーUUIDの配列を値とするマップを返します。
	// 存在する空のグループは空配列となり、存在しないグループはマップに含まれません。
	// DBによるエラーを返すことがあります。
	GetUserGroupMemberIDs(ctx context.Context, groupIDs []uuid.UUID) (map[uuid.UUID][]uuid.UUID, error)
	// GetUserGroupByName 指定した名前のユーザーグループを取得します
	//
	// 成功した場合、ユーザーグループとnilを返します。
	// 存在しないグループの場合、ErrNotFoundを返します。
	// DBによるエラーを返すことがあります。
	GetUserGroupByName(ctx context.Context, name string) (*model.UserGroup, error)
	// GetUserBelongingGroupIDs 指定したユーザーが所属しているグループのUUIDを取得します
	//
	// 成功した場合、ユーザーグループのUUIDの配列とnilを返します。
	// 存在しないユーザーを指定した場合は空配列とnilを返します。
	// DBによるエラーを返すことがあります。
	GetUserBelongingGroupIDs(ctx context.Context, userID uuid.UUID) ([]uuid.UUID, error)
	// GetAllUserGroups 全てのグループを取得します
	//
	// 成功した場合、ユーザーグループの配列とnilを返します。
	// DBによるエラーを返すことがあります。
	GetAllUserGroups(ctx context.Context) ([]*model.UserGroup, error)
	// GetUserGroupsWithoutIcon アイコンが未設定のグループを取得します。メンバーと管理者は読み込みません。
	GetUserGroupsWithoutIcon(ctx context.Context) ([]*model.UserGroup, error)
	// AddUserToGroup 指定したグループに指定したユーザーを追加します
	//
	// 新規追加なら true、既存メンバーのロール更新なら false を返します。
	// 存在しないグループの場合、ErrNotFoundを返します。
	// 引数にuuid.Nilを指定した場合、ErrNilIDを返します。
	// DBによるエラーを返すことがあります。
	AddUserToGroup(ctx context.Context, userID, groupID uuid.UUID, role string) (added bool, err error)
	// AddUsersToGroup 指定したグループに指定した複数のユーザーを追加します
	//
	// 一括更新前のメンバーを含むグループを返します。
	// 存在しないグループの場合、ErrNotFoundを返します。
	// 引数にuuid.Nilを指定した場合、ErrNilIDを返します。
	// DBによるエラーを返すことがあります。
	AddUsersToGroup(ctx context.Context, users []model.UserGroupMember, groupID uuid.UUID) (before *model.UserGroup, err error)
	// RemoveUserFromGroup 指定したグループから指定したユーザーを削除します
	//
	// メンバーを削除したときに true を返します。
	// 存在しないグループの場合、ErrNotFoundを返します。
	// 引数にuuid.Nilを指定した場合、ErrNilIDを返します。
	// DBによるエラーを返すことがあります。
	RemoveUserFromGroup(ctx context.Context, userID, groupID uuid.UUID) (removed bool, err error)
	// RemoveUsersFromGroup 指定したグループから指定した複数のユーザーを削除します
	//
	// 削除したメンバーを返します。グループが存在しない場合も成功します。
	// 引数にuuid.Nilを指定した場合、ErrNilIDを返します。
	// DBによるエラーを返すことがあります。
	RemoveUsersFromGroup(ctx context.Context, groupID uuid.UUID) (removed []model.UserGroupMember, err error)
	// AddUserToGroupAdmin 指定したグループの管理者に指定したユーザーを追加します
	//
	// 新規追加したときに true を返します。
	// 存在しないグループの場合、ErrNotFoundを返します。
	// 引数にuuid.Nilを指定した場合、ErrNilIDを返します。
	// DBによるエラーを返すことがあります。
	AddUserToGroupAdmin(ctx context.Context, userID, groupID uuid.UUID) (added bool, err error)
	// RemoveUserFromGroupAdmin 指定したグループの管理者から指定したユーザーを削除します
	//
	// 管理者を削除したときに true を返します。
	// 存在しないグループの場合、ErrNotFoundを返します。
	// グループから管理者が居なくなる場合、ErrForbiddenを返します。
	// 引数にuuid.Nilを指定した場合、ErrNilIDを返します。
	// DBによるエラーを返すことがあります。
	RemoveUserFromGroupAdmin(ctx context.Context, userID, groupID uuid.UUID) (removed bool, err error)
}
