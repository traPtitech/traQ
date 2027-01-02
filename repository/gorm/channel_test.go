package gorm

import (
	"context"
	"fmt"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/leandro-lugaresi/hub"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/traPtitech/traQ/event"
	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/repository"
	"github.com/traPtitech/traQ/utils/optional"
)

func TestGormRepository_UpdateChannel(t *testing.T) {
	t.Parallel()
	repo, _, _, user := setupWithUser(t, common, false)

	cases := []repository.UpdateChannelArgs{
		{
			UpdaterID: user.GetID(),
			Topic:     optional.From("test"),
		},
		{
			UpdaterID: user.GetID(),
			Topic:     optional.From(""),
		},
		{
			UpdaterID:          user.GetID(),
			Visibility:         optional.From(true),
			ForcedNotification: optional.From(true),
		},
		{
			UpdaterID:          user.GetID(),
			Visibility:         optional.From(true),
			ForcedNotification: optional.From(false),
		},
		{
			UpdaterID:          user.GetID(),
			Visibility:         optional.From(false),
			ForcedNotification: optional.From(true),
		},
		{
			UpdaterID:          user.GetID(),
			Visibility:         optional.From(false),
			ForcedNotification: optional.From(false),
		},
	}

	for i, v := range cases {
		v := v
		i := i
		t.Run(fmt.Sprintf("Case%d", i), func(t *testing.T) {
			t.Parallel()
			ch := mustMakeChannel(t, repo, rand)
			changed, err := repo.UpdateChannel(context.TODO(), ch.ID, v)
			if assert.NoError(t, err) {
				ch, err := repo.GetChannel(context.TODO(), ch.ID)
				require.NoError(t, err)
				assert.EqualValues(t, ch, changed)
			}
		})
	}
}

func TestRepositoryImpl_ArchiveChannelsConcurrently(t *testing.T) {
	t.Parallel()
	repo, assert, _ := setup(t, common)
	a := mustMakeChannel(t, repo, rand)
	b := mustMakeChannel(t, repo, rand)
	orders := [][]uuid.UUID{{a.ID, b.ID}, {b.ID, a.ID}}
	changed := make([][]uuid.UUID, len(orders))
	runConcurrently(len(orders), func(i int) {
		chs, err := repo.ArchiveChannels(t.Context(), orders[i])
		assert.NoError(err)
		for _, ch := range chs {
			assert.False(ch.IsVisible)
			changed[i] = append(changed[i], ch.ID)
		}
		if len(chs) > 0 {
			assert.Equal(orders[i], changed[i])
		}
	})
	assert.ElementsMatch(orders[0], append(changed[0], changed[1]...))
}

func TestRepositoryImpl_GetChannel(t *testing.T) {
	t.Parallel()
	repo, _, _ := setup(t, common)
	channel := mustMakeChannel(t, repo, rand)

	t.Run("Exists", func(t *testing.T) {
		t.Parallel()
		assert := assert.New(t)
		ch, err := repo.GetChannel(context.TODO(), channel.ID)
		if assert.NoError(err) {
			assert.Equal(channel.ID, ch.ID)
			assert.Equal(channel.Name, ch.Name)
		}
	})

	t.Run("NotExists", func(t *testing.T) {
		_, err := repo.GetChannel(context.TODO(), uuid.Nil)
		assert.Error(t, err)
	})
}

