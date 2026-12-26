package message

import (
	"bytes"
	"context"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/gofrs/uuid"
	"github.com/motoki317/sc"
	"go.uber.org/zap"

	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/repository"
	"github.com/traPtitech/traQ/service/channel"
	messageParser "github.com/traPtitech/traQ/utils/message"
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

func (m *manager) Get(ctx context.Context, id uuid.UUID) (*model.Message, error) {
	msg, err := m.getCached(ctx, id)
	if err != nil {
		return nil, err
	}
	return cloneMessage(msg), nil
}

// キャッシュや作成イベントと共有するメッセージは、取得済みの Stamps と Pin も含めてコピーする。
func cloneMessage(msg *model.Message) *model.Message {
	result := *msg
	result.Stamps = slices.Clone(msg.Stamps)
	if msg.Pin != nil {
		pin := *msg.Pin
		result.Pin = &pin
	}
	return &result
}

// getCached の戻り値はキャッシュが共有しているため、読み取り専用とする。
func (m *manager) getCached(ctx context.Context, id uuid.UUID) (*model.Message, error) {
	if id == uuid.Nil {
		return nil, ErrNotFound
	}

	// メモリキャッシュから取得。キャッシュに無い場合はキャッシュの replaceFn で自動取得し、キャッシュに追加
	return m.cache.Get(ctx, id)
}

func (m *manager) GetIn(ctx context.Context, ids []uuid.UUID) ([]*model.Message, error) {
	messages, _, err := m.R.GetMessages(ctx, repository.MessagesQuery{IDIn: optional.From(ids)})
	if err != nil {
		return nil, err
	}
	return messages, nil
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

// ResolveDetails は閲覧できる引用を1階層だけ展開し、本文と引用の添付をまとめて取得する。
func (m *manager) ResolveDetails(ctx context.Context, requesterID uuid.UUID, messages []*model.Message, opts DetailOptions) ([]*DetailedMessage, error) {
	details := make([]*DetailedMessage, len(messages))
	for i, msg := range messages {
		details[i] = &DetailedMessage{Message: msg}
	}
	if !opts.IncludeAttachments && !opts.IncludeQuotes {
		return details, nil
	}

	// 同じ参照が複数回現れても取得は一度にまとめ、返却時には本文中の順序を保つ。
	parsed := make([]*messageParser.ParseResult, len(messages))
	var quoteIDs, fileIDs []uuid.UUID
	for i, msg := range messages {
		p := messageParser.Parse(msg.Text)
		parsed[i] = p
		if opts.IncludeQuotes {
			quoteIDs = append(quoteIDs, p.Citation...)
		}
		if opts.IncludeAttachments {
			fileIDs = append(fileIDs, p.Attachments...)
		}
	}

	quotes, err := m.accessibleQuotes(ctx, requesterID, quoteIDs)
	if err != nil {
		return nil, err
	}
	quoteFiles := make(map[uuid.UUID][]uuid.UUID)
	if opts.IncludeAttachments {
		for id, quote := range quotes {
			ids := messageParser.Parse(quote.Message.Text).Attachments
			quoteFiles[id] = ids
			fileIDs = append(fileIDs, ids...)
		}
	}
	files, err := m.accessibleFiles(ctx, requesterID, fileIDs)
	if err != nil {
		return nil, err
	}
	for id, ids := range quoteFiles {
		quotes[id].Attachments = resolveReferences(ids, files)
	}
	for i, detail := range details {
		detail.Attachments = resolveReferences(parsed[i].Attachments, files)
		detail.Quotes = resolveReferences(parsed[i].Citation, quotes)
	}
	return details, nil
}

func resolveReferences[T any](ids []uuid.UUID, byID map[uuid.UUID]*T) []*T {
	var result []*T
	for _, id := range ids {
		if item := byID[id]; item != nil {
			result = append(result, item)
		}
	}
	return result
}

func uniqueIDs(ids []uuid.UUID) []uuid.UUID {
	slices.SortFunc(ids, func(a, b uuid.UUID) int { return bytes.Compare(a[:], b[:]) })
	return slices.Compact(ids)
}

func (m *manager) accessibleQuotes(ctx context.Context, requesterID uuid.UUID, ids []uuid.UUID) (map[uuid.UUID]*QuotedMessage, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	messages, _, err := m.R.GetMessages(ctx, repository.MessagesQuery{
		IDIn:           optional.From(uniqueIDs(ids)),
		DisablePreload: true,
	})
	if err != nil {
		return nil, err
	}
	quotes := make(map[uuid.UUID]*QuotedMessage)
	for _, msg := range messages {
		if ok, err := m.CM.IsChannelAccessibleToUser(ctx, requesterID, msg.ChannelID); err == nil && ok {
			quotes[msg.ID] = &QuotedMessage{Message: msg}
		}
	}
	return quotes, nil
}

func (m *manager) accessibleFiles(ctx context.Context, requesterID uuid.UUID, ids []uuid.UUID) (map[uuid.UUID]*model.FileMeta, error) {
	var allowed []uuid.UUID
	for _, id := range uniqueIDs(ids) {
		if ok, err := m.R.IsFileAccessible(ctx, id, requesterID); err == nil && ok {
			allowed = append(allowed, id)
		}
	}
	if len(allowed) == 0 {
		return nil, nil
	}
	metas, _, err := m.R.GetFileMetas(ctx, repository.FilesQuery{
		IDIn: optional.From(allowed),
		Type: model.FileTypeUserFile,
	})
	if err != nil {
		return nil, err
	}
	files := make(map[uuid.UUID]*model.FileMeta, len(metas))
	for _, meta := range metas {
		files[meta.ID] = meta
	}
	return files, nil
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
	if m.CM.IsPublicChannel(ctx, channelID) && m.CM.PublicChannelTree(context.Background()).IsArchivedChannel(channelID) {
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
	return cloneMessage(msg), nil
}

func (m *manager) Edit(ctx context.Context, id uuid.UUID, content string) error {
	// メッセージ取得
	msg, err := m.getCached(ctx, id)
	if err != nil {
		return err
	}

	// チャンネルがアーカイブされているかどうか確認
	if m.CM.IsPublicChannel(context.Background(), msg.ChannelID) && m.CM.PublicChannelTree(context.Background()).IsArchivedChannel(msg.ChannelID) {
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
	msg, err := m.getCached(ctx, id)
	if err != nil {
		return err
	}

	// チャンネルがアーカイブされているかどうか確認
	if m.CM.IsPublicChannel(context.Background(), msg.ChannelID) && m.CM.PublicChannelTree(context.Background()).IsArchivedChannel(msg.ChannelID) {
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
	msg, err := m.getCached(ctx, id)
	if err != nil {
		return nil, err
	}

	// すでにピンされているか
	if msg.Pin != nil {
		return nil, ErrAlreadyExists
	}

	// チャンネルがアーカイブされているかどうか確認
	if m.CM.IsPublicChannel(context.Background(), msg.ChannelID) && m.CM.PublicChannelTree(context.Background()).IsArchivedChannel(msg.ChannelID) {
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
	msg, err := m.getCached(ctx, id)
	if err != nil {
		return err
	}

	// ピンがあるかどうか
	if msg.Pin == nil {
		return ErrNotFound
	}

	// チャンネルがアーカイブされているかどうか確認
	if m.CM.IsPublicChannel(context.Background(), msg.ChannelID) && m.CM.PublicChannelTree(context.Background()).IsArchivedChannel(msg.ChannelID) {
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
	msg, err := m.getCached(ctx, id)
	if err != nil {
		return nil, err
	}

	// チャンネルがアーカイブされているかどうか確認
	if m.CM.IsPublicChannel(context.Background(), msg.ChannelID) && m.CM.PublicChannelTree(context.Background()).IsArchivedChannel(msg.ChannelID) {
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
	msg, err := m.getCached(ctx, id)
	if err != nil {
		return err
	}

	// チャンネルがアーカイブされているかどうか確認
	if m.CM.IsPublicChannel(context.Background(), msg.ChannelID) && m.CM.PublicChannelTree(context.Background()).IsArchivedChannel(msg.ChannelID) {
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
