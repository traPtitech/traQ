package gorm

import (
	"context"

	"github.com/gofrs/uuid"
	"gorm.io/gorm"

	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/repository"
	"github.com/traPtitech/traQ/utils/gormutil"
	"github.com/traPtitech/traQ/utils/optional"
)

// CreateClipFolder implements ClipRepository interface.
func (repo *Repository) CreateClipFolder(ctx context.Context, userID uuid.UUID, name string, description string) (*model.ClipFolder, error) {
	if userID == uuid.Nil {
		return nil, repository.ErrNilID
	}

	uid := uuid.Must(uuid.NewV7())
	clipFolder := &model.ClipFolder{
		ID:          uid,
		Description: description,
		Name:        name,
		OwnerID:     userID,
	}
	tx, err := repo.requireTx(ctx)
	if err != nil {
		return nil, err
	}
	if err := tx.Create(clipFolder).Error; err != nil {
		return nil, err
	}
	return clipFolder, nil
}

// UpdateClipFolder implements ClipRepository interface.
func (repo *Repository) UpdateClipFolder(ctx context.Context, folderID uuid.UUID, name optional.Of[string], description optional.Of[string]) (*model.ClipFolder, *model.ClipFolder, error) {
	if folderID == uuid.Nil {
		return nil, nil, repository.ErrNilID
	}
	tx, err := repo.requireTx(ctx)
	if err != nil {
		return nil, nil, err
	}
	var oldFolder, newFolder model.ClipFolder
	if err := forUpdate(tx).First(&oldFolder, &model.ClipFolder{ID: folderID}).Error; err != nil {
		return nil, nil, convertError(err)
	}
	changes := map[string]any{}
	if name.Valid {
		changes["name"] = name.V
	}
	if description.Valid {
		changes["description"] = description.V
	}
	if len(changes) > 0 {
		if err := tx.Model(&oldFolder).Updates(changes).Error; err != nil {
			return nil, nil, err
		}
	}
	if err := tx.Where(&model.ClipFolder{ID: folderID}).First(&newFolder).Error; err != nil {
		return nil, nil, err
	}
	return &oldFolder, &newFolder, nil
}

// DeleteClipFolder implements ClipRepository interface.
func (repo *Repository) DeleteClipFolder(ctx context.Context, folderID uuid.UUID) (*model.ClipFolder, error) {
	if folderID == uuid.Nil {
		return nil, repository.ErrNilID
	}
	tx, err := repo.requireTx(ctx)
	if err != nil {
		return nil, err
	}
	var cf model.ClipFolder
	if err := forUpdate(tx).First(&cf, &model.ClipFolder{ID: folderID}).Error; err != nil {
		return nil, convertError(err)
	}
	if err := tx.Delete(&model.ClipFolderMessage{}, &model.ClipFolderMessage{FolderID: folderID}).Error; err != nil {
		return nil, err
	}
	if err := tx.Delete(&model.ClipFolder{ID: folderID}).Error; err != nil {
		return nil, err
	}
	return &cf, nil
}

// DeleteClipFolderMessage implements ClipRepository interface.
func (repo *Repository) DeleteClipFolderMessage(ctx context.Context, folderID, messageID uuid.UUID) (*model.ClipFolderMessage, uuid.UUID, error) {
	if folderID == uuid.Nil || messageID == uuid.Nil {
		return nil, uuid.Nil, repository.ErrNilID
	}
	tx, err := repo.requireTx(ctx)
	if err != nil {
		return nil, uuid.Nil, err
	}
	var cf model.ClipFolder
	if err := forUpdate(tx).First(&cf, &model.ClipFolder{ID: folderID}).Error; err != nil {
		return nil, uuid.Nil, convertError(err)
	}
	var cfm model.ClipFolderMessage
	key := &model.ClipFolderMessage{MessageID: messageID, FolderID: folderID}
	if err := forUpdate(tx).First(&cfm, key).Error; err != nil && err != gorm.ErrRecordNotFound {
		return nil, uuid.Nil, err
	}
	if err := tx.Delete(&model.ClipFolderMessage{}, key).Error; err != nil {
		return nil, uuid.Nil, err
	}
	return &cfm, cf.OwnerID, nil
}