func TestGormRepository_ChangeChannelSubscription(t *testing.T) {
	t.Parallel()
	repo, _, _ := setup(t, common)

	t.Run("Nil ID", func(t *testing.T) {
		t.Parallel()
		assert := assert.New(t)

		_, _, err := repo.ChangeChannelSubscription(context.TODO(), uuid.Nil, repository.ChangeChannelSubscriptionArgs{})
		assert.EqualError(err, repository.ErrNilID.Error())
	})

	t.Run("Success (UUIDv4)", func(t *testing.T) {
		t.Parallel()
		assert := assert.New(t)
		ch := mustMakeChannel(t, repo, rand)
		user1 := mustMakeUser(t, repo, rand, true)
		user2 := mustMakeUser(t, repo, rand, true)

		args := repository.ChangeChannelSubscriptionArgs{
			Subscription: map[uuid.UUID]model.ChannelSubscribeLevel{
				user1.GetID():           model.ChannelSubscribeLevelMarkAndNotify,
				user2.GetID():           model.ChannelSubscribeLevelMarkAndNotify,
				uuid.Must(uuid.NewV4()): model.ChannelSubscribeLevelMarkAndNotify,
				uuid.Must(uuid.NewV7()): model.ChannelSubscribeLevelMarkAndNotify,
			},
		}
		_, _, err := repo.ChangeChannelSubscription(context.TODO(), ch.ID, args)
		if assert.NoError(err) {
			assert.Equal(2, count(t, getDB(repo).Model(model.UserSubscribeChannel{}).Where(&model.UserSubscribeChannel{ChannelID: ch.ID})))
		}

		args = repository.ChangeChannelSubscriptionArgs{
			Subscription: map[uuid.UUID]model.ChannelSubscribeLevel{
				user1.GetID():           model.ChannelSubscribeLevelMarkAndNotify,
				user2.GetID():           model.ChannelSubscribeLevelNone,
				uuid.Must(uuid.NewV4()): model.ChannelSubscribeLevelNone,
				uuid.Must(uuid.NewV7()): model.ChannelSubscribeLevelNone,
			},
		}
		_, _, err = repo.ChangeChannelSubscription(context.TODO(), ch.ID, args)
		if assert.NoError(err) {
			assert.Equal(1, count(t, getDB(repo).Model(model.UserSubscribeChannel{}).Where(&model.UserSubscribeChannel{ChannelID: ch.ID})))
		}
	})

	t.Run("Success (UUIDv7)", func(t *testing.T) {
		t.Parallel()
		assert := assert.New(t)
		ch := mustMakeChannel(t, repo, rand)
		user1 := mustMakeUser(t, repo, rand, false)
		user2 := mustMakeUser(t, repo, rand, false)

		args := repository.ChangeChannelSubscriptionArgs{
			Subscription: map[uuid.UUID]model.ChannelSubscribeLevel{
				user1.GetID():           model.ChannelSubscribeLevelMarkAndNotify,
				user2.GetID():           model.ChannelSubscribeLevelMarkAndNotify,
				uuid.Must(uuid.NewV4()): model.ChannelSubscribeLevelMarkAndNotify,
				uuid.Must(uuid.NewV7()): model.ChannelSubscribeLevelMarkAndNotify,
			},
		}
		_, _, err := repo.ChangeChannelSubscription(context.TODO(), ch.ID, args)
		if assert.NoError(err) {
			assert.Equal(2, count(t, getDB(repo).Model(model.UserSubscribeChannel{}).Where(&model.UserSubscribeChannel{ChannelID: ch.ID})))
		}

		args = repository.ChangeChannelSubscriptionArgs{
			Subscription: map[uuid.UUID]model.ChannelSubscribeLevel{
				user1.GetID():           model.ChannelSubscribeLevelMarkAndNotify,
				user2.GetID():           model.ChannelSubscribeLevelNone,
				uuid.Must(uuid.NewV4()): model.ChannelSubscribeLevelNone,
				uuid.Must(uuid.NewV7()): model.ChannelSubscribeLevelNone,
			},
		}
		_, _, err = repo.ChangeChannelSubscription(context.TODO(), ch.ID, args)
		if assert.NoError(err) {
			assert.Equal(1, count(t, getDB(repo).Model(model.UserSubscribeChannel{}).Where(&model.UserSubscribeChannel{ChannelID: ch.ID})))
		}
	})
}

