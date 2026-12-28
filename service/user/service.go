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

type Service struct {
	repo repository.Repository
	tx   repository.TransactionManager
	hub  *hub.Hub
}

func NewService(repo repository.Repository, tx repository.TransactionManager, h *hub.Hub) *Service {
	return &Service{repo: repo, tx: tx, hub: h}
}

func userError(err error) error {
	switch err {
	case repository.ErrNotFound:
		return ErrNotFound
	case repository.ErrAlreadyExists:
		return ErrAlreadyExists
	default:
		return err
	}
}

func (s *Service) Get(ctx context.Context, id uuid.UUID) (model.UserInfo, error) {
	u, err := s.repo.GetUser(ctx, id, false)
	return u, userError(err)
}

func (s *Service) GetByName(ctx context.Context, name string) (model.UserInfo, error) {
	u, err := s.repo.GetUserByName(ctx, name, false)
	return u, userError(err)
}

func (s *Service) GetByExternalID(ctx context.Context, provider, externalID string) (model.UserInfo, error) {
	u, err := s.repo.GetUserByExternalID(ctx, provider, externalID, false)
	return u, userError(err)
}

// List は名前指定時には利用状態にかかわらず一致するユーザーを返す。
func (s *Service) List(ctx context.Context, name string, includeSuspended bool) ([]model.UserInfo, error) {
	q := repository.UsersQuery{}
	if name != "" {
		q = q.NameOf(name)
	} else if !includeSuspended {
		q = q.Active()
	}
	return s.repo.GetUsers(ctx, q)
}

type Stats repository.UserStats

func (s *Service) GetStats(ctx context.Context, id uuid.UUID) (*Stats, error) {
	stats, err := s.repo.GetUserStats(ctx, id)
	return (*Stats)(stats), userError(err)
}

func (s *Service) LinkedAccounts(ctx context.Context, id uuid.UUID) ([]*model.ExternalProviderUser, error) {
	return s.repo.GetLinkedExternalUserAccounts(ctx, id)
}

// GetWithProfile はユーザーとそのプロフィールをまとめて取得する。
func (s *Service) GetWithProfile(ctx context.Context, id uuid.UUID) (model.UserInfo, error) {
	u, err := s.repo.GetUser(ctx, id, true)
	return u, userError(err)
}
