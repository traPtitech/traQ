package message

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/gofrs/uuid"
	"github.com/motoki317/sc"
	"go.uber.org/zap"

	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/repository"
	"github.com/traPtitech/traQ/service/channel"
	"github.com/traPtitech/traQ/utils"
	messageParser "github.com/traPtitech/traQ/utils/message"
	"github.com/traPtitech/traQ/utils/optional"
)

type DetailedMessage struct {
	Message     model.Message
	Attachments []*model.FileMeta
	Quotes      []*QuotedMessage
}

type QuotedMessage struct {
	Message     model.Message
	Attachments []*model.FileMeta
}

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

	cache *sc.Cache[uuid.UUID, *message]
}

func NewMessageManager(repo repository.Repository, cm channel.Manager, logger *zap.Logger) (Manager, error) {
	return &manager{
		CM: cm,
		R:  repo,
		L:  logger.Named("message_manager"),
		cache: sc.NewMust(func(ctx context.Context, key uuid.UUID) (*message, error) {
			m, err := repo.GetMessageByID(ctx, key)
			if err != nil {
				if err == repository.ErrNotFound {
					return nil, ErrNotFound
				}
				return nil, fmt.Errorf("failed to GetMessageByID: %w", err)
			}
			return &message{Model: m}, nil
		}, cacheTTL, cacheTTL*2, sc.With2QBackend(cacheSize)),
	}, nil
}

func (m *manager) Get(ctx context.Context, id uuid.UUID) (Message, error) {
	return m.get(ctx, id)
}

func (m *manager) get(ctx context.Context, id uuid.UUID) (*message, error) {
	if id == uuid.Nil {
		return nil, ErrNotFound
	}

	// メモリキャッシュから取得。キャッシュに無い場合はキャッシュの replaceFn で自動取得し、キャッシュに追加
	return m.cache.Get(ctx, id)
}

func (m *manager) resolveAttachments(ctx context.Context, fileIDs []uuid.UUID, uid uuid.UUID) []*model.FileMeta {
	attachmentsResult := []*model.FileMeta{}
	for _, fid := range fileIDs {
		auth, err := m.R.IsFileAccessible(ctx, fid, uid)
		if err != nil {
			continue
		}
		if auth {
			attachment, err := m.R.GetFileMeta(ctx, fid)
			if err != nil {
				continue
			}
			attachmentsResult = append(attachmentsResult, attachment)
		}
	}
	return attachmentsResult
}

func (m *manager) buildQuotedMessage(ctx context.Context, mm *model.Message, includeAttachments bool, uid uuid.UUID) (*QuotedMessage, error) {
	attachmentsResult := []*model.FileMeta{}
	if includeAttachments {
		parseResult := messageParser.Parse(mm.Text)
		attachmentsResult = m.resolveAttachments(ctx, parseResult.Attachments, uid)
	}
	return &QuotedMessage{
		Message:     *mm,
		Attachments: attachmentsResult,
	}, nil
}

func (m *manager) buildDetailedMessage(ctx context.Context, mm *model.Message, includeAttachments bool, includeQuotes bool, uid uuid.UUID) (*DetailedMessage, error) {
	var attachmentsResult []*model.FileMeta
	var citationResult []*QuotedMessage
	if includeAttachments || includeQuotes {
		parseResult := messageParser.Parse(mm.Text)
		if includeAttachments {
			attachmentsResult = m.resolveAttachments(ctx, parseResult.Attachments, uid)
		}
		if includeQuotes {
			citationResult = []*QuotedMessage{}
			citations := parseResult.Citation
			for _, citation := range citations {
				quote, err := m.R.GetMessageByID(ctx, citation)
				if err != nil {
					continue
				}
				cid := quote.ChannelID
				auth, err := m.CM.IsChannelAccessibleToUser(ctx, uid, cid)
				if err != nil {
					continue
				}
				if auth {
					qm, err := m.buildQuotedMessage(ctx, quote, includeAttachments, uid)
					if err != nil {
						continue
					}
					citationResult = append(citationResult, qm)
				}
			}
		}
	}
	return &DetailedMessage{
		Message:     *mm,
		Attachments: attachmentsResult,
		Quotes:      citationResult,
	}, nil
}

