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

type Service struct {
	repo repository.TagRepository
	tx   repository.TransactionManager
	hub  *hub.Hub
}

func NewService(repo repository.TagRepository, tx repository.TransactionManager, h *hub.Hub) *Service {
	return &Service{repo: repo, tx: tx, hub: h}
}

func (s *Service) GetWithUsers(ctx context.Context, id uuid.UUID) (*model.Tag, []uuid.UUID, error) {
	t, err := s.repo.GetTagByID(ctx, id)
	if err == repository.ErrNotFound {
		return nil, nil, ErrNotFound
	}
	if err != nil {
		return nil, nil, err
	}
	users, err := s.repo.GetUserIDsByTagID(ctx, t.ID)
	return t, users, err
}

func (s *Service) ListByUser(ctx context.Context, userID uuid.UUID) ([]model.UserTag, error) {
	return s.repo.GetUserTagsByUserID(ctx, userID)
}

func (s *Service) GetUserTag(ctx context.Context, userID, tagID uuid.UUID) (model.UserTag, error) {
	ut, err := s.repo.GetUserTag(ctx, userID, tagID)
	if err == repository.ErrNotFound {
		return nil, ErrNotFound
	}
	return ut, err
}

func (s *Service) Add(ctx context.Context, userID uuid.UUID, name string) (model.UserTag, error) {
	var ut model.UserTag
	err := s.tx.WithinTransaction(ctx, func(ctx context.Context) error {
		t, err := s.repo.GetOrCreateTag(ctx, name)
		if err != nil {
			return err
		}
		if err := s.repo.AddUserTag(ctx, userID, t.ID); err != nil {
			if err == repository.ErrAlreadyExists {
				return ErrAlreadyExists
			}
			return err
		}
		ut, err = s.GetUserTag(ctx, userID, t.ID)
		if err != nil {
			return err
		}
		payload := event.UserTagAddedPayload{UserID: userID, TagID: t.ID}
		s.tx.AfterCommit(ctx, func() { event.Publish(s.hub, payload) })
		return nil
	})
	if err != nil {
		return nil, err
	}
	return ut, nil
}

func (s *Service) ChangeLock(ctx context.Context, userID, tagID uuid.UUID, locked bool) error {
	return s.tx.WithinTransaction(ctx, func(ctx context.Context) error {
		if err := s.repo.ChangeUserTagLock(ctx, userID, tagID, locked); err != nil {
			if err == repository.ErrNotFound {
				return ErrNotFound
			}
			return err
		}
		payload := event.UserTagUpdatedPayload{UserID: userID, TagID: tagID}
		s.tx.AfterCommit(ctx, func() { event.Publish(s.hub, payload) })
		return nil
	})
}

func (s *Service) Remove(ctx context.Context, userID, tagID uuid.UUID) error {
	return s.tx.WithinTransaction(ctx, func(ctx context.Context) error {
		ut, err := s.repo.GetUserTagForUpdate(ctx, userID, tagID)
		if err == repository.ErrNotFound {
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
			payload := event.UserTagRemovedPayload{UserID: userID, TagID: tagID}
			s.tx.AfterCommit(ctx, func() { event.Publish(s.hub, payload) })
		}
		return nil
	})
}
