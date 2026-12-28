package gorm

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/repository"
	"github.com/traPtitech/traQ/service/rbac/role"
	"github.com/traPtitech/traQ/utils/optional"
	random2 "github.com/traPtitech/traQ/utils/random"
)

func createWebhookInTx(t *testing.T, repo repository.Repository, name, description string, channelID, iconID, creatorID uuid.UUID, secret string) (*model.WebhookBot, error) {
	t.Helper()
	var w *model.WebhookBot
	err := NewTransactionManager(getDB(repo)).WithinTransaction(t.Context(), func(ctx context.Context) error {
		var err error
		w, err = repo.CreateWebhook(ctx, name, description, channelID, iconID, creatorID, secret)
		return err
	})
	return w, err
}

func updateWebhookInTx(t *testing.T, repo repository.Repository, id uuid.UUID, args repository.UpdateWebhookArgs) error {
	t.Helper()
	return NewTransactionManager(getDB(repo)).WithinTransaction(t.Context(), func(ctx context.Context) error {
		_, err := repo.UpdateWebhook(ctx, id, args)
		return err
	})
}

func deleteWebhookInTx(t *testing.T, repo repository.Repository, id uuid.UUID) error {
	t.Helper()
	return NewTransactionManager(getDB(repo)).WithinTransaction(t.Context(), func(ctx context.Context) error {
		return repo.DeleteWebhook(ctx, id)
	})
}

func TestWebhookRequiresTransaction(t *testing.T) {
	t.Parallel()
	repo, _, _, user, ch := setupWithUserAndChannel(t, common, false)
	ctx := t.Context()
	_, err := repo.CreateWebhook(ctx, "test", "", ch.ID, uuid.Nil, user.GetID(), "")
	require.ErrorIs(t, err, repository.ErrTransactionRequired)
	list, err := repo.GetWebhooksByCreator(ctx, user.GetID())
	require.NoError(t, err)
	require.Empty(t, list)
	w := mustMakeWebhook(t, repo, rand, ch.ID, user.GetID(), "")
	_, err = repo.UpdateWebhook(ctx, w.GetID(), repository.UpdateWebhookArgs{Name: optional.From("new")})
	require.ErrorIs(t, err, repository.ErrTransactionRequired)
	require.ErrorIs(t, repo.DeleteWebhook(ctx, w.GetID()), repository.ErrTransactionRequired)
	got, err := repo.GetWebhook(ctx, w.GetID())
	require.NoError(t, err)
	require.Equal(t, w.GetName(), got.GetName())
}

func TestWebhookRollback(t *testing.T) {
	t.Parallel()
	repo, _, _, user, ch := setupWithUserAndChannel(t, common, false)
	tx := NewTransactionManager(getDB(repo))
	w := mustMakeWebhook(t, repo, rand, ch.ID, user.GetID(), "")
	abort := errors.New("abort")
	var created *model.WebhookBot
	err := tx.WithinTransaction(t.Context(), func(ctx context.Context) error {
		var err error
		created, err = repo.CreateWebhook(ctx, "test", "", ch.ID, uuid.Nil, user.GetID(), "")
		require.NoError(t, err)
		list, err := repo.GetWebhooksByCreator(ctx, user.GetID())
		require.NoError(t, err)
		require.Len(t, list, 2)
		result, err := repo.UpdateWebhook(ctx, w.GetID(), repository.UpdateWebhookArgs{Name: optional.From("new"), Description: optional.From("desc")})
		require.NoError(t, err)
		require.Equal(t, repository.WebhookUpdateResult{BotUserID: w.GetBotUserID(), WebhookUpdated: true, UserUpdated: true}, result)
		updated, err := repo.GetWebhookByBotUserID(ctx, w.GetBotUserID())
		require.NoError(t, err)
		require.Equal(t, "new", updated.GetName())
		require.NoError(t, repo.DeleteWebhook(ctx, w.GetID()))
		_, err = repo.GetWebhook(ctx, w.GetID())
		require.ErrorIs(t, err, repository.ErrNotFound)
		return abort
	})
	require.ErrorIs(t, err, abort)
	got, err := repo.GetWebhook(t.Context(), w.GetID())
	require.NoError(t, err)
	require.Equal(t, w.GetName(), got.GetName())
	require.Equal(t, w.GetDescription(), got.GetDescription())
	u, err := repo.GetUser(t.Context(), w.GetBotUserID(), false)
	require.NoError(t, err)
	require.True(t, u.IsActive())
	_, err = repo.GetWebhook(t.Context(), created.ID)
	require.ErrorIs(t, err, repository.ErrNotFound)
	_, err = repo.GetUser(t.Context(), created.BotUserID, false)
	require.ErrorIs(t, err, repository.ErrNotFound)
}

