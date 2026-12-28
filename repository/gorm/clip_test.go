package gorm

import (
	"context"
	"errors"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/leandro-lugaresi/hub"
	"github.com/stretchr/testify/assert"

	"github.com/traPtitech/traQ/event"
	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/repository"
	"github.com/traPtitech/traQ/service/clip"
	"github.com/traPtitech/traQ/utils/optional"
	random2 "github.com/traPtitech/traQ/utils/random"
)

func TestRepositoryImpl_CreateClipFolder(t *testing.T) {

	t.Parallel()
	repo, _, _, user := setupWithUser(t, common3, false)
	t.Run("nil user id", func(t *testing.T) {
		t.Parallel()
		assert := assert.New(t)

		_, err := createClipFolderInTx(t, repo, uuid.Nil, random2.AlphaNumeric(20), random2.AlphaNumeric(100))

		assert.Error(err)
	})

	t.Run("success", func(t *testing.T) {
		t.Parallel()
		assert := assert.New(t)

		name := random2.AlphaNumeric(20)
		description := random2.AlphaNumeric(100)
		cf, err := createClipFolderInTx(t, repo, user.GetID(), name, description)

		if assert.NoError(err) {
			assert.NotEmpty(cf.ID)
			assert.NotEmpty(cf.CreatedAt)
			assert.Equal(name, cf.Name)
			assert.Equal(description, cf.Description)
			assert.Equal(user.GetID(), cf.OwnerID)
		}

	})
}

func TestRepositoryImpl_UpdateClipFolder(t *testing.T) {
	t.Parallel()
	repo, _, _, user := setupWithUser(t, common3, false)

	clipFolder := mustMakeClipFolder(t, repo, user.GetID(), rand, rand)

	t.Run("nil id", func(t *testing.T) {
		t.Parallel()
		assert := assert.New(t)

		assert.EqualError(updateClipFolderInTx(t, repo, uuid.Nil, optional.Of[string]{}, optional.Of[string]{}), repository.ErrNilID.Error())
	})

	t.Run("not found(UUIDv4)", func(t *testing.T) {
		t.Parallel()
		assert := assert.New(t)

		assert.EqualError(updateClipFolderInTx(t, repo, uuid.Must(uuid.NewV4()), optional.Of[string]{}, optional.Of[string]{}), repository.ErrNotFound.Error())
	})

	t.Run("not found(UUIDv7)", func(t *testing.T) {
		t.Parallel()
		assert := assert.New(t)

		assert.EqualError(updateClipFolderInTx(t, repo, uuid.Must(uuid.NewV7()), optional.Of[string]{}, optional.Of[string]{}), repository.ErrNotFound.Error())
	})

	t.Run("no change", func(t *testing.T) {
		t.Parallel()
		assert := assert.New(t)

		assert.NoError(updateClipFolderInTx(t, repo, clipFolder.ID, optional.Of[string]{}, optional.Of[string]{}))
	})

	t.Run("success", func(t *testing.T) {
		t.Parallel()
		assert, require := assertAndRequire(t)

		newName := random2.AlphaNumeric(20)
		newDescription := random2.AlphaNumeric(100)

		if assert.NoError(updateClipFolderInTx(t, repo, clipFolder.ID, optional.From(newName), optional.From(newDescription))) {
			newClipFolder, err := repo.GetClipFolder(context.TODO(), clipFolder.ID)
			require.NoError(err)
			assert.Equal(newDescription, newClipFolder.Description)
			assert.Equal(newName, newClipFolder.Name)
		}
	})
}

