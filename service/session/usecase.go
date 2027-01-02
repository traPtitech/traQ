package session

import (
	"context"
	"errors"
	"time"

	"github.com/gofrs/uuid"

	"github.com/traPtitech/traQ/repository"
)

const (
	maxAge  = 14 * 24 * time.Hour
	keepAge = 14 * 24 * time.Hour
	// Lifetime は更新可能な期間を含むセッションの有効期間。
	Lifetime = maxAge + keepAge
)

var ErrSessionNotFound = errors.New("session not found")

type Usecase struct {
	repo repository.SessionRepository
	tx   repository.TxManager
}

func NewUsecase(repo repository.SessionRepository, tx repository.TxManager) *Usecase {
	return &Usecase{repo: repo, tx: tx}
}

func sessionError(err error) error {
	if errors.Is(err, repository.ErrNotFound) {
		return ErrSessionNotFound
	}
	return err
}

func (s *Usecase) GetSessionByToken(ctx context.Context, token string) (*Session, error) {
	if token == "" {
		return nil, ErrSessionNotFound
	}
	r, err := s.repo.GetSessionByToken(ctx, token)
	if err != nil {
		return nil, sessionError(err)
	}
	if _, err := r.GetData(); err != nil {
		return nil, err
	}
	return newSession(s, r), nil
}

func (s *Usecase) GetSessionsByUserID(ctx context.Context, userID uuid.UUID) ([]*Session, error) {
	if userID == uuid.Nil {
		return []*Session{}, nil
	}
	records, err := s.repo.GetSessionsByUserID(ctx, userID)
	if err != nil {
		return nil, err
	}
	result := make([]*Session, 0, len(records))
	for _, r := range records {
		if _, err := r.GetData(); err != nil {
			return nil, err
		}
		if current := newSession(s, r); current.Refreshable() {
			result = append(result, current)
		}
	}
	return result, nil
}

// ResumeSession は一度だけ更新を許可し、失効済みのトークンは未ログインとして扱う。
func (s *Usecase) ResumeSession(ctx context.Context, token string) (*Session, bool, error) {
	current, err := s.GetSessionByToken(ctx, token)
	if errors.Is(err, ErrSessionNotFound) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	if !current.Expired() {
		return current, false, nil
	}
	if !current.Refreshable() {
		return nil, false, s.RevokeSessionByToken(ctx, token)
	}
	next, err := s.RenewSession(ctx, token, current.UserID())
	if errors.Is(err, ErrSessionNotFound) {
		return nil, false, nil
	}
	return next, err == nil, err
}

func (s *Usecase) RenewSession(ctx context.Context, token string, userID uuid.UUID) (*Session, error) {
	return s.issueSession(ctx, token, userID, nil)
}

func (s *Usecase) IssueSession(ctx context.Context, userID uuid.UUID, data map[string]any) (*Session, error) {
	return s.issueSession(ctx, "", userID, data)
}

func (s *Usecase) issueSession(ctx context.Context, oldToken string, userID uuid.UUID, data map[string]any) (*Session, error) {
	r := issue(userID)
	if data == nil {
		data = map[string]any{}
	}
	r.SetData(data)
	err := s.tx.WithinTransaction(ctx, func(ctx context.Context) error {
		if oldToken != "" {
			// 同じトークンの更新と失効を直列化し、削除済みなら再発行しない。
			if _, err := s.repo.GetSessionByTokenForUpdate(ctx, oldToken); err != nil {
				return sessionError(err)
			}
			if err := s.repo.DeleteSessionByToken(ctx, oldToken); err != nil {
				return err
			}
		}
		return s.repo.CreateSession(ctx, r)
	})
	if err != nil {
		return nil, err
	}
	return newSession(s, r), nil
}

func (s *Usecase) RevokeSessionByToken(ctx context.Context, token string) error {
	if token == "" {
		return nil
	}
	return s.tx.WithinTransaction(ctx, func(ctx context.Context) error { return s.repo.DeleteSessionByToken(ctx, token) })
}

func (s *Usecase) RevokeSessionByRefID(ctx context.Context, refID uuid.UUID) error {
	if refID == uuid.Nil {
		return nil
	}
	return s.tx.WithinTransaction(ctx, func(ctx context.Context) error {
		r, err := s.repo.GetSessionByRefID(ctx, refID)
		if errors.Is(err, repository.ErrNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		return s.repo.DeleteSessionByToken(ctx, r.Token)
	})
}

func (s *Usecase) RevokeSessionsByUserID(ctx context.Context, userID uuid.UUID) error {
	if userID == uuid.Nil {
		return nil
	}
	return s.tx.WithinTransaction(ctx, func(ctx context.Context) error { return s.repo.DeleteSessionsByUserID(ctx, userID) })
}
