package gorm

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/leandro-lugaresi/hub"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/traPtitech/traQ/event"
	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/repository"
	"github.com/traPtitech/traQ/service/channel"
	"github.com/traPtitech/traQ/service/message"
)

func newTestChannelManager(t *testing.T, r *Repository) channel.Manager {
	t.Helper()
	cm, err := channel.InitChannelManager(r, zap.NewNop(), NewTransactionManager(r.db), r.hub, message.NewCache(r))
	require.NoError(t, err)
	t.Cleanup(cm.Wait)
	return cm
}

func TestChannelService_SetThreadSubscriptionEvents(t *testing.T) {
	t.Parallel()

	checkEvent := func(t *testing.T, previous, next int, wantEvent bool) {
		t.Helper()

		base, _, _, user := setupWithUser(t, common, false)
		repo := *base.(*Repository)

		// 並列テストのイベントが混ざらないようにHubを分離する。
		repo.hub = hub.New()
		defer repo.hub.Close()

		ctx := context.Background()
		channel := mustMakeChannel(t, &repo, rand)
		cm := newTestChannelManager(t, &repo)
		require.NoError(t, cm.SetThreadSubscription(ctx, user.GetID(), channel.ID, previous))

		sub := repo.hub.Subscribe(8, event.ThreadSubscribersChanged, event.ThreadDefaultSubscribersChanged, event.ChannelSubscribersChanged)

		require.NoError(t, cm.SetThreadSubscription(ctx, user.GetID(), channel.ID, next))

		setting, err := repo.GetThreadSubscription(ctx, user.GetID(), channel.ID)
		if next == -1 {
			require.ErrorIs(t, err, repository.ErrNotFound)
		} else {
			require.NoError(t, err)
			assert.Equal(t, model.ChannelSubscribeLevel(next), setting.Level)
		}

		if wantEvent {
			select {
			case ev := <-sub.Receiver:
				assert.Equal(t, event.ThreadSubscribersChanged, ev.Name)
				assert.Equal(t, hub.Fields{"channel_id": channel.ID, "subscriber_ids": []uuid.UUID{user.GetID()}}, ev.Fields)
			default:
				t.Fatal("subscription event was not published")
			}
		}

		select {
		case ev := <-sub.Receiver:
			t.Fatalf("unexpected event: %+v", ev)
		default:
		}
	}

	t.Run("Inherit to Inherit does not publish event", func(t *testing.T) {
		t.Parallel()
		checkEvent(t, -1, -1, false)
	})

	t.Run("Inherit to None publishes event", func(t *testing.T) {
		t.Parallel()
		checkEvent(t, -1, 0, true)
	})

	t.Run("Inherit to Mark publishes event", func(t *testing.T) {
		t.Parallel()
		checkEvent(t, -1, 1, true)
	})

	t.Run("Inherit to Notify publishes event", func(t *testing.T) {
		t.Parallel()
		checkEvent(t, -1, 2, true)
	})

	t.Run("None to Inherit publishes event", func(t *testing.T) {
		t.Parallel()
		checkEvent(t, 0, -1, true)
	})

	t.Run("None to None does not publish event", func(t *testing.T) {
		t.Parallel()
		checkEvent(t, 0, 0, false)
	})

	t.Run("None to Mark does not publish event", func(t *testing.T) {
		t.Parallel()
		checkEvent(t, 0, 1, false)
	})

	t.Run("None to Notify publishes event", func(t *testing.T) {
		t.Parallel()
		checkEvent(t, 0, 2, true)
	})

	t.Run("Mark to Inherit publishes event", func(t *testing.T) {
		t.Parallel()
		checkEvent(t, 1, -1, true)
	})

	t.Run("Mark to None does not publish event", func(t *testing.T) {
		t.Parallel()
		checkEvent(t, 1, 0, false)
	})

	t.Run("Mark to Mark does not publish event", func(t *testing.T) {
		t.Parallel()
		checkEvent(t, 1, 1, false)
	})

	t.Run("Mark to Notify publishes event", func(t *testing.T) {
		t.Parallel()
		checkEvent(t, 1, 2, true)
	})

	t.Run("Notify to Inherit publishes event", func(t *testing.T) {
		t.Parallel()
		checkEvent(t, 2, -1, true)
	})

	t.Run("Notify to None publishes event", func(t *testing.T) {
		t.Parallel()
		checkEvent(t, 2, 0, true)
	})

	t.Run("Notify to Mark publishes event", func(t *testing.T) {
		t.Parallel()
		checkEvent(t, 2, 1, true)
	})

	t.Run("Notify to Notify does not publish event", func(t *testing.T) {
		t.Parallel()
		checkEvent(t, 2, 2, false)
	})

	t.Run("Invalid writes do not publish events", func(t *testing.T) {
		t.Parallel()
		base, _, _, user := setupWithUser(t, common, false)
		repo := *base.(*Repository)
		repo.hub = hub.New()
		defer repo.hub.Close()

		ctx := context.Background()
		channel := mustMakeChannel(t, &repo, rand)
		cm := newTestChannelManager(t, &repo)

		sub := repo.hub.Subscribe(8, event.ThreadSubscribersChanged, event.ThreadDefaultSubscribersChanged, event.ChannelSubscribersChanged)

		require.Error(t, cm.SetThreadSubscription(ctx, user.GetID(), channel.ID, -2))
		require.Error(t, cm.SetThreadSubscription(ctx, user.GetID(), channel.ID, 3))
		require.ErrorIs(t, cm.SetThreadSubscription(ctx, uuid.Nil, channel.ID, 2), repository.ErrNilID)

		select {
		case ev := <-sub.Receiver:
			t.Fatalf("unexpected event: %+v", ev)
		default:
		}
	})
}

