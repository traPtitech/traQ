package channel

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	vd "github.com/go-ozzo/ozzo-validation/v4"
	"github.com/gofrs/uuid"
	"github.com/leandro-lugaresi/hub"
	"go.uber.org/zap"

	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/repository"
	"github.com/traPtitech/traQ/utils/optional"
	"github.com/traPtitech/traQ/utils/random"
	"github.com/traPtitech/traQ/utils/set"
	"github.com/traPtitech/traQ/utils/validator"
)

var (
	dmChannelRootUUID  = uuid.Must(uuid.FromString(model.DirectMessageChannelRootID))
	pubChannelRootUUID = uuid.Nil
)

type MessageCache interface {
	Forget(uuid.UUID)
}

type managerImpl struct {
	tx    repository.TransactionManager
	hub   *hub.Hub
	cache MessageCache
	R     repository.Repository
	L     *zap.Logger
	T     *treeImpl
	P     sync.WaitGroup

	MaxChannelDepth int
}

func InitChannelManager(repo repository.Repository, logger *zap.Logger, tx repository.TransactionManager, h *hub.Hub, cache MessageCache) (Manager, error) {
	channels, err := repo.GetPublicChannels(context.Background())
	if err != nil {
		return nil, fmt.Errorf("failed to init channel.Manager: %w", err)
	}

	m := &managerImpl{
		tx: tx, hub: h, cache: cache,
		R:               repo,
		L:               logger.Named("channel_manager"),
		MaxChannelDepth: 5,
	}
	m.T, err = makeChannelTree(channels)
	if err != nil {
		return nil, fmt.Errorf("failed to init channel.Manager: %w", err)
	}

	return m, nil
}

func (m *managerImpl) GetChannel(ctx context.Context, id uuid.UUID) (*model.Channel, error) {
	ch, err := m.T.GetModel(id)
	if err == nil {
		return ch, nil
	}

	ch, err = m.R.GetChannel(ctx, id)
	if err != nil {
		if err == repository.ErrNotFound {
			return nil, ErrChannelNotFound
		}
		return nil, fmt.Errorf("failed to GetChannel: %w", err)
	}
	ch.ChildrenID = make([]uuid.UUID, 0)
	return ch, nil
}

func (m *managerImpl) GetChannelStats(ctx context.Context, channelID uuid.UUID, excludeDeletedMessages bool) (*Stats, error) {
	stats, err := m.R.GetChannelStats(ctx, channelID, excludeDeletedMessages)
	if errors.Is(err, repository.ErrNotFound) {
		return nil, ErrChannelNotFound
	}
	if err != nil {
		return nil, err
	}
	return &Stats{
		TotalMessageCount: stats.TotalMessageCount,
		Stamps:            stats.Stamps,
		Users:             stats.Users,
		DateTime:          stats.DateTime,
	}, nil
}

func (m *managerImpl) GetChannelEvents(ctx context.Context, channelID uuid.UUID, query EventsQuery) ([]*model.ChannelEvent, bool, error) {
	// Repository ではチャンネル未指定だと全チャンネルの履歴を取得する。
	if channelID == uuid.Nil {
		return nil, false, ErrInvalidChannel
	}
	return m.R.GetChannelEvents(ctx, repository.ChannelEventsQuery{
		Channel:   channelID,
		Since:     query.Since,
		Until:     query.Until,
		Inclusive: query.Inclusive,
		Limit:     query.Limit,
		Offset:    query.Offset,
		Asc:       query.Asc,
	})
}

func (m *managerImpl) GetChannelPathFromID(_ context.Context, id uuid.UUID) string {
	return m.T.getChannelPath(id)
}

func (m *managerImpl) GetChannelFromPath(ctx context.Context, path string) (*model.Channel, error) {
	id := m.T.getChannelIDFromPath(path)
	if id == uuid.Nil {
		return nil, ErrInvalidChannelPath
	}
	return m.GetChannel(ctx, id)
}