func TestRepositoryImpl_CreateWebhook(t *testing.T) {
	t.Parallel()
	repo, _, _, user, channel := setupWithUserAndChannel(t, common, false)

	fid := mustMakeDummyFile(t, repo, false).ID
	t.Run("Invalid name", func(t *testing.T) {
		t.Parallel()
		_, err := createWebhookInTx(t, repo, "", "", channel.ID, fid, user.GetID(), "")
		assert.Error(t, err)
		_, err = createWebhookInTx(t, repo, strings.Repeat("a", 40), "", channel.ID, fid, user.GetID(), "")
		assert.Error(t, err)
	})

	t.Run("channel not found(UUIDv4)", func(t *testing.T) {
		t.Parallel()

		_, err := createWebhookInTx(t, repo, random2.AlphaNumeric(20), "aaa", uuid.Must(uuid.NewV4()), fid, user.GetID(), "test")
		assert.Error(t, err)
	})

	t.Run("channel not found(UUIDv7)", func(t *testing.T) {
		t.Parallel()

		_, err := createWebhookInTx(t, repo, random2.AlphaNumeric(20), "aaa", uuid.Must(uuid.NewV7()), fid, user.GetID(), "test")
		assert.Error(t, err)
	})

	t.Run("Success", func(t *testing.T) {
		t.Parallel()
		assert := assert.New(t)

		wb, err := createWebhookInTx(t, repo, "test", "aaa", channel.ID, fid, user.GetID(), "test")
		if assert.NoError(err) {
			assert.Equal("test", wb.GetName())
			assert.Equal("aaa", wb.GetDescription())
			assert.Equal(channel.ID, wb.GetChannelID())
			assert.Equal(user.GetID(), wb.GetCreatorID())
			assert.Equal("test", wb.GetSecret())

			u, err := repo.GetUser(context.TODO(), wb.GetBotUserID(), false)
			if assert.NoError(err) {
				assert.True(u.IsBot())
				assert.Equal(role.Bot, u.GetRole())
				assert.Equal(model.UserAccountStatusActive, u.GetState())
			}
		}
	})
}