func TestGormRepository_ChangeChannelSubscriptionEvents(t *testing.T) {
	t.Parallel()

	base, _, _, user, ch := setupWithUserAndChannel(t, common, false)
	uid := user.GetID()
	other := mustMakeUser(t, base, rand, true).GetID()

	// 並列実行中の他のテストからイベントが混ざるのを防ぐ。
	repo := *base.(*Repository)
	repo.hub = hub.New()
	defer repo.hub.Close()

	settings := repo.hub.Subscribe(4, event.SubscriptionChanged)
	subscribers := repo.hub.Subscribe(4, event.ChannelSubscribersChanged)

	change := func(levels map[uuid.UUID]model.ChannelSubscribeLevel, keepOff bool, changed, notificationChanged []uuid.UUID) {
		t.Helper()

		_, _, err := repo.ChangeChannelSubscription(t.Context(), ch.ID, repository.ChangeChannelSubscriptionArgs{
			Subscription: levels,
			KeepOffLevel: keepOff,
		})
		require.NoError(t, err)

		if len(changed) > 0 {
			require.Len(t, settings.Receiver, 1)
			p := event.MustPayload[event.SubscriptionChangedPayload]((<-settings.Receiver).Fields)
			assert.Equal(t, ch.ID, p.ChannelID)
			assert.Equal(t, event.SubscriptionTypeChannel, p.Type)
			assert.ElementsMatch(t, changed, p.UserIDs)
		} else {
			assert.Empty(t, settings.Receiver)
		}

		if len(notificationChanged) > 0 {
			require.Len(t, subscribers.Receiver, 1)
			p := event.MustPayload[event.ChannelSubscribersChangedPayload]((<-subscribers.Receiver).Fields)
			assert.Equal(t, ch.ID, p.ChannelID)
			assert.ElementsMatch(t, notificationChanged, p.SubscriberIDs)
		} else {
			assert.Empty(t, subscribers.Receiver)
		}
	}

	mark := map[uuid.UUID]model.ChannelSubscribeLevel{uid: model.ChannelSubscribeLevelMark}
	none := map[uuid.UUID]model.ChannelSubscribeLevel{uid: model.ChannelSubscribeLevelNone}
	change(mark, false, []uuid.UUID{uid}, nil)
	change(mark, false, nil, nil)
	change(none, true, nil, nil)
	change(none, false, []uuid.UUID{uid}, nil)

	change(map[uuid.UUID]model.ChannelSubscribeLevel{
		uid:                     model.ChannelSubscribeLevelMark,
		other:                   model.ChannelSubscribeLevelMarkAndNotify,
		uuid.Must(uuid.NewV7()): model.ChannelSubscribeLevelMark,
	}, false, []uuid.UUID{uid, other}, []uuid.UUID{other})

	change(map[uuid.UUID]model.ChannelSubscribeLevel{
		uid:   model.ChannelSubscribeLevelMark,
		other: model.ChannelSubscribeLevelMark,
	}, false, []uuid.UUID{other}, []uuid.UUID{other})
}