func (m *managerImpl) CreatePublicChannel(ctx context.Context, name string, parent, creatorID uuid.UUID) (*model.Channel, error) {
	m.T.Lock()
	defer m.T.Unlock()

	// チャンネル名の制約を確認
	if !validator.ChannelRegex.MatchString(name) {
		return nil, ErrInvalidChannelName
	}

	// 既にある子チャンネル名と重複する名付けはできない
	if m.T.isChildPresent(name, parent) {
		return nil, ErrChannelNameConflicts
	}

	if parent != pubChannelRootUUID {
		// 親チャンネルの存在を確認
		if !m.T.isChannelPresent(parent) {
			return nil, ErrInvalidParentChannel
		}
		// 親チャンネルがアーカイブされているかどうか確認
		if m.T.isArchivedChannel(parent) {
			return nil, ErrChannelArchived
		}
		// 深さを検証
		if len(m.T.getAscendantIDs(parent))+2 > m.MaxChannelDepth {
			return nil, ErrTooDeepChannel
		}
	}

	// チャンネル作成
	ch, err := m.R.CreateChannel(ctx, model.Channel{
		Name:      name,
		ParentID:  parent,
		CreatorID: creatorID,
		UpdaterID: creatorID,
		IsForced:  false,
		IsVisible: true,
	}, nil, model.ChannelTypePublic)
	if err != nil {
		if errors.Is(err, repository.ErrAlreadyExists) {
			return nil, ErrChannelNameConflicts
		}
		return nil, fmt.Errorf("failed to CreateChannel: %w", err)
	}
	m.T.add(ch)
	if parent != pubChannelRootUUID {
		// ロギング
		m.recordChannelEvent(ch.ParentID, model.ChannelEventChildCreated, model.ChannelEventDetail{
			"userId":    ch.CreatorID,
			"channelId": ch.ID,
		}, ch.CreatedAt)
	}
	m.L.Info(fmt.Sprintf("channel #%s was created", m.T.getChannelPath(ch.ID)), zap.Stringer("cid", ch.ID))
	return ch, nil
}

