package channel

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/gofrs/uuid"
	"github.com/leandro-lugaresi/hub"
	"go.uber.org/zap"

	"github.com/traPtitech/traQ/event"
	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/repository"
	"github.com/traPtitech/traQ/utils/optional"
	"github.com/traPtitech/traQ/utils/validator"
)

const maxChannelDepth = 5

var pubChannelRootUUID = uuid.Nil

type usecase struct {
	resolver
	tx      repository.TxManager
	hub     *hub.Hub
	logger  *zap.Logger
	history sync.WaitGroup
}

func NewUsecase(repo repository.Repository, tx repository.TxManager, logger *zap.Logger, h *hub.Hub) (Usecase, error) {
	channels, err := repo.GetPublicChannels(context.Background())
	if err != nil {
		return nil, fmt.Errorf("failed to init channel.Usecase: %w", err)
	}

	m := &usecase{
		resolver: resolver{repo: repo},
		tx:       tx,
		hub:      h,
		logger:   logger.Named("channel_usecase"),
	}
	m.tree, err = makeChannelTree(channels)
	if err != nil {
		return nil, fmt.Errorf("failed to init channel.Usecase: %w", err)
	}

	return m, nil
}

// withTreeWrite serializes validation, commit and tree updates. No locking
// tree methods may be called inside fn. Publish only after this returns.
func (m *usecase) withTreeWrite(fn func() error) error {
	m.tree.mu.Lock()
	defer m.tree.mu.Unlock()
	return fn()
}

func snapshotChannel(ch *model.Channel) *model.Channel {
	snapshot := *ch
	snapshot.ChildrenID = slices.Clone(ch.ChildrenID)
	return &snapshot
}

func (m *usecase) CreatePublicChannel(ctx context.Context, name string, parent, creatorID uuid.UUID) (*model.Channel, error) {
	var ch *model.Channel
	err := m.withTreeWrite(func() error {
		// チャンネル名の制約を確認
		if !validator.ChannelRegex.MatchString(name) {
			return ErrInvalidChannelName
		}

		// 既にある子チャンネル名と重複する名付けはできない
		if m.tree.isChildPresent(name, parent) {
			return ErrChannelNameConflicts
		}

		if parent != pubChannelRootUUID {
			// 親チャンネルの存在を確認
			if !m.tree.isChannelPresent(parent) {
				return ErrInvalidParentChannel
			}
			// 親チャンネルがアーカイブされているかどうか確認
			if m.tree.isArchivedChannel(parent) {
				return ErrChannelArchived
			}
			// 深さを検証
			if len(m.tree.getAscendantIDs(parent))+2 > maxChannelDepth {
				return ErrTooDeepChannel
			}
		}

		// チャンネル作成
		err := m.tx.WithinTransaction(ctx, func(ctx context.Context) error {
			var err error
			ch, err = m.repo.CreateChannel(ctx, model.Channel{
				Name:      name,
				ParentID:  parent,
				CreatorID: creatorID,
				UpdaterID: creatorID,
				IsForced:  false,
				IsVisible: true,
			})
			return err
		})
		if err != nil {
			if errors.Is(err, repository.ErrAlreadyExists) {
				return ErrChannelNameConflicts
			}
			return fmt.Errorf("failed to CreateChannel: %w", err)
		}
		m.tree.add(ch)
		return nil
	})
	if err != nil {
		return nil, err
	}
	event.Publish(m.hub, event.ChannelCreatedPayload{ChannelID: ch.ID, Channel: snapshotChannel(ch)})
	if parent != pubChannelRootUUID {
		// ロギング
		m.recordChannelEvent(ch.ParentID, model.ChannelEventChildCreated, model.ChannelEventDetail{
			"userId":    ch.CreatorID,
			"channelId": ch.ID,
		}, ch.CreatedAt)
	}
	m.logger.Info(fmt.Sprintf("channel #%s was created", m.tree.channelPath(ch.ID)), zap.Stringer("cid", ch.ID))
	return ch, nil
}

// validateMove runs under the tree write lock, before starting the transaction.
func (m *usecase) validateMove(ch *model.Channel, args UpdateChannelArgs) error {
	name, parent, visible := ch.Name, ch.ParentID, ch.IsVisible
	if args.Name.Valid {
		name = args.Name.V
	}
	if args.Parent.Valid {
		parent = args.Parent.V
	}
	if args.Visibility.Valid {
		visible = args.Visibility.V
	}
	if args.Name.Valid || args.Parent.Valid {
		if m.tree.isChildPresent(name, parent) {
			return ErrChannelNameConflicts
		}
		if args.Name.Valid && !validator.ChannelRegex.MatchString(name) {
			return ErrInvalidChannelName
		}
	}
	if parent == pubChannelRootUUID || (!args.Parent.Valid && !args.Visibility.Valid) {
		return nil
	}
	if !m.tree.isChannelPresent(parent) || visible && m.tree.isArchivedChannel(parent) {
		return ErrInvalidParentChannel
	}
	if args.Parent.Valid {
		ancestors := append(m.tree.getAscendantIDs(parent), parent)
		if slices.Contains(ancestors, ch.ID) || len(ancestors)+m.tree.getChannelDepth(ch.ID) > maxChannelDepth {
			return ErrTooDeepChannel
		}
	}
	return nil
}

