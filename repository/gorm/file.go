package gorm

import (
	"context"

	"github.com/gofrs/uuid"
	"gorm.io/gorm"

	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/repository"
)

// GetFileMetas implements FileRepository interface.
func (repo *Repository) GetFileMetas(ctx context.Context, q repository.FilesQuery) (result []*model.FileMeta, more bool, err error) {
	files := make([]*model.FileMeta, 0)
	tx := repo.dbFor(ctx).
		Where("files.type = ?", q.Type.String()).
		Scopes(filePreloads)

	if q.ChannelID.Valid {
		if q.ChannelID.V == uuid.Nil {
			tx = tx.Where("files.channel_id IS NULL")
		} else {
			tx = tx.Where("files.channel_id = ?", q.ChannelID.V)
		}
	}
	if q.UploaderID.Valid {
		if q.UploaderID.V == uuid.Nil {
			tx = tx.Where("files.creator_id IS NULL")
		} else {
			tx = tx.Where("files.creator_id = ?", q.UploaderID.V)
		}
	}

	if q.Inclusive {
		if q.Since.Valid {
			tx = tx.Where("files.created_at >= ?", q.Since.V)
		}
		if q.Until.Valid {
			tx = tx.Where("files.created_at <= ?", q.Until.V)
		}
	} else {
		if q.Since.Valid {
			tx = tx.Where("files.created_at > ?", q.Since.V)
		}
		if q.Until.Valid {
			tx = tx.Where("files.created_at < ?", q.Until.V)
		}
	}

	if q.Asc {
		tx = tx.Order("files.created_at")
	} else {
		tx = tx.Order("files.created_at DESC")
	}

	if q.Offset > 0 {
		tx = tx.Offset(q.Offset)
	}

	if q.Limit > 0 {
		err = tx.Limit(q.Limit + 1).Find(&files).Error
		if len(files) > q.Limit {
			return files[:len(files)-1], true, err
		}
	} else {
		err = tx.Find(&files).Error
	}
	return files, false, err
}

func (repo *Repository) SaveFileMeta(ctx context.Context, meta *model.FileMeta, acl []*model.FileACLEntry) error {
	if meta == nil || meta.ID == uuid.Nil {
		return repository.ErrNilID
	}
	tx, err := repo.requireTx(ctx)
	if err != nil {
		return err
	}
	// Create files, files_thumbnails
	if err := tx.Create(meta).Error; err != nil {
		return err
	}
	for _, entry := range acl {
		entry.FileID = meta.ID
	}
	return tx.Create(acl).Error
}

// GetFileMeta implements FileRepository interface.
func (repo *Repository) GetFileMeta(ctx context.Context, fileID uuid.UUID) (*model.FileMeta, error) {
	if fileID == uuid.Nil {
		return nil, repository.ErrNotFound
	}
	f := &model.FileMeta{}
	if err := repo.dbFor(ctx).
		Scopes(filePreloads).
		First(f, &model.FileMeta{ID: fileID}).
		Error; err != nil {
		return nil, convertError(err)
	}
	return f, nil
}

// DeleteFileMeta implements FileRepository interface.
func (repo *Repository) DeleteFileMeta(ctx context.Context, fileID uuid.UUID) error {
	if fileID == uuid.Nil {
		return repository.ErrNilID
	}

	tx, err := repo.requireTx(ctx)
	if err != nil {
		return err
	}
	if err := tx.Delete(&model.FileMeta{ID: fileID}).Error; err != nil {
		return err
	}
	return repo.deleteThumbnails(ctx, tx, model.FileThumbnail{FileID: fileID})
}

// IsFileAccessible implements FileRepository interface.
func (repo *Repository) IsFileAccessible(ctx context.Context, fileID, userID uuid.UUID) (bool, error) {
	var result struct {
		Allow int
		Deny  int
	}
	err := repo.dbFor(ctx).
		Model(&model.FileACLEntry{}).
		Select("COUNT(allow = TRUE OR NULL) AS allow, COUNT(allow = FALSE OR NULL) AS `deny`").
		Where("file_id = ? AND user_id IN (?)", fileID, []uuid.UUID{userID, uuid.Nil}).
		Scan(&result).
		Error
	if err != nil {
		return false, err
	}
	return result.Allow > 0 && result.Deny == 0, nil
}

func filePreloads(db *gorm.DB) *gorm.DB {
	return db.Preload("Thumbnails")
}

// DeleteFileThumbnail implements FileRepository interface.
func (repo *Repository) DeleteFileThumbnail(ctx context.Context, fileID uuid.UUID, thumbnailType model.ThumbnailType) error {
	tx, err := repo.requireTx(ctx)
	if err != nil {
		return err
	}
	if fileID == uuid.Nil {
		return repository.ErrNilID
	}
	return repo.deleteThumbnails(ctx, tx, model.FileThumbnail{FileID: fileID, Type: thumbnailType})
}

func (repo *Repository) deleteThumbnails(ctx context.Context, tx *gorm.DB, filter model.FileThumbnail) error {
	result := tx.Delete(&model.FileThumbnail{}, &filter)
	if result.Error == nil && result.RowsAffected > 0 {
		// スタンプ一覧と ETag はサムネイルの有無にも依存する。
		repo.invalidateStamps(ctx)
	}
	return result.Error
}
