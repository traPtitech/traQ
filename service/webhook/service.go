package webhook

import (
	"context"
	"errors"

	"github.com/gofrs/uuid"
	"github.com/leandro-lugaresi/hub"

	"github.com/traPtitech/traQ/event"
	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/repository"
	"github.com/traPtitech/traQ/utils/optional"
)

var ErrNotFound = errors.New("webhook not found")

type InvalidArgumentError struct {
	Message string
}

func (e *InvalidArgumentError) Error() string { return e.Message }

func serviceError(err error) error {
	switch {
	case err == repository.ErrNotFound:
		return ErrNotFound
	case repository.IsArgError(err):
		return &InvalidArgumentError{Message: err.Error()}
	default:
		return err
	}
}

type Service struct {
	repo repository.WebhookRepository
	tx   repository.TransactionManager
	hub  *hub.Hub
}

func NewService(repo repository.WebhookRepository, tx repository.TransactionManager, h *hub.Hub) *Service {
	return &Service{repo: repo, tx: tx, hub: h}
}

type CreateArgs struct {
	Name, Description                string
	ChannelID, IconFileID, CreatorID uuid.UUID
	Secret                           string
}

type UpdateArgs struct {
	Name        optional.Of[string]
	Description optional.Of[string]
	ChannelID   optional.Of[uuid.UUID]
	Secret      optional.Of[string]
	CreatorID   optional.Of[uuid.UUID]
}

func (s *Service) List(ctx context.Context) ([]model.Webhook, error) {
	return s.repo.GetAllWebhooks(ctx)
}

func (s *Service) ListByCreator(ctx context.Context, id uuid.UUID) ([]model.Webhook, error) {
	return s.repo.GetWebhooksByCreator(ctx, id)
}

func (s *Service) Get(ctx context.Context, id uuid.UUID) (model.Webhook, error) {
	w, err := s.repo.GetWebhook(ctx, id)
	return w, serviceError(err)
}

func (s *Service) publish(ctx context.Context, payload event.Payload) {
	s.tx.AfterCommit(ctx, func() { event.Publish(s.hub, payload) })
}

func (s *Service) Create(ctx context.Context, args CreateArgs) (model.Webhook, error) {
	var created *model.WebhookBot
	err := s.tx.WithinTransaction(ctx, func(ctx context.Context) error {
		var err error
		created, err = s.repo.CreateWebhook(ctx, args.Name, args.Description, args.ChannelID, args.IconFileID, args.CreatorID, args.Secret)
		if err != nil {
			return err
		}
		w := *created
		if w.BotUser.Profile != nil {
			profile := *w.BotUser.Profile
			w.BotUser.Profile = &profile
		}
		u := w.BotUser
		s.publish(ctx, event.UserCreatedPayload{UserID: u.ID, User: &u})
		s.publish(ctx, event.WebhookCreatedPayload{WebhookID: w.ID, Webhook: &w})
		return nil
	})
	if err != nil {
		return nil, serviceError(err)
	}
	return created, nil
}

func (s *Service) Update(ctx context.Context, id uuid.UUID, args UpdateArgs) error {
	err := s.tx.WithinTransaction(ctx, func(ctx context.Context) error {
		result, err := s.repo.UpdateWebhook(ctx, id, repository.UpdateWebhookArgs(args))
		if err != nil {
			return err
		}
		if result.UserUpdated {
			s.publish(ctx, event.UserUpdatedPayload{UserID: result.BotUserID})
		}
		if result.WebhookUpdated || result.UserUpdated {
			s.publish(ctx, event.WebhookUpdatedPayload{WebhookID: id})
		}
		return nil
	})
	return serviceError(err)
}

func (s *Service) Delete(ctx context.Context, id uuid.UUID) error {
	err := s.tx.WithinTransaction(ctx, func(ctx context.Context) error {
		if err := s.repo.DeleteWebhook(ctx, id); err != nil {
			return err
		}
		s.publish(ctx, event.WebhookDeletedPayload{WebhookID: id})
		return nil
	})
	return serviceError(err)
}
