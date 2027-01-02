package gorm

import (
	"context"

	vd "github.com/go-ozzo/ozzo-validation/v4"
	"github.com/gofrs/uuid"

	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/repository"
	"github.com/traPtitech/traQ/utils/validator"
)

// CreateStampPalette implements StampPaletteRepository interface.
func (repo *Repository) CreateStampPalette(ctx context.Context, name, description string, stamps model.UUIDs, userID uuid.UUID) (sp *model.StampPalette, err error) {
	if userID == uuid.Nil {
		return nil, repository.ErrNilID
	}
	stampPalette := &model.StampPalette{
		ID:          uuid.Must(uuid.NewV7()),
		Name:        name,
		Description: description,
		Stamps:      stamps,
		CreatorID:   userID,
	}

	tx, err := repo.requireTx(ctx)
	if err != nil {
		return nil, err
	}
	// 名前チェック
	if err := vd.Validate(name, validator.StampPaletteNameRuleRequired...); err != nil {
		return nil, repository.ArgError("name", "Name must be 1-30")
	}
	// 説明チェック
	if err := vd.Validate(description, validator.StampPaletteDescriptionRule...); err != nil {
		return nil, repository.ArgError("description", "Description must be 0-1000")
	}
	// スタンプ上限チェック
	// SqlのValuerが実装されていると、その結果でバリデーションをかけるため[]uuid.UUIDに変換
	uuids := stamps.ToUUIDSlice()
	if err := vd.Validate(uuids, validator.StampPaletteStampsRuleNotNil...); err != nil {
		return nil, repository.ArgError("stamps", "stamps must be 0-200")
	}
	// スタンプ存在チェック
	if err := repo.ExistStamps(ctx, stamps); err != nil {
		return nil, err
	}

	if err := tx.Create(stampPalette).Error; err != nil {
		return nil, err
	}
	return stampPalette, nil
}

// UpdateStampPalette implements StampPaletteRepository interface.
func (repo *Repository) UpdateStampPalette(ctx context.Context, id uuid.UUID, args repository.UpdateStampPaletteArgs) (bool, error) {
	if id == uuid.Nil {
		return false, repository.ErrNilID
	}
	tx, err := repo.requireTx(ctx)
	if err != nil {
		return false, err
	}
	changes := map[string]any{}
	var sp model.StampPalette
	if err := forUpdate(tx).First(&sp, &model.StampPalette{ID: id}).Error; err != nil {
		return false, convertError(err)
	}

	if args.Name.Valid {
		if err := vd.Validate(args.Name.V, validator.StampPaletteNameRuleRequired...); err != nil {
			return false, repository.ArgError("args.Name", "Name must be 1-30")
		}
		changes["name"] = args.Name.V
	}
	if args.Description.Valid {
		if err := vd.Validate(args.Description.V, validator.StampPaletteDescriptionRule...); err != nil {
			return false, repository.ArgError("args.Description", "Description must be 0-1000")
		}
		changes["description"] = args.Description.V
	}
	if args.Stamps != nil {
		uuids := args.Stamps.ToUUIDSlice()
		if err := vd.Validate(uuids, validator.StampPaletteStampsRuleNotNil...); err != nil {
			return false, repository.ArgError("args.Stamps", "stamps must be 0-200")
		}
		if err := repo.ExistStamps(ctx, args.Stamps); err != nil {
			return false, err
		}
		changes["stamps"] = args.Stamps
	}

	if len(changes) == 0 {
		return false, nil
	}
	if err := tx.Model(&sp).Updates(changes).Error; err != nil {
		return false, err
	}
	return true, nil
}

// GetStampPalette implements StampPaletteRepository interface.
func (repo *Repository) GetStampPalette(ctx context.Context, id uuid.UUID) (sp *model.StampPalette, err error) {
	if id == uuid.Nil {
		return nil, repository.ErrNotFound
	}
	sp = &model.StampPalette{}
	if err := repo.dbFor(ctx).Take(sp, &model.StampPalette{ID: id}).Error; err != nil {
		return nil, convertError(err)
	}
	return sp, nil
}

// DeleteStampPalette implements StampPaletteRepository interface.
func (repo *Repository) DeleteStampPalette(ctx context.Context, id uuid.UUID) (uuid.UUID, error) {
	if id == uuid.Nil {
		return uuid.Nil, repository.ErrNilID
	}
	tx, err := repo.requireTx(ctx)
	if err != nil {
		return uuid.Nil, err
	}
	stampPalette, err := repo.GetStampPalette(ctx, id)
	if err != nil {
		return uuid.Nil, err
	}
	result := tx.Delete(&model.StampPalette{ID: id})
	if result.Error != nil {
		return uuid.Nil, result.Error
	}
	if result.RowsAffected == 0 {
		return uuid.Nil, repository.ErrNotFound
	}
	return stampPalette.CreatorID, nil
}

// GetStampPalettes implements StampPaletteRepository interface.
func (repo *Repository) GetStampPalettes(ctx context.Context, userID uuid.UUID) (sps []*model.StampPalette, err error) {
	sps = make([]*model.StampPalette, 0)
	tx := repo.dbFor(ctx)
	return sps, tx.Where("creator_id = ?", userID).Find(&sps).Error
}
