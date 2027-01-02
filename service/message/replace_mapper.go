package message

import (
	"context"

	"github.com/gofrs/uuid"

	"github.com/traPtitech/traQ/repository"
	"github.com/traPtitech/traQ/service/channel"
	"github.com/traPtitech/traQ/utils/message"
)

type replaceMapperImpl struct {
	repo repository.Repository
	cm   channel.Usecase
}

func (m *replaceMapperImpl) Channel(ctx context.Context, path string) (uuid.UUID, bool) {
	ch, err := m.cm.GetChannelFromPath(ctx, path)
	if err != nil {
		return uuid.Nil, false
	}
	return ch.ID, true
}

func (m *replaceMapperImpl) ThreadNames(ctx context.Context, parentID uuid.UUID) map[string]uuid.UUID {
	names, err := m.cm.GetThreadNames(ctx, parentID)
	if err != nil {
		return nil
	}
	return names
}

func (m *replaceMapperImpl) Group(ctx context.Context, name string) (uuid.UUID, bool) {
	g, err := m.repo.GetUserGroupByName(ctx, name)
	if err != nil {
		return uuid.Nil, false
	}
	return g.ID, true
}

func (m *replaceMapperImpl) User(ctx context.Context, name string) (uuid.UUID, bool) {
	u, err := m.repo.GetUserByName(ctx, name, false)
	if err != nil {
		return uuid.Nil, false
	}
	return u.GetID(), true
}

func NewReplaceMapper(repo repository.Repository, cm channel.Usecase) message.ReplaceMapper {
	return &replaceMapperImpl{
		repo: repo,
		cm:   cm,
	}
}
