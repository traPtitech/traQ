package gorm

import (
	"context"
	"unicode/utf8"

	"github.com/gofrs/uuid"
	"gorm.io/gorm/clause"

	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/repository"
	"github.com/traPtitech/traQ/utils/gormutil"
)

// GetTagByID implements TagRepository interface.
func (repo *Repository) GetTagByID(ctx context.Context, id uuid.UUID) (*model.Tag, error) {
	if id == uuid.Nil {
		return nil, repository.ErrNotFound
	}
	tag := &model.Tag{}
	if err := repo.dbFor(ctx).Take(tag, &model.Tag{ID: id}).Error; err != nil {
		return nil, convertError(err)
	}
	return tag, nil
}

// GetOrCreateTag implements TagRepository interface.
func (repo *Repository) GetOrCreateTag(ctx context.Context, name string) (*model.Tag, error) {
	if len(name) == 0 {
		return nil, repository.ErrNotFound
	}
	if utf8.RuneCountInString(name) > 30 {
		return nil, repository.ArgError("name", "tag must be non-empty and shorter than 31 characters")
	}
	tx, err := repo.requireTx(ctx)
	if err != nil {
		return nil, err
	}
	// 先に SELECT すると同名タグを同時に作成した TX の結果がスナップショットに含まれない。
	// 一意制約で作成を直列化してから、実際に保存された ID を読み取る。
	candidate := &model.Tag{ID: uuid.Must(uuid.NewV7()), Name: name}
	if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(candidate).Error; err != nil {
		return nil, err
	}
	tag := &model.Tag{}
	if err := tx.Take(tag, &model.Tag{Name: name}).Error; err != nil {
		return nil, convertError(err)
	}
	return tag, nil
}

// AddUserTag implements TagRepository interface.
func (repo *Repository) AddUserTag(ctx context.Context, userID, tagID uuid.UUID) error {
	if userID == uuid.Nil || tagID == uuid.Nil {
		return repository.ErrNilID
	}
	tx, err := repo.requireTx(ctx)
	if err != nil {
		return err
	}
	ut := &model.UsersTag{
		UserID: userID,
		TagID:  tagID,
	}
	// TODO タグの存在確認
	if err := tx.Create(ut).Error; err != nil {
		if gormutil.IsMySQLDuplicatedRecordErr(err) {
			return repository.ErrAlreadyExists
		}
		return err
	}
	return nil
}

// ChangeUserTagLock implements TagRepository interface.
func (repo *Repository) ChangeUserTagLock(ctx context.Context, userID, tagID uuid.UUID, locked bool) error {
	if userID == uuid.Nil || tagID == uuid.Nil {
		return repository.ErrNilID
	}

	tx, err := repo.requireTx(ctx)
	if err != nil {
		return err
	}
	result := tx.Model(&model.UsersTag{UserID: userID, TagID: tagID}).Update("is_locked", locked)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return repository.ErrNotFound
	}
	return nil
}

// DeleteUserTag implements TagRepository interface.
func (repo *Repository) DeleteUserTag(ctx context.Context, userID, tagID uuid.UUID) (bool, error) {
	if userID == uuid.Nil || tagID == uuid.Nil {
		return false, repository.ErrNilID
	}
	tx, err := repo.requireTx(ctx)
	if err != nil {
		return false, err
	}
	result := tx.Delete(&model.UsersTag{}, &model.UsersTag{UserID: userID, TagID: tagID})
	return result.RowsAffected > 0, result.Error
}

// GetUserTagForUpdate はロック状態の判定から削除までユーザータグをロックする。
func (repo *Repository) GetUserTagForUpdate(ctx context.Context, userID, tagID uuid.UUID) (model.UserTag, error) {
	if userID == uuid.Nil || tagID == uuid.Nil {
		return nil, repository.ErrNotFound
	}
	tx, err := repo.requireTx(ctx)
	if err != nil {
		return nil, err
	}
	var ut model.UsersTag
	if err := forUpdate(tx).Take(&ut, &model.UsersTag{UserID: userID, TagID: tagID}).Error; err != nil {
		return nil, convertError(err)
	}
	return &ut, nil
}

// GetUserTag implements TagRepository interface.
func (repo *Repository) GetUserTag(ctx context.Context, userID, tagID uuid.UUID) (model.UserTag, error) {
	if userID == uuid.Nil || tagID == uuid.Nil {
		return nil, repository.ErrNotFound
	}
	ut := &model.UsersTag{}
	if err := repo.dbFor(ctx).Preload("Tag").Take(ut, &model.UsersTag{UserID: userID, TagID: tagID}).Error; err != nil {
		return nil, convertError(err)
	}
	return ut, nil
}

// GetUserTagsByUserID implements TagRepository interface.
func (repo *Repository) GetUserTagsByUserID(ctx context.Context, userID uuid.UUID) (tags []model.UserTag, err error) {
	var tmp []*model.UsersTag
	if userID == uuid.Nil {
		return tags, nil
	}
	err = repo.dbFor(ctx).
		Preload("Tag").
		Where(&model.UsersTag{UserID: userID}).
		Order("created_at").
		Find(&tmp).
		Error
	tags = make([]model.UserTag, len(tmp))
	for i, tag := range tmp {
		tags[i] = tag
	}
	return tags, err
}

// GetUserIDsByTagID implements TagRepository interface.
func (repo *Repository) GetUserIDsByTagID(ctx context.Context, tagID uuid.UUID) (arr []uuid.UUID, err error) {
	arr = make([]uuid.UUID, 0)
	if tagID == uuid.Nil {
		return arr, nil
	}
	err = repo.dbFor(ctx).
		Model(&model.UsersTag{}).
		Where(&model.UsersTag{TagID: tagID}).
		Pluck("user_id", &arr).
		Error
	return arr, err
}
