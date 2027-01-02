package stamp

import (
	"context"
	"errors"

	"github.com/gofrs/uuid"
	"github.com/leandro-lugaresi/hub"

	"github.com/traPtitech/traQ/event"
	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/repository"
	"github.com/traPtitech/traQ/utils/etag"
	"github.com/traPtitech/traQ/utils/optional"
)

type Usecase struct {
	repo repository.StampRepository
	tx   repository.TxManager
	hub  *hub.Hub
}

func NewUsecase(repo repository.StampRepository, tx repository.TxManager, h *hub.Hub) *Usecase {
	return &Usecase{repo: repo, tx: tx, hub: h}
}

type CreateArgs struct {
	Name      string
	FileID    uuid.UUID
	CreatorID uuid.UUID
	IsUnicode bool
}

type UpdateArgs struct {
	Name      optional.Of[string]
	FileID    optional.Of[uuid.UUID]
	CreatorID optional.Of[uuid.UUID]
}

type Type string

const (
	All      Type = "all"
	Original Type = "original"
	Unicode  Type = "unicode"
)

var (
	ErrNotFound      = errors.New("not found")
	ErrAlreadyExists = errors.New("already exists")
)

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
	case errors.Is(err, repository.ErrAlreadyExists):
		return ErrAlreadyExists
	default:
		return err
	}
}

func (s *Usecase) Get(ctx context.Context, id uuid.UUID) (*model.Stamp, error) {
	stamp, err := s.repo.GetStamp(ctx, id)
	return stamp, convertError(err)
}

func (s *Usecase) GetByName(ctx context.Context, name string) (*model.Stamp, error) {
	stamp, err := s.repo.GetStampByName(ctx, name)
	return stamp, convertError(err)
}

func (s *Usecase) Exists(ctx context.Context, id uuid.UUID) (bool, error) {
	return s.repo.StampExists(ctx, id)
}

func (s *Usecase) List(ctx context.Context, kind Type) (*etag.Entity[[]*model.StampWithThumbnail], error) {
	return s.repo.GetAllStampsWithThumbnail(ctx, repository.StampType(kind))
}

func (s *Usecase) History(ctx context.Context, userID uuid.UUID, limit int) ([]*model.UserStampHistory, error) {
	return s.repo.GetUserStampHistory(ctx, userID, limit)
}

func (s *Usecase) Recommendations(ctx context.Context, userID uuid.UUID, limit int) ([]*model.UserStampRecommendation, error) {
	return s.repo.GetUserStampRecommendations(ctx, userID, limit)
}

func (s *Usecase) Stats(ctx context.Context, id uuid.UUID) (*model.StampStats, error) {
	stats, err := s.repo.GetStampStats(ctx, id)
	return stats, convertError(err)
}

func (s *Usecase) Create(ctx context.Context, args CreateArgs) (*model.Stamp, error) {
	var created *model.Stamp
	var notification event.Payload
	err := s.tx.WithinTransaction(ctx, func(ctx context.Context) error {
		stamp, err := s.repo.CreateStamp(ctx, repository.CreateStampArgs(args))
		if err != nil {
			return convertError(err)
		}
		created = stamp
		snapshot := *stamp
		notification = event.StampCreatedPayload{StampID: stamp.ID, Stamp: &snapshot}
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
		updated, err := s.repo.UpdateStamp(ctx, id, repository.UpdateStampArgs(args))
		if err != nil {
			return convertError(err)
		}
		if updated != nil {
			notification = event.StampUpdatedPayload{StampID: id, Stamp: updated}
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
		if err := s.repo.DeleteStamp(ctx, id); err != nil {
			return convertError(err)
		}
		notification = event.StampDeletedPayload{StampID: id}
		return nil
	})
	if err == nil && notification != nil {
		event.Publish(s.hub, notification)
	}
	return err
}
