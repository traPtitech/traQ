package user

import (
	"context"
	"errors"

	"github.com/gofrs/uuid"

	"github.com/traPtitech/traQ/model"
)

func (s *Usecase) Exists(ctx context.Context, id uuid.UUID) (bool, error) {
	return s.repo.UserExists(ctx, id)
}

func (s *Usecase) IsActiveHuman(ctx context.Context, id uuid.UUID) (bool, error) {
	u, err := s.Get(ctx, id)
	if errors.Is(err, ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return u.IsActive() && !u.IsBot(), nil
}

// IsWebhook は存在しないユーザーに対しても false を返す。存在確認は Exists で行う。
func (s *Usecase) IsWebhook(ctx context.Context, id uuid.UUID) (bool, error) {
	u, err := s.Get(ctx, id)
	if errors.Is(err, ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return u.GetUserType() == model.UserTypeWebhook, nil
}
