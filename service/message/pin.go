package message

import (
	"context"
	"fmt"
	"time"

	"github.com/gofrs/uuid"

	"github.com/traPtitech/traQ/event"
	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/repository"
)

const PinLimit = 100 // ピン留めの上限数

func (m *manager) ListPins(ctx context.Context, channelID uuid.UUID) ([]*model.Pin, error) {
	return m.R.GetPinnedMessageByChannelID(ctx, channelID)
}

func (m *manager) Pin(ctx context.Context, id, userID uuid.UUID) (*model.Pin, error) {
	var pin *model.Pin
	err := m.tx.WithinTransaction(ctx, func(ctx context.Context) error {
		msg, err := loadMessage(ctx, m.R, id)
		if err != nil {
			return err
		}
		if msg.GetPin() != nil {
			return ErrAlreadyExists
		}
		if archived, err := m.CM.IsArchivedChannel(ctx, msg.GetChannelID()); err != nil {
			return err
		} else if archived {
			return ErrChannelArchived
		}
		pins, err := m.ListPins(ctx, msg.GetChannelID())
		if err != nil {
			return err
		}
		if len(pins) >= PinLimit {
			return ErrPinLimitExceeded
		}

		pin, err = m.R.PinMessage(ctx, id, userID)
		if err != nil {
			switch err {
			case repository.ErrNotFound:
				return ErrNotFound
			case repository.ErrAlreadyExists:
				return ErrAlreadyExists
			default:
				return fmt.Errorf("failed to PinMessage: %w", err)
			}
		}

		payload := event.MessagePinnedPayload{MessageID: pin.MessageID, ChannelID: pin.Message.ChannelID}
		createdAt := pin.CreatedAt
		m.tx.AfterCommit(ctx, func() {
			m.InvalidateCache(payload.MessageID)
			event.Publish(m.hub, payload)
			m.recordChannelEvent(payload.ChannelID, model.ChannelEventPinAdded, model.ChannelEventDetail{
				"userId":    userID,
				"messageId": payload.MessageID,
			}, createdAt)
		})
		return nil
	})
	if err != nil {
		return nil, err
	}
	return pin, nil
}

func (m *manager) Unpin(ctx context.Context, id, userID uuid.UUID) error {
	return m.tx.WithinTransaction(ctx, func(ctx context.Context) error {
		msg, err := loadMessage(ctx, m.R, id)
		if err != nil {
			return err
		}
		if msg.GetPin() == nil {
			return ErrNotFound
		}
		if archived, err := m.CM.IsArchivedChannel(ctx, msg.GetChannelID()); err != nil {
			return err
		} else if archived {
			return ErrChannelArchived
		}

		pin, err := m.R.UnpinMessage(ctx, id)
		if err != nil {
			if err == repository.ErrNotFound {
				return ErrNotFound
			}
			return fmt.Errorf("failed to UnpinMessage: %w", err)
		}

		payload := event.MessageUnpinnedPayload{MessageID: pin.MessageID, ChannelID: pin.Message.ChannelID}
		m.tx.AfterCommit(ctx, func() {
			m.InvalidateCache(payload.MessageID)
			event.Publish(m.hub, payload)
			m.recordChannelEvent(payload.ChannelID, model.ChannelEventPinRemoved, model.ChannelEventDetail{
				"userId":    userID,
				"messageId": payload.MessageID,
			}, time.Now())
		})
		return nil
	})
}
