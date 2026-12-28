package message

import (
	"context"
	"database/sql"
	"errors"

	"github.com/gofrs/uuid"

	"github.com/traPtitech/traQ/event"
	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/repository"
	"github.com/traPtitech/traQ/utils/optional"
)

func (m *manager) GetUserUnreadChannels(ctx context.Context, userID uuid.UUID) ([]*model.UserUnreadChannel, error) {
	return m.R.GetUserUnreadChannels(ctx, userID)
}

func (m *manager) SetMessageUnreads(ctx context.Context, userNoticeableMap map[uuid.UUID]bool, messageID uuid.UUID) error {
	// 既存の未読をロックするときのギャップロックを避ける。
	return m.tx.WithinTransaction(ctx, func(ctx context.Context) error {
		inserted, err := m.R.SetMessageUnreads(ctx, userNoticeableMap, messageID)
		if err != nil {
			return err
		}
		for _, unread := range inserted {
			payload := event.MessageUnreadPayload{
				MessageID:  messageID,
				UserID:     unread.UserID,
				Noticeable: unread.Noticeable,
			}
			m.tx.AfterCommit(ctx, func() { event.Publish(m.hub, payload) })
		}
		return nil
	}, repository.WithIsolation(sql.LevelReadCommitted))
}

func (m *manager) ReadChannel(ctx context.Context, query ReadChannelQuery) error {
	return m.tx.WithinTransaction(ctx, func(ctx context.Context) error {
		count, until, err := m.R.ReadChannel(ctx, repository.ReadChannelQuery(query))
		if errors.Is(err, repository.ErrNotFound) {
			return ErrNotFound
		}
		if err != nil || count == 0 {
			return err
		}
		payload := event.ChannelReadPayload{
			ChannelID:       query.ChannelID,
			UserID:          query.UserID,
			Until:           optional.New(event.ReadBoundary(until.V), until.Valid),
			ReadMessagesNum: count,
		}
		m.tx.AfterCommit(ctx, func() { event.Publish(m.hub, payload) })
		return nil
	})
}
