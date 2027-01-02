package gorm

import (
	"context"

	"github.com/gofrs/uuid"

	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/repository"
	"github.com/traPtitech/traQ/utils/gormutil"
)

// AddStar implements StarRepository interface.
func (repo *Repository) AddStar(ctx context.Context, userID, channelID uuid.UUID) error {
	if userID == uuid.Nil || channelID == uuid.Nil {
		return repository.ErrNilID
	}
	tx, err := repo.requireTx(ctx)
	if err != nil {
		return err
	}
	var s model.Star
	result := tx.FirstOrCreate(&s, &model.Star{UserID: userID, ChannelID: channelID})
	if result.Error != nil {
		if !gormutil.IsMySQLDuplicatedRecordErr(result.Error) {
			return result.Error
		}
	}
	return nil
}

// RemoveStar implements StarRepository interface.
func (repo *Repository) RemoveStar(ctx context.Context, userID, channelID uuid.UUID) (bool, error) {
	if userID == uuid.Nil || channelID == uuid.Nil {
		return false, repository.ErrNilID
	}
	tx, err := repo.requireTx(ctx)
	if err != nil {
		return false, err
	}
	result := tx.Delete(&model.Star{}, &model.Star{UserID: userID, ChannelID: channelID})
	return result.RowsAffected > 0, result.Error
}

// GetStaredChannels implements StarRepository interface.
func (repo *Repository) GetStaredChannels(ctx context.Context, userID uuid.UUID) (ids []uuid.UUID, err error) {
	ids = make([]uuid.UUID, 0)
	if userID == uuid.Nil {
		return ids, nil
	}
	return ids, repo.dbFor(ctx).Model(&model.Star{}).Where(&model.Star{UserID: userID}).Pluck("channel_id", &ids).Error
}