func (m *managerImpl) UpdateChannel(ctx context.Context, id uuid.UUID, args UpdateChannelArgs) error {
	ch, err := m.GetChannel(ctx, id)
	if err != nil {
		return ErrChannelNotFound
	}

	if ch.Type != model.ChannelTypePublic && ch.Type != model.ChannelTypeDM {
		return ErrInvalidChannelType
	}

	// トピックが同じだった場合、トピックの引数自体を無効化
	if ch.Topic == args.Topic.V {
		args.Topic = optional.New("", false)
	}

	m.T.Lock()
	defer m.T.Unlock()

	eventRecords := map[model.ChannelEventType]model.ChannelEventDetail{}
	if args.Topic.Valid {
		if ch.IsArchived() {
			return ErrChannelArchived
		}
		eventRecords[model.ChannelEventTopicChanged] = model.ChannelEventDetail{
			"userId": args.UpdaterID,
			"before": ch.Topic,
			"after":  args.Topic.V,
		}
	}
	if args.Visibility.Valid && ch.IsVisible != args.Visibility.V {
		eventRecords[model.ChannelEventVisibilityChanged] = model.ChannelEventDetail{
			"userId":     args.UpdaterID,
			"visibility": args.Visibility.V,
		}
	}
	if args.ForcedNotification.Valid && ch.IsForced != args.ForcedNotification.V {
		eventRecords[model.ChannelEventForcedNotificationChanged] = model.ChannelEventDetail{
			"userId": args.UpdaterID,
			"force":  args.ForcedNotification.V,
		}
	}
	if args.Name.Valid || args.Parent.Valid {
		// チャンネル名重複を確認
		{
			var (
				n string
				p uuid.UUID
			)

			if args.Name.Valid {
				n = args.Name.V
			} else {
				n = ch.Name
			}
			if args.Parent.Valid {
				p = args.Parent.V
			} else {
				p = ch.ParentID
			}

			if m.T.isChildPresent(n, p) {
				return ErrChannelNameConflicts
			}
		}

		if args.Name.Valid {
			// チャンネル名検証
			if !validator.ChannelRegex.MatchString(args.Name.V) {
				return ErrInvalidChannelName
			}
			eventRecords[model.ChannelEventNameChanged] = model.ChannelEventDetail{
				"userId": args.UpdaterID,
				"before": ch.Name,
				"after":  args.Name.V,
			}
		}
		if args.Parent.Valid {
			if args.Parent.V != pubChannelRootUUID {
				// 親チャンネル検証
				if !m.T.isChannelPresent(args.Parent.V) {
					return ErrInvalidParentChannel
				}

				// archiveされていないチャンネルを、アーカイブされているチャンネルの傘下に移動はできない
				if !ch.IsArchived() && m.T.isArchivedChannel(args.Parent.V) {
					return ErrInvalidParentChannel
				}

				// 深さを検証
				ascs := append(m.T.getAscendantIDs(args.Parent.V), args.Parent.V)
				for _, id := range ascs {
					if id == ch.ID {
						return ErrTooDeepChannel // ループ検出
					}
				}
				// 親チャンネル + 自分を含めた子チャンネルの深さ
				if len(ascs)+m.T.getChannelDepth(ch.ID) > m.MaxChannelDepth {
					return ErrTooDeepChannel
				}
			}
			eventRecords[model.ChannelEventParentChanged] = model.ChannelEventDetail{
				"userId": args.UpdaterID,
				"before": ch.ParentID,
				"after":  args.Parent.V,
			}
		}
	}

	ch, err = m.R.UpdateChannel(ctx, id, repository.UpdateChannelArgs{
		UpdaterID:          args.UpdaterID,
		Name:               args.Name,
		Topic:              args.Topic,
		Visibility:         args.Visibility,
		ForcedNotification: args.ForcedNotification,
		Parent:             args.Parent,
	})
	if err != nil {
		if errors.Is(err, repository.ErrAlreadyExists) {
			return ErrChannelNameConflicts
		}
		return fmt.Errorf("failed to UpdateChannel: %w", err)
	}

	if args.Name.Valid || args.Parent.Valid {
		m.T.move(id, args.Parent, args.Name)
	}
	m.T.updateSingle(id, ch)

	updated := time.Now()
	for eventType, detail := range eventRecords {
		m.recordChannelEvent(id, eventType, detail, updated)
	}
	return nil
}

func (m *managerImpl) UpdateThread(ctx context.Context, id uuid.UUID, args UpdateThreadArgs) error {
	if args.Name.Valid {
		if err := vd.Validate(args.Name.V, validator.ThreadNameRuleRequired...); err != nil {
			return ErrInvalidChannelName
		}
	}

	m.T.Lock()
	defer m.T.Unlock()

	ch, err := m.R.GetChannel(ctx, id)
	if err != nil {
		if errors.Is(err, repository.ErrNotFound) {
			return ErrChannelNotFound
		}
		return fmt.Errorf("failed to GetChannel: %w", err)
	}

	if ch.Type != model.ChannelTypeThread {
		return ErrInvalidChannelType
	}

	if !m.T.isChannelPresent(ch.ParentID) {
		return ErrInvalidParentChannel
	}

	// 親チャンネルがアーカイブされている場合、スレッドは変更できない
	if m.T.isArchivedChannel(ch.ParentID) {
		return ErrInvalidParentChannel
	}

	var visibility optional.Of[bool]
	if args.Archived.Valid {
		visibility = optional.From(!args.Archived.V)
	}

	eventRecords := map[model.ChannelEventType]model.ChannelEventDetail{}
	if visibility.Valid && ch.IsVisible != visibility.V {
		eventRecords[model.ChannelEventVisibilityChanged] = model.ChannelEventDetail{
			"userId":     args.UpdaterID,
			"visibility": visibility.V,
		}
	}

	if args.Name.Valid {
		eventRecords[model.ChannelEventNameChanged] = model.ChannelEventDetail{
			"userId": args.UpdaterID,
			"before": ch.Name,
			"after":  args.Name.V,
		}
	}

	updatedThread, err := m.R.UpdateThread(ctx, id, repository.UpdateThreadArgs{
		UpdaterID:  args.UpdaterID,
		Name:       args.Name,
		Visibility: visibility,
	})
	if err != nil {
		if errors.Is(err, repository.ErrAlreadyExists) {
			return ErrChannelNameConflicts
		}
		return fmt.Errorf("failed to UpdateThread: %w", err)
	}

	if updatedThread.IsVisible != ch.IsVisible {
		m.T.updateThreadVisibility(ch.ParentID, updatedThread.IsVisible)
	}

	updated := time.Now()
	for eventType, detail := range eventRecords {
		m.recordChannelEvent(id, eventType, detail, updated)
	}
	return nil
}