func TestRepositoryImpl_DeleteClipFolder(t *testing.T) {
	t.Parallel()
	repo, _, _, user := setupWithUser(t, common3, false)

	t.Run("nil id", func(t *testing.T) {
		t.Parallel()
		assert := assert.New(t)

		assert.EqualError(deleteClipFolderInTx(t, repo, uuid.Nil), repository.ErrNilID.Error())
	})

	t.Run("not found(UUIDv4)", func(t *testing.T) {
		t.Parallel()
		assert := assert.New(t)

		assert.EqualError(deleteClipFolderInTx(t, repo, uuid.Must(uuid.NewV4())), repository.ErrNotFound.Error())
	})
	t.Run("not found(UUIDv7)", func(t *testing.T) {
		t.Parallel()
		assert := assert.New(t)

		assert.EqualError(deleteClipFolderInTx(t, repo, uuid.Must(uuid.NewV7())), repository.ErrNotFound.Error())
	})

	t.Run("success", func(t *testing.T) {
		t.Parallel()
		assert := assert.New(t)

		clipFolder := mustMakeClipFolder(t, repo, user.GetID(), rand, rand)

		if assert.NoError(deleteClipFolderInTx(t, repo, clipFolder.ID)) {
			_, err := repo.GetClipFolder(context.TODO(), clipFolder.ID)
			assert.EqualError(err, repository.ErrNotFound.Error())
		}
	})

}

func TestRepositoryImpl_DeleteClipFolderMessage(t *testing.T) {
	t.Parallel()
	repo, _, _, user, channel := setupWithUserAndChannel(t, common3, false)

	t.Run("nil id", func(t *testing.T) {
		t.Parallel()
		assert := assert.New(t)

		assert.EqualError(deleteClipFolderMessageInTx(t, repo, uuid.Nil, uuid.Nil), repository.ErrNilID.Error())
	})

	t.Run("not found(UUIDv4)", func(t *testing.T) {
		t.Parallel()
		assert := assert.New(t)

		assert.EqualError(deleteClipFolderMessageInTx(t, repo, uuid.Must(uuid.NewV4()), uuid.Must(uuid.NewV4())), repository.ErrNotFound.Error())
	})
	t.Run("not found(UUIDv7)", func(t *testing.T) {
		t.Parallel()
		assert := assert.New(t)

		assert.EqualError(deleteClipFolderMessageInTx(t, repo, uuid.Must(uuid.NewV7()), uuid.Must(uuid.NewV7())), repository.ErrNotFound.Error())
	})

	t.Run("success", func(t *testing.T) {
		t.Parallel()
		assert := assert.New(t)

		clipFolder := mustMakeClipFolder(t, repo, user.GetID(), rand, rand)
		message := mustMakeMessage(t, repo, user.GetID(), channel.ID)
		clipFolderMessage := mustMakeClipFolderMessage(t, repo, clipFolder.ID, message.ID)

		if assert.NoError(deleteClipFolderMessageInTx(t, repo, clipFolderMessage.FolderID, clipFolderMessage.MessageID)) {
			messages, _, err := repo.GetClipFolderMessages(context.TODO(), clipFolderMessage.FolderID, repository.ClipFolderMessageQuery{})
			assert.Equal([]*model.ClipFolderMessage{}, messages)
			assert.NoError(err)
		}

	})
}

func TestRepositoryImpl_AddClipFolderMessage(t *testing.T) {
	repo, _, _, user, channel := setupWithUserAndChannel(t, common3, false)

	t.Run("nil id", func(t *testing.T) {
		t.Parallel()
		assert := assert.New(t)
		_, err := addClipFolderMessageInTx(t, repo, uuid.Nil, uuid.Nil)
		assert.EqualError(err, repository.ErrNilID.Error())
	})

	t.Run("not found(UUIDv4)", func(t *testing.T) {
		t.Parallel()
		assert := assert.New(t)
		_, err := addClipFolderMessageInTx(t, repo, uuid.Must(uuid.NewV4()), uuid.Must(uuid.NewV4()))
		assert.EqualError(err, repository.ErrNotFound.Error())
	})
	t.Run("not found(UUIDv7)", func(t *testing.T) {
		t.Parallel()
		assert := assert.New(t)
		_, err := addClipFolderMessageInTx(t, repo, uuid.Must(uuid.NewV7()), uuid.Must(uuid.NewV7()))
		assert.EqualError(err, repository.ErrNotFound.Error())
	})

	t.Run("already exist", func(t *testing.T) {
		t.Parallel()
		assert := assert.New(t)
		clipFolder := mustMakeClipFolder(t, repo, user.GetID(), rand, rand)
		message := mustMakeMessage(t, repo, user.GetID(), channel.ID)
		clipFolderMessage := mustMakeClipFolderMessage(t, repo, clipFolder.ID, message.ID)

		_, err := addClipFolderMessageInTx(t, repo, clipFolderMessage.FolderID, clipFolderMessage.MessageID)
		assert.EqualError(err, repository.ErrAlreadyExists.Error())
	})

	t.Run("success", func(t *testing.T) {
		t.Parallel()
		assert := assert.New(t)

		clipFolder := mustMakeClipFolder(t, repo, user.GetID(), rand, rand)
		message := mustMakeMessage(t, repo, user.GetID(), channel.ID)

		cfm, err := addClipFolderMessageInTx(t, repo, clipFolder.ID, message.ID)

		if assert.NoError(err) {
			assert.Equal(message.ID, cfm.MessageID)
			assert.Equal(clipFolder.ID, cfm.FolderID)
			assert.NotEmpty(cfm.CreatedAt)
			assert.Equal(message.ID, cfm.MessageID)
		}

	})
}

