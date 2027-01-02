package user

import (
	"context"
	"errors"

	"github.com/gofrs/uuid"
	"github.com/leandro-lugaresi/hub"

	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/repository"
)

var (
	ErrNotFound      = errors.New("user not found")
	ErrAlreadyExists = errors.New("already exists")
)

type Usecase struct {
	repo repository.Repository
	tx   repository.TxManager
	hub  *hub.Hub
}

func NewUsecase(repo repository.Repository, tx repository.TxManager, h *hub.Hub) *Usecase {
	return &Usecase{repo: repo, tx: tx, hub: h}
}

func userError(err error) error {
	switch {
	case errors.Is(err, repository.ErrNotFound):
		return ErrNotFound
	case errors.Is(err, repository.ErrAlreadyExists):
		return ErrAlreadyExists
	default:
		return err
	}
}

func (s *Usecase) Get(ctx context.Context, id uuid.UUID) (model.UserInfo, error) {
	u, err := s.repo.GetUser(ctx, id, false)
	return u, userError(err)
}

func (s *Usecase) GetByName(ctx context.Context, name string) (model.UserInfo, error) {
	u, err := s.repo.GetUserByName(ctx, name, false)
	return u, userError(err)
}

func (s *Usecase) GetByExternalID(ctx context.Context, provider, externalID string) (model.UserInfo, error) {
	u, err := s.repo.GetUserByExternalID(ctx, provider, externalID, false)
	return u, userError(err)
}

// List は名前指定時には利用状態にかかわらず一致するユーザーを返す。
func (s *Usecase) List(ctx context.Context, name string, includeSuspended bool) ([]model.UserInfo, error) {
	q := repository.UsersQuery{}
	if name != "" {
		q = q.NameOf(name)
	} else if !includeSuspended {
		q = q.Active()
	}
	return s.repo.GetUsers(ctx, q)
}

func (s *Usecase) GetStats(ctx context.Context, id uuid.UUID) (*model.UserStats, error) {
	stats, err := s.repo.GetUserStats(ctx, id)
	return stats, userError(err)
}

func (s *Usecase) LinkedAccounts(ctx context.Context, id uuid.UUID) ([]*model.ExternalProviderUser, error) {
	return s.repo.GetLinkedExternalUserAccounts(ctx, id)
}

// GetWithProfile はユーザーとそのプロフィールをまとめて取得する。
func (s *Usecase) GetWithProfile(ctx context.Context, id uuid.UUID) (model.UserInfo, error) {
	u, err := s.repo.GetUser(ctx, id, true)
	return u, userError(err)
}
