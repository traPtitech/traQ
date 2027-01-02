package testutils

import (
	"context"

	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/repository"
)

func (r *TestRepository) CreateSession(_ context.Context, record *model.SessionRecord) error {
	r.sessions.Store(record.Token, *record)
	return nil
}

func (r *TestRepository) GetSessionByToken(_ context.Context, token string) (*model.SessionRecord, error) {
	value, ok := r.sessions.Load(token)
	if !ok {
		return nil, repository.ErrNotFound
	}
	record := value.(model.SessionRecord)
	return &record, nil
}

func (r *TestRepository) GetSessionByTokenForUpdate(ctx context.Context, token string) (*model.SessionRecord, error) {
	return r.GetSessionByToken(ctx, token)
}

func (r *TestRepository) DeleteSessionByToken(_ context.Context, token string) error {
	r.sessions.Delete(token)
	return nil
}
