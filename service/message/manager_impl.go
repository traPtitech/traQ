package message

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/gofrs/uuid"
	"github.com/leandro-lugaresi/hub"
	"github.com/motoki317/sc"
	"github.com/samber/lo"
	"go.uber.org/zap"

	"github.com/traPtitech/traQ/event"
	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/repository"
	"github.com/traPtitech/traQ/service/channel"
	messageutil "github.com/traPtitech/traQ/utils/message"
	"github.com/traPtitech/traQ/utils/optional"
)

const (
	cacheSize = 512
	cacheTTL  = time.Minute
)

type manager struct {
	CM channel.Manager
	R  repository.Repository
	L  *zap.Logger
	P  sync.WaitGroup

	tx    repository.TransactionManager
	hub   *hub.Hub
	cache *Cache
}

func NewMessageManager(repo repository.Repository, cm channel.Manager, logger *zap.Logger, tx repository.TransactionManager, h *hub.Hub, cache *Cache) (Manager, error) {
	m := &manager{
		CM:    cm,
		R:     repo,
		L:     logger.Named("message_manager"),
		tx:    tx,
		hub:   h,
		cache: cache,
	}
	return m, nil
}

// Cache はメッセージを変更する各サービスで共有する。
type Cache struct {
	*sc.Cache[uuid.UUID, *message]
}

func NewCache(repo repository.Repository) *Cache {
	return &Cache{sc.NewMust(func(ctx context.Context, id uuid.UUID) (*message, error) {
		return loadMessage(ctx, repo, id)
	}, cacheTTL, cacheTTL*2, sc.With2QBackend(cacheSize))}
}