func (m *managerImpl) ArchiveChannel(ctx context.Context, id uuid.UUID, updaterID uuid.UUID) error {
	ch, err := m.GetChannel(ctx, id)
	if err != nil {
		return ErrChannelNotFound
	}

	if ch.IsDMChannel() {
		return ErrInvalidChannel // DMチャンネルはアーカイブ不可
	}
	if ch.IsThread() {
		return ErrInvalidChannel // スレッドはアーカイブ不可
	}

	m.T.Lock()
	defer m.T.Unlock()

	targets := append([]uuid.UUID{id}, m.T.getDescendantIDs(id)...)

	chs, err := m.R.ArchiveChannels(ctx, targets)
	if err != nil {
		return fmt.Errorf("failed to ArchiveChannels: %w", err)
	}

	m.T.archiveChannels(chs)

	updated := time.Now()
	for _, ch := range chs {
		m.recordChannelEvent(ch.ID, model.ChannelEventVisibilityChanged, model.ChannelEventDetail{
			"userId":     updaterID,
			"visibility": ch.IsVisible,
		}, updated)
	}
	return nil
}

func (m *managerImpl) UnarchiveChannel(ctx context.Context, id uuid.UUID, updaterID uuid.UUID) error {
	ch, err := m.GetChannel(ctx, id)
	if err != nil {
		return ErrChannelNotFound
	}
	if !ch.IsArchived() {
		return nil // アーカイブされていない
	}
	if ch.IsThread() {
		return ErrInvalidChannel
	}

	m.T.Lock()
	defer m.T.Unlock()

	if m.T.isArchivedChannel(ch.ParentID) {
		return ErrInvalidParentChannel // 親チャンネルがアーカイブされている
	}

	ch, err = m.R.UpdateChannel(ctx, id, repository.UpdateChannelArgs{Visibility: optional.From(true)})
	if err != nil {
		return fmt.Errorf("failed to UpdateChannel: %w", err)
	}

	m.T.updateSingle(id, ch)

	m.recordChannelEvent(ch.ID, model.ChannelEventVisibilityChanged, model.ChannelEventDetail{
		"userId":     updaterID,
		"visibility": ch.IsVisible,
	}, ch.UpdatedAt)
	return nil
}

func (m *managerImpl) PublicChannelTree(_ context.Context) Tree {
	return m.T
}

func (m *managerImpl) GetChannelSubscribers(ctx context.Context, channelID uuid.UUID) ([]uuid.UUID, error) {
	ch, err := m.GetChannel(ctx, channelID)
	if err != nil {
		return nil, err
	}
	if !ch.IsPublic() && !ch.IsThread() {
		return nil, ErrInvalidChannel
	}
	if ch.IsForced {
		return nil, ErrForcedNotification
	}
	if ch.IsThread() {
		users, err := m.R.GetThreadSubscribers(ctx, channelID)
		if err != nil {
			return nil, fmt.Errorf("failed to GetThreadSubscribers: %w", err)
		}
		return users, nil
	}

	subscriptions, err := m.R.GetChannelSubscriptions(ctx, repository.ChannelSubscriptionQuery{}.
		SetChannel(channelID).SetLevel(model.ChannelSubscribeLevelMarkAndNotify))
	if err != nil {
		return nil, fmt.Errorf("failed to GetChannelSubscriptions: %w", err)
	}

	users := make([]uuid.UUID, 0, len(subscriptions))
	for _, subscription := range subscriptions {
		users = append(users, subscription.UserID)
	}
	return users, nil
}

