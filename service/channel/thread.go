package channel

import (
	"context"
	"errors"
	"fmt"
	"time"

	vd "github.com/go-ozzo/ozzo-validation/v4"
	"github.com/gofrs/uuid"
	"go.uber.org/zap"

	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/repository"
	"github.com/traPtitech/traQ/utils/validator"
)

func (m *usecase) UpdateThread(ctx context.Context, id uuid.UUID, args UpdateThreadArgs) error {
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

	eventRecords := map[model.ChannelEventType]model.ChannelEventDetail{}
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

	updatedThread, err := m.R.UpdateThread(ctx, id, repository.UpdateThreadArgs{
		UpdaterID:  args.UpdaterID,
		Name:       args.Name,
		Visibility: args.Visibility,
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

func (m *usecase) CreateThreadChannel(ctx context.Context, name string, parentMessageID, creatorID uuid.UUID) (*model.Thread, error) {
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

	return m.R.GetThreadChannels(ctx, repository.ThreadChannelsQuery{
		ParentID:        query.ParentID,
		IncludeArchived: query.IncludeArchived,
		Limit:           query.Limit,
		Offset:          query.Offset,
		CreatedAtOrder:  order,
	})
}
