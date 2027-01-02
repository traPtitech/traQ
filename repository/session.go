package repository

import (
	"context"

	"github.com/gofrs/uuid"

	"github.com/traPtitech/traQ/model"
)

type SessionRepository interface {
	LockSessionOwner(ctx context.Context, userID uuid.UUID) error
	GetSessionByToken(ctx context.Context, token string) (*model.SessionRecord, error)
	GetSessionByTokenForUpdate(ctx context.Context, token string) (*model.SessionRecord, error)
	GetSessionByRefID(ctx context.Context, refID uuid.UUID) (*model.SessionRecord, error)
	GetSessionsByUserID(ctx context.Context, userID uuid.UUID) ([]*model.SessionRecord, error)
	CreateSession(ctx context.Context, record *model.SessionRecord) error
	UpdateSessionData(ctx context.Context, token string, data []byte) error
	DeleteSessionByToken(ctx context.Context, token string) error
	DeleteSessionsByUserID(ctx context.Context, userID uuid.UUID) error
}
