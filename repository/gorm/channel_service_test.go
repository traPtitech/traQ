package gorm

import (
	"context"
	"encoding/json"
	"errors"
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
	"github.com/traPtitech/traQ/utils/optional"
)

func newTestChannelManager(t *testing.T, r *Repository, h *hub.Hub) channel.Manager {
	t.Helper()
	cm, err := channel.InitChannelManager(r, zap.NewNop(), NewTransactionManager(r.db), h, message.NewCache(r))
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
		h := hub.New()
		defer h.Close()

		ctx := context.Background()
		channel := mustMakeChannel(t, &repo, rand)
		cm := newTestChannelManager(t, &repo, h)
		require.NoError(t, cm.SetThreadSubscription(ctx, user.GetID(), channel.ID, previous))

		sub := h.Subscribe(8, event.ThreadSubscribersChanged, event.ThreadDefaultSubscribersChanged, event.ChannelSubscribersChanged)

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
		h := hub.New()
		defer h.Close()

		ctx := context.Background()
		channel := mustMakeChannel(t, &repo, rand)
		cm := newTestChannelManager(t, &repo, h)

		sub := h.Subscribe(8, event.ThreadSubscribersChanged, event.ThreadDefaultSubscribersChanged, event.ChannelSubscribersChanged)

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
		h := hub.New()
		defer h.Close()

		ctx := context.Background()
		channel := mustMakeChannel(t, &repo, rand)
		cm := newTestChannelManager(t, &repo, h)
		require.NoError(t, cm.SetThreadSubscriptionDefault(ctx, user.GetID(), channel.ID, previous))

		sub := h.Subscribe(8, event.ThreadSubscribersChanged, event.ThreadDefaultSubscribersChanged, event.ChannelSubscribersChanged)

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
		h := hub.New()
		defer h.Close()

		ctx := context.Background()
		channel := mustMakeChannel(t, &repo, rand)
		cm := newTestChannelManager(t, &repo, h)

		sub := h.Subscribe(8, event.ThreadSubscribersChanged, event.ThreadDefaultSubscribersChanged, event.ChannelSubscribersChanged)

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
		h := hub.New()
		defer h.Close()

		ctx := context.Background()
		parent := mustMakeChannel(t, &repo, rand)
		message := mustMakeMessage(t, &repo, user.GetID(), parent.ID)
		thread, err := createThreadInTx(ctx, &repo, model.Channel{
			Name: "thread", ParentID: parent.ID, CreatorID: user.GetID(), UpdaterID: user.GetID(),
		}, model.Thread{MessageID: message.ID})
		require.NoError(t, err)
		cm := newTestChannelManager(t, &repo, h)
		require.NoError(t, cm.SetThreadSubscriptionDefault(ctx, user.GetID(), parent.ID, 2))
		require.NoError(t, cm.SetThreadSubscription(ctx, user.GetID(), thread.ChannelID, previous))

		sub := h.Subscribe(8, event.ThreadSubscribersChanged, event.ChannelSubscribersChanged)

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
	h := hub.New()
	defer h.Close()

	ctx := context.Background()
	parent := mustMakeChannel(t, &repo, rand)
	message := mustMakeMessage(t, &repo, creator.GetID(), parent.ID)
	thread, err := createThreadInTx(ctx, &repo, model.Channel{
		Name: "thread", ParentID: parent.ID, CreatorID: creator.GetID(), UpdaterID: creator.GetID(),
	}, model.Thread{MessageID: message.ID})
	require.NoError(t, err)

	cm := newTestChannelManager(t, &repo, h)
	inherited := mustMakeUser(t, &repo, rand, false).GetID()
	unchanged := mustMakeUser(t, &repo, rand, false).GetID()
	removed := mustMakeUser(t, &repo, rand, false).GetID()
	require.NoError(t, cm.SetThreadSubscriptionDefault(ctx, inherited, parent.ID, 2))
	require.NoError(t, cm.SetThreadSubscription(ctx, unchanged, thread.ChannelID, 2))
	require.NoError(t, cm.SetThreadSubscription(ctx, removed, thread.ChannelID, 2))

	sub := h.Subscribe(8, event.ThreadSubscribersChanged, event.ChannelSubscribersChanged)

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

func TestChannelService_CreateThreadSubscriptions(t *testing.T) {
	t.Parallel()

	checkSubscription := func(t *testing.T, creatorDefault, authorDefault, parentLevel int, forced, sameUser, creatorMarked, authorMarked bool) {
		t.Helper()

		base, _, _, creator, parent := setupWithUserAndChannel(t, common, false)
		repo := *base.(*Repository)
		h := hub.New()
		defer h.Close()

		ctx := context.Background()

		author := creator
		if !sameUser {
			author = mustMakeUser(t, &repo, rand, false)
		}
		require.NoError(t, getDB(&repo).Model(parent).Update("is_forced", forced).Error)

		wantChanged := make([]uuid.UUID, 0, 2)
		users := []uuid.UUID{creator.GetID()}
		defaults := []int{creatorDefault}
		marked := []bool{creatorMarked}
		if !sameUser {
			users = append(users, author.GetID())
			defaults = append(defaults, authorDefault)
			marked = append(marked, authorMarked)
		}

		for i, id := range users {
			_, _, err := changeChannelSubscriptionInTx(ctx, &repo, parent.ID, repository.ChangeChannelSubscriptionArgs{
				Subscription: map[uuid.UUID]model.ChannelSubscribeLevel{id: model.ChannelSubscribeLevel(parentLevel)},
			})
			require.NoError(t, err)

			// -2 は未設定、-1 は明示的な継承レコードも検証する。
			if defaults[i] >= -1 {
				require.NoError(t, getDB(&repo).Create(&model.UserThreadSubscriptionDefault{
					UserID: id, ChannelID: parent.ID, Level: model.ChannelSubscribeLevel(defaults[i]),
				}).Error)
			}
			if marked[i] {
				wantChanged = append(wantChanged, id)
			}
		}

		message := mustMakeMessage(t, &repo, author.GetID(), parent.ID)
		sub := h.Subscribe(8, event.ThreadCreated, event.ThreadSubscribersChanged,
			event.ThreadDefaultSubscribersChanged, event.ChannelSubscribersChanged)

		cm := newTestChannelManager(t, &repo, h)
		thread, err := cm.CreateThreadChannel(ctx, "thread", message.ID, creator.GetID())
		require.NoError(t, err)

		for i, id := range users {
			setting, err := repo.GetThreadSubscription(ctx, id, thread.ChannelID)
			if marked[i] {
				require.NoError(t, err)
				assert.Equal(t, model.ChannelSubscribeLevelMark, setting.Level)
			} else {
				assert.ErrorIs(t, err, repository.ErrNotFound)
			}
		}

		select {
		case ev := <-sub.Receiver:
			assert.Equal(t, event.ThreadCreated, ev.Name)
			assert.Equal(t, hub.Fields{"channel_id": thread.ChannelID, "thread": thread.Channel}, ev.Fields)
		default:
			t.Fatal("thread creation event was not published")
		}

		if len(wantChanged) > 0 {
			select {
			case ev := <-sub.Receiver:
				assert.Equal(t, event.ThreadSubscribersChanged, ev.Name)
				assert.Equal(t, thread.ChannelID, ev.Fields["channel_id"])
				assert.ElementsMatch(t, wantChanged, ev.Fields["subscriber_ids"])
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

	t.Run("No subscription", func(t *testing.T) {
		t.Parallel()
		checkSubscription(t, -2, -2, 0, false, false, true, true)
	})

	t.Run("Inherit parent none", func(t *testing.T) {
		t.Parallel()
		checkSubscription(t, -1, -1, 0, false, false, true, true)
	})

	t.Run("Inherit parent mark", func(t *testing.T) {
		t.Parallel()
		checkSubscription(t, -1, -1, 1, false, false, false, false)
	})

	t.Run("Inherit parent notify", func(t *testing.T) {
		t.Parallel()
		checkSubscription(t, -1, -1, 2, false, false, false, false)
	})

	t.Run("Inherit default mark", func(t *testing.T) {
		t.Parallel()
		checkSubscription(t, 1, 1, 0, false, false, false, false)
	})

	t.Run("Inherit default notify", func(t *testing.T) {
		t.Parallel()
		checkSubscription(t, 2, 2, 0, false, false, false, false)
	})

	t.Run("Default none overrides parent mark", func(t *testing.T) {
		t.Parallel()
		checkSubscription(t, 0, 0, 1, false, false, true, true)
	})

	t.Run("Default none overrides parent notification", func(t *testing.T) {
		t.Parallel()
		checkSubscription(t, 0, 0, 2, false, false, true, true)
	})

	t.Run("Default mark overrides parent notification", func(t *testing.T) {
		t.Parallel()
		checkSubscription(t, 1, 1, 2, false, false, false, false)
	})

	t.Run("Inherit forced notification", func(t *testing.T) {
		t.Parallel()
		checkSubscription(t, -1, -1, 0, true, false, false, false)
	})

	t.Run("No default inherits forced notification", func(t *testing.T) {
		t.Parallel()
		checkSubscription(t, -2, -2, 0, true, false, false, false)
	})

	t.Run("Default none overrides forced notification", func(t *testing.T) {
		t.Parallel()
		checkSubscription(t, 0, 0, 0, true, false, true, true)
	})

	t.Run("Default mark overrides forced notification", func(t *testing.T) {
		t.Parallel()
		checkSubscription(t, 1, 1, 0, true, false, false, false)
	})

	t.Run("Default notify preserves forced notification", func(t *testing.T) {
		t.Parallel()
		checkSubscription(t, 2, 2, 0, true, false, false, false)
	})

	t.Run("Only creator needs mark", func(t *testing.T) {
		t.Parallel()
		checkSubscription(t, 0, 2, 2, false, false, true, false)
	})

	t.Run("Only author needs mark", func(t *testing.T) {
		t.Parallel()
		checkSubscription(t, 1, 0, 2, false, false, false, true)
	})

	t.Run("Creator is author", func(t *testing.T) {
		t.Parallel()
		checkSubscription(t, -2, -2, 0, false, true, true, true)
	})
}

func TestChannelService_ThreadParent(t *testing.T) {
	t.Parallel()
	t.Run("parent message update event", func(t *testing.T) {
		t.Parallel()

		base, _, _, user, parent := setupWithUserAndChannel(t, common, false)
		repo := *base.(*Repository)
		h := hub.New()
		defer h.Close()

		ctx := context.Background()
		message := mustMakeMessage(t, &repo, user.GetID(), parent.ID)
		oldMessage, err := repo.GetMessageByID(ctx, message.ID)
		require.NoError(t, err)
		sub := h.Subscribe(2, event.MessageUpdated)
		cm := newTestChannelManager(t, &repo, h)
		thread, err := cm.CreateThreadChannel(ctx, "thread", message.ID, user.GetID())
		require.NoError(t, err)

		newMessage, err := repo.GetMessageByID(ctx, message.ID)
		require.NoError(t, err)

		select {
		case ev := <-sub.Receiver:
			assert.Equal(t, event.MessageUpdated, ev.Name)
			assert.Equal(t, message.ID, ev.Fields["message_id"])
			assert.Equal(t, newMessage, ev.Fields["message"])
			assert.Equal(t, oldMessage, ev.Fields["old_message"])
			assert.Nil(t, ev.Fields["old_message"].(*model.Message).Thread)

			updated := ev.Fields["message"].(*model.Message)
			require.NotNil(t, updated.Thread)
			assert.Equal(t, thread.ChannelID, updated.Thread.ChannelID)
		default:
			t.Fatal("parent message update event was not published")
		}

		_, err = cm.CreateThreadChannel(ctx, "other", message.ID, user.GetID())
		require.ErrorIs(t, err, channel.ErrThreadConflicts)
		select {
		case ev := <-sub.Receiver:
			t.Fatalf("unexpected event after failed thread creation: %+v", ev)
		default:
		}
	})
}

func TestChannelService_ThreadUpdates(t *testing.T) {
	r, _, _, u, parent := setupWithUserAndChannel(t, common2, false)
	uid := u.GetID()
	msg := mustMakeMessage(t, r, uid, parent.ID)
	tx := NewTransactionManager(getDB(r))
	h := hub.New()
	defer h.Close()
	cache := message.NewCache(r)
	cm, err := channel.InitChannelManager(r, zap.NewNop(), tx, h, cache)
	require.NoError(t, err)
	defer cm.Wait()
	ctx := t.Context()
	_, err = cache.Get(ctx, msg.ID)
	require.NoError(t, err)
	sub := h.Subscribe(16, event.ThreadCreated, event.MessageUpdated, event.ThreadSubscribersChanged, event.ThreadUpdated, event.ChannelUpdated, event.ThreadDefaultSubscribersChanged)

	thread, err := cm.CreateThreadChannel(ctx, "discussion", msg.ID, uid)
	require.NoError(t, err)
	id := thread.ChannelID
	require.Len(t, sub.Receiver, 3)
	for _, topic := range []string{event.ThreadCreated, event.MessageUpdated, event.ThreadSubscribersChanged} {
		require.Equal(t, topic, (<-sub.Receiver).Name)
	}
	fresh, err := cache.Get(ctx, msg.ID)
	require.NoError(t, err)
	require.Equal(t, optional.From(id), fresh.GetThreadID())
	public, err := cm.GetChannel(ctx, parent.ID)
	require.NoError(t, err)
	require.EqualValues(t, 1, public.VisibleThreadCount)

	subscribe := func(inner context.Context) error {
		require.NoError(t, cm.SetThreadSubscription(inner, uid, id, 2))
		require.NoError(t, cm.SetThreadSubscriptionDefault(inner, uid, parent.ID, 2))
		level, err := cm.GetThreadSubscriptionLevel(inner, uid, id)
		require.NoError(t, err)
		require.Equal(t, 2, level)
		require.Empty(t, sub.Receiver)
		return nil
	}
	require.ErrorIs(t, tx.WithinTransaction(ctx, func(inner context.Context) error {
		require.NoError(t, subscribe(inner))
		return context.Canceled
	}), context.Canceled)
	require.Empty(t, sub.Receiver)
	level, err := cm.GetThreadSubscriptionLevel(ctx, uid, id)
	require.NoError(t, err)
	require.Equal(t, 1, level)
	require.NoError(t, tx.WithinTransaction(ctx, subscribe))
	require.Len(t, sub.Receiver, 2)
	require.Equal(t, event.ThreadSubscribersChanged, (<-sub.Receiver).Name)
	require.Equal(t, event.ThreadDefaultSubscribersChanged, (<-sub.Receiver).Name)
	for _, args := range []channel.UpdateThreadArgs{
		{Name: optional.From("renamed")}, {Archived: optional.From(true)}, {Archived: optional.From(false)},
	} {
		require.NoError(t, cm.UpdateThread(ctx, id, args))
		require.Len(t, sub.Receiver, 1)
		require.Equal(t, hub.Message{Name: event.ThreadUpdated, Fields: hub.Fields{"channel_id": id}}, <-sub.Receiver)
	}
	require.ErrorIs(t, cm.UpdateThread(ctx, mustGenerateUUID(false), channel.UpdateThreadArgs{}), channel.ErrChannelNotFound)
	require.Empty(t, sub.Receiver)
}

func TestChannelService_DMAndSubscriptionRollback(t *testing.T) {
	base, _, _, u, parent := setupWithUserAndChannel(t, common2, false)
	r := base.(*Repository)
	h := hub.New()
	defer h.Close()
	cm := newTestChannelManager(t, r, h)
	uid := u.GetID()
	ctx := t.Context()
	tx := NewTransactionManager(r.db)
	sub := h.Subscribe(32, event.ChannelCreated, event.ChannelSubscribersChanged)
	var dmID uuid.UUID
	abort := errors.New("rollback")
	err := tx.WithinTransaction(ctx, func(inner context.Context) error {
		dm, err := cm.GetDMChannel(inner, uid, uid)
		require.NoError(t, err)
		dmID = dm.ID
		again, err := cm.GetDMChannel(inner, uid, uid)
		require.NoError(t, err)
		require.Equal(t, dm.ID, again.ID)
		require.NoError(t, cm.SetChannelSubscribers(inner, parent.ID, []uuid.UUID{uid}, uid))
		require.Empty(t, sub.Receiver)
		return abort
	})
	require.ErrorIs(t, err, abort)
	require.Empty(t, sub.Receiver)
	_, err = r.GetChannel(ctx, dmID)
	require.ErrorIs(t, err, repository.ErrNotFound)
}

func TestChannelService_PublicChannelUpdates(t *testing.T) {
	base, _, _, u, parent := setupWithUserAndChannel(t, common2, false)
	h := hub.New()
	defer h.Close()
	cm := newTestChannelManager(t, base.(*Repository), h)
	uid := u.GetID()
	ctx := t.Context()
	sub := h.Subscribe(32, event.ChannelCreated, event.ChannelUpdated, event.ChannelTopicUpdated, event.ChannelSubscribersChanged)

	child, err := cm.CreatePublicChannel(ctx, "child", parent.ID, uid)
	require.NoError(t, err)
	require.NoError(t, cm.UpdateChannel(ctx, child.ID, channel.UpdateChannelArgs{UpdaterID: uid, Topic: optional.From("topic")}))
	require.NoError(t, cm.SetChannelSubscribers(ctx, child.ID, []uuid.UUID{uid}, uid))
	require.NoError(t, cm.ArchiveChannel(ctx, parent.ID, uid))
	cm.Wait()
	require.Len(t, sub.Receiver, 6)
	for i, topic := range []string{event.ChannelCreated, event.ChannelUpdated, event.ChannelTopicUpdated, event.ChannelSubscribersChanged, event.ChannelUpdated, event.ChannelUpdated} {
		ev := <-sub.Receiver
		require.Equal(t, topic, ev.Name)
		switch i {
		case 0:
			require.Equal(t, child.ID, ev.Fields["channel_id"])
		case 2:
			require.Equal(t, "topic", ev.Fields["topic"])
		case 3:
			require.Equal(t, []uuid.UUID{uid}, ev.Fields["subscriber_ids"])
		}
	}
	require.True(t, cm.PublicChannelTree(ctx).IsArchivedChannel(child.ID))
	require.True(t, cm.PublicChannelTree(ctx).IsArchivedChannel(parent.ID))
	require.NoError(t, cm.ArchiveChannel(ctx, parent.ID, uid))
	require.Empty(t, sub.Receiver)
	require.NoError(t, cm.UnarchiveChannel(ctx, parent.ID, uid))
	require.Len(t, sub.Receiver, 1)
	require.Equal(t, event.ChannelUpdated, (<-sub.Receiver).Name)
}

// アーカイブが先なら作成を拒否し、作成が先なら子もアーカイブする。
func TestChannelService_ArchiveWhileCreatingChild(t *testing.T) {
	base, _, _, u, parent := setupWithUserAndChannel(t, common2, false)
	r := base.(*Repository)
	h := hub.New()
	defer h.Close()
	cm := newTestChannelManager(t, r, h)
	ctx := t.Context()
	start := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		<-start
		done <- cm.ArchiveChannel(ctx, parent.ID, u.GetID())
	}()
	close(start)
	child, err := cm.CreatePublicChannel(ctx, "child", parent.ID, u.GetID())
	require.NoError(t, <-done)
	require.True(t, cm.PublicChannelTree(ctx).IsArchivedChannel(parent.ID))
	if errors.Is(err, channel.ErrChannelArchived) {
		require.Nil(t, child)
		return
	}
	require.NoError(t, err)
	require.True(t, cm.PublicChannelTree(ctx).IsArchivedChannel(child.ID))
	stored, err := r.GetChannel(ctx, child.ID)
	require.NoError(t, err)
	require.True(t, stored.IsArchived())
}
