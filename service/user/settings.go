package user

import (
	"context"

	"github.com/gofrs/uuid"

	"github.com/traPtitech/traQ/model"
)

func (s *Usecase) GetSettings(ctx context.Context, id uuid.UUID) (*model.UserSettings, error) {
	return s.repo.GetUserSettings(ctx, id)
}

func (s *Usecase) GetNotifyCitation(ctx context.Context, id uuid.UUID) (bool, error) {
	return s.repo.GetNotifyCitation(ctx, id)
}

func (s *Usecase) UpdateNotifyCitation(ctx context.Context, id uuid.UUID, enable bool) error {
	return s.tx.WithinTransaction(ctx, func(ctx context.Context) error {
		return s.repo.UpdateNotifyCitation(ctx, id, enable)
	})
}
