package gorm

import (
	"context"
	"time"

	"github.com/gofrs/uuid"
	"github.com/motoki317/sc"

	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/repository"
)

type messageCache = sc.Cache[uuid.UUID, *model.Message]

func newMessageCache(repo *Repository) *messageCache {
	return sc.NewMust(repo.loadMessage, time.Minute, 2*time.Minute, sc.With2QBackend(512))
}

func (repo *Repository) GetMessageByID(ctx context.Context, id uuid.UUID) (*model.Message, error) {
	if id == uuid.Nil {
		return nil, repository.ErrNotFound
	}
	if currentTx(ctx) != nil {
		return repo.loadMessage(ctx, id)
	}
	cached, err := repo.messages.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	return cached.Clone(), nil
}
