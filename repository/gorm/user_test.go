package gorm

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/traPtitech/traQ/event"
	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/repository"
	usersvc "github.com/traPtitech/traQ/service/user"
	"github.com/traPtitech/traQ/utils/optional"
	random2 "github.com/traPtitech/traQ/utils/random"
)

func TestRepositoryImpl_GetUsers(t *testing.T) {
	t.Parallel()
	repo, assert, require := setup(t, ex2)
	mustMakeUser(t, repo, "traq", false)

	u0, err := repo.GetUserByName(context.TODO(), "traq", false)
	require.NoError(err)
	g1 := mustMakeUserGroup(t, repo, rand, u0.GetID())
	us := make([]uuid.UUID, 0)

	type u struct {
		Bot    bool
		Active bool
		g1     bool
	}
	ut := []u{
		{false, false, false},
		{true, false, false},
		{false, true, true},
		{true, true, true},
		{false, false, true},
		{true, false, true},
		{false, true, false},
		{true, true, false},
	}
	for _, v := range ut {
		u := mustMakeUser(t, repo, rand, false)
		us = append(us, u.GetID())

		if v.Bot {
			getDB(repo).Model(&model.User{ID: u.GetID()}).Update("bot", true)
		}
		if !v.Active {
			getDB(repo).Model(&model.User{ID: u.GetID()}).Update("status", model.UserAccountStatusDeactivated)
		}
		if v.g1 {
			mustAddUserToGroup(t, repo, u.GetID(), g1.ID)
		}
	}

	ut = append(ut, u{false, true, false}) // traQユーザー
	us = append(us, u0.GetID())

	tt := []struct {
		bot    int
		active int
		g1     int
	}{
		{-1, -1, -1},
		{0, -1, -1},
		{1, -1, -1},
		{-1, 0, -1},
		{-1, 1, -1},
		{0, 1, -1},
		{0, 1, 1},
	}
	for i, v := range tt {
		v := v
		t.Run(fmt.Sprintf("case%d", i), func(t *testing.T) {
			t.Parallel()

			ans := make([]uuid.UUID, 0)
			for k, u := range ut {
				if (v.bot == 0 && u.Bot) || (v.bot == 1 && !u.Bot) {
					continue
				}
				if (v.active == 0 && u.Active) || (v.active == 1 && !u.Active) {
					continue
				}
				if (v.g1 == 0 && u.g1) || (v.g1 == 1 && !u.g1) {
					continue
				}
				ans = append(ans, us[k])
			}

			q := repository.UsersQuery{}
			switch v.bot {
			case 0:
				q.IsBot = optional.From(false)
			case 1:
				q.IsBot = optional.From(true)
			}
			switch v.active {
			case 0:
				q.IsActive = optional.From(false)
			case 1:
				q.IsActive = optional.From(true)
			}
			if v.g1 == 1 {
				q.IsGMemberOf = optional.From(g1.ID)
			}

			uids, err := repo.GetUserIDs(context.TODO(), q)
			if assert.NoError(err) {
				assert.ElementsMatch(uids, ans)
			}
		})
	}

	t.Run("GetUsers", func(t *testing.T) {
		t.Parallel()

		users, err := repo.GetUsers(context.TODO(), repository.UsersQuery{})
		if assert.NoError(err) {
			assert.Len(users, len(us))
		}
	})
}

func TestRepositoryImpl_GetUser(t *testing.T) {
	t.Parallel()
	repo, assert, _, user := setupWithUser(t, common2, false)

	_, err := repo.GetUser(context.TODO(), uuid.Nil, false)
	assert.Error(err)

	u, err := repo.GetUser(context.TODO(), user.GetID(), false)
	if assert.NoError(err) {
		assert.Equal(user.GetID(), u.GetID())
		assert.Equal(user.GetName(), u.GetName())
	}
}

func TestRepositoryImpl_GetUserByName(t *testing.T) {
	t.Parallel()
	repo, assert, _, user := setupWithUser(t, common2, false)

	_, err := repo.GetUserByName(context.TODO(), "", false)
	assert.Error(err)

	u, err := repo.GetUserByName(context.TODO(), user.GetName(), false)
	if assert.NoError(err) {
		assert.Equal(user.GetID(), u.GetID())
		assert.Equal(user.GetName(), u.GetName())
	}
}

