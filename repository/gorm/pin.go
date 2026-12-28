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
	tx, err := repo.RequireTx(ctx)
	if err != nil {
		return nil, err
	}
	var msg model.Message
	if err := forUpdate(tx).First(&msg, &model.Message{ID: messageID}).Error; err != nil {
		return nil, convertError(err)
	}

	pin := model.Pin{ID: uuid.Must(uuid.NewV7()), MessageID: messageID, UserID: userID}
	if err := tx.Create(&pin).Error; err != nil {
		if gormutil.IsMySQLDuplicatedRecordErr(err) {
			return nil, repository.ErrAlreadyExists
		}
		return nil, err
	}
	pin.Message = msg
	return &pin, nil
}

// UnpinMessage implements PinRepository interface.
func (repo *Repository) UnpinMessage(ctx context.Context, messageID uuid.UUID) (*model.Pin, error) {
	if messageID == uuid.Nil {
		return nil, repository.ErrNilID
	}
	tx, err := repo.RequireTx(ctx)
	if err != nil {
		return nil, err
	}
	var pin model.Pin
	if err := forUpdate(tx).Preload("Message").Where(&model.Pin{MessageID: messageID}).First(&pin).Error; err != nil {
		return nil, convertError(err)
	}
	if err := tx.Delete(&pin).Error; err != nil {
		return nil, err
	}
	return &pin, nil
}

// GetPinnedMessageByChannelID implements PinRepository interface.
func (repo *Repository) GetPinnedMessageByChannelID(ctx context.Context, channelID uuid.UUID) (pins []*model.Pin, err error) {
	pins = make([]*model.Pin, 0)
	if channelID == uuid.Nil {
		return pins, nil
	}
	err = repo.DB(ctx).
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
