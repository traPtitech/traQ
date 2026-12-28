package gorm

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"github.com/leandro-lugaresi/hub"
	"github.com/stretchr/testify/require"

	"github.com/traPtitech/traQ/event"
	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/service/user"
	"github.com/traPtitech/traQ/utils/optional"
	"github.com/traPtitech/traQ/utils/random"
)

func TestUserServiceCache(t *testing.T) {
	t.Parallel()
	r, _, _, u := setupWithUser(t, common3, false)
	tx := NewTransactionManager(getDB(r))
	h := hub.New()
	defer h.Close()
	sub := h.Subscribe(8, event.UserUpdated, event.UserActivated)
	users := user.NewService(r, tx, h)
	ctx, id := t.Context(), u.GetID()
	link := user.LinkAccountArgs{ProviderName: "test", ExternalID: id.String(), Extra: model.JSON{}}
	require.NoError(t, users.LinkAccount(ctx, id, link))
	require.ErrorIs(t, users.LinkAccount(ctx, id, link), user.ErrAlreadyExists)

	get := func(ctx context.Context, withProfile bool) model.UserInfo {
		t.Helper()
		got, err := r.GetUser(ctx, id, withProfile)
		require.NoError(t, err)
		return got
	}
	cached, profile := get(ctx, false), get(ctx, true)
	rollback := errors.New("rollback")
	change := func(inner context.Context) error {
		require.NoError(t, users.Update(inner, id, user.UpdateArgs{
			DisplayName: optional.From("updated"),
			Bio:         optional.From("new bio"),
			UserState:   optional.From(model.UserAccountStatusActive),
		}))
		require.Equal(t, "updated", get(inner, false).GetDisplayName())
		require.Equal(t, "new bio", get(inner, true).GetBio())
		linked, err := users.GetByExternalID(inner, link.ProviderName, link.ExternalID)
		require.NoError(t, err)
		require.Equal(t, "updated", linked.GetDisplayName())
		require.Same(t, cached, get(ctx, false))
		require.Same(t, profile, get(ctx, true))
		require.Empty(t, sub.Receiver)
		return nil
	}
	err := tx.WithinTransaction(ctx, func(inner context.Context) error {
		require.NoError(t, change(inner))
		require.NoError(t, users.UnlinkAccount(inner, id, link.ProviderName))
		_, err := users.GetByExternalID(inner, link.ProviderName, link.ExternalID)
		require.ErrorIs(t, err, user.ErrNotFound)
		return rollback
	})
	require.ErrorIs(t, err, rollback)
	require.Same(t, cached, get(ctx, false))
	require.Same(t, profile, get(ctx, true))
	require.Empty(t, sub.Receiver)

	require.NoError(t, tx.WithinTransaction(ctx, change))
	require.Equal(t, "updated", get(ctx, false).GetDisplayName())
	require.Equal(t, "new bio", get(ctx, true).GetBio())
	require.Len(t, sub.Receiver, 2)
	activated := <-sub.Receiver
	require.Equal(t, event.UserActivated, activated.Topic())
	require.Equal(t, "new bio", event.MustPayload[event.UserActivatedPayload](activated.Fields).User.GetBio())
	require.Equal(t, event.UserUpdated, (<-sub.Receiver).Name)

	first := time.Date(2026, 9, 24, 10, 15, 0, 123456000, time.UTC)
	for _, lastOnline := range []time.Time{first, first.Add(time.Hour)} {
		require.NoError(t, users.Update(ctx, id, user.UpdateArgs{LastOnline: optional.From(lastOnline)}))
		fresh := get(ctx, true)
		require.True(t, fresh.GetLastOnline().Valid)
		require.True(t, lastOnline.Equal(fresh.GetLastOnline().V))
	}

	for _, password := range []string{"first", "second"} {
		require.NoError(t, users.Update(ctx, id, user.UpdateArgs{Password: optional.From(password)}))
		require.NoError(t, get(ctx, false).Authenticate(password))
		require.NoError(t, get(ctx, true).Authenticate(password))
	}
	require.Error(t, get(ctx, true).Authenticate("first"))
	require.Empty(t, sub.Receiver)
}

func TestUserServiceCreate(t *testing.T) {
	t.Parallel()
	r, _, _ := setup(t, common3)
	tx := NewTransactionManager(getDB(r))
	h := hub.New()
	defer h.Close()
	sub := h.Subscribe(4, event.UserCreated)
	users := user.NewService(r, tx, h)
	ctx := t.Context()
	args := user.CreateArgs{Name: random.AlphaNumeric(20), IconFileID: uuid.Must(uuid.NewV7()),
		ExternalLogin: &model.ExternalProviderUser{ProviderName: "test", ExternalID: random.AlphaNumeric(20), Extra: model.JSON{}},
	}
	var id uuid.UUID
	create := func(inner context.Context) error {
		u, err := users.Create(inner, args)
		require.NoError(t, err)
		id = u.GetID()
		require.Empty(t, sub.Receiver)
		linked, err := users.GetByExternalID(inner, args.ExternalLogin.ProviderName, args.ExternalLogin.ExternalID)
		require.NoError(t, err)
		require.Equal(t, id, linked.GetID())
		exists, err := r.UserExists(inner, id)
		require.NoError(t, err)
		require.True(t, exists)
		list, err := users.List(inner, args.Name, false)
		require.NoError(t, err)
		require.Len(t, list, 1)
		accounts, err := users.LinkedAccounts(inner, id)
		require.NoError(t, err)
		require.Len(t, accounts, 1)
		_, err = users.GetByName(ctx, args.Name)
		require.ErrorIs(t, err, user.ErrNotFound)
		return nil
	}
	rollback := errors.New("rollback")
	err := tx.WithinTransaction(ctx, func(inner context.Context) error {
		require.NoError(t, create(inner))
		return rollback
	})
	require.ErrorIs(t, err, rollback)
	_, err = users.Get(ctx, id)
	require.ErrorIs(t, err, user.ErrNotFound)
	require.Empty(t, sub.Receiver)

	require.NoError(t, tx.WithinTransaction(ctx, create))
	require.Len(t, sub.Receiver, 1)
	payload := event.MustPayload[event.UserCreatedPayload]((<-sub.Receiver).Fields)
	require.Equal(t, id, payload.UserID)
	require.Equal(t, args.Name, payload.User.Name)
	_, err = users.Create(ctx, args)
	require.ErrorIs(t, err, user.ErrAlreadyExists)
	require.Empty(t, sub.Receiver)
}
