package gorm

import (
	"context"

	"github.com/gofrs/uuid"
	"gorm.io/gorm"

	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/repository"
	"github.com/traPtitech/traQ/utils/gormutil"
)

// PinMessage implements PinRepository interface.
func (repo *Repository) PinMessage(ctx context.Context, messageID, userID uuid.UUID) (*model.Pin, error) {
	if messageID == uuid.Nil || userID == uuid.Nil {
		return nil, repository.ErrNilID
	}
	var (
		p model.Pin
		m model.Message
	)
	err := repo.withRequiredTx(ctx, func(tx *gorm.DB) error {
		if err := forUpdate(tx).First(&m, &model.Message{ID: messageID}).Error; err != nil {
			return convertError(err)
		}

		p = model.Pin{ID: uuid.Must(uuid.NewV7()), MessageID: messageID, UserID: userID}
		if err := tx.Create(&p).Error; err != nil {
			if gormutil.IsMySQLDuplicatedRecordErr(err) {
				return repository.ErrAlreadyExists
			}
			return err
		}
		p.Message = m
		return nil
	})
	if err != nil {
		return nil, err
	}
	repo.invalidateMessage(ctx, messageID)
	return &p, err
}

// UnpinMessage implements PinRepository interface.
func (repo *Repository) UnpinMessage(ctx context.Context, messageID uuid.UUID) (*model.Pin, error) {
	if messageID == uuid.Nil {
		return nil, repository.ErrNilID
	}
	var pin model.Pin
	err := repo.withRequiredTx(ctx, func(tx *gorm.DB) error {
		if err := forUpdate(tx).Preload("Message").Where(&model.Pin{MessageID: messageID}).First(&pin).Error; err != nil {
			return convertError(err)
		}
		return tx.Delete(model.Pin{}, &model.Pin{MessageID: messageID}).Error
	})
	if err != nil {
		return nil, err
	}
	repo.invalidateMessage(ctx, messageID)
	return &pin, nil
}

func (repo *Repository) GetPinnedMessageIDs(ctx context.Context, channelID uuid.UUID) ([]uuid.UUID, error) {
	var ids []uuid.UUID
	err := repo.dbFor(ctx).Model(&model.Pin{}).
		Joins("INNER JOIN messages ON messages.id = pins.message_id AND messages.channel_id = ?", channelID).
		Pluck("pins.message_id", &ids).Error
	return ids, err
}

// GetPinnedMessageByChannelID implements PinRepository interface.
func (repo *Repository) GetPinnedMessageByChannelID(ctx context.Context, channelID uuid.UUID) (pins []*model.Pin, err error) {
	pins = make([]*model.Pin, 0)
	if channelID == uuid.Nil {
		return pins, nil
	}
	err = repo.dbFor(ctx).
		Scopes(pinPreloads).
		Joins("INNER JOIN messages ON messages.id = pins.message_id AND messages.channel_id = ?", channelID).
		Find(&pins).
		Error
	return
}

func pinPreloads(db *gorm.DB) *gorm.DB {
	return db.
		Preload("Message").
		Preload("Message.Stamps").
		Preload("Message.Thread")
}
