package session

import (
	"context"
	"time"

	"github.com/gofrs/uuid"
	"github.com/motoki317/sc"

	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/repository"
)

const cacheSize = 2048

type Repository interface {
	GetByToken(ctx context.Context, token string) (*model.SessionRecord, error)
	GetByTokenForUpdate(ctx context.Context, token string) (*model.SessionRecord, error)
	GetByRefID(ctx context.Context, refID uuid.UUID) (*model.SessionRecord, error)
	ListByUserID(ctx context.Context, userID uuid.UUID) ([]*model.SessionRecord, error)
	Create(ctx context.Context, record *model.SessionRecord) error
	UpdateData(ctx context.Context, token string, data []byte) error
	DeleteByToken(ctx context.Context, token string) error
	DeleteByUserID(ctx context.Context, userID uuid.UUID) ([]string, error)
}

type sessionStore struct {
	tx    repository.TransactionManager
	repo  Repository
	cache *sc.Cache[string, Session]
}

func NewService(repo Repository, tx repository.TransactionManager) *Service {
	ss := &sessionStore{repo: repo, tx: tx}
	ss.cache = sc.NewMust(ss.getSessionByToken, 24*time.Hour, 24*time.Hour, sc.WithLRUBackend(cacheSize))
	return &Service{ss}
}

func (ss *sessionStore) GetSessionByToken(ctx context.Context, token string) (Session, error) {
	if len(token) == 0 {
		return nil, ErrSessionNotFound
	}
	if ss.tx.InTransaction(ctx) {
		return ss.getSessionByToken(ctx, token)
	}
	return ss.cache.Get(ctx, token)
}

func (ss *sessionStore) getSessionByToken(ctx context.Context, token string) (Session, error) {
	r, err := ss.repo.GetByToken(ctx, token)
	if err != nil {
		if err == repository.ErrNotFound {
			return nil, ErrSessionNotFound
		}
		return nil, err
	}

	data, err := r.GetData()
	if err != nil {
		return nil, err
	}
	return newSession(ss, r, data), nil
}

func (ss *sessionStore) GetSessionsByUserID(ctx context.Context, userID uuid.UUID) ([]Session, error) {
	if userID == uuid.Nil {
		return []Session{}, nil
	}

	records, err := ss.repo.ListByUserID(ctx, userID)
	if err != nil {
		return nil, err
	}

	result := make([]Session, 0, len(records))
	for _, r := range records {
		data, err := r.GetData()
		if err != nil {
			return nil, err
		}
		s := newSession(ss, r, data)
		if s.Refreshable() {
			result = append(result, s)
		}
	}
	return result, nil
}

func (ss *sessionStore) RevokeSessionByToken(ctx context.Context, token string) error {
	if token == "" {
		return nil
	}
	return ss.tx.WithinTransaction(ctx, func(ctx context.Context) error {
		if err := ss.repo.DeleteByToken(ctx, token); err != nil {
			return err
		}
		ss.tx.AfterCommit(ctx, func() { ss.cache.Forget(token) })
		return nil
	})
}

func (ss *sessionStore) RevokeSessionByRefID(ctx context.Context, refID uuid.UUID) error {
	if refID == uuid.Nil {
		return nil
	}
	return ss.tx.WithinTransaction(ctx, func(ctx context.Context) error {
		r, err := ss.repo.GetByRefID(ctx, refID)
		if err == repository.ErrNotFound {
			return nil
		}
		if err != nil {
			return err
		}
		return ss.RevokeSessionByToken(ctx, r.Token)
	})
}

func (ss *sessionStore) RevokeSessionsByUserID(ctx context.Context, userID uuid.UUID) error {
	if userID == uuid.Nil {
		return nil
	}
	return ss.tx.WithinTransaction(ctx, func(ctx context.Context) error {
		tokens, err := ss.repo.DeleteByUserID(ctx, userID)
		if err != nil {
			return err
		}
		ss.tx.AfterCommit(ctx, func() {
			for _, token := range tokens {
				ss.cache.Forget(token)
			}
		})
		return nil
	})
}

func (ss *sessionStore) IssueSession(ctx context.Context, userID uuid.UUID, data map[string]interface{}) (Session, error) {
	if data == nil {
		data = map[string]interface{}{}
	}
	r := issue(userID)
	r.SetData(data)
	if err := ss.tx.WithinTransaction(ctx, func(ctx context.Context) error { return ss.repo.Create(ctx, r) }); err != nil {
		return nil, err
	}
	return newSession(ss, r, data), nil
}
