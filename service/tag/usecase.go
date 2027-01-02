package tag

import (
	"context"
	"errors"

	"github.com/gofrs/uuid"
	"github.com/leandro-lugaresi/hub"

	"github.com/traPtitech/traQ/event"
	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/repository"
)

var (
	ErrNotFound      = errors.New("tag not found")
	ErrAlreadyExists = errors.New("user already has this tag")
	ErrLocked        = errors.New("this tag is locked")
)

type Usecase struct {
	repo repository.TagRepository
	tx   repository.TxManager
	hub  *hub.Hub
}

func NewUsecase(repo repository.TagRepository, tx repository.TxManager, h *hub.Hub) *Usecase {
	return &Usecase{repo: repo, tx: tx, hub: h}
}

func (s *Usecase) GetWithUsers(ctx context.Context, id uuid.UUID) (*model.Tag, []uuid.UUID, error) {
	t, err := s.repo.GetTagByID(ctx, id)
	if errors.Is(err, repository.ErrNotFound) {
		return nil, nil, ErrNotFound
	}
	if err != nil {
		return nil, nil, err
	}
	users, err := s.repo.GetUserIDsByTagID(ctx, t.ID)
	return t, users, err
}

func (s *Usecase) ListByUser(ctx context.Context, userID uuid.UUID) ([]model.UserTag, error) {
	return s.repo.GetUserTagsByUserID(ctx, userID)
}

func (s *Usecase) GetUserTag(ctx context.Context, userID, tagID uuid.UUID) (model.UserTag, error) {
	ut, err := s.repo.GetUserTag(ctx, userID, tagID)
	if errors.Is(err, repository.ErrNotFound) {
		return nil, ErrNotFound
	}
	return ut, err
}

func (s *Usecase) Add(ctx context.Context, userID uuid.UUID, name string) (model.UserTag, error) {
	var ut model.UserTag
	var notification event.Payload
	err := s.tx.WithinTransaction(ctx, func(ctx context.Context) error {
		t, err := s.repo.GetOrCreateTag(ctx, name)
		if err != nil {
			return err
		}
		if err := s.repo.AddUserTag(ctx, userID, t.ID); err != nil {
			if errors.Is(err, repository.ErrAlreadyExists) {
				return ErrAlreadyExists
			}
			return err
		}
		ut, err = s.GetUserTag(ctx, userID, t.ID)
		if err != nil {
			return err
		}
		notification = event.UserTagAddedPayload{UserID: userID, TagID: t.ID}
		return nil
	})
	if err != nil {
		return nil, err
	}
	event.Publish(s.hub, notification)
	return ut, nil
}

func (s *Usecase) ChangeLock(ctx context.Context, userID, tagID uuid.UUID, locked bool) error {
	var notification event.Payload
	err := s.tx.WithinTransaction(ctx, func(ctx context.Context) error {
		if err := s.repo.ChangeUserTagLock(ctx, userID, tagID, locked); err != nil {
			if errors.Is(err, repository.ErrNotFound) {
				return ErrNotFound
			}
			return err
		}
		notification = event.UserTagUpdatedPayload{UserID: userID, TagID: tagID}
		return nil
	})
	if err == nil && notification != nil {
		event.Publish(s.hub, notification)
	}
	return err
}

func (s *Usecase) Remove(ctx context.Context, userID, tagID uuid.UUID) error {
	var notification event.Payload
	err := s.tx.WithinTransaction(ctx, func(ctx context.Context) error {
		ut, err := s.repo.GetUserTagForUpdate(ctx, userID, tagID)
		if errors.Is(err, repository.ErrNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		if ut.GetIsLocked() {
			return ErrLocked
		}
		removed, err := s.repo.DeleteUserTag(ctx, userID, tagID)
		if err != nil {
			return err
		}
		if removed {
			notification = event.UserTagRemovedPayload{UserID: userID, TagID: tagID}
		}
		return nil
	})
	if err == nil && notification != nil {
		event.Publish(s.hub, notification)
	}
	return err
}