func TestChannelService_SetThreadSubscriptionDefaultEvents(t *testing.T) {
	t.Parallel()

	checkEvent := func(t *testing.T, previous, next int, wantEvent bool) {
		t.Helper()

		base, _, _, user := setupWithUser(t, common, false)
		repo := *base.(*Repository)

		// 並列テストのイベントが混ざらないようにHubを分離する。
		repo.hub = hub.New()
		defer repo.hub.Close()

		ctx := context.Background()
		channel := mustMakeChannel(t, &repo, rand)
		cm := newTestChannelManager(t, &repo)
		require.NoError(t, cm.SetThreadSubscriptionDefault(ctx, user.GetID(), channel.ID, previous))

		sub := repo.hub.Subscribe(8, event.ThreadSubscribersChanged, event.ThreadDefaultSubscribersChanged, event.ChannelSubscribersChanged)

		require.NoError(t, cm.SetThreadSubscriptionDefault(ctx, user.GetID(), channel.ID, next))

		settings, err := repo.GetThreadSubscriptionDefaults(ctx, user.GetID())
		require.NoError(t, err)
		if next == -1 {
			assert.Empty(t, settings)
		} else {
			require.Len(t, settings, 1)
			assert.Equal(t, model.ChannelSubscribeLevel(next), settings[0].Level)
		}

		if wantEvent {
			select {
			case ev := <-sub.Receiver:
				assert.Equal(t, event.ThreadDefaultSubscribersChanged, ev.Name)
				assert.Equal(t, hub.Fields{"channel_id": channel.ID, "subscriber_ids": []uuid.UUID{user.GetID()}}, ev.Fields)
			default:
				t.Fatal("subscription event was not published")
			}
		}

		select {
		case ev := <-sub.Receiver:
			t.Fatalf("unexpected event: %+v", ev)
		default:
		}
	}

	t.Run("Inherit to Inherit does not publish event", func(t *testing.T) {
		t.Parallel()
		checkEvent(t, -1, -1, false)
	})

	t.Run("Inherit to None publishes event", func(t *testing.T) {
		t.Parallel()
		checkEvent(t, -1, 0, true)
	})

	t.Run("Inherit to Mark publishes event", func(t *testing.T) {
		t.Parallel()
		checkEvent(t, -1, 1, true)
	})

	t.Run("Inherit to Notify publishes event", func(t *testing.T) {
		t.Parallel()
		checkEvent(t, -1, 2, true)
	})

	t.Run("None to Inherit publishes event", func(t *testing.T) {
		t.Parallel()
		checkEvent(t, 0, -1, true)
	})

	t.Run("None to None does not publish event", func(t *testing.T) {
		t.Parallel()
		checkEvent(t, 0, 0, false)
	})

	t.Run("None to Mark does not publish event", func(t *testing.T) {
		t.Parallel()
		checkEvent(t, 0, 1, false)
	})

	t.Run("None to Notify publishes event", func(t *testing.T) {
		t.Parallel()
		checkEvent(t, 0, 2, true)
	})

	t.Run("Mark to Inherit publishes event", func(t *testing.T) {
		t.Parallel()
		checkEvent(t, 1, -1, true)
	})

	t.Run("Mark to None does not publish event", func(t *testing.T) {
		t.Parallel()
		checkEvent(t, 1, 0, false)
	})

	t.Run("Mark to Mark does not publish event", func(t *testing.T) {
		t.Parallel()
		checkEvent(t, 1, 1, false)
	})

	t.Run("Mark to Notify publishes event", func(t *testing.T) {
		t.Parallel()
		checkEvent(t, 1, 2, true)
	})

	t.Run("Notify to Inherit publishes event", func(t *testing.T) {
		t.Parallel()
		checkEvent(t, 2, -1, true)
	})

	t.Run("Notify to None publishes event", func(t *testing.T) {
		t.Parallel()
		checkEvent(t, 2, 0, true)
	})

	t.Run("Notify to Mark publishes event", func(t *testing.T) {
		t.Parallel()
		checkEvent(t, 2, 1, true)
	})

	t.Run("Notify to Notify does not publish event", func(t *testing.T) {
		t.Parallel()
		checkEvent(t, 2, 2, false)
	})

	t.Run("Invalid writes do not publish events", func(t *testing.T) {
		t.Parallel()
		base, _, _, user := setupWithUser(t, common, false)
		repo := *base.(*Repository)
		repo.hub = hub.New()
		defer repo.hub.Close()

		ctx := context.Background()
		channel := mustMakeChannel(t, &repo, rand)
		cm := newTestChannelManager(t, &repo)

		sub := repo.hub.Subscribe(8, event.ThreadSubscribersChanged, event.ThreadDefaultSubscribersChanged, event.ChannelSubscribersChanged)

		require.Error(t, cm.SetThreadSubscriptionDefault(ctx, user.GetID(), channel.ID, -2))
		require.Error(t, cm.SetThreadSubscriptionDefault(ctx, user.GetID(), channel.ID, 3))
		require.ErrorIs(t, cm.SetThreadSubscriptionDefault(ctx, uuid.Nil, channel.ID, 2), repository.ErrNilID)

		select {
		case ev := <-sub.Receiver:
			t.Fatalf("unexpected event: %+v", ev)
		default:
		}
	})
}