func TestRepositoryImpl_UpdateUserProfileConcurrently(t *testing.T) {
	t.Parallel()
	repo, assert, require, user := setupWithUser(t, common3, false)
	args := []repository.UpdateUserArgs{
		{Bio: optional.From("updated")},
		{TwitterID: optional.From("traq")},
	}
	runConcurrently(len(args), func(i int) {
		assert.NoError(updateUserInTx(t.Context(), repo, user.GetID(), args[i]))
	})

	updated, err := repo.GetUser(t.Context(), user.GetID(), true)
	require.NoError(err)
	assert.Equal("updated", updated.GetBio())
	assert.Equal("traq", updated.GetTwitterID())
}

func TestRepositoryImpl_SetHomeChannelAndSubscribeConcurrently(t *testing.T) {
	t.Parallel()
	repo, assert, require, user, ch := setupWithUserAndChannel(t, common3, false)
	ctx := t.Context()
	runConcurrently(2, func(i int) {
		if i == 0 {
			assert.NoError(updateUserInTx(ctx, repo, user.GetID(), repository.UpdateUserArgs{HomeChannel: optional.From(ch.ID)}))
			return
		}
		on, _, err := writes(repo).ChangeChannelSubscription(ctx, ch.ID, repository.ChangeChannelSubscriptionArgs{
			Subscription: map[uuid.UUID]model.ChannelSubscribeLevel{user.GetID(): model.ChannelSubscribeLevelMarkAndNotify},
		})
		assert.NoError(err)
		assert.Equal([]uuid.UUID{user.GetID()}, on)
	})

	updated, err := repo.GetUser(ctx, user.GetID(), true)
	require.NoError(err)
	assert.Equal(optional.From(ch.ID), updated.GetHomeChannel())
}

