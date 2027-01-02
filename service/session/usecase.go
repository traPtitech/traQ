package session

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/gofrs/uuid"

	"github.com/traPtitech/traQ/model"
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

// ResumeSession は一度だけ更新を許可する。並行更新で削除された可能性がある
// トークンは ErrSessionNotFound を返し、有効期間を過ぎたセッションと区別する。
func (s *Usecase) ResumeSession(ctx context.Context, token string) (*Session, bool, error) {
	current, err := s.GetSessionByToken(ctx, token)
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
	return next, err == nil, err
}

// Login は認証済みのユーザーに新規発行する。元のセッションは存在すれば破棄する。
func (s *Usecase) Login(ctx context.Context, token string, userID uuid.UUID) (*Session, error) {
	r := issue(userID)
	r.SetData(map[string]any{})
	err := s.tx.WithinTransaction(ctx, func(ctx context.Context) error {
		return s.replaceSession(ctx, token, r)
	})
	if err != nil {
		return nil, err
	}
	return newSession(s, r), nil
}

// RenewSession は元のセッションが削除済みなら再発行しない。
func (s *Usecase) RenewSession(ctx context.Context, token string, userID uuid.UUID) (*Session, error) {
	r := issue(userID)
	r.SetData(map[string]any{})
	err := s.tx.WithinTransaction(ctx, func(ctx context.Context) error {
		if userID != uuid.Nil {
			if err := s.repo.LockSessionOwner(ctx, userID); err != nil {
				return err
			}
		}
		if _, err := s.repo.GetSessionByTokenForUpdate(ctx, token); err != nil {
			return sessionError(err)
		}
		return s.replaceSession(ctx, token, r)
	})
	if err != nil {
		return nil, err
	}
	return newSession(s, r), nil
}

func (s *Usecase) replaceSession(ctx context.Context, token string, r *model.SessionRecord) error {
	if token != "" {
		if err := s.repo.DeleteSessionByToken(ctx, token); err != nil {
			return err
		}
	}
	return s.repo.CreateSession(ctx, r)
}

func (s *Usecase) IssueSession(ctx context.Context, userID uuid.UUID, data map[string]any) (*Session, error) {
	r := issue(userID)
	if data == nil {
		data = map[string]any{}
	}
	r.SetData(data)
	err := s.tx.WithinTransaction(ctx, func(ctx context.Context) error {
		return s.repo.CreateSession(ctx, r)
	})
	if err != nil {
		return nil, err
	}
	return newSession(s, r), nil
}

// Logout はセッションを自動更新せずに失効させる。
func (s *Usecase) Logout(ctx context.Context, token string, all bool) error {
	if !all || token == "" {
		return s.RevokeSessionByToken(ctx, token)
	}
	return s.tx.WithinTransaction(ctx, func(ctx context.Context) error {
		// 共有キャッシュを通さず本人を確認する。別端末からの同時ログアウトで
		// ロック順が逆転しないよう、個々のトークンは先にロックしない。
		current, err := s.GetSessionByToken(ctx, token)
		if errors.Is(err, ErrSessionNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		if !current.LoggedIn() || !current.Refreshable() {
			return s.repo.DeleteSessionByToken(ctx, token)
		}
		// READ COMMITTED で本人確認後に更新されたセッションもロックして削除する。
		return s.repo.DeleteSessionsByUserID(ctx, current.UserID())
	}, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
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