func TestRepositoryImpl_UpdateWebhook(t *testing.T) {
	t.Parallel()
	repo, _, _, user, channel := setupWithUserAndChannel(t, common, false)

	t.Run("Nil id", func(t *testing.T) {
		t.Parallel()
		assert.EqualError(t, updateWebhookInTx(t, repo, uuid.Nil, repository.UpdateWebhookArgs{}), repository.ErrNilID.Error())
	})

	t.Run("Not found(UUIDv4)", func(t *testing.T) {
		t.Parallel()
		assert.EqualError(t, updateWebhookInTx(t, repo, uuid.Must(uuid.NewV4()), repository.UpdateWebhookArgs{}), repository.ErrNotFound.Error())
	})

	t.Run("Not found(UUIDv7)", func(t *testing.T) {
		t.Parallel()
		assert.EqualError(t, updateWebhookInTx(t, repo, uuid.Must(uuid.NewV7()), repository.UpdateWebhookArgs{}), repository.ErrNotFound.Error())
	})

	t.Run("Invalid name", func(t *testing.T) {
		t.Parallel()
		wb := mustMakeWebhook(t, repo, rand, channel.ID, user.GetID(), "test")
		err := updateWebhookInTx(t, repo, wb.GetID(), repository.UpdateWebhookArgs{
			Name: optional.From(strings.Repeat("a", 40)),
		})
		assert.Error(t, err)
	})

	t.Run("channel not found(UUIDv4)", func(t *testing.T) {
		t.Parallel()
		wb := mustMakeWebhook(t, repo, rand, channel.ID, user.GetID(), "test")
		err := updateWebhookInTx(t, repo, wb.GetID(), repository.UpdateWebhookArgs{
			ChannelID: optional.From(uuid.Must(uuid.NewV4())),
		})
		assert.Error(t, err)
	})

	t.Run("channel not found(UUIDv7)", func(t *testing.T) {
		t.Parallel()
		wb := mustMakeWebhook(t, repo, rand, channel.ID, user.GetID(), "test")
		err := updateWebhookInTx(t, repo, wb.GetID(), repository.UpdateWebhookArgs{
			ChannelID: optional.From(uuid.Must(uuid.NewV7())),
		})
		assert.Error(t, err)
	})

	t.Run("creator not found(UUIDv4)", func(t *testing.T) {
		t.Parallel()
		wb := mustMakeWebhook(t, repo, rand, channel.ID, user.GetID(), "test")
		err := updateWebhookInTx(t, repo, wb.GetID(), repository.UpdateWebhookArgs{
			CreatorID: optional.From(uuid.Must(uuid.NewV4())),
		})
		assert.Error(t, err)
	})

	t.Run("creator not found(UUIDv7)", func(t *testing.T) {
		t.Parallel()
		wb := mustMakeWebhook(t, repo, rand, channel.ID, user.GetID(), "test")
		err := updateWebhookInTx(t, repo, wb.GetID(), repository.UpdateWebhookArgs{
			CreatorID: optional.From(uuid.Must(uuid.NewV7())),
		})
		assert.Error(t, err)
	})

	t.Run("invalid creator", func(t *testing.T) {
		t.Parallel()
		wb := mustMakeWebhook(t, repo, rand, channel.ID, user.GetID(), "test")
		err := updateWebhookInTx(t, repo, wb.GetID(), repository.UpdateWebhookArgs{
			CreatorID: optional.From(wb.GetBotUserID()),
		})
		assert.Error(t, err)
	})

	t.Run("No changes", func(t *testing.T) {
		t.Parallel()
		wb := mustMakeWebhook(t, repo, rand, channel.ID, user.GetID(), "test")
		err := updateWebhookInTx(t, repo, wb.GetID(), repository.UpdateWebhookArgs{})
		assert.NoError(t, err)
	})

	t.Run("Success", func(t *testing.T) {
		t.Parallel()
		wb := mustMakeWebhook(t, repo, rand, channel.ID, user.GetID(), "test")
		ch := mustMakeChannel(t, repo, rand)
		assert, require := assertAndRequire(t)

		err := updateWebhookInTx(t, repo, wb.GetID(), repository.UpdateWebhookArgs{
			Description: optional.From("new description"),
			Name:        optional.From("new name"),
			Secret:      optional.From("new secret"),
			ChannelID:   optional.From(ch.ID),
			CreatorID:   optional.From(user.GetID()),
		})
		if assert.NoError(err) {
			wb, err := repo.GetWebhook(context.TODO(), wb.GetID())
			require.NoError(err)
			assert.Equal("new name", wb.GetName())
			assert.Equal("new description", wb.GetDescription())
			assert.Equal("new secret", wb.GetSecret())
			assert.Equal(user.GetID(), wb.GetCreatorID())
			assert.Equal(ch.ID, wb.GetChannelID())
		}
	})
}

func TestRepositoryImpl_DeleteWebhook(t *testing.T) {
	t.Parallel()
	repo, _, _, user, channel := setupWithUserAndChannel(t, common, false)

	t.Run("Nil id", func(t *testing.T) {
		t.Parallel()
		assert.EqualError(t, deleteWebhookInTx(t, repo, uuid.Nil), repository.ErrNilID.Error())
	})

	t.Run("Not found(UUIDv4)", func(t *testing.T) {
		t.Parallel()
		assert.EqualError(t, deleteWebhookInTx(t, repo, uuid.Must(uuid.NewV4())), repository.ErrNotFound.Error())
	})

	t.Run("Not found(UUIDv7)", func(t *testing.T) {
		t.Parallel()
		assert.EqualError(t, deleteWebhookInTx(t, repo, uuid.Must(uuid.NewV7())), repository.ErrNotFound.Error())
	})

	t.Run("Success", func(t *testing.T) {
		t.Parallel()
		assert := assert.New(t)
		wb := mustMakeWebhook(t, repo, rand, channel.ID, user.GetID(), "test")

		err := deleteWebhookInTx(t, repo, wb.GetID())
		if assert.NoError(err) {
			_, err := repo.GetWebhook(context.TODO(), wb.GetID())
			assert.EqualError(err, repository.ErrNotFound.Error())
		}
	})
}