func TestRepositoryImpl_UpdateUser(t *testing.T) {
	t.Parallel()
	repo, _, _, user := setupWithUser(t, common2, false)

	t.Run("No Args", func(t *testing.T) {
		t.Parallel()
		assert := assert.New(t)

		assert.NoError(updateUserInTx(context.TODO(), repo, user.GetID(), repository.UpdateUserArgs{}))
	})

	t.Run("Nil ID", func(t *testing.T) {
		t.Parallel()
		assert := assert.New(t)
		assert.EqualError(updateUserInTx(context.TODO(), repo, uuid.Nil, repository.UpdateUserArgs{}), repository.ErrNilID.Error())
	})

	t.Run("Unknown User(UUIDv4)", func(t *testing.T) {
		t.Parallel()
		assert := assert.New(t)
		assert.EqualError(updateUserInTx(context.TODO(), repo, uuid.Must(uuid.NewV4()), repository.UpdateUserArgs{}), repository.ErrNotFound.Error())
	})

	t.Run("Unknown User(UUIDv7)", func(t *testing.T) {
		t.Parallel()
		assert := assert.New(t)
		assert.EqualError(updateUserInTx(context.TODO(), repo, uuid.Must(uuid.NewV7()), repository.UpdateUserArgs{}), repository.ErrNotFound.Error())
	})

	t.Run("DisplayName", func(t *testing.T) {
		t.Parallel()

		user := mustMakeUser(t, repo, rand, false)

		t.Run("Success", func(t *testing.T) {
			assert, require := assertAndRequire(t)
			newDN := random2.AlphaNumeric(32)

			if assert.NoError(updateUserInTx(context.TODO(), repo, user.GetID(), repository.UpdateUserArgs{DisplayName: optional.From(newDN)})) {
				u, err := repo.GetUser(context.TODO(), user.GetID(), true)
				require.NoError(err)
				assert.Equal(newDN, u.GetDisplayName())
			}
		})
	})

	t.Run("TwitterID", func(t *testing.T) {
		t.Parallel()

		user := mustMakeUser(t, repo, rand, false)

		t.Run("Failed", func(t *testing.T) {
			assert := assert.New(t)

			err := updateUserInTx(context.TODO(), repo, user.GetID(), repository.UpdateUserArgs{TwitterID: optional.From("ああああ")})
			if assert.IsType(&repository.ArgumentError{}, err) {
				assert.Equal("args.TwitterID", err.(*repository.ArgumentError).FieldName)
			}
		})

		t.Run("Success1", func(t *testing.T) {
			assert, require := assertAndRequire(t)
			newTwitter := "aiueo"

			if assert.NoError(updateUserInTx(context.TODO(), repo, user.GetID(), repository.UpdateUserArgs{TwitterID: optional.From(newTwitter)})) {
				u, err := repo.GetUser(context.TODO(), user.GetID(), true)
				require.NoError(err)
				assert.Equal(newTwitter, u.GetTwitterID())
			}
		})

		t.Run("Success2", func(t *testing.T) {
			assert, require := assertAndRequire(t)
			newTwitter := ""

			if assert.NoError(updateUserInTx(context.TODO(), repo, user.GetID(), repository.UpdateUserArgs{TwitterID: optional.From(newTwitter)})) {
				u, err := repo.GetUser(context.TODO(), user.GetID(), true)
				require.NoError(err)
				assert.Equal(newTwitter, u.GetTwitterID())
			}
		})
	})

	t.Run("Role", func(t *testing.T) {
		t.Parallel()

		user := mustMakeUser(t, repo, rand, false)

		t.Run("Success", func(t *testing.T) {
			assert, require := assertAndRequire(t)

			if assert.NoError(updateUserInTx(context.TODO(), repo, user.GetID(), repository.UpdateUserArgs{Role: optional.From("admin")})) {
				u, err := repo.GetUser(context.TODO(), user.GetID(), false)
				require.NoError(err)
				assert.Equal("admin", u.GetRole())
			}
		})
	})

	t.Run("LastOnline", func(t *testing.T) {
		t.Parallel()
		assert, require := assertAndRequire(t)
		user := mustMakeUser(t, repo, rand, false)
		ctx := t.Context()
		userID := user.GetID()
		cached, err := repo.GetUser(ctx, userID, true)
		require.NoError(err)
		require.False(cached.GetLastOnline().Valid)

		h := eventBus(t, repo)
		users := usersvc.NewUsecase(repo, NewTxManager(getDB(repo)), h)
		sub := h.Subscribe(100, event.UserUpdated)
		defer h.Unsubscribe(sub)
		first := time.Date(2026, 9, 24, 10, 15, 0, 123456000, time.UTC)
		for _, lastOnline := range []time.Time{first, first.Add(time.Hour)} {
			require.NoError(users.Update(ctx, userID, usersvc.UpdateArgs{LastOnline: optional.From(lastOnline)}))
			fresh, err := repo.GetUser(ctx, userID, true)
			require.NoError(err)
			assert.True(fresh.GetLastOnline().Valid)
			assert.True(lastOnline.Equal(fresh.GetLastOnline().V))
		}

		for {
			select {
			case msg := <-sub.Receiver:
				assert.NotEqual(userID, msg.Fields["user_id"], "lastOnline changes do not emit USER_UPDATED")
			default:
				return
			}
		}
	})
}

func TestGormRepository_GetUserStats(t *testing.T) {
	t.Parallel()
	repo, _, _ := setup(t, common)

	t.Run("nil id", func(t *testing.T) {
		t.Parallel()

		_, err := repo.GetUserStats(context.TODO(), uuid.Nil)
		assert.Error(t, err)
	})

	t.Run("not found(UUIDv4)", func(t *testing.T) {
		t.Parallel()

		_, err := repo.GetUserStats(context.TODO(), uuid.Must(uuid.NewV4()))
		assert.Error(t, err)
	})

	t.Run("not found(UUIDv7)", func(t *testing.T) {
		t.Parallel()

		_, err := repo.GetUserStats(context.TODO(), uuid.Must(uuid.NewV7()))
		assert.Error(t, err)
	})

	t.Run("success", func(t *testing.T) {
		t.Parallel()

		channel := mustMakeChannel(t, repo, rand)
		user := mustMakeUser(t, repo, rand, false)
		stamp1 := mustMakeStamp(t, repo, rand, user.GetID())
		stamp2 := mustMakeStamp(t, repo, rand, user.GetID())

		messages := make([]*model.Message, 15)

		for i := range 15 {
			messages[i] = mustMakeMessage(t, repo, user.GetID(), channel.ID)
		}
		require.NoError(t, writes(repo).DeleteMessage(context.TODO(), messages[14].ID))
		require.NoError(t, writes(repo).DeleteMessage(context.TODO(), messages[13].ID))

		for i := range 5 {
			for range 3 {
				mustAddMessageStamp(t, repo, messages[i].ID, stamp1.ID, user.GetID())
			}
		}

		for i := range 12 {
			mustAddMessageStamp(t, repo, messages[i].ID, stamp2.ID, user.GetID())
		}

		stats, err := repo.GetUserStats(context.TODO(), user.GetID())
		if assert.NoError(t, err) {
			assert.NotEmpty(t, stats.DateTime)

			assert.EqualValues(t, 15, stats.TotalMessageCount)

			if assert.Len(t, stats.Stamps, 2) {
				assert.EqualValues(t, stamp2.ID, stats.Stamps[0].ID)
				assert.EqualValues(t, 12, stats.Stamps[0].Count)
				assert.EqualValues(t, 12, stats.Stamps[0].Total)
				assert.EqualValues(t, stamp1.ID, stats.Stamps[1].ID)
				assert.EqualValues(t, 5, stats.Stamps[1].Count)
				assert.EqualValues(t, 15, stats.Stamps[1].Total)
			}
		}
	})

}