func (m *managerImpl) SetChannelSubscribers(ctx context.Context, channelID uuid.UUID, on []uuid.UUID, updaterID uuid.UUID) error {
	subscriptions := make(map[uuid.UUID]model.ChannelSubscribeLevel, len(on))
	for _, id := range on {
		subscriptions[id] = model.ChannelSubscribeLevelMarkAndNotify
	}
	return m.changeChannelSubscribers(ctx, channelID, subscriptions, true, updaterID)
}

func (m *managerImpl) EditChannelSubscribers(ctx context.Context, channelID uuid.UUID, on, off []uuid.UUID, updaterID uuid.UUID) error {
	subscriptions := make(map[uuid.UUID]model.ChannelSubscribeLevel, len(on)+len(off))
	for _, id := range off {
		subscriptions[id] = model.ChannelSubscribeLevelNone
	}
	for _, id := range on {
		subscriptions[id] = model.ChannelSubscribeLevelMarkAndNotify
	}
	for _, id := range off {
		if subscriptions[id] == model.ChannelSubscribeLevelMarkAndNotify {
			delete(subscriptions, id) // onとoffの両方にあるユーザーは変更しない。
		}
	}
	return m.changeChannelSubscribers(ctx, channelID, subscriptions, false, updaterID)
}

func (m *managerImpl) changeChannelSubscribers(ctx context.Context, channelID uuid.UUID, subscriptions map[uuid.UUID]model.ChannelSubscribeLevel, replace bool, updaterID uuid.UUID) error {
	ch, err := m.GetChannel(ctx, channelID)
	if err != nil {
		return err
	}
	if !ch.IsPublic() && !ch.IsThread() {
		return ErrInvalidChannel
	}
	if ch.IsForced {
		return ErrForcedNotification
	}

	args := repository.ChangeChannelSubscriptionArgs{Subscription: subscriptions, KeepOffLevel: true, Replace: replace}
	var on, off []uuid.UUID
	if ch.IsThread() {
		on, off, err = m.R.ChangeThreadSubscription(ctx, channelID, args)
	} else {
		on, off, err = m.R.ChangeChannelSubscription(ctx, channelID, args)
	}
	if err != nil {
		return fmt.Errorf("failed to change channel subscribers: %w", err)
	}

	if len(on) > 0 || len(off) > 0 {
		m.recordChannelEvent(channelID, model.ChannelEventSubscribersChanged, model.ChannelEventDetail{
			"userId": updaterID, "on": on, "off": off,
		}, time.Now())
	}
	return nil
}

func (m *managerImpl) ChangeChannelSubscriptions(ctx context.Context, channelID uuid.UUID, subscriptions map[uuid.UUID]model.ChannelSubscribeLevel, keepOffLevel bool, updaterID uuid.UUID) error {
	if !m.IsPublicChannel(ctx, channelID) {
		return ErrInvalidChannel
	}
	if m.PublicChannelTree(ctx).IsForceChannel(channelID) {
		return ErrForcedNotification
	}

	on, off, err := m.R.ChangeChannelSubscription(ctx, channelID, repository.ChangeChannelSubscriptionArgs{
		Subscription: subscriptions,
		KeepOffLevel: keepOffLevel,
	})
	if err != nil {
		return fmt.Errorf("failed to ChangeChannelSubscription: %w", err)
	}
	if len(on) > 0 || len(off) > 0 {
		m.recordChannelEvent(channelID, model.ChannelEventSubscribersChanged, model.ChannelEventDetail{
			"userId": updaterID,
			"on":     on,
			"off":    off,
		}, time.Now())
	}
	return nil
}

