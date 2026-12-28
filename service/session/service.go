package session

import (
	"context"
	"errors"
	"time"

	"github.com/gofrs/uuid"
)

const (
	maxAge  = 14 * 24 * time.Hour
	keepAge = 14 * 24 * time.Hour
	// Lifetime は更新可能な期間を含むセッションの有効期間。
	Lifetime = maxAge + keepAge
)

var ErrSessionNotFound = errors.New("session not found")

type Session interface {
	Token() string
	RefID() uuid.UUID
	UserID() uuid.UUID
	CreatedAt() time.Time
	LoggedIn() bool

	Get(ctx context.Context, key string) (interface{}, error)
	Set(ctx context.Context, key string, value interface{}) error
	Delete(ctx context.Context, key string) error

	Expired() bool
	Refreshable() bool
}

type store interface {
	GetSessionByToken(ctx context.Context, token string) (Session, error)
	GetSessionsByUserID(ctx context.Context, userID uuid.UUID) ([]Session, error)
	RevokeSessionByToken(ctx context.Context, token string) error
	RevokeSessionByRefID(ctx context.Context, refID uuid.UUID) error
	RevokeSessionsByUserID(ctx context.Context, userID uuid.UUID) error
	IssueSession(ctx context.Context, userID uuid.UUID, data map[string]interface{}) (Session, error)
}

type Service struct {
	store
}

// ResumeSession は期限切れなら更新を試み、更新できないセッションを破棄する。
func (s *Service) ResumeSession(ctx context.Context, token string) (current Session, renewed bool, err error) {
	if token == "" {
		return nil, false, nil
	}
	current, err = s.GetSessionByToken(ctx, token)
	if err != nil && err != ErrSessionNotFound {
		return nil, false, err
	}
	if current != nil {
		if !current.Expired() {
			return current, false, nil
		}
		if current.Refreshable() {
			next, err := s.RenewSession(ctx, token, current.UserID())
			return next, err == nil, err
		}
	}
	return nil, false, s.RevokeSessionByToken(ctx, token)
}

func (s *Service) RenewSession(ctx context.Context, token string, userID uuid.UUID) (Session, error) {
	if token != "" {
		if err := s.RevokeSessionByToken(ctx, token); err != nil {
			return nil, err
		}
	}
	return s.IssueSession(ctx, userID, nil)
}