func TestChannelService_ChangeThreadSubscriptionEvents(t *testing.T) {
	t.Parallel()

	checkEvent := func(t *testing.T, previous, next int, wantEvent bool) {
		t.Helper()

		base, _, _, user := setupWithUser(t, common, false)
		repo := *base.(*Repository)
		repo.hub = hub.New()
		defer repo.hub.Close()

		ctx := context.Background()
		parent := mustMakeChannel(t, &repo, rand)
		message := mustMakeMessage(t, &repo, user.GetID(), parent.ID)
		thread, err := repo.CreateThread(ctx, model.Channel{
			Name: "thread", ParentID: parent.ID, CreatorID: user.GetID(), UpdaterID: user.GetID(),
		}, model.Thread{MessageID: message.ID})
		require.NoError(t, err)
		cm := newTestChannelManager(t, &repo)
		require.NoError(t, cm.SetThreadSubscriptionDefault(ctx, user.GetID(), parent.ID, 2))
		require.NoError(t, cm.SetThreadSubscription(ctx, user.GetID(), thread.ChannelID, previous))

		sub := repo.hub.Subscribe(8, event.ThreadSubscribersChanged, event.ChannelSubscribersChanged)

		var on, off []uuid.UUID
		if next == 0 {
			off = []uuid.UUID{user.GetID()}
		} else {
			on = []uuid.UUID{user.GetID()}
		}
		err = cm.EditChannelSubscribers(ctx, thread.ChannelID, on, off, user.GetID())
		require.NoError(t, err)

		if wantEvent {
			select {
			case ev := <-sub.Receiver:
				assert.Equal(t, event.ThreadSubscribersChanged, ev.Name)
				assert.Equal(t, hub.Fields{"channel_id": thread.ChannelID, "subscriber_ids": []uuid.UUID{user.GetID()}}, ev.Fields)
			default:
				t.Fatal("subscription event was not published")
			}
		}

		select {
		case ev := <-sub.Receiver:
			t.Fatalf("unexpected event: %+v", ev)
		default:
		}
	}

	t.Run("Pin inherited notification publishes event", func(t *testing.T) {
		t.Parallel()
		checkEvent(t, -1, 2, true)
	})

	t.Run("Unchanged notification does not publish event", func(t *testing.T) {
		t.Parallel()
		checkEvent(t, 2, 2, false)
	})

	t.Run("Disable notification publishes event", func(t *testing.T) {
		t.Parallel()
		checkEvent(t, 2, 0, true)
	})

	t.Run("Unchanged none does not publish event", func(t *testing.T) {
		t.Parallel()
		checkEvent(t, 0, 0, false)
	})

	t.Run("Enable notification publishes event", func(t *testing.T) {
		t.Parallel()
		checkEvent(t, 0, 2, true)
	})
}

