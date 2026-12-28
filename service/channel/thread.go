package channel

import (
	"context"
	"errors"
	"fmt"
	"time"

	vd "github.com/go-ozzo/ozzo-validation/v4"
	"github.com/gofrs/uuid"
	"github.com/leandro-lugaresi/hub"
	"go.uber.org/zap"

	"github.com/traPtitech/traQ/event"
	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/repository"
	"github.com/traPtitech/traQ/utils/optional"
	"github.com/traPtitech/traQ/utils/validator"
)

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

	var result *model.Thread
	txErr := m.writeTree(ctx, func(ctx context.Context, tree *treeUpdate) error {
		// 親チャンネルが存在しなければスレッド作成できない
		parentChannel, err := m.R.GetChannel(ctx, parentChannelID)
		if err != nil {
			if errors.Is(err, repository.ErrNotFound) {
				return ErrChannelNotFound
			}
			return fmt.Errorf("failed to GetChannel: %w", err)
		}
		// 親チャンネルがスレッドならスレッド作成できない
		if parentChannel.IsThread() {
			return ErrChannelThreadParent
		}
		if !parentChannel.IsPublic() {
			return ErrInvalidParentChannel
		}
		// 親チャンネルがアーカイブされているならスレッド作成できない
		if parentChannel.IsArchived() || tree.IsArchivedChannel(parentChannelID) {
			return ErrChannelArchived
		}

		// 既にある子チャンネル名と重複する名付けはできない
		ok, err := m.R.IsChildPresent(ctx, name, parentChannelID)
		if err != nil {
			return fmt.Errorf("failed to IsChildPresent: %w", err)
		}
		if ok {
			return ErrChannelNameConflicts
		}

		// チャンネル作成
		creation, err := m.R.CreateThread(ctx, model.Channel{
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
				return ErrThreadConflicts
			}
			return fmt.Errorf("failed to CreateThread: %w", err)
		}
		th := creation.Thread
		th.Message = parentMessage
		result = th
		changed, err := m.subscribeThreadParticipants(ctx, parentChannel, th.ChannelID, creatorID, creation.Before.UserID)
		if err != nil {
			return fmt.Errorf("failed to CreateThread: %w", err)
		}
		created := *th.Channel
		before := *creation.Before
		after := *creation.After
		tree.apply = func() { tree.addThread(created.ParentID) }
		m.tx.AfterCommit(ctx, func() {
			ch := &created
			m.cache.Forget(parentMessageID)
			m.hub.Publish(hub.Message{Name: event.ThreadCreated, Fields: hub.Fields{"channel_id": ch.ID, "thread": ch}})
			event.Publish(m.hub, event.MessageUpdatedPayload{MessageID: parentMessageID, OldMessage: &before, Message: &after})
			if len(changed) > 0 {
				m.publishThreadSubscribers(event.ThreadSubscribersChanged, ch.ID, changed)
			}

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
		})
		return nil
	})
	if txErr != nil {
		return nil, txErr
	}
	return result, nil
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

func (m *managerImpl) UpdateThread(ctx context.Context, id uuid.UUID, args UpdateThreadArgs) error {
	if args.Name.Valid {
		if err := vd.Validate(args.Name.V, validator.ThreadNameRuleRequired...); err != nil {
			return ErrInvalidChannelName
		}
	}

	return m.writeTree(ctx, func(ctx context.Context, tree *treeUpdate) error {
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

		if !tree.IsChannelPresent(ch.ParentID) {
			return ErrInvalidParentChannel
		}

		// 親チャンネルがアーカイブされている場合、スレッドは変更できない
		if tree.IsArchivedChannel(ch.ParentID) {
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
			tree.apply = func() { tree.updateThreadVisibility(ch.ParentID, updatedThread.IsVisible) }
		}

		m.tx.AfterCommit(ctx, func() {
			m.publishUpdated(updatedThread)
			updated := time.Now()
			for eventType, detail := range eventRecords {
				m.recordChannelEvent(id, eventType, detail, updated)
			}
		})
		return nil
	})
}
