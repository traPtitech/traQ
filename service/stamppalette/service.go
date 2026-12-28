package stamppalette

import (
	"context"
	"errors"
	"slices"

	"github.com/gofrs/uuid"
	"github.com/leandro-lugaresi/hub"

	"github.com/traPtitech/traQ/event"
	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/repository"
	"github.com/traPtitech/traQ/utils/optional"
)

type Service struct {
	repo repository.StampPaletteRepository
	tx   repository.TransactionManager
	hub  *hub.Hub
}

func NewService(repo repository.StampPaletteRepository, tx repository.TransactionManager, h *hub.Hub) *Service {
	return &Service{repo: repo, tx: tx, hub: h}
}

type UpdateArgs struct {
	Name        optional.Of[string]
	Description optional.Of[string]
	Stamps      model.UUIDs
}

var ErrNotFound = errors.New("not found")

type argumentError string

func (e argumentError) Error() string { return string(e) }

func IsArgError(err error) bool {
	_, ok := err.(argumentError)
	return ok
}

func convertError(err error) error {
	switch {
	case repository.IsArgError(err):
		return argumentError(err.Error())
	case errors.Is(err, repository.ErrNotFound):
		return ErrNotFound
	default:
		return err
	}
}

func (s *Service) Get(ctx context.Context, id uuid.UUID) (*model.StampPalette, error) {
	sp, err := s.repo.GetStampPalette(ctx, id)
	return sp, convertError(err)
}

func (s *Service) List(ctx context.Context, userID uuid.UUID) ([]*model.StampPalette, error) {
	return s.repo.GetStampPalettes(ctx, userID)
}

func (s *Service) Create(ctx context.Context, name, description string, stamps model.UUIDs, userID uuid.UUID) (*model.StampPalette, error) {
	var created *model.StampPalette
	err := s.tx.WithinTransaction(ctx, func(ctx context.Context) error {
		sp, err := s.repo.CreateStampPalette(ctx, name, description, stamps, userID)
		if err != nil {
			return convertError(err)
		}
		created = sp
		snapshot := *sp
		snapshot.Stamps = slices.Clone(sp.Stamps)
		payload := event.StampPaletteCreatedPayload{UserID: userID, StampPaletteID: sp.ID, StampPalette: &snapshot}
		s.tx.AfterCommit(ctx, func() { event.Publish(s.hub, payload) })
		return nil
	})
	if err != nil {
		return nil, err
	}
	return created, nil
}

func (s *Service) Update(ctx context.Context, id uuid.UUID, args UpdateArgs) error {
	return s.tx.WithinTransaction(ctx, func(ctx context.Context) error {
		changed, err := s.repo.UpdateStampPalette(ctx, id, repository.UpdateStampPaletteArgs(args))
		if err != nil {
			return convertError(err)
		}
		if changed {
			// 従来の更新通知は作成・削除と異なり UserID がゼロ値。
			payload := event.StampPaletteUpdatedPayload{UserID: uuid.Nil, StampPaletteID: id}
			s.tx.AfterCommit(ctx, func() { event.Publish(s.hub, payload) })
		}
		return nil
	})
}

func (s *Service) Delete(ctx context.Context, id uuid.UUID) error {
	return s.tx.WithinTransaction(ctx, func(ctx context.Context) error {
		owner, err := s.repo.DeleteStampPalette(ctx, id)
		if err != nil {
			return convertError(err)
		}
		payload := event.StampPaletteDeletedPayload{UserID: owner, StampPaletteID: id}
		s.tx.AfterCommit(ctx, func() { event.Publish(s.hub, payload) })
		return nil
	})
}