func TestChannelService_ChangeThreadSubscriptionEventUsers(t *testing.T) {
	t.Parallel()

	base, _, _, creator := setupWithUser(t, common, false)
	repo := *base.(*Repository)
	repo.hub = hub.New()
	defer repo.hub.Close()

	ctx := context.Background()
	parent := mustMakeChannel(t, &repo, rand)
	message := mustMakeMessage(t, &repo, creator.GetID(), parent.ID)
	thread, err := repo.CreateThread(ctx, model.Channel{
		Name: "thread", ParentID: parent.ID, CreatorID: creator.GetID(), UpdaterID: creator.GetID(),
	}, model.Thread{MessageID: message.ID})
	require.NoError(t, err)

	cm := newTestChannelManager(t, &repo)
	inherited := mustMakeUser(t, &repo, rand, false).GetID()
	unchanged := mustMakeUser(t, &repo, rand, false).GetID()
	removed := mustMakeUser(t, &repo, rand, false).GetID()
	require.NoError(t, cm.SetThreadSubscriptionDefault(ctx, inherited, parent.ID, 2))
	require.NoError(t, cm.SetThreadSubscription(ctx, unchanged, thread.ChannelID, 2))
	require.NoError(t, cm.SetThreadSubscription(ctx, removed, thread.ChannelID, 2))

	sub := repo.hub.Subscribe(8, event.ThreadSubscribersChanged, event.ChannelSubscribersChanged)

	err = cm.EditChannelSubscribers(ctx, thread.ChannelID, []uuid.UUID{inherited, unchanged}, []uuid.UUID{removed}, creator.GetID())
	require.NoError(t, err)
	cm.Wait()
	records, _, err := cm.GetChannelEvents(ctx, thread.ChannelID, channel.EventsQuery{})
	require.NoError(t, err)
	require.Len(t, records, 1)
	detail, err := json.Marshal(records[0].Detail)
	require.NoError(t, err)
	assert.JSONEq(t, fmt.Sprintf(`{"userId":"%s","on":[],"off":["%s"]}`, creator.GetID(), removed), string(detail))
	select {
	case ev := <-sub.Receiver:
		assert.Equal(t, event.ThreadSubscribersChanged, ev.Name)
		assert.Equal(t, thread.ChannelID, ev.Fields["channel_id"])
		assert.ElementsMatch(t, []uuid.UUID{inherited, removed}, ev.Fields["subscriber_ids"])
	default:
		t.Fatal("subscription event was not published")
	}

	select {
	case ev := <-sub.Receiver:
		t.Fatalf("unexpected event: %+v", ev)
	default:
	}
}