func TestRepositoryImpl_GetWebhook(t *testing.T) {
	t.Parallel()
	repo, _, _, user, channel := setupWithUserAndChannel(t, common, false)

	t.Run("Nil id", func(t *testing.T) {
		t.Parallel()
		_, err := repo.GetWebhook(context.TODO(), uuid.Nil)
		assert.EqualError(t, err, repository.ErrNotFound.Error())
	})

	t.Run("Not found(UUIDv4)", func(t *testing.T) {
		t.Parallel()
		_, err := repo.GetWebhook(context.TODO(), uuid.Must(uuid.NewV4()))
		assert.EqualError(t, err, repository.ErrNotFound.Error())
	})

	t.Run("Not found(UUIDv7)", func(t *testing.T) {
		t.Parallel()
		_, err := repo.GetWebhook(context.TODO(), uuid.Must(uuid.NewV7()))
		assert.EqualError(t, err, repository.ErrNotFound.Error())
	})

	t.Run("Success", func(t *testing.T) {
		t.Parallel()
		assert := assert.New(t)
		wb := mustMakeWebhook(t, repo, rand, channel.ID, user.GetID(), "test")

		w, err := repo.GetWebhook(context.TODO(), wb.GetID())
		if assert.NoError(err) {
			assert.Equal(wb.GetID(), w.GetID())
			assert.Equal(wb.GetName(), w.GetName())
			assert.Equal(wb.GetChannelID(), w.GetChannelID())
			assert.Equal(wb.GetSecret(), w.GetSecret())
			assert.Equal(wb.GetDescription(), w.GetDescription())
			assert.Equal(wb.GetCreatorID(), w.GetCreatorID())
			assert.Equal(wb.GetBotUserID(), w.GetBotUserID())
		}
	})
}

func TestRepositoryImpl_GetWebhookByBotUserId(t *testing.T) {
	t.Parallel()
	repo, _, _, user, channel := setupWithUserAndChannel(t, common, false)

	t.Run("Nil id", func(t *testing.T) {
		t.Parallel()
		_, err := repo.GetWebhookByBotUserID(context.TODO(), uuid.Nil)
		assert.EqualError(t, err, repository.ErrNotFound.Error())
	})

	t.Run("Not found(UUIDv4)", func(t *testing.T) {
		t.Parallel()
		_, err := repo.GetWebhookByBotUserID(context.TODO(), uuid.Must(uuid.NewV4()))
		assert.EqualError(t, err, repository.ErrNotFound.Error())
	})

	t.Run("Not found(UUIDv7)", func(t *testing.T) {
		t.Parallel()
		_, err := repo.GetWebhookByBotUserID(context.TODO(), uuid.Must(uuid.NewV7()))
		assert.EqualError(t, err, repository.ErrNotFound.Error())
	})

	t.Run("Success", func(t *testing.T) {
		t.Parallel()
		assert := assert.New(t)
		wb := mustMakeWebhook(t, repo, rand, channel.ID, user.GetID(), "test")

		w, err := repo.GetWebhookByBotUserID(context.TODO(), wb.GetBotUserID())
		if assert.NoError(err) {
			assert.Equal(wb.GetID(), w.GetID())
			assert.Equal(wb.GetName(), w.GetName())
			assert.Equal(wb.GetChannelID(), w.GetChannelID())
			assert.Equal(wb.GetSecret(), w.GetSecret())
			assert.Equal(wb.GetDescription(), w.GetDescription())
			assert.Equal(wb.GetCreatorID(), w.GetCreatorID())
			assert.Equal(wb.GetBotUserID(), w.GetBotUserID())
		}
	})
}

func TestRepositoryImpl_GetAllWebhooks(t *testing.T) {
	t.Parallel()
	repo, assert, _, user, channel := setupWithUserAndChannel(t, ex3, false)

	n := 10
	for range n {
		mustMakeWebhook(t, repo, rand, channel.ID, user.GetID(), "test")
	}

	arr, err := repo.GetAllWebhooks(context.TODO())
	if assert.NoError(err) {
		assert.Len(arr, n)
	}
}

func TestRepositoryImpl_GetWebhooksByCreator(t *testing.T) {
	t.Parallel()
	repo, _, _, user, channel := setupWithUserAndChannel(t, common, false)

	n := 10
	for range n {
		mustMakeWebhook(t, repo, rand, channel.ID, user.GetID(), "test")
	}
	user2 := mustMakeUser(t, repo, rand, false)
	mustMakeWebhook(t, repo, rand, channel.ID, user2.GetID(), "test")

	t.Run("Nil id", func(t *testing.T) {
		t.Parallel()
		arr, err := repo.GetWebhooksByCreator(context.TODO(), uuid.Nil)
		if assert.NoError(t, err) {
			assert.Empty(t, arr)
		}
	})

	t.Run("Success", func(t *testing.T) {
		t.Parallel()
		arr, err := repo.GetWebhooksByCreator(context.TODO(), user.GetID())
		if assert.NoError(t, err) {
			assert.Len(t, arr, n)
		}
	})
}
