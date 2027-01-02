package gorm

import (
	"context"

	"github.com/gofrs/uuid"
	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/repository"
)

func (repo *Repository) CreateSoundboardItem(ctx context.Context, args repository.CreateSoundboardItemArgs) error {
	tx, err := repo.requireTx(ctx)
	if err != nil {
		return err
	}
	return tx.Create(&model.SoundboardItem{
		ID:        args.SoundID,
		Name:      args.SoundName,
		StampID:   args.StampID,
		CreatorID: args.CreatorID,
	}).Error
}

func (repo *Repository) GetAllSoundboardItems(ctx context.Context) ([]*model.SoundboardItem, error) {
	items := make([]*model.SoundboardItem, 0)
	if err := repo.dbFor(ctx).Find(&items).Error; err != nil {
		return nil, err
	}
	return items, nil
}

func (repo *Repository) GetSoundboardByCreatorID(ctx context.Context, creatorID uuid.UUID) ([]*model.SoundboardItem, error) {
	items := make([]*model.SoundboardItem, 0)
	if err := repo.dbFor(ctx).Where(&model.SoundboardItem{CreatorID: creatorID}).Find(&items).Error; err != nil {
		return nil, err
	}
	return items, nil
}

func (repo *Repository) UpdateSoundboardCreatorID(ctx context.Context, soundID uuid.UUID, creatorID uuid.UUID) error {
	tx, err := repo.requireTx(ctx)
	if err != nil {
		return err
	}
	return tx.Model(&model.SoundboardItem{}).Where("id = ?", soundID).Update("creator_id", creatorID).Error
}

func (repo *Repository) DeleteSoundboardItem(ctx context.Context, soundID uuid.UUID) error {
	tx, err := repo.requireTx(ctx)
	if err != nil {
		return err
	}
	return tx.Delete(&model.SoundboardItem{}, soundID).Error
}