func (m *managerImpl) GetDMChannel(ctx context.Context, user1, user2 uuid.UUID) (*model.Channel, error) {
	if user1 == uuid.Nil || user2 == uuid.Nil {
		return nil, ErrChannelNotFound
	}

	ch, err := m.R.GetDirectMessageChannel(ctx, user1, user2)
	if err == nil {
		return ch, nil
	} else if err != repository.ErrNotFound {
		return nil, fmt.Errorf("failed to GetDirectMessageChannel: %w", err)
	}

	// 存在しなかったので作成
	ch, err = m.R.CreateChannel(ctx, model.Channel{
		Name:      "dm_" + random.AlphaNumeric(17),
		IsVisible: true,
	},
		set.UUIDSetFromArray([]uuid.UUID{user1, user2}),
		model.ChannelTypeDM)
	if err != nil {
		return nil, fmt.Errorf("failed to CreateChannel: %w", err)
	}
	ch.ChildrenID = make([]uuid.UUID, 0)
	return ch, nil
}

func (m *managerImpl) GetDMChannelMembers(ctx context.Context, id uuid.UUID) ([]uuid.UUID, error) {
	members, err := m.R.GetPrivateChannelMemberIDs(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("failed to GetDMCHannelMembers: %w", err)
	}
	return members, nil
}

func (m *managerImpl) GetDMChannelMapping(ctx context.Context, userID uuid.UUID) (map[uuid.UUID]uuid.UUID, error) {
	mappings, err := m.R.GetDirectMessageChannelMapping(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("failed to GetDMChannelMapping: %w", err)
	}

	result := map[uuid.UUID]uuid.UUID{}
	for _, ch := range mappings {
		if ch.User1 != userID {
			result[ch.ChannelID] = ch.User1
		} else {
			result[ch.ChannelID] = ch.User2
		}
	}
	return result, nil
}

func (m *managerImpl) CreateThreadChannel(ctx context.Context, name string, parentMessageID, creatorID uuid.UUID) (*model.Thread, error) {
	if err := vd.Validate(name, validator.ThreadNameRuleRequired...); err != nil {
		return nil, ErrInvalidChannelName
	}
	parentMessage, err := m.R.GetMessageByID(ctx, parentMessageID)
	if err != nil {
		if errors.Is(err, repository.ErrNotFound) {
			return nil, ErrParentMessageNotFound
		}
		return nil, fmt.Errorf("failed to GetMessageByID: %w", err)
	}
	parentChannelID := parentMessage.ChannelID

	// ルートチャンネルの下にスレッドは作れない
	if parentChannelID == pubChannelRootUUID {
		return nil, ErrInvalidParentChannel
	}

	m.T.Lock()
	defer m.T.Unlock()

	// 親チャンネルが存在しなければスレッド作成できない
	parentChannel, err := m.R.GetChannel(ctx, parentChannelID)
	if err != nil {
		if errors.Is(err, repository.ErrNotFound) {
			return nil, ErrChannelNotFound
		}
		return nil, fmt.Errorf("failed to GetChannel: %w", err)
	}
	// 親チャンネルがスレッドならスレッド作成できない
	if parentChannel.IsThread() {
		return nil, ErrChannelThreadParent
	}
	if !parentChannel.IsPublic() {
		return nil, ErrInvalidParentChannel
	}
	// 親チャンネルがアーカイブされているならスレッド作成できない
	if parentChannel.IsArchived() {
		return nil, ErrChannelArchived
	}

	// 既にある子チャンネル名と重複する名付けはできない
	ok, err := m.R.IsChildPresent(ctx, name, parentChannelID)
	if err != nil {
		return nil, fmt.Errorf("failed to IsChildPresent: %w", err)
	}
	if ok {
		return nil, ErrChannelNameConflicts
	}

	// チャンネル作成
	th, err := m.R.CreateThread(ctx, model.Channel{
		Name:      name,
		ParentID:  parentChannelID,
		CreatorID: creatorID,
		UpdaterID: creatorID,
		IsForced:  false,
		IsVisible: true,
	}, model.Thread{
		MessageID: parentMessageID,
	})
	if err != nil {
		if errors.Is(err, repository.ErrAlreadyExists) {
			return nil, ErrThreadConflicts
		}
		return nil, fmt.Errorf("failed to CreateThread: %w", err)
	}
	th.Message = parentMessage
	ch := th.Channel
	m.T.addThread(ch.ParentID)

	// ロギング
	m.recordChannelEvent(ch.ParentID, model.ChannelEventChildCreated, model.ChannelEventDetail{
		"userId":    ch.CreatorID,
		"channelId": ch.ID,
	}, ch.CreatedAt)
	m.L.Info("thread was created",
		zap.Stringer("cid", ch.ID),
		zap.String("name", ch.Name),
		zap.Stringer("parent_channel_id", parentChannelID),
		zap.Stringer("parent_message_id", parentMessageID),
	)

	return th, nil
}

