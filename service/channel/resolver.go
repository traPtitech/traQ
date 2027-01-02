package channel

import (
	"context"
	"errors"
	"fmt"

	"github.com/gofrs/uuid"

	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/repository"
)

type resolver struct {
	repo repository.Repository
	tree *channelTree
}

func (m *resolver) GetChannel(ctx context.Context, id uuid.UUID) (*model.Channel, error) {
	if ch, err := m.tree.lookupModel(id); err == nil {
		return ch, nil
	}
	return m.loadChannel(ctx, id)
}

// getChannel requires the caller to hold the tree lock.
func (m *resolver) getChannel(ctx context.Context, id uuid.UUID) (*model.Channel, error) {
	if ch, err := m.tree.getModel(id); err == nil {
		return ch, nil
	}
	return m.loadChannel(ctx, id)
}

func (m *resolver) loadChannel(ctx context.Context, id uuid.UUID) (*model.Channel, error) {
	ch, err := m.repo.GetChannel(ctx, id)
	if err != nil {
		if errors.Is(err, repository.ErrNotFound) {
			return nil, ErrChannelNotFound
		}
		return nil, fmt.Errorf("failed to GetChannel: %w", err)
	}
	ch.ChildrenID = make([]uuid.UUID, 0)
	return ch, nil
}

func (m *resolver) GetChannelPathFromID(_ context.Context, id uuid.UUID) string {
	return m.tree.channelPath(id)
}

func (m *resolver) GetChannelFromPath(_ context.Context, path string) (*model.Channel, error) {
	m.tree.mu.RLock()
	defer m.tree.mu.RUnlock()
	id := m.tree.getChannelIDFromPath(path)
	if id == uuid.Nil {
		return nil, ErrInvalidChannelPath
	}
	return m.tree.getModel(id)
}

func (m *resolver) GetDMChannelMembers(ctx context.Context, id uuid.UUID) ([]uuid.UUID, error) {
	members, err := m.repo.GetPrivateChannelMemberIDs(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("failed to GetDMChannelMembers: %w", err)
	}
	return members, nil
}
