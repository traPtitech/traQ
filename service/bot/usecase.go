package bot

import (
	"context"
	"errors"
	"time"

	"github.com/gofrs/uuid"
	"github.com/leandro-lugaresi/hub"

	"github.com/traPtitech/traQ/event"
	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/repository"
	"github.com/traPtitech/traQ/utils/optional"
)

var (
	ErrNotFound  = errors.New("bot not found")
	ErrNameInUse = errors.New("this name is already used")
)

// Usecase は API とイベント処理の両方から使う Bot の操作を提供する。
type Usecase struct {
	repo repository.Repository
	tx   repository.TxManager
	hub  *hub.Hub
}

func NewUsecase(repo repository.Repository, tx repository.TxManager, h *hub.Hub) *Usecase {
	return &Usecase{repo: repo, tx: tx, hub: h}
}

type CreateArgs struct {
	Name, DisplayName, Description string
	IconFileID, CreatorID          uuid.UUID
	Mode                           model.BotMode
	WebhookURL                     string
}

type UpdateArgs struct {
	DisplayName     optional.Of[string]
	Description     optional.Of[string]
	Mode            optional.Of[string]
	WebhookURL      optional.Of[string]
	Privileged      optional.Of[bool]
	CreatorID       optional.Of[uuid.UUID]
	SubscribeEvents model.BotEventTypes
	Bio             optional.Of[string]
}

func (m *Usecase) List(ctx context.Context, creator optional.Of[uuid.UUID]) ([]*model.Bot, error) {
	return m.repo.GetBots(ctx, repository.BotsQuery{Creator: creator})
}

func (m *Usecase) ListByChannel(ctx context.Context, channelID uuid.UUID) ([]*model.Bot, error) {
	return m.repo.GetBots(ctx, repository.BotsQuery{}.CMemberOf(channelID))
}

func (m *Usecase) Get(ctx context.Context, id uuid.UUID) (*model.Bot, error) {
	b, err := m.repo.GetBotByID(ctx, id)
	if errors.Is(err, repository.ErrNotFound) {
		return nil, ErrNotFound
	}
	return b, err
}

// Detail は失効済みのトークンも含めて返す。
func (m *Usecase) Detail(ctx context.Context, b *model.Bot) (*model.OAuth2Token, []uuid.UUID, error) {
	t, err := m.repo.GetTokenByIDWithDeleted(ctx, b.AccessTokenID)
	if err != nil {
		return nil, nil, err
	}
	ids, err := m.repo.GetParticipatingChannelIDsByBot(ctx, b.ID)
	if err != nil {
		return nil, nil, err
	}
	return t, ids, nil
}

