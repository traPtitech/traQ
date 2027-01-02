//go:generate mockgen -source=$GOFILE -destination=mock_$GOPACKAGE/mock_$GOFILE
package repository

import (
	"context"

	"github.com/gofrs/uuid"

	"github.com/traPtitech/traQ/model"
)

// TagRepository ユーザータグリポジトリ。更新系はトランザクション内で呼び出します。
type TagRepository interface {
	// GetTagByID 指定したIDのタグを取得します
	//
	// 成功した場合、タグとnilを返します。
	// 存在しないタグの場合、ErrNotFoundを返します。
	// DBによるエラーを返すことがあります。
	GetTagByID(ctx context.Context, id uuid.UUID) (*model.Tag, error)
	// GetOrCreateTag 指定したタグを取得するか、生成したものを返します
	//
	// 成功した場合、タグとnilを返します。
	// 引数に問題がある場合、ArgumentErrorを返します。
	// 空文字を指定した場合、ErrNotFoundを返します。
	// DBによるエラーを返すことがあります。
	GetOrCreateTag(ctx context.Context, name string) (*model.Tag, error)
	// AddUserTag 指定したユーザーに指定したタグを付与します
	//
	// 成功した場合、nilを返します。
	// 既に付与されている場合、ErrAlreadyExistsを返します。
	// 引数にuuid.Nilを指定した場合、ErrNilIDを返します。
	// DBによるエラーを返すことがあります。
	AddUserTag(ctx context.Context, userID, tagID uuid.UUID) error
	// ChangeUserTagLock 指定したユーザーの指定したタグのロック状態を変更します
	//
	// 成功した場合、nilを返します。
	// 存在しないユーザータグの場合、ErrNotFoundを返します。
	// 引数にuuid.Nilを指定した場合、ErrNilIDを返します。
	// DBによるエラーを返すことがあります。
	ChangeUserTagLock(ctx context.Context, userID, tagID uuid.UUID, locked bool) error
	// DeleteUserTag 指定したユーザーから指定したタグを削除します
	//
	// 削除したときに true を返します。
	// 引数にuuid.Nilを指定した場合、ErrNilIDを返します。
	// DBによるエラーを返すことがあります。
	DeleteUserTag(ctx context.Context, userID, tagID uuid.UUID) (removed bool, err error)
	// GetUserTagForUpdate トランザクション内でユーザータグをロックして取得します。Tag は読み込みません。
	GetUserTagForUpdate(ctx context.Context, userID, tagID uuid.UUID) (model.UserTag, error)
	// GetUserTag 指定したユーザーの指定したタグのユーザータグを取得します
	//
	// 成功した場合、ユーザータグとnilを返します。
	// 存在しないユーザータグの場合、ErrNotFoundを返します。
	// DBによるエラーを返すことがあります。
	GetUserTag(ctx context.Context, userID, tagID uuid.UUID) (model.UserTag, error)
	// GetUserTagsByUserID 指定したユーザーに付与されているタグを全て取得します
	//
	// 成功した場合、ユーザータグの配列とnilを返します。
	// 存在しないユーザーを指定した場合は空配列とnilを返します。
	// DBによるエラーを返すことがあります。
	GetUserTagsByUserID(ctx context.Context, userID uuid.UUID) ([]model.UserTag, error)
	// GetUserIDsByTagID 指定したタグを持った全ユーザーのUUIDを取得します
	//
	// 成功した場合、UUIDの配列とnilを返します。
	// 存在しないタグを指定した場合は空配列とnilを返します。
	// DBによるエラーを返すことがあります。
	GetUserIDsByTagID(ctx context.Context, tagID uuid.UUID) ([]uuid.UUID, error)
}
