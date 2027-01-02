package message

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/gofrs/uuid"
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

const PinLimit = 100 // ピン留めの上限数

type manager struct {
	CM channel.Manager
	R  repository.Repository
	L  *zap.Logger
	P  sync.WaitGroup

	cache *sc.Cache[uuid.UUID, *model.Message]
}

func NewMessageManager(repo repository.Repository, cm channel.Manager, logger *zap.Logger) (Manager, error) {
	return &manager{
		CM: cm,
		R:  repo,
		L:  logger.Named("message_manager"),
		cache: sc.NewMust(func(ctx context.Context, key uuid.UUID) (*model.Message, error) {
			m, err := repo.GetMessageByID(ctx, key)
			if err != nil {
				if err == repository.ErrNotFound {
					return nil, ErrNotFound
				}
				return nil, fmt.Errorf("failed to GetMessageByID: %w", err)
			}
			return m, nil
		}, cacheTTL, cacheTTL*2, sc.With2QBackend(cacheSize)),
	}, nil
}

func (m *manager) InvalidateCache(id uuid.UUID) {
	m.cache.Forget(id)
}

func (m *manager) Get(ctx context.Context, id uuid.UUID) (*model.Message, error) {
	if id == uuid.Nil {
		return nil, ErrNotFound
	}

	// メモリキャッシュから取得。キャッシュに無い場合はキャッシュの replaceFn で自動取得し、キャッシュに追加
	msg, err := m.cache.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	// 呼び出し元にキャッシュ内のメッセージや関連データを共有しない。
	return msg.Clone(), nil
}