func TestRepositoryImpl_GetClipFoldersByUserID(t *testing.T) {
	repo, _, _, user := setupWithUser(t, common3, false)
	t.Run("nil id", func(t *testing.T) {
		t.Parallel()
		assert := assert.New(t)
		_, err := repo.GetClipFoldersByUserID(context.TODO(), uuid.Nil)
		assert.EqualError(err, repository.ErrNilID.Error())
	})
	t.Run("success", func(t *testing.T) {
		t.Parallel()
		assert := assert.New(t)
		otherUser := mustMakeUser(t, repo, rand, false)
		n := 10
		for range n {
			mustMakeClipFolder(t, repo, user.GetID(), rand, rand)
		}
		mustMakeClipFolder(t, repo, otherUser.GetID(), rand, rand)
		clipFolders, err := repo.GetClipFoldersByUserID(context.TODO(), user.GetID())
		if assert.NoError(err) {
			assert.Len(clipFolders, n)
			for _, clipFolder := range clipFolders {
				assert.Equal(user.GetID(), clipFolder.OwnerID)
			}
		}
	})
}

func TestRepositoryImpl_GetClipFolder(t *testing.T) {
	repo, _, _, user := setupWithUser(t, common3, false)

	t.Run("nil id", func(t *testing.T) {
		t.Parallel()
		assert := assert.New(t)

		_, err := repo.GetClipFolder(context.TODO(), uuid.Nil)
		assert.EqualError(err, repository.ErrNilID.Error())
	})

	t.Run("not found(UUIDv4)", func(t *testing.T) {
		t.Parallel()
		assert := assert.New(t)

		_, err := repo.GetClipFolder(context.TODO(), uuid.Must(uuid.NewV4()))
		assert.EqualError(err, repository.ErrNotFound.Error())
	})

	t.Run("not found(UUIDv7)", func(t *testing.T) {
		t.Parallel()
		assert := assert.New(t)

		_, err := repo.GetClipFolder(context.TODO(), uuid.Must(uuid.NewV7()))
		assert.EqualError(err, repository.ErrNotFound.Error())
	})

	t.Run("success", func(t *testing.T) {
		t.Parallel()
		assert := assert.New(t)

		createdClipFolder := mustMakeClipFolder(t, repo, user.GetID(), rand, rand)
		clipFolder, err := repo.GetClipFolder(context.TODO(), createdClipFolder.ID)

		if assert.NoError(err) {
			assert.Equal(createdClipFolder.Description, clipFolder.Description)
			assert.Equal(createdClipFolder.ID, clipFolder.ID)
			assert.Equal(createdClipFolder.Name, clipFolder.Name)
			assert.Equal(createdClipFolder.OwnerID, clipFolder.OwnerID)
		}

	})
}

