package channel

import (
	"context"
	"errors"
	"fmt"

	"github.com/gofrs/uuid"

	"github.com/traPtitech/traQ/event"
	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/repository"
)

func (m *usecase) GetChannelSubscribers(ctx context.Context, channelID uuid.UUID) ([]uuid.UUID, error) {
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
		var users []uuid.UUID
		err := m.tx.WithinTransaction(ctx, func(ctx context.Context) error {
			var err error
			users, err = m.repo.GetThreadSubscribers(ctx, channelID)
			return err
		})
		if err != nil {
			return nil, fmt.Errorf("failed to GetThreadSubscribers: %w", err)
		}
		return users, nil
	}

	subscriptions, err := m.repo.GetChannelSubscriptions(ctx, repository.ChannelSubscriptionQuery{}.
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

func (m *usecase) SetChannelSubscribers(ctx context.Context, channelID uuid.UUID, on []uuid.UUID, updaterID uuid.UUID) error {
	subscriptions := make(map[uuid.UUID]model.ChannelSubscribeLevel, len(on))
	for _, id := range on {
		subscriptions[id] = model.ChannelSubscribeLevelMarkAndNotify
	}
	return m.changeChannelSubscribers(ctx, channelID, subscriptions, true, updaterID)
}

func (m *usecase) EditChannelSubscribers(ctx context.Context, channelID uuid.UUID, on, off []uuid.UUID, updaterID uuid.UUID) error {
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

func (m *usecase) changeChannelSubscribers(ctx context.Context, channelID uuid.UUID, subscriptions map[uuid.UUID]model.ChannelSubscribeLevel, replace bool, updaterID uuid.UUID) error {
	return m.changeSubscriptions(ctx, channelID, repository.ChangeChannelSubscriptionArgs{Subscription: subscriptions, KeepOffLevel: true, Replace: replace}, updaterID, true)
}

func (m *usecase) SetChannelSubscription(ctx context.Context, userID, channelID uuid.UUID, level model.ChannelSubscribeLevel) error {
	return m.changeSubscriptions(ctx, channelID, repository.ChangeChannelSubscriptionArgs{
		Subscription: map[uuid.UUID]model.ChannelSubscribeLevel{userID: level},
	}, userID, false)
}

func (m *usecase) changeSubscriptions(ctx context.Context, id uuid.UUID, args repository.ChangeChannelSubscriptionArgs, updaterID uuid.UUID, allowThread bool) error {
	var on, off, changed []uuid.UUID
	var thread bool
	err := func() error {
		m.tree.writer.RLock()
		defer m.tree.writer.RUnlock()
		ch, err := m.GetChannel(ctx, id)
		if err != nil {
			return err
		}
		thread = ch.IsThread()
		if !ch.IsPublic() && (!allowThread || !thread) {
			return ErrInvalidChannel
		}
		if ch.IsForced {
			return ErrForcedNotification
		}
		return m.tx.WithinTransaction(ctx, func(ctx context.Context) error {
			if thread {
				on, off, changed, err = m.repo.ChangeThreadSubscription(ctx, id, args)
			} else {
				on, off, err = m.repo.ChangeChannelSubscription(ctx, id, args)
			}
			if err != nil {
				return fmt.Errorf("failed to change channel subscribers: %w", err)
			}
			if len(on) == 0 && len(off) == 0 {
				return nil
			}
			return m.repo.RecordChannelEvents(ctx, []repository.ChannelEventInput{{
				ChannelID: id,
				EventType: model.ChannelEventSubscribersChanged,
				Detail:    model.ChannelEventDetail{"userId": updaterID, "on": on, "off": off},
			}})
		})
	}()
	if err != nil {
		return err
	}
	if len(changed) > 0 {
		event.Publish(m.hub, event.ThreadSubscribersChangedPayload{ChannelID: id, SubscriberIDs: changed})
	}
	if !thread && (len(on) > 0 || len(off) > 0) {
		event.Publish(m.hub, event.ChannelSubscribersChangedPayload{ChannelID: id, SubscriberIDs: append(on, off...)})
	}
	return nil
}

func (m *usecase) checkSubscriptionChannel(ctx context.Context, id uuid.UUID, want model.ChannelType) error {
	ch, err := m.repo.GetChannelForUpdate(ctx, id)
	if errors.Is(err, repository.ErrNotFound) {
		return ErrChannelNotFound
	}
	if err != nil {
		return err
	}
	if ch.Type != want {
		return ErrInvalidChannelType
	}
	return nil
}

func (m *usecase) SetThreadSubscription(ctx context.Context, userID, channelID uuid.UUID, level model.ChannelSubscribeLevel) error {
	var changed bool
	err := m.tx.WithinTransaction(ctx, func(ctx context.Context) error {
		if err := m.checkSubscriptionChannel(ctx, channelID, model.ChannelTypeThread); err != nil {
			return err
		}
		var err error
		changed, err = m.repo.SetThreadSubscription(ctx, userID, channelID, level)
		return err
	})
	if err == nil && changed {
		event.Publish(m.hub, event.ThreadSubscribersChangedPayload{ChannelID: channelID, SubscriberIDs: []uuid.UUID{userID}})
	}
	return err
}

func (m *usecase) SetThreadSubscriptionDefault(ctx context.Context, userID, channelID uuid.UUID, level model.ChannelSubscribeLevel) error {
	var changed bool
	err := m.tx.WithinTransaction(ctx, func(ctx context.Context) error {
		if err := m.checkSubscriptionChannel(ctx, channelID, model.ChannelTypePublic); err != nil {
			return err
		}
		var err error
		changed, err = m.repo.SetThreadSubscriptionDefault(ctx, userID, channelID, level)
		return err
	})
	if err == nil && changed {
		event.Publish(m.hub, event.ThreadDefaultSubscribersChangedPayload{ChannelID: channelID, SubscriberIDs: []uuid.UUID{userID}})
	}
	return err
}

func (m *usecase) GetChannelSubscriptions(ctx context.Context, userID uuid.UUID) ([]*model.UserSubscribeChannel, error) {
	return m.repo.GetChannelSubscriptions(ctx, repository.ChannelSubscriptionQuery{}.SetUser(userID))
}

func (m *usecase) GetThreadSubscriptionDefaults(ctx context.Context, userID uuid.UUID) ([]*model.UserThreadSubscriptionDefault, error) {
	return m.repo.GetThreadSubscriptionDefaults(ctx, userID)
}

func (m *usecase) GetThreadSubscriptions(ctx context.Context, userID uuid.UUID) ([]*model.UserThreadSubscription, error) {
	return m.repo.GetThreadSubscriptions(ctx, userID)
}

func (m *usecase) GetThreadSubscription(ctx context.Context, userID, channelID uuid.UUID) (*model.UserThreadSubscription, error) {
	ch, err := m.GetChannel(ctx, channelID)
	if err != nil {
		return nil, err
	}
	if !ch.IsThread() {
		return nil, ErrInvalidChannelType
	}
	setting, err := m.repo.GetThreadSubscription(ctx, userID, channelID)
	if errors.Is(err, repository.ErrNotFound) {
		return &model.UserThreadSubscription{UserID: userID, ChannelID: channelID, Level: model.ChannelSubscribeLevelInherit}, nil
	}
	return setting, err
}
