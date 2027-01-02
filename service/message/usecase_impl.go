package message

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/gofrs/uuid"
	"github.com/leandro-lugaresi/hub"
	"github.com/samber/lo"
	"go.uber.org/zap"

	"github.com/traPtitech/traQ/event"
	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/repository"
	"github.com/traPtitech/traQ/service/channel"
	messageutil "github.com/traPtitech/traQ/utils/message"
	"github.com/traPtitech/traQ/utils/optional"
)

const PinLimit = 100 // ピン留めの上限数

type usecase struct {
	tx      repository.TxManager
	hub     *hub.Hub
	repo    repository.Repository
	logger  *zap.Logger
	history sync.WaitGroup
}

func NewUsecase(repo repository.Repository, tx repository.TxManager, logger *zap.Logger, h *hub.Hub) Usecase {
	return &usecase{repo: repo, tx: tx, logger: logger.Named("message_usecase"), hub: h}
}

func (m *usecase) Get(ctx context.Context, id uuid.UUID) (*model.Message, error) {
	return getMessage(ctx, id, m.repo.GetMessageByID)
}

type messageLoader func(context.Context, uuid.UUID) (*model.Message, error)

func getMessage(ctx context.Context, id uuid.UUID, load messageLoader) (*model.Message, error) {
	if id == uuid.Nil {
		return nil, ErrNotFound
	}

	msg, err := load(ctx, id)
	if errors.Is(err, repository.ErrNotFound) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("failed to GetMessageByID: %w", err)
	}
	return msg, nil
}

func (m *usecase) GetIn(ctx context.Context, ids []uuid.UUID, accessibleTo optional.Of[uuid.UUID]) ([]*model.Message, error) {
	if len(ids) == 0 {
		return []*model.Message{}, nil
	}

	ids = lo.Uniq(ids)
	messages, _, err := m.repo.GetMessages(ctx, repository.MessagesQuery{
		IDIn:         optional.From(ids),
		AccessibleTo: accessibleTo,
	})
	if err != nil {
		return nil, err
	}

	byID := make(map[uuid.UUID]*model.Message, len(messages))
	for _, msg := range messages {
		byID[msg.ID] = msg
	}

	result := make([]*model.Message, 0, len(messages))
	for _, id := range ids {
		if msg, ok := byID[id]; ok {
			result = append(result, msg)
		}
	}

	return result, nil
}

func (m *usecase) GetChannelPins(ctx context.Context, channelID uuid.UUID) ([]*model.Pin, error) {
	return m.repo.GetPinnedMessageByChannelID(ctx, channelID)
}

func (o ListOptions) query() repository.MessagesQuery {
	return repository.MessagesQuery{
		Since:     o.Since,
		Until:     o.Until,
		Inclusive: o.Inclusive,
		Limit:     o.Limit,
		Offset:    o.Offset,
		Asc:       o.Asc,
	}
}

func (m *usecase) list(ctx context.Context, q repository.MessagesQuery) (ListResult, error) {
	messages, more, err := m.repo.GetMessages(ctx, q)
	if err != nil {
		return ListResult{}, err
	}
	return ListResult{Messages: messages, HasMore: more}, nil
}

func (m *usecase) ListByChannel(ctx context.Context, channelID uuid.UUID, opts ListOptions) (ListResult, error) {
	if channelID == uuid.Nil {
		return ListResult{}, ErrNotFound
	}
	q := opts.query()
	q.Channel = channelID
	return m.list(ctx, q)
}

func (m *usecase) ListByWebhook(ctx context.Context, webhook model.Webhook, opts ListOptions) (ListResult, error) {
	if webhook == nil || webhook.GetBotUserID() == uuid.Nil {
		return ListResult{}, ErrNotFound
	}
	q := opts.query()
	q.User = webhook.GetBotUserID()
	return m.list(ctx, q)
}

const activityRange = 7 * 24 * time.Hour

