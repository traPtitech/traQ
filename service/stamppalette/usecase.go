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

type Usecase struct {
	repo repository.StampPaletteRepository
	tx   repository.TxManager
	hub  *hub.Hub
}

func NewUsecase(repo repository.StampPaletteRepository, tx repository.TxManager, h *hub.Hub) *Usecase {
	return &Usecase{repo: repo, tx: tx, hub: h}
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
	var arg argumentError
	return errors.As(err, &arg)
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

func (s *Usecase) Get(ctx context.Context, id uuid.UUID) (*model.StampPalette, error) {
	sp, err := s.repo.GetStampPalette(ctx, id)
	return sp, convertError(err)
}

func (s *Usecase) List(ctx context.Context, userID uuid.UUID) ([]*model.StampPalette, error) {
	return s.repo.GetStampPalettes(ctx, userID)
}

func (s *Usecase) Create(ctx context.Context, name, description string, stamps model.UUIDs, userID uuid.UUID) (*model.StampPalette, error) {
	var created *model.StampPalette
	var notification event.Payload
	err := s.tx.WithinTransaction(ctx, func(ctx context.Context) error {
		sp, err := s.repo.CreateStampPalette(ctx, name, description, stamps, userID)
		if err != nil {
			return convertError(err)
		}
		created = sp
		snapshot := *sp
		snapshot.Stamps = slices.Clone(sp.Stamps)
		notification = event.StampPaletteCreatedPayload{UserID: userID, StampPaletteID: sp.ID, StampPalette: &snapshot}
		return nil
	})
	if err != nil {
		return nil, err
	}
	event.Publish(s.hub, notification)
	return created, nil
}

func (s *Usecase) Update(ctx context.Context, id uuid.UUID, args UpdateArgs) error {
	var notification event.Payload
	err := s.tx.WithinTransaction(ctx, func(ctx context.Context) error {
		changed, err := s.repo.UpdateStampPalette(ctx, id, repository.UpdateStampPaletteArgs(args))
		if err != nil {
			return convertError(err)
		}
		if changed {
			// 従来の更新通知は作成・削除と異なり UserID がゼロ値。
			notification = event.StampPaletteUpdatedPayload{UserID: uuid.Nil, StampPaletteID: id}
		}
		return nil
	})
	if err == nil && notification != nil {
		event.Publish(s.hub, notification)
	}
	return err
}

func (s *Usecase) Delete(ctx context.Context, id uuid.UUID) error {
	var notification event.Payload
	err := s.tx.WithinTransaction(ctx, func(ctx context.Context) error {
		owner, err := s.repo.DeleteStampPalette(ctx, id)
		if err != nil {
			return convertError(err)
		}
		notification = event.StampPaletteDeletedPayload{UserID: owner, StampPaletteID: id}
		return nil
	})
	if err == nil && notification != nil {
		event.Publish(s.hub, notification)
	}
	return err
}
