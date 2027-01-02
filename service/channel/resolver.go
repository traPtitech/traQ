package channel

import (
	"context"
	"fmt"

	"github.com/gofrs/uuid"

	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/repository"
)

func (m *usecase) GetChannel(ctx context.Context, id uuid.UUID) (*model.Channel, error) {
	ch, err := m.T.GetModel(id)
	if err == nil {
		return ch, nil
	}

	ch, err = m.R.GetChannel(ctx, id)
	if err != nil {
		if err == repository.ErrNotFound {
			return nil, ErrChannelNotFound
		}
		return nil, fmt.Errorf("failed to GetChannel: %w", err)
	}
	ch.ChildrenID = make([]uuid.UUID, 0)
	return ch, nil
}

func (m *usecase) GetChannelPathFromID(_ context.Context, id uuid.UUID) string {
	return m.T.GetChannelPath(id)
}

func (m *usecase) GetChannelFromPath(ctx context.Context, path string) (*model.Channel, error) {
	id := m.T.GetChannelIDFromPath(path)
	if id == uuid.Nil {
		return nil, ErrInvalidChannelPath
	}
	return m.GetChannel(ctx, id)
}

func (m *usecase) GetDMChannelMembers(ctx context.Context, id uuid.UUID) ([]uuid.UUID, error) {
	members, err := m.R.GetPrivateChannelMemberIDs(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("failed to GetDMCHannelMembers: %w", err)
	}
	return members, nil
}
