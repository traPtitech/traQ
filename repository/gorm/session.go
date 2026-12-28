package gorm

import (
	"context"

	"github.com/gofrs/uuid"
	"gorm.io/gorm"

	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/repository"
)

type SessionRepository struct {
	DBProvider
}

func NewSessionRepository(db *gorm.DB) *SessionRepository {
	return &SessionRepository{NewDBProvider(db)}
}

func (r *SessionRepository) GetByToken(ctx context.Context, token string) (*model.SessionRecord, error) {
	return firstSession(r.DB(ctx), &model.SessionRecord{Token: token})
}

func (r *SessionRepository) GetByRefID(ctx context.Context, refID uuid.UUID) (*model.SessionRecord, error) {
	return firstSession(r.DB(ctx), &model.SessionRecord{ReferenceID: refID})
}

func (r *SessionRepository) GetByTokenForUpdate(ctx context.Context, token string) (*model.SessionRecord, error) {
	tx, err := r.RequireTx(ctx)
	if err != nil {
		return nil, err
	}
	return firstSession(forUpdate(tx), &model.SessionRecord{Token: token})
}

func firstSession(db *gorm.DB, condition *model.SessionRecord) (*model.SessionRecord, error) {
	var record model.SessionRecord
	if err := db.First(&record, condition).Error; err != nil {
		if err == gorm.ErrRecordNotFound {
			return nil, repository.ErrNotFound
		}
		return nil, err
	}
	return &record, nil
}

func (r *SessionRepository) ListByUserID(ctx context.Context, userID uuid.UUID) ([]*model.SessionRecord, error) {
	var records []*model.SessionRecord
	err := r.DB(ctx).Find(&records, &model.SessionRecord{UserID: userID}).Error
	return records, err
}

func (r *SessionRepository) Create(ctx context.Context, record *model.SessionRecord) error {
	tx, err := r.RequireTx(ctx)
	if err != nil {
		return err
	}
	return tx.Create(record).Error
}

func (r *SessionRepository) UpdateData(ctx context.Context, token string, data []byte) error {
	tx, err := r.RequireTx(ctx)
	if err != nil {
		return err
	}
	return tx.Model(&model.SessionRecord{Token: token}).Update("data", data).Error
}

func (r *SessionRepository) DeleteByToken(ctx context.Context, token string) error {
	tx, err := r.RequireTx(ctx)
	if err != nil {
		return err
	}
	return tx.Delete(&model.SessionRecord{Token: token}).Error
}

// DeleteByUserID は実際に削除するセッションに対応するキャッシュキーを返す。
func (r *SessionRepository) DeleteByUserID(ctx context.Context, userID uuid.UUID) ([]string, error) {
	tx, err := r.RequireTx(ctx)
	if err != nil {
		return nil, err
	}
	var tokens []string
	if err := forUpdate(tx).Model(&model.SessionRecord{}).Where("user_id = ?", userID).Pluck("token", &tokens).Error; err != nil {
		return nil, err
	}
	if len(tokens) == 0 {
		return nil, nil
	}
	if err := tx.Delete(&model.SessionRecord{}, "token IN ?", tokens).Error; err != nil {
		return nil, err
	}
	return tokens, nil
}
