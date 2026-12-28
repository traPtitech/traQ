package channel

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/gofrs/uuid"
	"github.com/leandro-lugaresi/hub"
	"go.uber.org/zap"

	"github.com/traPtitech/traQ/event"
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
	writer sync.Mutex
	tx     repository.TransactionManager
	hub    *hub.Hub
	cache  MessageCache
	R      repository.Repository
	L      *zap.Logger
	T      *treeImpl
	P      sync.WaitGroup

	MaxChannelDepth int
}

func InitChannelManager(repo repository.Repository, logger *zap.Logger, tx repository.TransactionManager, h *hub.Hub, cache MessageCache) (Manager, error) {
	channels, err := repo.GetPublicChannels(context.Background())
	if err != nil {
		return nil, fmt.Errorf("failed to init channel.Manager: %w", err)
	}

	m := &managerImpl{
		tx:              tx,
		hub:             h,
		cache:           cache,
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
	return m.T.GetChannelPath(id)
}

func (m *managerImpl) GetChannelFromPath(ctx context.Context, path string) (*model.Channel, error) {
	id := m.T.GetChannelIDFromPath(path)
	if id == uuid.Nil {
		return nil, ErrInvalidChannelPath
	}
	return m.GetChannel(ctx, id)
}

func (m *managerImpl) CreatePublicChannel(ctx context.Context, name string, parent, creatorID uuid.UUID) (*model.Channel, error) {
	var result *model.Channel
	txErr := m.writeTree(ctx, func(ctx context.Context, tree *treeUpdate) error {
		// チャンネル名の制約を確認
		if !validator.ChannelRegex.MatchString(name) {
			return ErrInvalidChannelName
		}

		// 既にある子チャンネル名と重複する名付けはできない
		if tree.IsChildPresent(name, parent) {
			return ErrChannelNameConflicts
		}

		if parent != pubChannelRootUUID {
			// 親チャンネルの存在を確認
			if !tree.IsChannelPresent(parent) {
				return ErrInvalidParentChannel
			}
			// 親チャンネルがアーカイブされているかどうか確認
			if tree.IsArchivedChannel(parent) {
				return ErrChannelArchived
			}
			// 深さを検証
			if len(tree.GetAscendantIDs(parent))+2 > m.MaxChannelDepth {
				return ErrTooDeepChannel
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
				return ErrChannelNameConflicts
			}
			return fmt.Errorf("failed to CreateChannel: %w", err)
		}
		tree.apply = func() { tree.add(ch) }
		created := *ch
		result = ch

		m.tx.AfterCommit(ctx, func() {
			ch := &created
			m.publishCreated(ch)
			if parent != pubChannelRootUUID {
				// ロギング
				m.recordChannelEvent(ch.ParentID, model.ChannelEventChildCreated, model.ChannelEventDetail{
					"userId":    ch.CreatorID,
					"channelId": ch.ID,
				}, ch.CreatedAt)
			}
			m.L.Info(fmt.Sprintf("channel #%s was created", m.T.GetChannelPath(ch.ID)), zap.Stringer("cid", ch.ID))
		})
		return nil
	})
	if txErr != nil {
		return nil, txErr
	}
	return result, nil
}

func (m *managerImpl) UpdateChannel(ctx context.Context, id uuid.UUID, args UpdateChannelArgs) error {
	return m.writeTree(ctx, func(ctx context.Context, tree *treeUpdate) error {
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

				if tree.IsChildPresent(n, p) {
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
					if !tree.IsChannelPresent(args.Parent.V) {
						return ErrInvalidParentChannel
					}

					// archiveされていないチャンネルを、アーカイブされているチャンネルの傘下に移動はできない
					if !ch.IsArchived() && tree.IsArchivedChannel(args.Parent.V) {
						return ErrInvalidParentChannel
					}

					// 深さを検証
					ascs := append(tree.GetAscendantIDs(args.Parent.V), args.Parent.V)
					for _, id := range ascs {
						if id == ch.ID {
							return ErrTooDeepChannel // ループ検出
						}
					}
					// 親チャンネル + 自分を含めた子チャンネルの深さ
					if len(ascs)+tree.GetChannelDepth(ch.ID) > m.MaxChannelDepth {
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

		if !ch.IsDMChannel() {
			tree.apply = func() {
				if args.Name.Valid || args.Parent.Valid {
					tree.move(id, args.Parent, args.Name)
				}
				tree.updateSingle(id, ch)
			}
		}
		m.tx.AfterCommit(ctx, func() {
			m.publishUpdated(ch)
			if args.Topic.Valid {
				event.Publish(m.hub, event.ChannelTopicUpdatedPayload{ChannelID: id, Topic: args.Topic.V, UpdaterID: args.UpdaterID})
			}
			updated := time.Now()
			for eventType, detail := range eventRecords {
				m.recordChannelEvent(id, eventType, detail, updated)
			}
		})
		return nil
	})
}

func (m *managerImpl) ArchiveChannel(ctx context.Context, id uuid.UUID, updaterID uuid.UUID) error {
	return m.writeTree(ctx, func(ctx context.Context, tree *treeUpdate) error {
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

		targets := append([]uuid.UUID{id}, tree.GetDescendantIDs(id)...)

		chs, err := m.R.ArchiveChannels(ctx, targets)
		if err != nil {
			return fmt.Errorf("failed to ArchiveChannels: %w", err)
		}

		tree.apply = func() { tree.archiveChannels(chs) }
		m.tx.AfterCommit(ctx, func() {
			for _, ch := range chs {
				m.publishUpdated(ch)
			}

			updated := time.Now()
			for _, ch := range chs {
				m.recordChannelEvent(ch.ID, model.ChannelEventVisibilityChanged, model.ChannelEventDetail{
					"userId":     updaterID,
					"visibility": ch.IsVisible,
				}, updated)
			}
		})
		return nil
	})
}

func (m *managerImpl) UnarchiveChannel(ctx context.Context, id uuid.UUID, updaterID uuid.UUID) error {
	return m.writeTree(ctx, func(ctx context.Context, tree *treeUpdate) error {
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

		if tree.IsArchivedChannel(ch.ParentID) {
			return ErrInvalidParentChannel // 親チャンネルがアーカイブされている
		}

		ch, err = m.R.UpdateChannel(ctx, id, repository.UpdateChannelArgs{Visibility: optional.From(true)})
		if err != nil {
			return fmt.Errorf("failed to UpdateChannel: %w", err)
		}

		tree.apply = func() { tree.updateSingle(id, ch) }
		m.tx.AfterCommit(ctx, func() {
			m.publishUpdated(ch)
			m.recordChannelEvent(ch.ID, model.ChannelEventVisibilityChanged, model.ChannelEventDetail{
				"userId":     updaterID,
				"visibility": ch.IsVisible,
			}, ch.UpdatedAt)
		})
		return nil
	})
}

func (m *managerImpl) PublicChannelTree(_ context.Context) Tree {
	return m.T
}

func (m *managerImpl) GetDMChannel(ctx context.Context, user1, user2 uuid.UUID) (*model.Channel, error) {
	if user1 == uuid.Nil || user2 == uuid.Nil {
		return nil, ErrChannelNotFound
	}

	var result *model.Channel
	txErr := m.tx.WithinTransaction(ctx, func(ctx context.Context) error {
		ch, err := m.R.GetDirectMessageChannel(ctx, user1, user2)
		if err == nil {
			result = ch
			return nil
		} else if err != repository.ErrNotFound {
			return fmt.Errorf("failed to GetDirectMessageChannel: %w", err)
		}

		// 存在しなかったので作成
		ch, err = m.R.CreateChannel(ctx, model.Channel{
			Name:      "dm_" + random.AlphaNumeric(17),
			IsVisible: true,
		},
			set.UUIDSetFromArray([]uuid.UUID{user1, user2}),
			model.ChannelTypeDM)
		if err != nil {
			return fmt.Errorf("failed to CreateChannel: %w", err)
		}
		created := *ch
		m.tx.AfterCommit(ctx, func() { m.publishCreated(&created) })
		ch.ChildrenID = make([]uuid.UUID, 0)
		result = ch
		return nil
	})
	if txErr != nil {
		return nil, txErr
	}
	return result, nil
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

func (m *managerImpl) publishCreated(ch *model.Channel) {
	event.Publish(m.hub, event.ChannelCreatedPayload{ChannelID: ch.ID, Channel: ch, Private: ch.IsDMChannel()})
}

func (m *managerImpl) publishUpdated(ch *model.Channel) {
	if ch.IsThread() {
		m.hub.Publish(hub.Message{Name: event.ThreadUpdated, Fields: hub.Fields{"channel_id": ch.ID}})
		return
	}
	event.Publish(m.hub, event.ChannelUpdatedPayload{ChannelID: ch.ID, Private: ch.IsDMChannel()})
}
