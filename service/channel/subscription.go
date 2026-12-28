package channel

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/gofrs/uuid"
	"github.com/leandro-lugaresi/hub"

	"github.com/traPtitech/traQ/event"
	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/repository"
	"github.com/traPtitech/traQ/utils/set"
)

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
		var users []uuid.UUID
		err := m.tx.WithinTransaction(ctx, func(ctx context.Context) error {
			var err error
			users, err = m.R.GetThreadSubscribers(ctx, channelID)
			return err
		})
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
	if err := m.changeSubscriptions(ctx, channelID, args, ch.IsThread(), updaterID); err != nil {
		return fmt.Errorf("failed to change channel subscribers: %w", err)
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

	if err := m.changeSubscriptions(ctx, channelID, repository.ChangeChannelSubscriptionArgs{
		Subscription: subscriptions, KeepOffLevel: keepOffLevel,
	}, false, updaterID); err != nil {
		return fmt.Errorf("failed to ChangeChannelSubscription: %w", err)
	}
	return nil
}

func (m *managerImpl) changeSubscriptions(ctx context.Context, id uuid.UUID, args repository.ChangeChannelSubscriptionArgs, thread bool, updaterID uuid.UUID) error {
	return m.tx.WithinTransaction(ctx, func(ctx context.Context) error {
		var on, off, changed []uuid.UUID
		var err error
		if thread {
			on, off, changed, err = m.R.ChangeThreadSubscription(ctx, id, args)
		} else {
			on, off, err = m.R.ChangeChannelSubscription(ctx, id, args)
			changed = slices.Concat(on, off)
		}
		if err != nil {
			return err
		}

		// 継承から明示設定に変わると、通知対象の増減がなくてもイベントが必要。
		m.tx.AfterCommit(ctx, func() {
			if len(changed) > 0 {
				if thread {
					m.publishThreadSubscribers(event.ThreadSubscribersChanged, id, changed)
				} else {
					event.Publish(m.hub, event.ChannelSubscribersChangedPayload{ChannelID: id, SubscriberIDs: changed})
				}
			}
			if len(on) > 0 || len(off) > 0 {
				m.recordChannelEvent(id, model.ChannelEventSubscribersChanged, model.ChannelEventDetail{
					"userId": updaterID, "on": on, "off": off,
				}, time.Now())
			}
		})
		return nil
	})
}

func (m *managerImpl) GetUserChannelSubscriptions(ctx context.Context, userID uuid.UUID) ([]*model.UserSubscribeChannel, error) {
	return m.R.GetChannelSubscriptions(ctx, repository.ChannelSubscriptionQuery{}.SetUser(userID))
}

func (m *managerImpl) GetThreadSubscriptionDefaults(ctx context.Context, userID uuid.UUID) ([]*model.UserThreadSubscriptionDefault, error) {
	return m.R.GetThreadSubscriptionDefaults(ctx, userID)
}

func (m *managerImpl) GetThreadSubscriptions(ctx context.Context, userID uuid.UUID) ([]*model.UserThreadSubscription, error) {
	return m.R.GetThreadSubscriptions(ctx, userID)
}

func (m *managerImpl) GetThreadSubscriptionLevel(ctx context.Context, userID, channelID uuid.UUID) (int, error) {
	setting, err := m.R.GetThreadSubscription(ctx, userID, channelID)
	if errors.Is(err, repository.ErrNotFound) {
		return -1, nil
	}
	if err != nil {
		return 0, err
	}
	return setting.Level.Int(), nil
}

func (m *managerImpl) SetThreadSubscriptionDefault(ctx context.Context, userID, channelID uuid.UUID, level int) error {
	return m.setThreadLevel(ctx, userID, channelID, level, m.R.SetThreadSubscriptionDefault, event.ThreadDefaultSubscribersChanged)
}

func (m *managerImpl) SetThreadSubscription(ctx context.Context, userID, channelID uuid.UUID, level int) error {
	return m.setThreadLevel(ctx, userID, channelID, level, m.R.SetThreadSubscription, event.ThreadSubscribersChanged)
}

func (m *managerImpl) setThreadLevel(ctx context.Context, userID, channelID uuid.UUID, level int, write func(context.Context, uuid.UUID, uuid.UUID, int) (int, error), topic string) error {
	return m.tx.WithinTransaction(ctx, func(ctx context.Context) error {
		previous, err := write(ctx, userID, channelID, level)
		if err != nil {
			return err
		}
		if subscriptionClass(previous) != subscriptionClass(level) {
			m.tx.AfterCommit(ctx, func() { m.publishThreadSubscribers(topic, channelID, []uuid.UUID{userID}) })
		}
		return nil
	})
}

// 通知なしと未読管理のみは同じクラス。継承は別のクラスとして扱う。
func subscriptionClass(level int) int {
	if level == 1 {
		return 0
	}
	return level
}

func (m *managerImpl) publishThreadSubscribers(topic string, channelID uuid.UUID, ids []uuid.UUID) {
	m.hub.Publish(hub.Message{Name: topic, Fields: hub.Fields{"channel_id": channelID, "subscriber_ids": ids}})
}

// スレッド作成者と親メッセージの投稿者が継承後に未読管理されない場合だけ追加する。
// 個別設定のイベントは作成イベントと親メッセージ更新の後に一括で発行する。
func (m *managerImpl) subscribeThreadParticipants(ctx context.Context, parent *model.Channel, threadID, creator, author uuid.UUID) ([]uuid.UUID, error) {
	users := set.UUID{}
	users.Add(creator, author)
	users.Remove(uuid.Nil)
	var changed []uuid.UUID
	for userID := range users {
		level, err := m.R.GetThreadSubscriptionDefault(ctx, userID, parent.ID)
		if err != nil {
			return nil, err
		}
		if level == -1 {
			if parent.IsForced {
				continue
			}
			subs, err := m.R.GetChannelSubscriptions(ctx, repository.ChannelSubscriptionQuery{}.SetUser(userID).SetChannel(parent.ID))
			if err != nil {
				return nil, err
			}
			if len(subs) > 0 {
				continue
			}
		} else if level != model.ChannelSubscribeLevelNone {
			continue
		}
		if _, err := m.R.SetThreadSubscription(ctx, userID, threadID, model.ChannelSubscribeLevelMark.Int()); err != nil {
			return nil, err
		}
		changed = append(changed, userID)
	}
	return changed, nil
}