func TestGormRepository_GetChannelStats(t *testing.T) {
	t.Parallel()
	repo, _, _ := setup(t, common)

	t.Run("nil id", func(t *testing.T) {
		t.Parallel()

		_, err := repo.GetChannelStats(context.TODO(), uuid.Nil, false)
		assert.Error(t, err)
	})

	t.Run("not found(UUIDv4)", func(t *testing.T) {
		t.Parallel()

		_, err := repo.GetChannelStats(context.TODO(), uuid.Must(uuid.NewV4()), false)
		assert.Error(t, err)
	})

	t.Run("not found(UUIDv7)", func(t *testing.T) {
		t.Parallel()

		_, err := repo.GetChannelStats(context.TODO(), uuid.Must(uuid.NewV7()), false)
		assert.Error(t, err)
	})

	t.Run("success (include deleted messages) - UUIDv4", func(t *testing.T) {
		t.Parallel()

		channel := mustMakeChannel(t, repo, rand)
		user1 := mustMakeUser(t, repo, rand, true)
		user2 := mustMakeUser(t, repo, rand, true)
		stamp1 := mustMakeStamp(t, repo, rand, user1.GetID())
		stamp2 := mustMakeStamp(t, repo, rand, user1.GetID())

		u1Messages := make([]*model.Message, 13)
		u2Messages := make([]*model.Message, 14)

		for i := range 13 {
			u1Messages[i] = mustMakeMessage(t, repo, user1.GetID(), channel.ID)
		}

		for i := range 14 {
			u2Messages[i] = mustMakeMessage(t, repo, user2.GetID(), channel.ID)
		}
		require.NoError(t, repo.DeleteMessage(context.TODO(), u2Messages[12].ID))
		require.NoError(t, repo.DeleteMessage(context.TODO(), u2Messages[13].ID))

		for i := range 7 {
			mustAddMessageStamp(t, repo, u1Messages[i].ID, stamp1.ID, user1.GetID())
			mustAddMessageStamp(t, repo, u1Messages[i].ID, stamp1.ID, user2.GetID())
		}

		for i := range 12 {
			mustAddMessageStamp(t, repo, u2Messages[i].ID, stamp2.ID, user1.GetID())
			mustAddMessageStamp(t, repo, u2Messages[i].ID, stamp2.ID, user1.GetID())
		}

		stats, err := repo.GetChannelStats(context.TODO(), channel.ID, false)
		if assert.NoError(t, err) {
			assert.NotEmpty(t, stats.DateTime)

			assert.EqualValues(t, 27, stats.TotalMessageCount)

			if assert.Len(t, stats.Users, 2) {
				assert.EqualValues(t, user2.GetID(), stats.Users[0].ID)
				assert.EqualValues(t, 14, stats.Users[0].MessageCount)
				assert.EqualValues(t, user1.GetID(), stats.Users[1].ID)
				assert.EqualValues(t, 13, stats.Users[1].MessageCount)
			}

			if assert.Len(t, stats.Stamps, 2) {
				assert.EqualValues(t, stamp1.ID, stats.Stamps[0].ID)
				assert.EqualValues(t, 14, stats.Stamps[0].Count)
				assert.EqualValues(t, 14, stats.Stamps[0].Total)
				assert.EqualValues(t, stamp2.ID, stats.Stamps[1].ID)
				assert.EqualValues(t, 12, stats.Stamps[1].Count)
				assert.EqualValues(t, 24, stats.Stamps[1].Total)
			}
		}
	})

	t.Run("success (include deleted messages) - UUIDv7", func(t *testing.T) {
		t.Parallel()

		channel := mustMakeChannel(t, repo, rand)
		user1 := mustMakeUser(t, repo, rand, false)
		user2 := mustMakeUser(t, repo, rand, false)
		stamp1 := mustMakeStamp(t, repo, rand, user1.GetID())
		stamp2 := mustMakeStamp(t, repo, rand, user1.GetID())

		u1Messages := make([]*model.Message, 13)
		u2Messages := make([]*model.Message, 14)

		for i := range 13 {
			u1Messages[i] = mustMakeMessage(t, repo, user1.GetID(), channel.ID)
		}

		for i := range 14 {
			u2Messages[i] = mustMakeMessage(t, repo, user2.GetID(), channel.ID)
		}
		require.NoError(t, repo.DeleteMessage(context.TODO(), u2Messages[12].ID))
		require.NoError(t, repo.DeleteMessage(context.TODO(), u2Messages[13].ID))

		for i := range 7 {
			mustAddMessageStamp(t, repo, u1Messages[i].ID, stamp1.ID, user1.GetID())
			mustAddMessageStamp(t, repo, u1Messages[i].ID, stamp1.ID, user2.GetID())
		}

		for i := range 12 {
			mustAddMessageStamp(t, repo, u2Messages[i].ID, stamp2.ID, user1.GetID())
			mustAddMessageStamp(t, repo, u2Messages[i].ID, stamp2.ID, user1.GetID())
		}

		stats, err := repo.GetChannelStats(context.TODO(), channel.ID, false)
		if assert.NoError(t, err) {
			assert.NotEmpty(t, stats.DateTime)

			assert.EqualValues(t, 27, stats.TotalMessageCount)

			if assert.Len(t, stats.Users, 2) {
				assert.EqualValues(t, user2.GetID(), stats.Users[0].ID)
				assert.EqualValues(t, 14, stats.Users[0].MessageCount)
				assert.EqualValues(t, user1.GetID(), stats.Users[1].ID)
				assert.EqualValues(t, 13, stats.Users[1].MessageCount)
			}

			if assert.Len(t, stats.Stamps, 2) {
				assert.EqualValues(t, stamp1.ID, stats.Stamps[0].ID)
				assert.EqualValues(t, 14, stats.Stamps[0].Count)
				assert.EqualValues(t, 14, stats.Stamps[0].Total)
				assert.EqualValues(t, stamp2.ID, stats.Stamps[1].ID)
				assert.EqualValues(t, 12, stats.Stamps[1].Count)
				assert.EqualValues(t, 24, stats.Stamps[1].Total)
			}
		}
	})

	t.Run("success (exclude deleted messages) - UUIDv4", func(t *testing.T) {
		t.Parallel()

		channel := mustMakeChannel(t, repo, rand)
		user1 := mustMakeUser(t, repo, rand, true)
		user2 := mustMakeUser(t, repo, rand, true)
		stamp1 := mustMakeStamp(t, repo, rand, user1.GetID())
		stamp2 := mustMakeStamp(t, repo, rand, user1.GetID())

		u1Messages := make([]*model.Message, 13)
		u2Messages := make([]*model.Message, 14)

		for i := range 13 {
			u1Messages[i] = mustMakeMessage(t, repo, user1.GetID(), channel.ID)
		}

		for i := range 14 {
			u2Messages[i] = mustMakeMessage(t, repo, user2.GetID(), channel.ID)
		}

		for i := range 7 {
			mustAddMessageStamp(t, repo, u1Messages[i].ID, stamp1.ID, user1.GetID())
			mustAddMessageStamp(t, repo, u1Messages[i].ID, stamp1.ID, user2.GetID())
		}

		for i := range 14 {
			mustAddMessageStamp(t, repo, u2Messages[i].ID, stamp2.ID, user1.GetID())
			mustAddMessageStamp(t, repo, u2Messages[i].ID, stamp2.ID, user1.GetID())
		}

		require.NoError(t, repo.DeleteMessage(context.TODO(), u2Messages[12].ID))
		require.NoError(t, repo.DeleteMessage(context.TODO(), u2Messages[13].ID))

		stats, err := repo.GetChannelStats(context.TODO(), channel.ID, true)
		if assert.NoError(t, err) {
			assert.NotEmpty(t, stats.DateTime)

			assert.EqualValues(t, 25, stats.TotalMessageCount)

			if assert.Len(t, stats.Users, 2) {
				assert.EqualValues(t, user1.GetID(), stats.Users[0].ID)
				assert.EqualValues(t, 13, stats.Users[0].MessageCount)
				assert.EqualValues(t, user2.GetID(), stats.Users[1].ID)
				assert.EqualValues(t, 12, stats.Users[1].MessageCount)
			}

			if assert.Len(t, stats.Stamps, 2) {
				assert.EqualValues(t, stamp1.ID, stats.Stamps[0].ID)
				assert.EqualValues(t, 14, stats.Stamps[0].Count)
				assert.EqualValues(t, 14, stats.Stamps[0].Total)
				assert.EqualValues(t, stamp2.ID, stats.Stamps[1].ID)
				assert.EqualValues(t, 12, stats.Stamps[1].Count)
				assert.EqualValues(t, 24, stats.Stamps[1].Total)
			}
		}
	})

	t.Run("success (exclude deleted messages) - UUIDv7", func(t *testing.T) {
		t.Parallel()

		channel := mustMakeChannel(t, repo, rand)
		user1 := mustMakeUser(t, repo, rand, false)
		user2 := mustMakeUser(t, repo, rand, false)
		stamp1 := mustMakeStamp(t, repo, rand, user1.GetID())
		stamp2 := mustMakeStamp(t, repo, rand, user1.GetID())

		u1Messages := make([]*model.Message, 13)
		u2Messages := make([]*model.Message, 14)

		for i := range 13 {
			u1Messages[i] = mustMakeMessage(t, repo, user1.GetID(), channel.ID)
		}

		for i := range 14 {
			u2Messages[i] = mustMakeMessage(t, repo, user2.GetID(), channel.ID)
		}

		for i := range 7 {
			mustAddMessageStamp(t, repo, u1Messages[i].ID, stamp1.ID, user1.GetID())
			mustAddMessageStamp(t, repo, u1Messages[i].ID, stamp1.ID, user2.GetID())
		}

		for i := range 14 {
			mustAddMessageStamp(t, repo, u2Messages[i].ID, stamp2.ID, user1.GetID())
			mustAddMessageStamp(t, repo, u2Messages[i].ID, stamp2.ID, user1.GetID())
		}

		require.NoError(t, repo.DeleteMessage(context.TODO(), u2Messages[12].ID))
		require.NoError(t, repo.DeleteMessage(context.TODO(), u2Messages[13].ID))

		stats, err := repo.GetChannelStats(context.TODO(), channel.ID, true)
		if assert.NoError(t, err) {
			assert.NotEmpty(t, stats.DateTime)

			assert.EqualValues(t, 25, stats.TotalMessageCount)

			if assert.Len(t, stats.Users, 2) {
				assert.EqualValues(t, user1.GetID(), stats.Users[0].ID)
				assert.EqualValues(t, 13, stats.Users[0].MessageCount)
				assert.EqualValues(t, user2.GetID(), stats.Users[1].ID)
				assert.EqualValues(t, 12, stats.Users[1].MessageCount)
			}

			if assert.Len(t, stats.Stamps, 2) {
				assert.EqualValues(t, stamp1.ID, stats.Stamps[0].ID)
				assert.EqualValues(t, 14, stats.Stamps[0].Count)
				assert.EqualValues(t, 14, stats.Stamps[0].Total)
				assert.EqualValues(t, stamp2.ID, stats.Stamps[1].ID)
				assert.EqualValues(t, 12, stats.Stamps[1].Count)
				assert.EqualValues(t, 24, stats.Stamps[1].Total)
			}
		}
	})
}
