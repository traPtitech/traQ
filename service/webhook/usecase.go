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
	case errors.Is(err, repository.ErrNotFound):
		return ErrNotFound
	case repository.IsArgError(err):
		return &InvalidArgumentError{Message: err.Error()}
	default:
		return err
	}
}

type Usecase struct {
	repo repository.WebhookRepository
	tx   repository.TxManager
	hub  *hub.Hub
}

func NewUsecase(repo repository.WebhookRepository, tx repository.TxManager, h *hub.Hub) *Usecase {
	return &Usecase{repo: repo, tx: tx, hub: h}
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

func (s *Usecase) List(ctx context.Context) ([]model.Webhook, error) {
	return s.repo.GetAllWebhooks(ctx)
}

func (s *Usecase) ListByCreator(ctx context.Context, id uuid.UUID) ([]model.Webhook, error) {
	return s.repo.GetWebhooksByCreator(ctx, id)
}

func (s *Usecase) Get(ctx context.Context, id uuid.UUID) (model.Webhook, error) {
	w, err := s.repo.GetWebhook(ctx, id)
	return w, serviceError(err)
}

func (s *Usecase) Create(ctx context.Context, args CreateArgs) (model.Webhook, error) {
	var created *model.WebhookBot
	var events []event.Payload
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
		events = append(events, event.UserCreatedPayload{UserID: u.ID, User: &u})
		events = append(events, event.WebhookCreatedPayload{WebhookID: w.ID, Webhook: &w})
		return nil
	})
	if err != nil {
		return nil, serviceError(err)
	}
	for _, payload := range events {
		event.Publish(s.hub, payload)
	}
	return created, nil
}

func (s *Usecase) Update(ctx context.Context, id uuid.UUID, args UpdateArgs) error {
	var events []event.Payload
	err := s.tx.WithinTransaction(ctx, func(ctx context.Context) error {
		result, err := s.repo.UpdateWebhook(ctx, id, repository.UpdateWebhookArgs(args))
		if err != nil {
			return err
		}
		if result.UserUpdated {
			events = append(events, event.UserUpdatedPayload{UserID: result.BotUserID})
		}
		if result.WebhookUpdated || result.UserUpdated {
			events = append(events, event.WebhookUpdatedPayload{WebhookID: id})
		}
		return nil
	})
	if err == nil {
		for _, payload := range events {
			event.Publish(s.hub, payload)
		}
	}
	return serviceError(err)
}

func (s *Usecase) Delete(ctx context.Context, id uuid.UUID) error {
	var notification event.Payload
	err := s.tx.WithinTransaction(ctx, func(ctx context.Context) error {
		if err := s.repo.DeleteWebhook(ctx, id); err != nil {
			return err
		}
		notification = event.WebhookDeletedPayload{WebhookID: id}
		return nil
	})
	if err == nil && notification != nil {
		event.Publish(s.hub, notification)
	}
	return serviceError(err)
}
