package channel

import (
	"context"
	"errors"
	"fmt"
	"time"

	vd "github.com/go-ozzo/ozzo-validation/v4"
	"github.com/gofrs/uuid"
	"go.uber.org/zap"

	"github.com/traPtitech/traQ/event"
	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/repository"
	"github.com/traPtitech/traQ/utils/validator"
)

func (m *usecase) CreateThreadChannel(ctx context.Context, name string, parentMessageID, creatorID uuid.UUID) (*model.Thread, error) {
	var result *repository.CreatedThread
	if err := vd.Validate(name, validator.ThreadNameRuleRequired...); err != nil {
		return nil, ErrInvalidChannelName
	}
	err := m.withTreeWrite(func() error {
		err := m.tx.WithinTransaction(ctx, func(ctx context.Context) error {
			// 親の購読変更を待つ前に通常の SELECT でスナップショットを確定させない。
			parentMessage, err := m.repo.GetMessageForUpdate(ctx, parentMessageID)
			if err != nil {
				if errors.Is(err, repository.ErrNotFound) {
					return ErrParentMessageNotFound
				}
				return fmt.Errorf("failed to GetMessageByID: %w", err)
			}
			parentChannelID := parentMessage.ChannelID

			// ルートチャンネルの下にスレッドは作れない
			if parentChannelID == pubChannelRootUUID {
				return ErrInvalidParentChannel
			}

			// 親チャンネルが存在しなければスレッド作成できない
			parentChannel, err := m.repo.GetChannelForShare(ctx, parentChannelID)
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
			if parentChannel.IsArchived() {
				return ErrChannelArchived
			}

			// 既にある子チャンネル名と重複する名付けはできない
			ok, err := m.repo.IsChildPresent(ctx, name, parentChannelID)
			if err != nil {
				return fmt.Errorf("failed to IsChildPresent: %w", err)
			}
			if ok {
				return ErrChannelNameConflicts
			}

			// チャンネル作成
			result, err = m.repo.CreateThread(ctx, model.Channel{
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
			return nil
		})
		if err != nil {
			return err
		}
		m.tree.addThread(result.Thread.Channel.ParentID)
		return nil
	})
	if err != nil {
		return nil, err
	}
	th := *result.Thread
	ch := th.Channel
	th.Message = result.Parent
	published := *result.Thread
	published.Channel = snapshotChannel(ch)
	event.Publish(m.hub, event.ThreadCreatedPayload{ChannelID: ch.ID, Thread: &published})
	event.Publish(m.hub, event.MessageUpdatedPayload{MessageID: parentMessageID, OldMessage: result.OldParent, Message: result.Parent.Clone()})
	if len(result.SubscriberIDs) > 0 {
		event.Publish(m.hub, event.ThreadSubscribersChangedPayload{ChannelID: ch.ID, SubscriberIDs: result.SubscriberIDs})
	}

	// ロギング
	m.recordChannelEvent(ch.ParentID, model.ChannelEventChildCreated, model.ChannelEventDetail{
		"userId":    ch.CreatorID,
		"channelId": ch.ID,
	}, ch.CreatedAt)
	m.logger.Info("thread was created",
		zap.Stringer("cid", ch.ID),
		zap.String("name", ch.Name),
		zap.Stringer("parent_channel_id", ch.ParentID),
		zap.Stringer("parent_message_id", parentMessageID),
	)

	return &th, nil
}

func (m *usecase) UpdateThread(ctx context.Context, id uuid.UUID, args UpdateThreadArgs) error {
	var thread *model.Thread
	eventRecords := map[model.ChannelEventType]model.ChannelEventDetail{}
	if args.Name.Valid {
		if err := vd.Validate(args.Name.V, validator.ThreadNameRuleRequired...); err != nil {
			return ErrInvalidChannelName
		}
	}

	err := m.withTreeWrite(func() error {
		var ch *model.Channel
		err := m.tx.WithinTransaction(ctx, func(ctx context.Context) error {
			var err error
			ch, err = m.repo.GetChannelForUpdate(ctx, id)
			if err != nil {
				if errors.Is(err, repository.ErrNotFound) {
					return ErrChannelNotFound
				}
				return fmt.Errorf("failed to GetChannel: %w", err)
			}

			if ch.Type != model.ChannelTypeThread {
				return ErrInvalidChannelType
			}

			if !m.tree.isChannelPresent(ch.ParentID) || m.tree.isArchivedChannel(ch.ParentID) {
				return ErrInvalidParentChannel
			}

			// ArchiveChannels は親、子の順でロックする。子のロック取得後に
			// 初めて通常読み取りを行い、親のロックを逆順で取得しない。
			parent, err := m.repo.GetChannel(ctx, ch.ParentID)
			if errors.Is(err, repository.ErrNotFound) {
				return ErrInvalidParentChannel
			}
			if err != nil {
				return fmt.Errorf("failed to GetChannel: %w", err)
			}
			if parent.IsArchived() {
				return ErrInvalidParentChannel
			}

			if args.Visibility.Valid && ch.IsVisible != args.Visibility.V {
				eventRecords[model.ChannelEventVisibilityChanged] = model.ChannelEventDetail{
					"userId":     args.UpdaterID,
					"visibility": args.Visibility.V,
				}
			}

			if args.Name.Valid && args.Name.V != ch.Name {
				eventRecords[model.ChannelEventNameChanged] = model.ChannelEventDetail{
					"userId": args.UpdaterID,
					"before": ch.Name,
					"after":  args.Name.V,
				}
			}

			if len(eventRecords) == 0 {
				return nil
			}

			thread, err = m.repo.UpdateThread(ctx, id, repository.UpdateThreadArgs{
				UpdaterID:  args.UpdaterID,
				Name:       args.Name,
				Visibility: args.Visibility,
			})
			if errors.Is(err, repository.ErrAlreadyExists) {
				return ErrChannelNameConflicts
			}
			if err != nil {
				return fmt.Errorf("failed to UpdateThread: %w", err)
			}
			return nil
		})
		if err != nil || thread == nil {
			return err
		}

		if thread.Channel.IsVisible != ch.IsVisible {
			m.tree.updateThreadVisibility(ch.ParentID, thread.Channel.IsVisible)
		}

		return nil
	})
	if err == nil && thread != nil {
		event.Publish(m.hub, event.ThreadUpdatedPayload{ChannelID: id, Thread: thread})
		updated := time.Now()
		for kind, detail := range eventRecords {
			m.recordChannelEvent(id, kind, detail, updated)
		}
	}
	return err
}

func (m *usecase) GetThreadChannels(ctx context.Context, query ThreadChannelsQuery) ([]*model.Thread, error) {
	if !m.IsPublicChannel(ctx, query.ParentID) {
		return nil, ErrInvalidParentChannel
	}

	var order repository.SortOrder
	switch query.Sort {
	case ThreadChannelSortCreatedAtDesc:
		order = repository.SortOrderDesc
	case ThreadChannelSortCreatedAtAsc:
		order = repository.SortOrderAsc
	default:
		return nil, ErrInvalidThreadSort
	}

	return m.repo.GetThreadChannels(ctx, repository.ThreadChannelsQuery{
		ParentID:        query.ParentID,
		IncludeArchived: query.IncludeArchived,
		Limit:           query.Limit,
		Offset:          query.Offset,
		CreatedAtOrder:  order,
	})
}

func (m *usecase) GetThread(ctx context.Context, id uuid.UUID) (*model.Thread, error) {
	return m.repo.GetThread(ctx, id)
}

func (m *usecase) GetThreadNames(ctx context.Context, parentID uuid.UUID) (map[string]uuid.UUID, error) {
	return m.repo.GetThreadNames(ctx, parentID)
}
