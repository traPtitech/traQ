package session

import (
	"context"
	"encoding/gob"
	"time"

	"github.com/gofrs/uuid"

	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/utils/random"
)

func init() {
	gob.Register(uuid.UUID{})
	gob.Register(map[string]any{})
}

type Session struct {
	token     string
	refID     uuid.UUID
	userID    uuid.UUID
	createdAt time.Time

	uc *Usecase
}

func newSession(uc *Usecase, r *model.SessionRecord) *Session {
	return &Session{
		token:     r.Token,
		refID:     r.ReferenceID,
		userID:    r.UserID,
		createdAt: r.Created,
		uc:        uc,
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

func (s *Session) Token() string {
	return s.token
}

func (s *Session) RefID() uuid.UUID {
	return s.refID
}

func (s *Session) UserID() uuid.UUID {
	return s.userID
}

func (s *Session) CreatedAt() time.Time {
	return s.createdAt
}

func (s *Session) LoggedIn() bool {
	return s.userID != uuid.Nil
}

func (s *Session) Get(ctx context.Context, key string) (any, error) {
	record, err := s.uc.repo.GetSessionByToken(ctx, s.token)
	if err != nil {
		return nil, sessionError(err)
	}
	data, err := record.GetData()
	return data[key], err
}

func (s *Session) Set(ctx context.Context, key string, value any) error {
	return s.update(ctx, func(data map[string]any) { data[key] = value })
}

func (s *Session) Delete(ctx context.Context, key string) error {
	return s.update(ctx, func(data map[string]any) { delete(data, key) })
}

// 更新対象をロックしてから読み直し、TX の途中で共有データを書き換えない。
func (s *Session) update(ctx context.Context, change func(map[string]any)) error {
	return s.uc.tx.WithinTransaction(ctx, func(ctx context.Context) error {
		record, err := s.uc.repo.GetSessionByTokenForUpdate(ctx, s.token)
		if err != nil {
			return sessionError(err)
		}
		data, err := record.GetData()
		if err != nil {
			return err
		}
		change(data)
		record.SetData(data)
		return s.uc.repo.UpdateSessionData(ctx, s.token, record.Data)
	})
}

func (s *Session) Expired() bool {
	return time.Since(s.createdAt) > maxAge
}

func (s *Session) Refreshable() bool {
	return time.Since(s.createdAt) <= Lifetime
}