func TestRepositoryImpl_GetClipFolderMessages(t *testing.T) {
	repo, _, _, user, channel := setupWithUserAndChannel(t, common3, false)

	t.Run("nil id", func(t *testing.T) {
		t.Parallel()
		assert := assert.New(t)
		_, _, err := repo.GetClipFolderMessages(context.TODO(), uuid.Nil, repository.ClipFolderMessageQuery{})
		assert.EqualError(err, repository.ErrNilID.Error())
	})

	t.Run("not found(UUIDv4)", func(t *testing.T) {
		t.Parallel()
		assert := assert.New(t)
		_, _, err := repo.GetClipFolderMessages(context.TODO(), uuid.Must(uuid.NewV4()), repository.ClipFolderMessageQuery{})
		assert.EqualError(err, repository.ErrNotFound.Error())
	})

	t.Run("not found(UUIDv7)", func(t *testing.T) {
		t.Parallel()
		assert := assert.New(t)
		_, _, err := repo.GetClipFolderMessages(context.TODO(), uuid.Must(uuid.NewV7()), repository.ClipFolderMessageQuery{})
		assert.EqualError(err, repository.ErrNotFound.Error())
	})

	t.Run("success", func(t *testing.T) {
		t.Parallel()
		assert := assert.New(t)

		createdClipFolder := mustMakeClipFolder(t, repo, user.GetID(), rand, rand)
		createdClipFolderMessages := make([]*model.ClipFolderMessage, 10)
		createdMessages := make([]*model.Message, 10)

		n := 10
		for i := range n {
			createdMessages[i] = mustMakeMessage(t, repo, user.GetID(), channel.ID)
			createdClipFolderMessages[i] = mustMakeClipFolderMessage(t, repo, createdClipFolder.ID, createdMessages[i].ID)
		}

		otherCreatedClipFolder := mustMakeClipFolder(t, repo, user.GetID(), rand, rand)
		otherCreatedMessage := mustMakeMessage(t, repo, user.GetID(), channel.ID)
		mustMakeClipFolderMessage(t, repo, otherCreatedClipFolder.ID, otherCreatedMessage.ID)

		clipFolderMessages, more, err := repo.GetClipFolderMessages(context.TODO(), createdClipFolder.ID, repository.ClipFolderMessageQuery{})

		if assert.NoError(err) {
			assert.EqualValues(false, more)
			assert.Len(clipFolderMessages, n)
			for i, clipFolderMessage := range clipFolderMessages {
				assert.Equal(createdClipFolderMessages[n-i-1].FolderID, clipFolderMessage.FolderID)
				assert.Equal(createdClipFolderMessages[n-i-1].MessageID, clipFolderMessage.MessageID)
			}
		}
	})
}

func createClipFolderInTx(t *testing.T, repo repository.Repository, userID uuid.UUID, name, description string) (*model.ClipFolder, error) {
	t.Helper()
	var result *model.ClipFolder
	err := NewTransactionManager(getDB(repo)).WithinTransaction(t.Context(), func(ctx context.Context) error {
		var err error
		result, err = repo.CreateClipFolder(ctx, userID, name, description)
		return err
	})
	return result, err
}

func updateClipFolderInTx(t *testing.T, repo repository.Repository, id uuid.UUID, name, description optional.Of[string]) error {
	t.Helper()
	return NewTransactionManager(getDB(repo)).WithinTransaction(t.Context(), func(ctx context.Context) error {
		_, _, err := repo.UpdateClipFolder(ctx, id, name, description)
		return err
	})
}

func deleteClipFolderInTx(t *testing.T, repo repository.Repository, id uuid.UUID) error {
	t.Helper()
	return NewTransactionManager(getDB(repo)).WithinTransaction(t.Context(), func(ctx context.Context) error {
		_, err := repo.DeleteClipFolder(ctx, id)
		return err
	})
}

func addClipFolderMessageInTx(t *testing.T, repo repository.Repository, folderID, messageID uuid.UUID) (*model.ClipFolderMessage, error) {
	t.Helper()
	var result *model.ClipFolderMessage
	err := NewTransactionManager(getDB(repo)).WithinTransaction(t.Context(), func(ctx context.Context) error {
		var err error
		result, _, err = repo.AddClipFolderMessage(ctx, folderID, messageID)
		return err
	})
	return result, err
}

func deleteClipFolderMessageInTx(t *testing.T, repo repository.Repository, folderID, messageID uuid.UUID) error {
	t.Helper()
	return NewTransactionManager(getDB(repo)).WithinTransaction(t.Context(), func(ctx context.Context) error {
		_, _, err := repo.DeleteClipFolderMessage(ctx, folderID, messageID)
		return err
	})
}