func TestRepositoryImpl_GetUserIDs_ThreadSubscribers(t *testing.T) {
	t.Parallel()

	repo, _, _ := setup(t, common)
	ctx := context.Background()

	checkSubscriber := func(t *testing.T, threadLevel, defaultLevel model.ChannelSubscribeLevel, parentLevel int, forced bool, status model.UserAccountStatus, bot, markExpected, notifyExpected bool) {
		t.Helper()

		parent := mustMakeChannel(t, repo, rand)
		require.NoError(t, getDB(repo).Model(parent).Update("is_forced", forced).Error)

		user := mustMakeUser(t, repo, rand, false)
		id := user.GetID()
		require.NoError(t, getDB(repo).Model(&model.User{ID: id}).Updates(map[string]interface{}{
			"status": status, "bot": bot,
		}).Error)

		message := mustMakeMessage(t, repo, id, parent.ID)
		thread, err := writes(repo).CreateThread(ctx, model.Channel{
			Name: "notification", ParentID: parent.ID, CreatorID: id, UpdaterID: id,
		}, model.Thread{MessageID: message.ID})
		require.NoError(t, err)

		_, _, err = writes(repo).ChangeChannelSubscription(ctx, parent.ID, repository.ChangeChannelSubscriptionArgs{
			Subscription: map[uuid.UUID]model.ChannelSubscribeLevel{id: model.ChannelSubscribeLevel(parentLevel)},
		})
		require.NoError(t, err)
		require.NoError(t, channelsForTest(t, repo).SetThreadSubscriptionDefault(ctx, id, parent.ID, defaultLevel))
		require.NoError(t, channelsForTest(t, repo).SetThreadSubscription(ctx, id, thread.ChannelID, threadLevel))

		q := repository.UsersQuery{}.NameOf(user.GetName()).Active().NotBot()
		mark, err := repo.GetUserIDs(ctx, q.ThreadSubscriberAtMarkLevelOf(thread.ChannelID))
		require.NoError(t, err)

		if markExpected {
			assert.ElementsMatch(t, []uuid.UUID{id}, mark)
		} else {
			assert.Empty(t, mark)
		}

		notify, err := repo.GetUserIDs(ctx, q.ThreadSubscriberAtNotifyLevelOf(thread.ChannelID))
		require.NoError(t, err)

		if notifyExpected {
			assert.ElementsMatch(t, []uuid.UUID{id}, notify)
		} else {
			assert.Empty(t, notify)
		}
	}

	t.Run("Thread notify", func(t *testing.T) {
		t.Parallel()
		checkSubscriber(t, 2, 0, 0, false, model.UserAccountStatusActive, false, true, true)
	})

	t.Run("Thread mark", func(t *testing.T) {
		t.Parallel()
		checkSubscriber(t, 1, 2, 2, false, model.UserAccountStatusActive, false, true, false)
	})

	t.Run("Thread none", func(t *testing.T) {
		t.Parallel()
		checkSubscriber(t, 0, 2, 2, false, model.UserAccountStatusActive, false, false, false)
	})

	t.Run("Inherit default notify", func(t *testing.T) {
		t.Parallel()
		checkSubscriber(t, -1, 2, 0, false, model.UserAccountStatusActive, false, true, true)
	})

	t.Run("Inherit default mark", func(t *testing.T) {
		t.Parallel()
		checkSubscriber(t, -1, 1, 2, false, model.UserAccountStatusActive, false, true, false)
	})

	t.Run("Default none", func(t *testing.T) {
		t.Parallel()
		checkSubscriber(t, -1, 0, 2, false, model.UserAccountStatusActive, false, false, false)
	})

	t.Run("Inherit parent notify", func(t *testing.T) {
		t.Parallel()
		checkSubscriber(t, -1, -1, 2, false, model.UserAccountStatusActive, false, true, true)
	})

	t.Run("Inherit parent mark", func(t *testing.T) {
		t.Parallel()
		checkSubscriber(t, -1, -1, 1, false, model.UserAccountStatusActive, false, true, false)
	})

	t.Run("No subscription", func(t *testing.T) {
		t.Parallel()
		checkSubscriber(t, -1, -1, 0, false, model.UserAccountStatusActive, false, false, false)
	})

	t.Run("Inherit forced notification", func(t *testing.T) {
		t.Parallel()
		checkSubscriber(t, -1, -1, 0, true, model.UserAccountStatusActive, false, true, true)
	})

	t.Run("Thread notify overrides forced notification", func(t *testing.T) {
		t.Parallel()
		checkSubscriber(t, 2, 0, 0, true, model.UserAccountStatusActive, false, true, true)
	})

	t.Run("Thread mark overrides forced notification", func(t *testing.T) {
		t.Parallel()
		checkSubscriber(t, 1, -1, 0, true, model.UserAccountStatusActive, false, true, false)
	})

	t.Run("Thread none overrides forced notification", func(t *testing.T) {
		t.Parallel()
		checkSubscriber(t, 0, -1, 0, true, model.UserAccountStatusActive, false, false, false)
	})

	t.Run("Default mark overrides forced notification", func(t *testing.T) {
		t.Parallel()
		checkSubscriber(t, -1, 1, 0, true, model.UserAccountStatusActive, false, true, false)
	})

	t.Run("Default none overrides forced notification", func(t *testing.T) {
		t.Parallel()
		checkSubscriber(t, -1, 0, 0, true, model.UserAccountStatusActive, false, false, false)
	})

	t.Run("Inactive user", func(t *testing.T) {
		t.Parallel()
		checkSubscriber(t, 2, -1, 0, false, model.UserAccountStatusDeactivated, false, false, false)
	})

	t.Run("Bot", func(t *testing.T) {
		t.Parallel()
		checkSubscriber(t, 2, -1, 0, false, model.UserAccountStatusActive, true, false, false)
	})
}