func (m *usecase) ListActivity(ctx context.Context, userID uuid.UUID, opts ActivityOptions) ([]*model.Message, error) {
	if !opts.All && userID == uuid.Nil {
		return nil, ErrNotFound
	}
	since := optional.From(time.Now().Add(-activityRange))
	subscribedBy := optional.New(userID, !opts.All)

	if opts.PerChannel {
		return m.repo.GetChannelLatestMessages(ctx, repository.ChannelLatestMessagesQuery{
			Limit:            opts.Limit,
			Since:            since,
			SubscribedByUser: subscribedBy,
		})
	}

	messages, _, err := m.repo.GetMessages(ctx, repository.MessagesQuery{
		Limit:                    opts.Limit,
		Since:                    since,
		ChannelsSubscribedByUser: subscribedBy.ValueOrZero(),
		ExcludeDMs:               true,
		DisablePreload:           true,
	})
	return messages, err
}

func (m *usecase) CreateDM(ctx context.Context, from, to uuid.UUID, content string) (*model.Message, error) {
	if from == uuid.Nil || to == uuid.Nil {
		return nil, channel.ErrChannelNotFound
	}
	var ch *model.Channel
	var created bool
	var result *repository.CreatedMessage
	attempt := func(ctx context.Context) error {
		var err error
		ch, created, err = m.repo.GetOrCreateDMChannel(ctx, from, to)
		if err != nil {
			return err
		}
		result, err = m.repo.CreateMessage(ctx, from, ch.ID, content)
		if err != nil {
			return fmt.Errorf("failed to CreateMessage: %w", err)
		}
		return nil
	}
	err := m.tx.WithinTransaction(ctx, attempt)
	if errors.Is(err, repository.ErrDMPairConflict) {
		err = m.tx.WithinTransaction(ctx, attempt)
	}
	if err != nil {
		return nil, fmt.Errorf("failed to create DM: %w", err)
	}
	if created {
		event.Publish(m.hub, event.ChannelCreatedPayload{ChannelID: ch.ID, Channel: ch, Private: true})
	}
	return m.publishCreated(result), nil
}

func (m *usecase) checkChannel(ctx context.Context, id uuid.UUID) error {
	ch, err := m.repo.GetChannelForShare(ctx, id)
	if err != nil {
		return channelLookupError(err)
	}
	if ch.IsArchived() {
		return ErrChannelArchived
	}
	return nil
}