func channelChanges(ch *model.Channel, args UpdateChannelArgs) map[model.ChannelEventType]model.ChannelEventDetail {
	records := map[model.ChannelEventType]model.ChannelEventDetail{}
	if args.Topic.Valid {
		records[model.ChannelEventTopicChanged] = model.ChannelEventDetail{"userId": args.UpdaterID, "before": ch.Topic, "after": args.Topic.V}
	}
	if args.Name.Valid {
		records[model.ChannelEventNameChanged] = model.ChannelEventDetail{"userId": args.UpdaterID, "before": ch.Name, "after": args.Name.V}
	}
	if args.Parent.Valid {
		records[model.ChannelEventParentChanged] = model.ChannelEventDetail{"userId": args.UpdaterID, "before": ch.ParentID, "after": args.Parent.V}
	}
	if args.ForcedNotification.Valid && ch.IsForced != args.ForcedNotification.V {
		records[model.ChannelEventForcedNotificationChanged] = model.ChannelEventDetail{"userId": args.UpdaterID, "force": args.ForcedNotification.V}
	}
	// Archive history includes descendants and is based on the rows actually changed.
	if args.Visibility.Valid && args.Visibility.V && !ch.IsVisible {
		records[model.ChannelEventVisibilityChanged] = model.ChannelEventDetail{"userId": args.UpdaterID, "visibility": true}
	}
	return records
}

func (m *usecase) UpdateChannel(ctx context.Context, id uuid.UUID, args UpdateChannelArgs) error {
	var updates []event.Payload
	var archived []*model.Channel
	var history map[model.ChannelEventType]model.ChannelEventDetail
	err := m.withTreeWrite(func() error {
		ch, err := m.getChannel(ctx, id)
		if err != nil {
			return ErrChannelNotFound
		}
		if !ch.IsPublic() && !ch.IsDMChannel() {
			return ErrInvalidChannelType
		}
		if args.Visibility.Valid && ch.IsDMChannel() {
			return ErrInvalidChannel
		}
		// A PATCH must be able to unarchive under the current parent before
		// moving the channel.
		if args.Visibility.Valid && args.Visibility.V && ch.IsArchived() && m.tree.isArchivedChannel(ch.ParentID) {
			return ErrInvalidParentChannel
		}
		if ch.Topic == args.Topic.V {
			args.Topic = optional.Of[string]{}
		}
		if args.Topic.Valid && ch.IsArchived() {
			return ErrChannelArchived
		}
		if err := m.validateMove(ch, args); err != nil {
			return err
		}

		archive := args.Visibility.Valid && !args.Visibility.V
		history = channelChanges(ch, args)
		// 親チャンネルを先頭に、変更された子とスレッドを続けて通知する。
		updates = append(updates, event.ChannelUpdatedPayload{ChannelID: id, Private: ch.IsDMChannel()})
		var targets []uuid.UUID
		if archive {
			targets = append([]uuid.UUID{id}, m.tree.getDescendantIDs(id)...)
		}
		var updated *model.Channel
		err = m.tx.WithinTransaction(ctx, func(ctx context.Context) error {
			var err error
			if archive {
				archived, err = m.repo.ArchiveChannels(ctx, targets)
				if err != nil {
					return fmt.Errorf("failed to ArchiveChannels: %w", err)
				}
				for _, a := range archived {
					if a.IsThread() {
						th, err := m.repo.GetThread(ctx, a.ID)
						if err != nil {
							return err
						}
						th.Channel = a
						updates = append(updates, event.ThreadUpdatedPayload{ChannelID: a.ID, Thread: th})
					} else if a.ID != id {
						updates = append(updates, event.ChannelUpdatedPayload{ChannelID: a.ID})
					}
				}
			}
			updated, err = m.repo.UpdateChannel(ctx, id, repository.UpdateChannelArgs(args))
			if errors.Is(err, repository.ErrAlreadyExists) {
				return ErrChannelNameConflicts
			}
			if err != nil {
				return fmt.Errorf("failed to UpdateChannel: %w", err)
			}
			return nil
		})
		if err != nil {
			return err
		}
		if len(archived) > 0 {
			m.tree.archiveChannels(archived)
		}
		if updated.IsPublic() {
			if args.Name.Valid || args.Parent.Valid {
				m.tree.move(id, args.Parent, args.Name)
			}
			m.tree.updateSingle(id, updated)
		}
		if args.Topic.Valid {
			updates = append(updates, event.ChannelTopicUpdatedPayload{ChannelID: id, Topic: args.Topic.V, UpdaterID: args.UpdaterID})
		}
		return nil
	})
	if err != nil {
		return err
	}
	for _, update := range updates {
		event.Publish(m.hub, update)
	}
	now := time.Now()
	for _, a := range archived {
		m.recordChannelEvent(a.ID, model.ChannelEventVisibilityChanged, model.ChannelEventDetail{"userId": args.UpdaterID, "visibility": false}, now)
	}
	for kind, detail := range history {
		m.recordChannelEvent(id, kind, detail, now)
	}
	return nil
}

