package session

import (
	"context"
	"encoding/gob"
	"sync"
	"time"

	"github.com/gofrs/uuid"

	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/utils/random"
)

func init() {
	gob.Register(map[string]interface{}{})
}

type session struct {
	t         string
	refID     uuid.UUID
	userID    uuid.UUID
	createdAt time.Time

	store *sessionStore
	data  map[string]interface{}
	sync.Mutex
}

func newSession(store *sessionStore, r *model.SessionRecord, data map[string]interface{}) *session {
	return &session{
		t:         r.Token,
		refID:     r.ReferenceID,
		userID:    r.UserID,
		createdAt: r.Created,
		store:     store,
		data:      data,
	}
}

func issue(userID uuid.UUID) *model.SessionRecord {
	return &model.SessionRecord{
		Token:       random.SecureAlphaNumeric(50),
		ReferenceID: uuid.Must(uuid.NewV7()),
		UserID:      userID,
		Created:     time.Now(),
	}
}

func (s *session) Token() string {
	return s.t
}

func (s *session) RefID() uuid.UUID {
	return s.refID
}

func (s *session) UserID() uuid.UUID {
	return s.userID
}

func (s *session) CreatedAt() time.Time {
	return s.createdAt
}

func (s *session) LoggedIn() bool {
	return s.userID != uuid.Nil
}

func (s *session) Get(ctx context.Context, key string) (interface{}, error) {
	if s.store != nil && s.store.tx.InTransaction(ctx) {
		r, err := s.store.repo.GetByToken(ctx, s.t)
		if err != nil {
			return nil, err
		}
		data, err := r.GetData()
		return data[key], err
	}
	s.Lock()
	defer s.Unlock()
	return s.data[key], nil
}

func (s *session) Set(ctx context.Context, key string, value interface{}) error {
	return s.update(ctx, func(data map[string]any) { data[key] = value })
}

func (s *session) Delete(ctx context.Context, key string) error {
	return s.update(ctx, func(data map[string]any) { delete(data, key) })
}

// 更新対象をロックしてから読み直し、TX の途中で共有データを書き換えない。
func (s *session) update(ctx context.Context, change func(map[string]any)) error {
	if s.store == nil {
		s.Lock()
		defer s.Unlock()
		change(s.data)
		return nil
	}
	return s.store.tx.WithinTransaction(ctx, func(ctx context.Context) error {
		record, err := s.store.repo.GetByTokenForUpdate(ctx, s.t)
		if err != nil {
			return err
		}
		data, err := record.GetData()
		if err != nil {
			return err
		}
		change(data)
		record.SetData(data)
		if err := s.store.repo.UpdateData(ctx, s.t, record.Data); err != nil {
			return err
		}
		s.store.tx.AfterCommit(ctx, func() {
			s.Lock()
			s.data = data
			s.Unlock()
			s.store.cache.Forget(s.t)
		})
		return nil
	})
}

func (s *session) Expired() bool {
	return time.Since(s.createdAt) > maxAge
}

func (s *session) Refreshable() bool {
	return time.Since(s.createdAt) <= Lifetime
}