func (m *manager) GetIn(ctx context.Context, ids []uuid.UUID) ([]Message, error) {
	messages, _, err := m.R.GetMessages(ctx, repository.MessagesQuery{IDIn: optional.From(ids)})
	if err != nil {
		return nil, err
	}
	ret := utils.Map(messages, func(mm *model.Message) Message {
		return &message{Model: mm}
	})
	return ret, nil
}

func (m *manager) GetTimeline(ctx context.Context, query TimelineQuery, requesterID uuid.UUID) (Timeline, error) {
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
	records := make([]*DetailedMessage, len(messages))
	attachments := []uuid.UUID{}
	citations := []uuid.UUID{}
	for _, mm := range messages {
		result := messageParser.Parse(mm.Text)
		if query.IncludeAttachments {
			attachments = append(attachments, result.Attachments...)
		}
		if query.IncludeQuotes {
			citations = append(citations, result.Citation...)
		}
	}
	attachments_auth := []uuid.UUID{}
	var fileMetas []*model.FileMeta
	var quotes []*model.Message
	if query.IncludeAttachments {
		for _, fid := range attachments {
			auth, err := m.R.IsFileAccessible(ctx, fid, requesterID)
			if err != nil {
				continue
			}
			if auth {
				attachments_auth = append(attachments_auth, fid)
			}
		}
		fileMetas, _, err = m.R.GetFileMetas(ctx, repository.FilesQuery{
			IDIn: optional.From(attachments_auth),
		})
		if err != nil {
			return nil, err
		}
	}
	if query.IncludeQuotes {
		quotes, _, err = m.R.GetMessages(ctx, repository.MessagesQuery{
			IDIn: optional.From(citations),
		})
		if err != nil {
			return nil, err
		}
	}
	for i, mm := range messages {
		mod, err := m.buildDetailedMessage(ctx, mm, query.IncludeAttachments, query.IncludeQuotes, requesterID)
		if err != nil {
			return nil, err
		}
		records[i] = mod
	}
	return &timeline{
		query:       query,
		records:     records,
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
	if m.CM.IsPublicChannel(ctx, channelID) && m.CM.PublicChannelTree(context.Background()).IsArchivedChannel(channelID) {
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
	if m.CM.IsPublicChannel(context.Background(), msg.GetChannelID()) && m.CM.PublicChannelTree(context.Background()).IsArchivedChannel(msg.GetChannelID()) {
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
	if m.CM.IsPublicChannel(context.Background(), msg.GetChannelID()) && m.CM.PublicChannelTree(context.Background()).IsArchivedChannel(msg.GetChannelID()) {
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
	if msg.GetPin() != nil {
		return nil, ErrAlreadyExists
	}

	// チャンネルがアーカイブされているかどうか確認
	if m.CM.IsPublicChannel(context.Background(), msg.GetChannelID()) && m.CM.PublicChannelTree(context.Background()).IsArchivedChannel(msg.GetChannelID()) {
		return nil, ErrChannelArchived
	}

	// チャンネルに上限数以上のメッセージがピン留めされていないか確認
	pins, err := m.R.GetPinnedMessageByChannelID(ctx, msg.GetChannelID())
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
	if msg.GetPin() == nil {
		return ErrNotFound
	}

	// チャンネルがアーカイブされているかどうか確認
	if m.CM.IsPublicChannel(context.Background(), msg.GetChannelID()) && m.CM.PublicChannelTree(context.Background()).IsArchivedChannel(msg.GetChannelID()) {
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
	msg, err := m.get(ctx, id)
	if err != nil {
		return nil, err
	}

	// チャンネルがアーカイブされているかどうか確認
	if m.CM.IsPublicChannel(context.Background(), msg.GetChannelID()) && m.CM.PublicChannelTree(context.Background()).IsArchivedChannel(msg.GetChannelID()) {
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
	if m.CM.IsPublicChannel(context.Background(), msg.GetChannelID()) && m.CM.PublicChannelTree(context.Background()).IsArchivedChannel(msg.GetChannelID()) {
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

		err := m.R.RecordChannelEvent(context.Background(), channelID, eventType, detail, datetime)
		if err != nil {
			m.L.Warn("failed to record channel event", zap.Error(err), zap.Stringer("channelID", channelID), zap.Stringer("type", eventType), zap.Any("detail", detail), zap.Time("datetime", datetime))
		}
	}()
}