func loadMessage(ctx context.Context, repo repository.Repository, id uuid.UUID) (*message, error) {
	if id == uuid.Nil {
		return nil, ErrNotFound
	}
	msg, err := repo.GetMessageByID(ctx, id)
	if err != nil {
		if err == repository.ErrNotFound {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("failed to GetMessageByID: %w", err)
	}
	return &message{Model: msg}, nil
}

func (m *manager) InvalidateCache(id uuid.UUID) {
	m.cache.Forget(id)
}

func (m *manager) Get(ctx context.Context, id uuid.UUID) (Message, error) {
	if id == uuid.Nil {
		return nil, ErrNotFound
	}

	if m.tx.InTransaction(ctx) {
		return loadMessage(ctx, m.R, id)
	}

	// メモリキャッシュから取得。キャッシュに無い場合はキャッシュの replaceFn で自動取得し、キャッシュに追加
	return m.cache.Get(ctx, id)
}

func (m *manager) GetIn(ctx context.Context, ids []uuid.UUID, accessibleTo optional.Of[uuid.UUID]) ([]Message, error) {
	if len(ids) == 0 {
		return []Message{}, nil
	}

	ids = lo.Uniq(ids)
	messages, _, err := m.R.GetMessages(ctx, repository.MessagesQuery{
		IDIn:         optional.From(ids),
		AccessibleTo: accessibleTo,
	})
	if err != nil {
		return nil, err
	}

	byID := make(map[uuid.UUID]*message, len(messages))
	for _, msg := range messages {
		byID[msg.ID] = &message{Model: msg}
	}

	result := make([]Message, 0, len(messages))
	for _, id := range ids {
		if msg, ok := byID[id]; ok {
			result = append(result, msg)
		}
	}

	return result, nil
}

func (m *manager) GetTimeline(ctx context.Context, query TimelineQuery) (Timeline, error) {
	q := repository.MessagesQuery{
		User:                     query.User,
		Channel:                  query.Channel,
		ChannelsSubscribedByUser: query.ChannelsSubscribedByUser,
		Since:                    query.Since,
		Until:                    query.Until,
		Inclusive:                query.Inclusive,
		Limit:                    query.Limit,
		Offset:                   query.Offset,
		Asc:                      query.Asc,
		ExcludeDMs:               query.ExcludeDMs,
		DisablePreload:           query.DisablePreload,
	}
	messages, more, err := m.R.GetMessages(ctx, q)
	if err != nil {
		return nil, fmt.Errorf("failed to GetMessages: %w", err)
	}

	return &timeline{
		query:       query,
		records:     messages,
		more:        more,
		preloaded:   !q.DisablePreload,
		retrievedAt: time.Now(),
		man:         m,
	}, nil
}

func (m *manager) GetChannelLatestMessages(ctx context.Context, query ChannelLatestMessagesQuery) ([]Message, error) {
	records, err := m.R.GetChannelLatestMessages(ctx, repository.ChannelLatestMessagesQuery(query))
	if err != nil {
		return nil, err
	}
	return (&timeline{records: records}).Records(), nil
}

func (m *manager) CreateDM(ctx context.Context, from, to uuid.UUID, content string) (Message, error) {
	// 初回の DM チャンネル作成と投稿は同時に確定する。
	var msg Message
	err := m.tx.WithinTransaction(ctx, func(ctx context.Context) error {
		ch, err := m.CM.GetDMChannel(ctx, from, to)
		if err != nil {
			return err
		}
		msg, err = m.create(ctx, ch.ID, from, content)
		return err
	})
	if err != nil {
		return nil, err
	}
	return msg, nil
}

func (m *manager) Create(ctx context.Context, channelID, userID uuid.UUID, content string) (Message, error) {
	// チャンネルがアーカイブされているかどうか確認
	if archived, err := m.CM.IsArchivedChannel(ctx, channelID); err != nil {
		return nil, err
	} else if archived {
		return nil, ErrChannelArchived
	}

	return m.create(ctx, channelID, userID, content)
}

func (m *manager) create(ctx context.Context, channelID, userID uuid.UUID, content string) (Message, error) {
	var msg *model.Message
	err := m.tx.WithinTransaction(ctx, func(ctx context.Context) error {
		created, parentID, err := m.R.CreateMessage(ctx, userID, channelID, content)
		if err != nil {
			return fmt.Errorf("failed to CreateMessage: %w", err)
		}
		snapshot := *created
		msg = &snapshot
		parsed := messageutil.Parse(content)
		payload := event.MessageCreatedPayload{
			MessageID:             created.ID,
			Message:               created,
			ParseResult:           parsed,
			ThreadParentMessageID: parentID,
		}
		m.tx.AfterCommit(ctx, func() {
			event.Publish(m.hub, payload)
			if len(parsed.Citation) > 0 {
				event.Publish(m.hub, event.MessageCitedPayload{
					MessageID: payload.MessageID, Message: created, CitedIDs: parsed.Citation,
				})
			}
		})
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &message{Model: msg}, nil
}

func (m *manager) getEditableMessage(ctx context.Context, id uuid.UUID) (Message, error) {
	msg, err := m.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	if archived, err := m.CM.IsArchivedChannel(ctx, msg.GetChannelID()); err != nil {
		return nil, err
	} else if archived {
		return nil, ErrChannelArchived
	}
	return msg, nil
}

func (m *manager) Edit(ctx context.Context, id uuid.UUID, content string) error {
	if _, err := m.getEditableMessage(ctx, id); err != nil {
		return err
	}
	return m.tx.WithinTransaction(ctx, func(ctx context.Context) error {
		before, after, err := m.R.UpdateMessage(ctx, id, content)
		if err == repository.ErrNotFound {
			return ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("failed to UpdateMessage: %w", err)
		}

		payload := event.MessageUpdatedPayload{MessageID: id, OldMessage: before, Message: after}
		m.tx.AfterCommit(ctx, func() {
			m.InvalidateCache(id)
			event.Publish(m.hub, payload)
		})
		return nil
	})
}

func (m *manager) DeleteAs(ctx context.Context, id, requesterID uuid.UUID) error {
	msg, err := m.Get(ctx, id)
	if err != nil {
		return err
	}
	if msg.GetUserID() != requesterID {
		if err := m.checkDeletePermission(ctx, msg.GetUserID(), requesterID); err != nil {
			return err
		}
	}
	return m.Delete(ctx, id)
}

func (m *manager) checkDeletePermission(ctx context.Context, authorID, requesterID uuid.UUID) error {
	author, err := m.R.GetUser(ctx, authorID, false)
	if err != nil {
		return err
	}
	switch author.GetUserType() {
	case model.UserTypeBot:
		bot, err := m.R.GetBotByBotUserID(ctx, author.GetID())
		if err == repository.ErrNotFound {
			return ErrForbiddenDelete
		}
		if err != nil {
			return err
		}
		if bot.CreatorID == requesterID {
			return nil
		}
	case model.UserTypeWebhook:
		webhook, err := m.R.GetWebhookByBotUserID(ctx, author.GetID())
		if err == repository.ErrNotFound {
			return ErrForbiddenDelete
		}
		if err != nil {
			return err
		}
		if webhook.GetCreatorID() == requesterID {
			return nil
		}
	}
	return ErrForbiddenDelete
}

func (m *manager) Delete(ctx context.Context, id uuid.UUID) error {
	if _, err := m.getEditableMessage(ctx, id); err != nil {
		return err
	}
	return m.tx.WithinTransaction(ctx, func(ctx context.Context) error {
		msg, unreads, err := m.R.DeleteMessage(ctx, id)
		if err == repository.ErrNotFound {
			return ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("failed to DeleteMessage: %w", err)
		}

		payload := event.MessageDeletedPayload{MessageID: id, Message: msg, DeletedUnreads: unreads}
		m.tx.AfterCommit(ctx, func() {
			m.InvalidateCache(id)
			event.Publish(m.hub, payload)
		})
		return nil
	})
}

func (m *manager) AddStamps(ctx context.Context, id, stampID, userID uuid.UUID, n int) (*model.MessageStamp, error) {
	if _, err := m.getEditableMessage(ctx, id); err != nil {
		return nil, err
	}
	var ms *model.MessageStamp
	err := m.tx.WithinTransaction(ctx, func(ctx context.Context) error {
		var err error
		ms, err = m.R.AddStampToMessage(ctx, id, stampID, userID, n)
		if err != nil {
			return fmt.Errorf("failed to AddStampToMessage: %w", err)
		}
		payload := event.MessageStampedPayload{
			MessageID: id, StampID: stampID, UserID: userID, Count: ms.Count, CreatedAt: ms.CreatedAt,
		}
		m.tx.AfterCommit(ctx, func() {
			m.InvalidateCache(id)
			event.Publish(m.hub, payload)
		})
		return nil
	})
	if err != nil {
		return nil, err
	}
	return ms, nil
}

func (m *manager) RemoveStamps(ctx context.Context, id, stampID, requesterID uuid.UUID, userIDs []uuid.UUID) error {
	msg, err := m.getEditableMessage(ctx, id)
	if err != nil {
		return err
	}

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
		user, err := m.R.GetUser(ctx, requesterID, false)
		if err != nil {
			return fmt.Errorf("failed to GetUser: %w", err)
		}
		if !user.IsBot() || msg.GetUserID() != requesterID {
			return ErrForbiddenRemoveStamp
		}
	}

	return m.tx.WithinTransaction(ctx, func(ctx context.Context) error {
		removed, err := m.R.RemoveStampsFromMessage(ctx, id, stampID, userIDs)
		if err != nil {
			return fmt.Errorf("failed to RemoveStampsFromMessage: %w", err)
		}
		m.tx.AfterCommit(ctx, func() { m.InvalidateCache(id) })
		for _, stamp := range removed {
			payload := event.MessageUnstampedPayload{
				MessageID: stamp.MessageID, StampID: stamp.StampID, UserID: stamp.UserID,
			}
			m.tx.AfterCommit(ctx, func() { event.Publish(m.hub, payload) })
		}
		return nil
	})
}

func (m *manager) Wait(_ context.Context) error {
	m.P.Wait()
	return nil
}

func (m *manager) recordChannelEvent(channelID uuid.UUID, eventType model.ChannelEventType, detail model.ChannelEventDetail, datetime time.Time) {
	m.P.Add(1)
	go func() {
		defer m.P.Done()

		err := m.tx.WithinTransaction(context.Background(), func(ctx context.Context) error {
			return m.R.RecordChannelEvent(ctx, channelID, eventType, detail, datetime)
		})
		if err != nil {
			m.L.Warn("failed to record channel event", zap.Error(err), zap.Stringer("channelID", channelID), zap.Stringer("type", eventType), zap.Any("detail", detail), zap.Time("datetime", datetime))
		}
	}()
}