func updateUserInTx(ctx context.Context, repo repository.Repository, id uuid.UUID, args repository.UpdateUserArgs) error {
	return NewTxManager(getDB(repo)).WithinTransaction(ctx, func(ctx context.Context) error {
		_, err := repo.UpdateUser(ctx, id, args)
		return err
	})
}
func TestUserWritesRequireTransaction(t *testing.T) {
	t.Parallel()
	r, _, _, u := setupWithUser(t, common3, false)
	ctx, id := t.Context(), u.GetID()
	name := random2.AlphaNumeric(20)
	_, err := r.CreateUser(ctx, repository.CreateUserArgs{Name: name})
	require.ErrorIs(t, err, repository.ErrTxRequired)
	_, err = r.GetUserByName(ctx, name, false)
	require.ErrorIs(t, err, repository.ErrNotFound)
	_, err = r.UpdateUser(ctx, id, repository.UpdateUserArgs{DisplayName: optional.From(name)})
	require.ErrorIs(t, err, repository.ErrTxRequired)
	fresh, err := r.GetUserByName(ctx, u.GetName(), false)
	require.NoError(t, err)
	require.Equal(t, u.GetDisplayName(), fresh.GetDisplayName())
	link := repository.LinkExternalUserAccountArgs{ProviderName: "test", ExternalID: id.String(), Extra: model.JSON{}}
	require.ErrorIs(t, r.LinkExternalUserAccount(ctx, id, link), repository.ErrTxRequired)
	err = NewTxManager(getDB(r)).WithinTransaction(ctx, func(inner context.Context) error {
		return r.LinkExternalUserAccount(inner, id, link)
	})
	require.NoError(t, err)
	require.ErrorIs(t, r.UnlinkExternalUserAccount(ctx, id, link.ProviderName), repository.ErrTxRequired)
	links, err := r.GetLinkedExternalUserAccounts(ctx, id)
	require.NoError(t, err)
	require.Len(t, links, 1)
}
