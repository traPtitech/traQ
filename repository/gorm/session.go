package gorm

import (
	"bytes"
	"context"
	"time"

	"github.com/gofrs/uuid"
	"github.com/motoki317/sc"
	"gorm.io/gorm"

	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/repository"
)

// MariaDB の照合順序にかかわらず、トークンとキャッシュキーは完全一致で扱う。
const sessionTokenCondition = "token = BINARY ?"

type sessionCache = sc.Cache[string, *model.SessionRecord]

func newSessionCache(r *Repository) *sessionCache {
	return sc.NewMust(r.loadSession, 24*time.Hour, 24*time.Hour, sc.WithLRUBackend(2048))
}

func (r *Repository) invalidateSessions(ctx context.Context, tokens ...string) {
	tx := currentTx(ctx)
	tx.mu.Lock()
	defer tx.mu.Unlock()
	keys := tx.sessions[r.sessions]
	if keys == nil {
		keys = make(map[string]struct{})
		tx.sessions[r.sessions] = keys
	}
	for _, token := range tokens {
		keys[token] = struct{}{}
	}
}

func (r *Repository) GetSessionByToken(ctx context.Context, token string) (*model.SessionRecord, error) {
	if token == "" {
		return nil, repository.ErrNotFound
	}
	if currentTx(ctx) != nil {
		return r.loadSession(ctx, token)
	}
	rec, err := r.sessions.Get(ctx, token)
	if err != nil {
		return nil, err
	}
	result := *rec
	result.Data = bytes.Clone(rec.Data)
	return &result, nil
}

func (r *Repository) loadSession(ctx context.Context, token string) (*model.SessionRecord, error) {
	return firstSession(r.dbFor(ctx).Where(sessionTokenCondition, token))
}

func (r *Repository) GetSessionByRefID(ctx context.Context, refID uuid.UUID) (*model.SessionRecord, error) {
	if refID == uuid.Nil {
		return nil, repository.ErrNotFound
	}
	return firstSession(r.dbFor(ctx).Where("reference_id = ?", refID))
}

func (r *Repository) GetSessionByTokenForUpdate(ctx context.Context, token string) (*model.SessionRecord, error) {
	tx, err := r.requireTx(ctx)
	if err != nil {
		return nil, err
	}
	if token == "" {
		return nil, repository.ErrNotFound
	}
	return firstSession(forUpdate(tx).Where(sessionTokenCondition, token))
}

func firstSession(db *gorm.DB) (*model.SessionRecord, error) {
	var record model.SessionRecord
	if err := db.First(&record).Error; err != nil {
		if err == gorm.ErrRecordNotFound {
			return nil, repository.ErrNotFound
		}
		return nil, err
	}
	return &record, nil
}

func (r *Repository) GetSessionsByUserID(ctx context.Context, userID uuid.UUID) ([]*model.SessionRecord, error) {
	var records []*model.SessionRecord
	err := r.dbFor(ctx).Find(&records, "user_id = ?", userID).Error
	return records, err
}

func (r *Repository) CreateSession(ctx context.Context, record *model.SessionRecord) error {
	tx, err := r.requireTx(ctx)
	if err != nil {
		return err
	}
	if err := tx.Create(record).Error; err != nil {
		return err
	}
	r.invalidateSessions(ctx, record.Token)
	return nil
}

func (r *Repository) UpdateSessionData(ctx context.Context, token string, data []byte) error {
	tx, err := r.requireTx(ctx)
	if err != nil {
		return err
	}
	if err := tx.Model(&model.SessionRecord{}).Where(sessionTokenCondition, token).Update("data", data).Error; err != nil {
		return err
	}
	r.invalidateSessions(ctx, token)
	return nil
}

func (r *Repository) DeleteSessionByToken(ctx context.Context, token string) error {
	tx, err := r.requireTx(ctx)
	if err != nil {
		return err
	}
	if err := tx.Delete(&model.SessionRecord{}, sessionTokenCondition, token).Error; err != nil {
		return err
	}
	r.invalidateSessions(ctx, token)
	return nil
}

// 自動更新と全失効はユーザー行、セッション行の順でロックする。ユーザー単位の
// 走査中に更新後のトークンが走査済みの範囲に挿入されるのを防ぐ。
func (r *Repository) LockSessionOwner(ctx context.Context, userID uuid.UUID) error {
	tx, err := r.requireTx(ctx)
	if err != nil {
		return err
	}
	return forUpdate(tx).Select("id").Where("id = ?", userID).Find(&model.User{}).Error
}

func (r *Repository) DeleteSessionsByUserID(ctx context.Context, userID uuid.UUID) error {
	if err := r.LockSessionOwner(ctx, userID); err != nil {
		return err
	}
	tx := r.dbFor(ctx)
	var tokens []string
	if err := forUpdate(tx).Model(&model.SessionRecord{}).Where("user_id = ?", userID).Pluck("token", &tokens).Error; err != nil {
		return err
	}
	if len(tokens) == 0 {
		return nil
	}
	if err := tx.Delete(&model.SessionRecord{}, "token IN ?", tokens).Error; err != nil {
		return err
	}
	r.invalidateSessions(ctx, tokens...)
	return nil
}