func (m *usecase) PublicChannelsJSON(_ context.Context, includeArchivedThreads bool) json.RawMessage {
	return m.tree.cachedJSON(includeArchivedThreads)
}

func (m *usecase) GetDMChannel(ctx context.Context, user1, user2 uuid.UUID) (*model.Channel, error) {
	if user1 == uuid.Nil || user2 == uuid.Nil {
		return nil, ErrChannelNotFound
	}

	var ch *model.Channel
	var created bool
	attempt := func(ctx context.Context) error {
		var err error
		ch, created, err = m.repo.GetOrCreateDMChannel(ctx, user1, user2)
		return err
	}
	err := m.tx.WithinTransaction(ctx, attempt)
	if errors.Is(err, repository.ErrDMPairConflict) {
		err = m.tx.WithinTransaction(ctx, attempt)
	}
	if err != nil {
		return nil, fmt.Errorf("failed to GetOrCreateDMChannel: %w", err)
	}
	if created {
		event.Publish(m.hub, event.ChannelCreatedPayload{ChannelID: ch.ID, Channel: snapshotChannel(ch), Private: true})
	}
	return ch, nil
}

func (m *usecase) GetDMChannelMapping(ctx context.Context, userID uuid.UUID) (map[uuid.UUID]uuid.UUID, error) {
	mappings, err := m.repo.GetDirectMessageChannelMapping(ctx, userID)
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

func (m *usecase) IsChannelAccessibleToUser(ctx context.Context, userID, channelID uuid.UUID) (bool, error) {
	if m.tree.contains(channelID) {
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
		members, err := m.repo.GetPrivateChannelMemberIDs(ctx, channelID)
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

func (m *usecase) IsPublicChannel(_ context.Context, id uuid.UUID) bool {
	return m.tree.contains(id)
}

func (m *usecase) IsThreadChannel(ctx context.Context, id uuid.UUID) (bool, error) {
	ch, err := m.GetChannel(ctx, id)
	if err != nil {
		return false, err
	}
	return ch.IsThread(), nil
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

func (m *usecase) GetUserUnreadChannels(ctx context.Context, userID uuid.UUID) ([]*model.UserUnreadChannel, error) {
	return m.repo.GetUserUnreadChannels(ctx, userID)
}

func (m *usecase) ReadChannel(ctx context.Context, query ReadChannelQuery) error {
	userID, channelID, until := query.UserID, query.ChannelID, query.Until
	if until.Valid {
		ok, err := m.IsChannelAccessibleToUser(ctx, userID, channelID)
		if err != nil {
			return err
		}
		if !ok {
			return ErrChannelNotFound
		}
	}
	var result *repository.ReadChannelResult
	err := m.tx.WithinTransaction(ctx, func(ctx context.Context) error {
		var err error
		result, err = m.repo.ReadChannel(ctx, repository.ReadChannelQuery{ChannelID: channelID, UserID: userID, Until: until})
		return err
	})
	if errors.Is(err, repository.ErrNotFound) {
		return ErrChannelNotFound
	}
	if err != nil {
		return err
	}
	if result.Count > 0 {
		payload := event.ChannelReadPayload{UserID: userID, ChannelID: channelID, ReadMessagesNum: result.Count}
		if until.Valid {
			payload.Until = optional.From(event.ReadBoundary{ID: until.V, CreatedAt: result.UntilCreatedAt})
		}
		event.Publish(m.hub, payload)
	}
	return nil
}

func (m *usecase) GetChannelEvents(ctx context.Context, query EventsQuery) ([]*model.ChannelEvent, bool, error) {
	return m.repo.GetChannelEvents(ctx, repository.ChannelEventsQuery{
		Channel: query.Channel, Since: query.Since, Until: query.Until, Inclusive: query.Inclusive,
		Limit: query.Limit, Offset: query.Offset, Asc: query.Asc,
	})
}

func (m *usecase) GetChannelStats(ctx context.Context, channelID uuid.UUID, excludeDeletedMessages bool) (*model.ChannelStats, error) {
	return m.repo.GetChannelStats(ctx, channelID, excludeDeletedMessages)
}