func TestClipServiceWithinTransaction(t *testing.T) {
	r, _, require, user, ch := setupWithUserAndChannel(t, common3, false)
	uid := user.GetID()
	msg := mustMakeMessage(t, r, uid, ch.ID)
	ctx := t.Context()
	_, err := r.CreateClipFolder(ctx, uid, "test", "")
	require.ErrorIs(err, repository.ErrTransactionRequired)
	id := uuid.Must(uuid.NewV7())
	_, _, err = r.UpdateClipFolder(ctx, id, optional.From("new"), optional.Of[string]{})
	require.ErrorIs(err, repository.ErrTransactionRequired)
	_, err = r.DeleteClipFolder(ctx, id)
	require.ErrorIs(err, repository.ErrTransactionRequired)
	_, _, err = r.AddClipFolderMessage(ctx, id, msg.ID)
	require.ErrorIs(err, repository.ErrTransactionRequired)
	_, _, err = r.DeleteClipFolderMessage(ctx, id, msg.ID)
	require.ErrorIs(err, repository.ErrTransactionRequired)

	tx := NewTransactionManager(getDB(r))
	h := hub.New()
	defer h.Close()
	svc := clip.NewService(r, tx, h)
	sub := h.Subscribe(16, event.ClipFolderCreated, event.ClipFolderUpdated, event.ClipFolderDeleted, event.ClipFolderMessageAdded, event.ClipFolderMessageDeleted)
	rollback := errors.New("rollback")
	err = tx.WithinTransaction(ctx, func(inner context.Context) error {
		f, err := svc.CreateFolder(inner, uid, "old", "")
		require.NoError(err)
		id = f.ID
		_, err = svc.AddMessage(inner, id, msg.ID)
		require.NoError(err)
		clips, err := svc.ListMessageClips(inner, uid, msg.ID)
		require.NoError(err)
		require.Len(clips, 1)
		return rollback
	})
	require.ErrorIs(err, rollback)
	_, err = svc.GetFolder(ctx, id)
	require.ErrorIs(err, clip.ErrNotFound)
	require.Empty(sub.Receiver)

	err = tx.WithinTransaction(ctx, func(inner context.Context) error {
		f, err := svc.CreateFolder(inner, uid, "old", "")
		require.NoError(err)
		id = f.ID
		require.NoError(svc.UpdateFolder(inner, id, optional.From("new"), optional.Of[string]{}))
		require.NoError(svc.UpdateFolder(inner, id, optional.Of[string]{}, optional.Of[string]{}))
		_, err = svc.AddMessage(inner, id, msg.ID)
		require.NoError(err)
		duplicate, err := svc.AddMessage(inner, id, msg.ID)
		require.ErrorIs(err, clip.ErrAlreadyExists)
		require.Equal(msg.ID, duplicate.MessageID)
		_, err = svc.AddMessage(inner, id, uuid.Must(uuid.NewV7()))
		require.ErrorIs(err, clip.ErrInvalidMessage)
		for range 2 {
			require.NoError(svc.DeleteMessage(inner, id, msg.ID))
		}
		require.NoError(svc.DeleteFolder(inner, id))
		require.Empty(sub.Receiver)
		return nil
	})
	require.NoError(err)
	want := []string{event.ClipFolderCreated, event.ClipFolderUpdated, event.ClipFolderUpdated, event.ClipFolderMessageAdded, event.ClipFolderMessageDeleted, event.ClipFolderMessageDeleted, event.ClipFolderDeleted}
	require.Len(sub.Receiver, len(want))
	for i, name := range want {
		ev := <-sub.Receiver
		require.Equal(name, ev.Name)
		require.Equal(uid, ev.Fields["user_id"])
		require.Equal(id, ev.Fields["clip_folder_id"])
		if i == 1 {
			payload := event.MustPayload[event.ClipFolderUpdatedPayload](ev.Fields)
			require.Equal(id, payload.OldClipFolder.ID)
			require.Equal("new", payload.ClipFolder.Name)
		}
		if name == event.ClipFolderMessageAdded || name == event.ClipFolderMessageDeleted {
			require.Equal(msg.ID, ev.Fields["clip_folder_message_id"])
		}
	}
}