func (m *usecase) Create(ctx context.Context, channelID, userID uuid.UUID, content string) (*model.Message, error) {
	var result *repository.CreatedMessage
	err := m.tx.WithinTransaction(ctx, func(ctx context.Context) error {
		if err := m.checkChannel(ctx, channelID); err != nil {
			return err
		}
		var err error
		result, err = m.repo.CreateMessage(ctx, userID, channelID, content)
		if err != nil {
			return fmt.Errorf("failed to CreateMessage: %w", err)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return m.publishCreated(result), nil
}

func (m *usecase) publishCreated(result *repository.CreatedMessage) *model.Message {
	msg := result.Message
	parsed := messageutil.Parse(msg.Text)
	cited := slices.Clone(parsed.Citation)
	event.Publish(m.hub, event.MessageCreatedPayload{MessageID: msg.ID, Message: msg.Clone(), Thread: result.Thread, ParseResult: parsed, IsFirstThreadMessage: result.IsFirstThreadMessage})
	if len(cited) > 0 {
		event.Publish(m.hub, event.MessageCitedPayload{MessageID: msg.ID, Message: msg.Clone(), CitedIDs: cited})
	}
	return msg
}

func channelLookupError(err error) error {
	if errors.Is(err, repository.ErrNotFound) {
		return channel.ErrChannelNotFound
	}
	return fmt.Errorf("failed to GetChannel: %w", err)
}

// Lock the message before its channel. In particular, DeleteMessage must
// lock the latest row before any consistent read (including preloads).
func (m *usecase) withMessage(ctx context.Context, id uuid.UUID, fn func(context.Context, *model.Message) error) error {
	return m.tx.WithinTransaction(ctx, func(ctx context.Context) error {
		msg, err := getMessage(ctx, id, m.repo.GetMessageForUpdate)
		if err != nil {
			return err
		}
		if err := m.checkChannel(ctx, msg.ChannelID); err != nil {
			return err
		}
		return fn(ctx, msg)
	})
}

func messageWriteError(op string, err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, repository.ErrNotFound) {
		return ErrNotFound
	}
	return fmt.Errorf("failed to %s: %w", op, err)
}

func (m *usecase) Edit(ctx context.Context, id uuid.UUID, content string) error {
	var before, after *model.Message
	err := m.withMessage(ctx, id, func(ctx context.Context, msg *model.Message) error {
		before = msg
		var err error
		after, err = m.repo.UpdateMessage(ctx, id, content)
		return messageWriteError("UpdateMessage", err)
	})
	if err != nil {
		return err
	}
	event.Publish(m.hub, event.MessageUpdatedPayload{MessageID: id, OldMessage: before, Message: after})
	return nil
}

func (m *usecase) Delete(ctx context.Context, id uuid.UUID) error {
	var deleted *repository.DeletedMessage
	err := m.withMessage(ctx, id, func(ctx context.Context, _ *model.Message) error {
		var err error
		deleted, err = m.repo.DeleteMessage(ctx, id)
		return messageWriteError("DeleteMessage", err)
	})
	if err != nil {
		return err
	}
	event.Publish(m.hub, event.MessageDeletedPayload{MessageID: id, Message: deleted.Message, DeletedUnreads: deleted.Unreads})
	return nil
}

// Pin changes on different messages must share a lock before reading the
// pin set. A locking JOIN over messages would invert the message lock order.
func (m *usecase) changePin(ctx context.Context, id, userID uuid.UUID, add bool) (*model.Pin, error) {
	var pin *model.Pin
	err := m.tx.WithinTransaction(ctx, func(ctx context.Context) error {
		msg, err := getMessage(ctx, id, m.repo.GetMessageForUpdate)
		if err != nil {
			return err
		}
		ch, err := m.repo.GetChannelForUpdate(ctx, msg.ChannelID)
		if err != nil {
			return channelLookupError(err)
		}
		ids, err := m.repo.GetPinnedMessageIDs(ctx, ch.ID)
		if err != nil {
			return err
		}
		pinned := slices.Contains(ids, id)
		if add && pinned {
			return ErrAlreadyExists
		}
		if !add && !pinned {
			return ErrNotFound
		}
		if ch.IsArchived() {
			return ErrChannelArchived
		}
		if !add {
			pin, err = m.repo.UnpinMessage(ctx, id)
			return messageWriteError("UnpinMessage", err)
		}
		if len(ids) >= PinLimit {
			return ErrPinLimitExceeded
		}
		pin, err = m.repo.PinMessage(ctx, id, userID)
		if errors.Is(err, repository.ErrAlreadyExists) {
			return ErrAlreadyExists
		}
		return messageWriteError("PinMessage", err)
	})
	if err != nil {
		return nil, err
	}
	return pin, nil
}

func (m *usecase) Pin(ctx context.Context, id, userID uuid.UUID) (*model.Pin, error) {
	pin, err := m.changePin(ctx, id, userID, true)
	if err != nil {
		return nil, err
	}
	event.Publish(m.hub, event.MessagePinnedPayload{MessageID: id, ChannelID: pin.Message.ChannelID})
	m.recordChannelEvent(pin.Message.ChannelID, model.ChannelEventPinAdded, model.ChannelEventDetail{"userId": userID, "messageId": pin.MessageID}, pin.CreatedAt)
	return pin, nil
}

func (m *usecase) Unpin(ctx context.Context, id, userID uuid.UUID) error {
	pin, err := m.changePin(ctx, id, userID, false)
	if err != nil {
		return err
	}
	event.Publish(m.hub, event.MessageUnpinnedPayload{MessageID: id, ChannelID: pin.Message.ChannelID})
	m.recordChannelEvent(pin.Message.ChannelID, model.ChannelEventPinRemoved, model.ChannelEventDetail{"userId": userID, "messageId": pin.MessageID}, time.Now())
	return nil
}

func (m *usecase) AddStamps(ctx context.Context, id, stampID, userID uuid.UUID, n int) (*model.MessageStamp, error) {
	var ms *model.MessageStamp
	err := m.withMessage(ctx, id, func(ctx context.Context, _ *model.Message) error {
		var err error
		ms, err = m.repo.AddStampToMessage(ctx, id, stampID, userID, n)
		if err != nil {
			return fmt.Errorf("failed to AddStampToMessage: %w", err)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	event.Publish(m.hub, event.MessageStampedPayload{MessageID: id, StampID: stampID, UserID: userID, Count: ms.Count, CreatedAt: ms.CreatedAt})
	return ms, nil
}

func (m *usecase) RemoveStamps(ctx context.Context, id, stampID, requesterID uuid.UUID, userIDs []uuid.UUID) error {
	var stamps []model.MessageStamp
	err := m.withMessage(ctx, id, func(ctx context.Context, msg *model.Message) error {
		if len(userIDs) == 0 {
			userIDs = []uuid.UUID{requesterID}
		}

		hasOtherUser := false
		for _, userID := range userIDs {
			if userID != requesterID {
				hasOtherUser = true
				break
			}
		}

		// 他のユーザーのスタンプを削除できるのは、Botかつ自分のメッセージのみ
		// TODO: IsBot() ではなく Bot Scope (RBAC) の権限で判定できるようにする
		if hasOtherUser {
			user, err := m.repo.GetUser(ctx, requesterID, false)
			if err != nil {
				return fmt.Errorf("failed to GetUser: %w", err)
			}
			if !user.IsBot() || msg.UserID != requesterID {
				return ErrForbiddenRemoveStamp
			}
		}

		var err error
		stamps, err = m.repo.RemoveStampsFromMessage(ctx, id, stampID, userIDs)
		if err != nil {
			return fmt.Errorf("failed to RemoveStampsFromMessage: %w", err)
		}
		return nil
	})
	if err != nil {
		return err
	}
	for _, stamp := range stamps {
		event.Publish(m.hub, event.MessageUnstampedPayload{MessageID: id, StampID: stamp.StampID, UserID: stamp.UserID})
	}
	return nil
}

func (m *usecase) Wait() {
	m.history.Wait()
}

func (m *usecase) recordChannelEvent(channelID uuid.UUID, eventType model.ChannelEventType, detail model.ChannelEventDetail, datetime time.Time) {
	m.history.Add(1)
	go func() {
		defer m.history.Done()

		err := m.tx.WithinTransaction(context.Background(), func(ctx context.Context) error {
			return m.repo.RecordChannelEvent(ctx, channelID, eventType, detail, datetime)
		})
		if err != nil {
			m.logger.Warn("failed to record channel event", zap.Error(err), zap.Stringer("channelID", channelID), zap.Stringer("type", eventType), zap.Any("detail", detail), zap.Time("datetime", datetime))
		}
	}()
}

func (m *usecase) SetMessageUnreads(ctx context.Context, targets map[uuid.UUID]bool, messageID uuid.UUID) error {
	var inserted []*model.Unread
	// Avoid gap locks when two posts add unread rows for the same user.
	err := m.tx.WithinTransaction(ctx, func(ctx context.Context) error {
		var err error
		inserted, err = m.repo.SetMessageUnreads(ctx, targets, messageID)
		return err
	}, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return err
	}
	for _, u := range inserted {
		event.Publish(m.hub, event.MessageUnreadPayload{MessageID: messageID, UserID: u.UserID, Noticeable: u.Noticeable})
	}
	return nil
}

func (m *usecase) CanDelete(ctx context.Context, authorID, requesterID uuid.UUID) (bool, error) {
	if authorID == requesterID {
		return true, nil
	}
	author, err := m.repo.GetUser(ctx, authorID, false)
	if err != nil {
		return false, err
	}
	switch author.GetUserType() {
	case model.UserTypeBot:
		b, err := m.repo.GetBotByBotUserID(ctx, authorID)
		if errors.Is(err, repository.ErrNotFound) {
			return false, nil
		}
		return err == nil && b.CreatorID == requesterID, err
	case model.UserTypeWebhook:
		w, err := m.repo.GetWebhookByBotUserID(ctx, authorID)
		if errors.Is(err, repository.ErrNotFound) {
			return false, nil
		}
		return err == nil && w.GetCreatorID() == requesterID, err
	default:
		return false, nil
	}
}