func (m *Usecase) Create(ctx context.Context, args CreateArgs) (*model.Bot, *model.OAuth2Token, error) {
	if _, err := m.repo.GetUserByName(ctx, "BOT_"+args.Name, false); err == nil {
		return nil, nil, ErrNameInUse
	} else if !errors.Is(err, repository.ErrNotFound) {
		return nil, nil, err
	}

	state := model.BotInactive
	if args.Mode == model.BotModeWebSocket {
		state = model.BotActive
	}

	var created *repository.CreatedBot
	var events []event.Payload
	err := m.tx.WithinTransaction(ctx, func(ctx context.Context) error {
		var err error
		created, err = m.repo.CreateBot(ctx, args.Name, args.DisplayName, args.Description, args.IconFileID, args.CreatorID, args.Mode, state, args.WebhookURL)
		if err != nil {
			return err
		}
		b := *created.Bot
		b.SubscribeEvents = b.SubscribeEvents.Clone()
		events = append(events, event.UserCreatedPayload{UserID: created.User.ID, User: created.User})
		events = append(events, event.BotCreatedPayload{BotID: b.ID, Bot: &b})
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	for _, payload := range events {
		event.Publish(m.hub, payload)
	}
	return created.Bot, created.Token, nil
}

func (m *Usecase) Update(ctx context.Context, id uuid.UUID, args UpdateArgs) error {
	var events []event.Payload
	err := m.tx.WithinTransaction(ctx, func(ctx context.Context) error {
		result, err := m.repo.UpdateBot(ctx, id, repository.UpdateBotArgs(args))
		if err != nil {
			return err
		}
		if result.UserUpdated {
			events = append(events, event.UserUpdatedPayload{UserID: result.BotUserID})
		}
		if result.BotUpdated || result.UserUpdated {
			events = append(events, event.BotUpdatedPayload{BotID: id})
		}
		return nil
	})
	if err == nil {
		for _, payload := range events {
			event.Publish(m.hub, payload)
		}
	}
	return err
}

func (m *Usecase) Delete(ctx context.Context, id uuid.UUID) error {
	var notification event.Payload
	err := m.tx.WithinTransaction(ctx, func(ctx context.Context) error {
		if err := m.repo.DeleteBot(ctx, id); err != nil {
			return err
		}
		notification = event.BotDeletedPayload{BotID: id}
		return nil
	})
	if err == nil && notification != nil {
		event.Publish(m.hub, notification)
	}
	return err
}

func (m *Usecase) RequestActivation(b *model.Bot) {
	bot := *b
	bot.SubscribeEvents = b.SubscribeEvents.Clone()
	event.Publish(m.hub, event.BotPingRequestPayload{BotID: bot.ID, Bot: &bot})
}

func (m *Usecase) ChangeState(ctx context.Context, id uuid.UUID, state model.BotState) error {
	var notification event.Payload
	err := m.tx.WithinTransaction(ctx, func(ctx context.Context) error {
		changed, err := m.repo.ChangeBotState(ctx, id, state)
		if err != nil {
			return err
		}
		if changed {
			notification = event.BotStateChangedPayload{BotID: id, State: state}
		}
		return nil
	})
	if err == nil && notification != nil {
		event.Publish(m.hub, notification)
	}
	return err
}

func (m *Usecase) ReissueTokens(ctx context.Context, id uuid.UUID) (*model.Bot, *model.OAuth2Token, error) {
	var b *model.Bot
	var token *model.OAuth2Token
	var notification event.Payload
	err := m.tx.WithinTransaction(ctx, func(ctx context.Context) error {
		var err error
		b, token, err = m.repo.ReissueBotTokens(ctx, id)
		if err != nil {
			return err
		}
		// 再発行時は状態が同じでも通知する。
		notification = event.BotStateChangedPayload{BotID: id, State: b.State}
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	event.Publish(m.hub, notification)
	return b, token, nil
}

func (m *Usecase) JoinChannel(ctx context.Context, botID, channelID uuid.UUID) error {
	var notification event.Payload
	err := m.tx.WithinTransaction(ctx, func(ctx context.Context) error {
		joined, err := m.repo.AddBotToChannel(ctx, botID, channelID)
		if err != nil {
			return err
		}
		if joined {
			notification = event.BotJoinedPayload{BotID: botID, ChannelID: channelID}
		}
		return nil
	})
	if err == nil && notification != nil {
		event.Publish(m.hub, notification)
	}
	return err
}

func (m *Usecase) LeaveChannel(ctx context.Context, botID, channelID uuid.UUID) error {
	var notification event.Payload
	err := m.tx.WithinTransaction(ctx, func(ctx context.Context) error {
		left, err := m.repo.RemoveBotFromChannel(ctx, botID, channelID)
		if err != nil {
			return err
		}
		if left {
			notification = event.BotLeftPayload{BotID: botID, ChannelID: channelID}
		}
		return nil
	})
	if err == nil && notification != nil {
		event.Publish(m.hub, notification)
	}
	return err
}

func (m *Usecase) EventLogs(ctx context.Context, id uuid.UUID, limit, offset int) ([]*model.BotEventLog, error) {
	return m.repo.GetBotEventLogs(ctx, id, limit, offset)
}

func (m *Usecase) WriteEventLog(ctx context.Context, log *model.BotEventLog) error {
	return m.tx.WithinTransaction(ctx, func(ctx context.Context) error {
		return m.repo.WriteBotEventLog(ctx, log)
	})
}

func (m *Usecase) PurgeEventLogs(ctx context.Context, before time.Time) error {
	return m.tx.WithinTransaction(ctx, func(ctx context.Context) error {
		return m.repo.PurgeBotEventLogs(ctx, before)
	})
}