// AddClipFolderMessage implements ClipRepository interface.
func (repo *Repository) AddClipFolderMessage(ctx context.Context, folderID, messageID uuid.UUID) (*model.ClipFolderMessage, uuid.UUID, error) {
	if folderID == uuid.Nil || messageID == uuid.Nil {
		return nil, uuid.Nil, repository.ErrNilID
	}
	tx, err := repo.requireTx(ctx)
	if err != nil {
		return nil, uuid.Nil, err
	}
	cfm := &model.ClipFolderMessage{FolderID: folderID, MessageID: messageID}
	var cf model.ClipFolder
	if err := forUpdate(tx).First(&cf, &model.ClipFolder{ID: folderID}).Error; err != nil {
		return nil, uuid.Nil, convertError(err)
	}
	// 重複確認の前にメッセージ削除と直列化する。
	if err := forUpdate(tx).Select("id").First(&model.Message{ID: messageID}).Error; err != nil {
		if err == gorm.ErrRecordNotFound {
			return nil, uuid.Nil, repository.ArgError("messageID", "invalid messageId")
		}
		return nil, uuid.Nil, err
	}
	if exists, err := gormutil.RecordExists(tx, cfm); err != nil {
		return nil, uuid.Nil, err
	} else if exists {
		return nil, uuid.Nil, repository.ErrAlreadyExists
	}
	if err := tx.Create(cfm).Error; err != nil {
		return nil, uuid.Nil, err
	}
	if err := tx.Scopes(messagePreloads).First(&cfm.Message, model.Message{ID: messageID}).Error; err != nil {
		return nil, uuid.Nil, err
	}
	return cfm, cf.OwnerID, nil
}

// GetClipFoldersByUserID implements ClipRepository interface.
func (repo *Repository) GetClipFoldersByUserID(ctx context.Context, userID uuid.UUID) ([]*model.ClipFolder, error) {
	if userID == uuid.Nil {
		return nil, repository.ErrNilID
	}

	clipFolders := make([]*model.ClipFolder, 0)

	if err := repo.dbFor(ctx).Find(&clipFolders, "owner_id=?", userID).Error; err != nil {
		return nil, convertError(err)
	}

	return clipFolders, nil
}

// GetClipFolder implements ClipRepository interface.
func (repo *Repository) GetClipFolder(ctx context.Context, folderID uuid.UUID) (*model.ClipFolder, error) {
	if folderID == uuid.Nil {
		return nil, repository.ErrNilID
	}
	clipFolder := &model.ClipFolder{}

	if err := repo.dbFor(ctx).First(clipFolder, &model.ClipFolder{ID: folderID}).Error; err != nil {
		return nil, convertError(err)
	}

	return clipFolder, nil
}

// GetClipFolderMessages implements ClipRepository interface.
func (repo *Repository) GetClipFolderMessages(ctx context.Context, folderID uuid.UUID, query repository.ClipFolderMessageQuery) (messages []*model.ClipFolderMessage, more bool, err error) {
	if folderID == uuid.Nil {
		return nil, false, repository.ErrNilID
	}
	messages = make([]*model.ClipFolderMessage, 0)

	// フォルダ存在チェック
	if exists, err := gormutil.RecordExists(repo.dbFor(ctx), &model.ClipFolder{ID: folderID}); err != nil {
		return nil, false, err
	} else if !exists {
		return nil, false, repository.ErrNotFound
	}

	tx := repo.dbFor(ctx)
	tx = tx.Where("folder_id=?", folderID).Scopes(clipPreloads)

	if query.Asc {
		tx = tx.Order("created_at")
	} else {
		tx = tx.Order("created_at DESC")
	}

	if query.Offset > 0 {
		tx = tx.Offset(query.Offset)
	}

	if query.Limit > 0 {
		err = tx.Limit(query.Limit + 1).Find(&messages).Error
		if len(messages) > query.Limit {
			return messages[:len(messages)-1], true, err
		}
	} else {
		err = tx.Find(&messages).Error
	}
	return messages, false, err
}

// GetMessageClips implements ClipRepository interface.
func (repo *Repository) GetMessageClips(ctx context.Context, userID, messageID uuid.UUID) ([]*model.ClipFolderMessage, error) {
	clips := make([]*model.ClipFolderMessage, 0)
	if userID == uuid.Nil || messageID == uuid.Nil {
		return clips, nil
	}

	err := repo.dbFor(ctx).
		Joins("INNER JOIN clip_folders ON clip_folders.id = clip_folder_messages.folder_id").
		Where("clip_folders.owner_id = ? AND clip_folder_messages.message_id = ?", userID, messageID).
		Find(&clips).
		Error
	return clips, err
}

func clipPreloads(db *gorm.DB) *gorm.DB {
	return db.Preload("Message").Preload("Message.Stamps").Preload("Message.Pin").Preload("Message.Thread")
}
