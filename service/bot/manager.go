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

// Manager は API とイベント処理の両方から使う Bot の操作を提供する。
type Manager struct {
	repo repository.Repository
	tx   repository.TransactionManager
	hub  *hub.Hub
}

func NewManager(repo repository.Repository, tx repository.TransactionManager, h *hub.Hub) *Manager {
	return &Manager{repo: repo, tx: tx, hub: h}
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

func (m *Manager) List(ctx context.Context, creator optional.Of[uuid.UUID]) ([]*model.Bot, error) {
	return m.repo.GetBots(ctx, repository.BotsQuery{Creator: creator})
}

func (m *Manager) ListByChannel(ctx context.Context, channelID uuid.UUID) ([]*model.Bot, error) {
	return m.repo.GetBots(ctx, repository.BotsQuery{}.CMemberOf(channelID))
}

func (m *Manager) Get(ctx context.Context, id uuid.UUID) (*model.Bot, error) {
	b, err := m.repo.GetBotByID(ctx, id)
	if err == repository.ErrNotFound {
		return nil, ErrNotFound
	}
	return b, err
}

func (m *Manager) IsCreator(ctx context.Context, botUserID, userID uuid.UUID) (bool, error) {
	b, err := m.repo.GetBotByBotUserID(ctx, botUserID)
	if err == repository.ErrNotFound {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return b.CreatorID == userID, nil
}

// Detail は失効済みのトークンも含めて返す。
func (m *Manager) Detail(ctx context.Context, b *model.Bot) (*model.OAuth2Token, []uuid.UUID, error) {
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

func (m *Manager) IconUser(ctx context.Context, userID uuid.UUID) (model.UserInfo, error) {
	return m.repo.GetUser(ctx, userID, false)
}

func (m *Manager) ChangeIcon(ctx context.Context, userID, iconID uuid.UUID) error {
	return m.repo.UpdateUser(ctx, userID, repository.UpdateUserArgs{IconFileID: optional.From(iconID)})
}

func (m *Manager) publish(ctx context.Context, payload event.Payload) {
	m.tx.AfterCommit(ctx, func() { event.Publish(m.hub, payload) })
}

func (m *Manager) Create(ctx context.Context, args CreateArgs) (*model.Bot, *model.OAuth2Token, error) {
	if _, err := m.repo.GetUserByName(ctx, "BOT_"+args.Name, false); err == nil {
		return nil, nil, ErrNameInUse
	} else if err != repository.ErrNotFound {
		return nil, nil, err
	}

	state := model.BotInactive
	if args.Mode == model.BotModeWebSocket {
		state = model.BotActive
	}

	var created *repository.CreatedBot
	err := m.tx.WithinTransaction(ctx, func(ctx context.Context) error {
		var err error
		created, err = m.repo.CreateBot(ctx, args.Name, args.DisplayName, args.Description, args.IconFileID, args.CreatorID, args.Mode, state, args.WebhookURL)
		if err != nil {
			return err
		}
		b := *created.Bot
		b.SubscribeEvents = b.SubscribeEvents.Clone()
		m.publish(ctx, event.UserCreatedPayload{UserID: created.User.ID, User: created.User})
		m.publish(ctx, event.BotCreatedPayload{BotID: b.ID, Bot: &b})
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	return created.Bot, created.Token, nil
}

func (m *Manager) Update(ctx context.Context, id uuid.UUID, args UpdateArgs) error {
	return m.tx.WithinTransaction(ctx, func(ctx context.Context) error {
		result, err := m.repo.UpdateBot(ctx, id, repository.UpdateBotArgs(args))
		if err != nil {
			return err
		}
		if result.UserUpdated {
			m.publish(ctx, event.UserUpdatedPayload{UserID: result.BotUserID})
		}
		if result.BotUpdated || result.UserUpdated {
			m.publish(ctx, event.BotUpdatedPayload{BotID: id})
		}
		return nil
	})
}

func (m *Manager) Delete(ctx context.Context, id uuid.UUID) error {
	return m.tx.WithinTransaction(ctx, func(ctx context.Context) error {
		if err := m.repo.DeleteBot(ctx, id); err != nil {
			return err
		}
		m.publish(ctx, event.BotDeletedPayload{BotID: id})
		return nil
	})
}

func (m *Manager) RequestActivation(ctx context.Context, b *model.Bot) {
	bot := *b
	bot.SubscribeEvents = b.SubscribeEvents.Clone()
	m.publish(ctx, event.BotPingRequestPayload{BotID: bot.ID, Bot: &bot})
}

func (m *Manager) ChangeState(ctx context.Context, id uuid.UUID, state model.BotState) error {
	return m.tx.WithinTransaction(ctx, func(ctx context.Context) error {
		changed, err := m.repo.ChangeBotState(ctx, id, state)
		if err != nil {
			return err
		}
		if changed {
			m.publish(ctx, event.BotStateChangedPayload{BotID: id, State: state})
		}
		return nil
	})
}

func (m *Manager) ReissueTokens(ctx context.Context, id uuid.UUID) (*model.Bot, *model.OAuth2Token, error) {
	var b *model.Bot
	var token *model.OAuth2Token
	err := m.tx.WithinTransaction(ctx, func(ctx context.Context) error {
		var err error
		b, token, err = m.repo.ReissueBotTokens(ctx, id)
		if err != nil {
			return err
		}
		// 再発行時は状態が同じでも通知する。
		m.publish(ctx, event.BotStateChangedPayload{BotID: id, State: b.State})
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	return b, token, nil
}

func (m *Manager) JoinChannel(ctx context.Context, botID, channelID uuid.UUID) error {
	return m.tx.WithinTransaction(ctx, func(ctx context.Context) error {
		joined, err := m.repo.AddBotToChannel(ctx, botID, channelID)
		if err != nil {
			return err
		}
		if joined {
			m.publish(ctx, event.BotJoinedPayload{BotID: botID, ChannelID: channelID})
		}
		return nil
	})
}

func (m *Manager) LeaveChannel(ctx context.Context, botID, channelID uuid.UUID) error {
	return m.tx.WithinTransaction(ctx, func(ctx context.Context) error {
		left, err := m.repo.RemoveBotFromChannel(ctx, botID, channelID)
		if err != nil {
			return err
		}
		if left {
			m.publish(ctx, event.BotLeftPayload{BotID: botID, ChannelID: channelID})
		}
		return nil
	})
}

func (m *Manager) EventLogs(ctx context.Context, id uuid.UUID, limit, offset int) ([]*model.BotEventLog, error) {
	return m.repo.GetBotEventLogs(ctx, id, limit, offset)
}

func (m *Manager) WriteEventLog(ctx context.Context, log *model.BotEventLog) error {
	return m.tx.WithinTransaction(ctx, func(ctx context.Context) error {
		return m.repo.WriteBotEventLog(ctx, log)
	})
}

func (m *Manager) PurgeEventLogs(ctx context.Context, before time.Time) error {
	return m.tx.WithinTransaction(ctx, func(ctx context.Context) error {
		return m.repo.PurgeBotEventLogs(ctx, before)
	})
}
