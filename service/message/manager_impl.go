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

	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/repository"
	"github.com/traPtitech/traQ/service/channel"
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
	return m.get(ctx, id)
}

func (m *manager) get(ctx context.Context, id uuid.UUID) (*message, error) {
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

func (m *manager) CreateDM(ctx context.Context, from, to uuid.UUID, content string) (Message, error) {
	// DMチャンネルを取得
	ch, err := m.CM.GetDMChannel(ctx, from, to)
	if err != nil {
		return nil, err
	}

	return m.create(ctx, ch.ID, from, content)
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
	// 作成
	msg, err := m.R.CreateMessage(ctx, userID, channelID, content)
	if err != nil {
		return nil, fmt.Errorf("failed to CreateMessage: %w", err)
	}
	return &message{Model: msg}, nil
}

func (m *manager) Edit(ctx context.Context, id uuid.UUID, content string) error {
	// メッセージ取得
	msg, err := m.Get(ctx, id)
	if err != nil {
		return err
	}

	// チャンネルがアーカイブされているかどうか確認
	if archived, err := m.CM.IsArchivedChannel(ctx, msg.GetChannelID()); err != nil {
		return err
	} else if archived {
		return ErrChannelArchived
	}

	// 更新
	if err := m.R.UpdateMessage(ctx, id, content); err != nil {
		switch err {
		case repository.ErrNotFound:
			return ErrNotFound
		default:
			return fmt.Errorf("failed to UpdateMessage: %w", err)
		}
	}
	m.cache.Forget(id)

	return nil
}

func (m *manager) Delete(ctx context.Context, id uuid.UUID) error {
	// メッセージ取得
	msg, err := m.Get(ctx, id)
	if err != nil {
		return err
	}

	// チャンネルがアーカイブされているかどうか確認
	if archived, err := m.CM.IsArchivedChannel(ctx, msg.GetChannelID()); err != nil {
		return err
	} else if archived {
		return ErrChannelArchived
	}

	// 削除
	if err := m.R.DeleteMessage(ctx, id); err != nil {
		switch err {
		case repository.ErrNotFound:
			return ErrNotFound
		default:
			return fmt.Errorf("failed to DeleteMessage: %w", err)
		}
	}
	m.cache.Forget(id)

	return nil
}

func (m *manager) AddStamps(ctx context.Context, id, stampID, userID uuid.UUID, n int) (*model.MessageStamp, error) {
	// メッセージ取得
	msg, err := m.get(ctx, id)
	if err != nil {
		return nil, err
	}

	// チャンネルがアーカイブされているかどうか確認
	if archived, err := m.CM.IsArchivedChannel(ctx, msg.GetChannelID()); err != nil {
		return nil, err
	} else if archived {
		return nil, ErrChannelArchived
	}

	// スタンプを押す
	ms, err := m.R.AddStampToMessage(ctx, id, stampID, userID, n)
	if err != nil {
		return nil, fmt.Errorf("failed to AddStampToMessage: %w", err)
	}

	// キャッシュ削除
	m.cache.Forget(id)

	return ms, nil
}

func (m *manager) RemoveStamps(ctx context.Context, id, stampID, requesterID uuid.UUID, userIDs []uuid.UUID) error {
	// メッセージ取得
	msg, err := m.get(ctx, id)
	if err != nil {
		return err
	}

	// チャンネルがアーカイブされているかどうか確認
	if archived, err := m.CM.IsArchivedChannel(ctx, msg.GetChannelID()); err != nil {
		return err
	} else if archived {
		return ErrChannelArchived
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

	// スタンプを消す
	if err := m.R.RemoveStampsFromMessage(ctx, id, stampID, userIDs); err != nil {
		return fmt.Errorf("failed to RemoveStampsFromMessage: %w", err)
	}

	// キャッシュ削除
	m.cache.Forget(id)

	return nil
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