func (m *managerImpl) GetThreadParentMessageID(ctx context.Context, threadID uuid.UUID) (uuid.UUID, error) {
	thread, err := m.R.GetThread(ctx, threadID)
	if errors.Is(err, repository.ErrNotFound) {
		return uuid.Nil, ErrParentMessageNotFound
	}
	if err != nil {
		return uuid.Nil, err
	}
	return thread.MessageID, nil
}

func (m *managerImpl) GetThreadChannels(ctx context.Context, parentID uuid.UUID, query ThreadQuery) ([]*model.Thread, error) {
	var sort repository.ThreadChannelSort
	switch query.Sort {
	case ThreadSortCreatedAtAsc:
		sort = repository.ThreadChannelSortCreatedAtAsc
	case ThreadSortCreatedAtDesc:
		sort = repository.ThreadChannelSortCreatedAtDesc
	}
	return m.R.GetThreadChannels(ctx, repository.GetThreadChannelQuery{
		ChannelID: parentID,
		Archived:  query.IncludeArchived,
		Limit:     query.Limit,
		Offset:    query.Offset,
		Sort:      sort,
	})
}

func (m *managerImpl) IsChannelAccessibleToUser(ctx context.Context, userID, channelID uuid.UUID) (bool, error) {
	if m.T.IsChannelPresent(channelID) {
		return true, nil // 公開チャンネルは全員アクセス可能
	}

	// DMチャンネルかどうかを判定し、DMチャンネルならそのDMチャンネルにアクセス可能なユーザーか判定する
	channel, err := m.GetChannel(ctx, channelID)
	if err != nil {
		if errors.Is(err, ErrChannelNotFound) {
			return false, nil
		}

		return false, fmt.Errorf("failed to IsChannelAccessibleToUser: %w", err)
	}

	if channel.IsDMChannel() {
		members, err := m.R.GetPrivateChannelMemberIDs(ctx, channelID)
		if err != nil {
			return false, fmt.Errorf("failed to IsChannelAccessibleToUser: %w", err)
		}
		for _, id := range members {
			if id == userID {
				return true, nil
			}
		}
	}

	//スレッドチャンネルは全員アクセス可能
	return channel.IsThread(), nil
}

func (m *managerImpl) IsArchivedChannel(ctx context.Context, id uuid.UUID) (bool, error) {
	ch, err := m.GetChannel(ctx, id)
	if err != nil {
		return false, err
	}
	return ch.IsArchived(), nil
}

func (m *managerImpl) IsPublicChannel(_ context.Context, id uuid.UUID) bool {
	return m.T.IsChannelPresent(id)
}

func (m *managerImpl) IsThreadChannel(ctx context.Context, id uuid.UUID) (bool, error) {
	ch, err := m.GetChannel(ctx, id)
	if err != nil {
		return false, err
	}
	return ch.IsThread(), nil
}

func (m *managerImpl) Wait() {
	m.P.Wait()
}

func (m *managerImpl) recordChannelEvent(channelID uuid.UUID, eventType model.ChannelEventType, detail model.ChannelEventDetail, datetime time.Time) {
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