func (m *manager) GetIn(ctx context.Context, ids []uuid.UUID, accessibleTo optional.Of[uuid.UUID]) ([]*model.Message, error) {
	if len(ids) == 0 {
		return []*model.Message{}, nil
	}

	ids = lo.Uniq(ids)
	messages, _, err := m.R.GetMessages(ctx, repository.MessagesQuery{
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

func (m *manager) list(ctx context.Context, q repository.MessagesQuery) (ListResult, error) {
	messages, more, err := m.R.GetMessages(ctx, q)
	if err != nil {
		return ListResult{}, err
	}
	return ListResult{Messages: messages, HasMore: more}, nil
}

func (m *manager) ListByChannel(ctx context.Context, channelID uuid.UUID, opts ListOptions) (ListResult, error) {
	if channelID == uuid.Nil {
		return ListResult{}, ErrNotFound
	}
	q := opts.query()
	q.Channel = channelID
	return m.list(ctx, q)
}

func (m *manager) ListByWebhook(ctx context.Context, webhook model.Webhook, opts ListOptions) (ListResult, error) {
	if webhook == nil || webhook.GetBotUserID() == uuid.Nil {
		return ListResult{}, ErrNotFound
	}
	q := opts.query()
	q.User = webhook.GetBotUserID()
	return m.list(ctx, q)
}

const activityRange = 7 * 24 * time.Hour

func (m *manager) ListActivity(ctx context.Context, userID uuid.UUID, opts ActivityOptions) ([]*model.Message, error) {
	if !opts.All && userID == uuid.Nil {
		return nil, ErrNotFound
	}
	since := optional.From(time.Now().Add(-activityRange))
	subscribedBy := optional.New(userID, !opts.All)

	if opts.PerChannel {
		return m.R.GetChannelLatestMessages(ctx, repository.ChannelLatestMessagesQuery{
			Limit:            opts.Limit,
			Since:            since,
			SubscribedByUser: subscribedBy,
		})
	}

	messages, _, err := m.R.GetMessages(ctx, repository.MessagesQuery{
		Limit:                    opts.Limit,
		Since:                    since,
		ChannelsSubscribedByUser: subscribedBy.ValueOrZero(),
		ExcludeDMs:               true,
		DisablePreload:           true,
	})
	return messages, err
}

func (m *manager) CreateDM(ctx context.Context, from, to uuid.UUID, content string) (*model.Message, error) {
	// DMチャンネルを取得
	ch, err := m.CM.GetDMChannel(ctx, from, to)
	if err != nil {
		return nil, err
	}

	return m.create(ctx, ch.ID, from, content)
}

func (m *manager) Create(ctx context.Context, channelID, userID uuid.UUID, content string) (*model.Message, error) {
	// チャンネルがアーカイブされているかどうか確認
	if archived, err := m.CM.IsArchivedChannel(ctx, channelID); err != nil {
		return nil, err
	} else if archived {
		return nil, ErrChannelArchived
	}

	return m.create(ctx, channelID, userID, content)
}

func (m *manager) create(ctx context.Context, channelID, userID uuid.UUID, content string) (*model.Message, error) {
	// 作成
	msg, err := m.R.CreateMessage(ctx, userID, channelID, content)
	if err != nil {
		return nil, fmt.Errorf("failed to CreateMessage: %w", err)
	}
	// Repository が作成イベントにも使うメッセージと分離する。
	return msg.Clone(), nil
}

func (m *manager) Edit(ctx context.Context, id uuid.UUID, content string) error {
	// メッセージ取得
	msg, err := m.Get(ctx, id)
	if err != nil {
		return err
	}

	// チャンネルがアーカイブされているかどうか確認
	if archived, err := m.CM.IsArchivedChannel(ctx, msg.ChannelID); err != nil {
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
	if archived, err := m.CM.IsArchivedChannel(ctx, msg.ChannelID); err != nil {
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

func (m *manager) Pin(ctx context.Context, id uuid.UUID, userID uuid.UUID) (*model.Pin, error) {
	// メッセージ取得
	msg, err := m.Get(ctx, id)
	if err != nil {
		return nil, err
	}

	// すでにピンされているか
	if msg.Pin != nil {
		return nil, ErrAlreadyExists
	}

	// チャンネルがアーカイブされているかどうか確認
	if archived, err := m.CM.IsArchivedChannel(ctx, msg.ChannelID); err != nil {
		return nil, err
	} else if archived {
		return nil, ErrChannelArchived
	}

	// チャンネルに上限数以上のメッセージがピン留めされていないか確認
	pins, err := m.R.GetPinnedMessageByChannelID(ctx, msg.ChannelID)
	if err != nil {
		return nil, err
	}
	if len(pins) >= PinLimit {
		return nil, ErrPinLimitExceeded
	}

	// ピン
	pin, err := m.R.PinMessage(ctx, id, userID)
	if err != nil {
		switch err {
		case repository.ErrNotFound:
			return nil, ErrNotFound
		case repository.ErrAlreadyExists:
			return nil, ErrAlreadyExists
		default:
			return nil, fmt.Errorf("failed to PinMessage: %w", err)
		}
	}
	m.cache.Forget(id)

	// ロギング
	m.recordChannelEvent(pin.Message.ChannelID, model.ChannelEventPinAdded, model.ChannelEventDetail{
		"userId":    userID,
		"messageId": pin.MessageID,
	}, pin.CreatedAt)
	return pin, nil
}

func (m *manager) Unpin(ctx context.Context, id uuid.UUID, userID uuid.UUID) error {
	// メッセージ取得
	msg, err := m.Get(ctx, id)
	if err != nil {
		return err
	}

	// ピンがあるかどうか
	if msg.Pin == nil {
		return ErrNotFound
	}

	// チャンネルがアーカイブされているかどうか確認
	if archived, err := m.CM.IsArchivedChannel(ctx, msg.ChannelID); err != nil {
		return err
	} else if archived {
		return ErrChannelArchived
	}

	// ピン外し
	pin, err := m.R.UnpinMessage(ctx, id)
	if err != nil {
		switch err {
		case repository.ErrNotFound:
			return ErrNotFound
		default:
			return fmt.Errorf("failed to UnpinMessage: %w", err)
		}
	}
	m.cache.Forget(id)

	// ロギング
	m.recordChannelEvent(pin.Message.ChannelID, model.ChannelEventPinRemoved, model.ChannelEventDetail{
		"userId":    userID,
		"messageId": pin.MessageID,
	}, time.Now())
	return nil
}

func (m *manager) AddStamps(ctx context.Context, id, stampID, userID uuid.UUID, n int) (*model.MessageStamp, error) {
	// メッセージ取得
	msg, err := m.Get(ctx, id)
	if err != nil {
		return nil, err
	}

	// チャンネルがアーカイブされているかどうか確認
	if archived, err := m.CM.IsArchivedChannel(ctx, msg.ChannelID); err != nil {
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
	msg, err := m.Get(ctx, id)
	if err != nil {
		return err
	}

	// チャンネルがアーカイブされているかどうか確認
	if archived, err := m.CM.IsArchivedChannel(ctx, msg.ChannelID); err != nil {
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
		if !user.IsBot() || msg.UserID != requesterID {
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

		err := m.R.RecordChannelEvent(context.Background(), channelID, eventType, detail, datetime)
		if err != nil {
			m.L.Warn("failed to record channel event", zap.Error(err), zap.Stringer("channelID", channelID), zap.Stringer("type", eventType), zap.Any("detail", detail), zap.Time("datetime", datetime))
		}
	}()
}
