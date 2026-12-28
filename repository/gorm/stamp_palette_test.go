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
	"github.com/traPtitech/traQ/service/stamp"
	"github.com/traPtitech/traQ/service/stamppalette"
	"github.com/traPtitech/traQ/utils/optional"
	random2 "github.com/traPtitech/traQ/utils/random"
)

func TestRepositoryImpl_CreateStampPalette(t *testing.T) {
	t.Parallel()
	repo, _, _, user := setupWithUser(t, common2, false)

	t.Run("nil user id", func(t *testing.T) {
		t.Parallel()
		assert := assert.New(t)

		_, err := createStampPaletteInTx(t, repo, random2.AlphaNumeric(20), random2.AlphaNumeric(100), make([]uuid.UUID, 0), uuid.Nil)
		assert.Error(err)
	})

	t.Run("success", func(t *testing.T) {
		t.Parallel()
		assert := assert.New(t)

		name := random2.AlphaNumeric(20)
		description := random2.AlphaNumeric(100)
		stamps := make([]uuid.UUID, 0)
		n := 100
		for range n {
			s := mustMakeStamp(t, repo, rand, user.GetID())
			stamps = append(stamps, s.ID)
		}
		sp, err := createStampPaletteInTx(t, repo, name, description, stamps, user.GetID())
		if assert.NoError(err) {
			assert.NotEmpty(sp.ID)
			assert.Equal(name, sp.Name)
			assert.Equal(description, sp.Description)
			assert.Equal(user.GetID(), sp.CreatorID)
			assert.EqualValues(stamps, sp.Stamps)
			assert.NotEmpty(sp.CreatedAt)
			assert.NotEmpty(sp.UpdatedAt)
		}
	})
}

func TestRepositoryImpl_UpdateStampPalette(t *testing.T) {
	t.Parallel()
	repo, _, _, user := setupWithUser(t, common2, false)

	stampPalette := mustMakeStampPalette(t, repo, rand, rand, make([]uuid.UUID, 0), user.GetID())

	t.Run("nil id", func(t *testing.T) {
		t.Parallel()
		assert := assert.New(t)

		assert.EqualError(updateStampPaletteInTx(t, repo, uuid.Nil, repository.UpdateStampPaletteArgs{}), repository.ErrNilID.Error())
	})

	t.Run("not found(UUIDv4)", func(t *testing.T) {
		t.Parallel()
		assert := assert.New(t)

		assert.EqualError(updateStampPaletteInTx(t, repo, uuid.Must(uuid.NewV4()), repository.UpdateStampPaletteArgs{}), repository.ErrNotFound.Error())
	})

	t.Run("not found(UUIDv7)", func(t *testing.T) {
		t.Parallel()
		assert := assert.New(t)

		assert.EqualError(updateStampPaletteInTx(t, repo, uuid.Must(uuid.NewV7()), repository.UpdateStampPaletteArgs{}), repository.ErrNotFound.Error())
	})

	t.Run("no change", func(t *testing.T) {
		t.Parallel()
		assert := assert.New(t)

		assert.NoError(updateStampPaletteInTx(t, repo, stampPalette.ID, repository.UpdateStampPaletteArgs{}))
	})

	t.Run("success", func(t *testing.T) {
		t.Parallel()
		assert, require := assertAndRequire(t)

		stampPalette := mustMakeStampPalette(t, repo, rand, rand, make([]uuid.UUID, 0), user.GetID())
		newName := random2.AlphaNumeric(20)
		newDescription := random2.AlphaNumeric(100)

		if assert.NoError(updateStampPaletteInTx(t, repo, stampPalette.ID, repository.UpdateStampPaletteArgs{
			Name:        optional.From(newName),
			Description: optional.From(newDescription),
			Stamps:      make([]uuid.UUID, 0),
		})) {
			newStampPalette, err := repo.GetStampPalette(context.TODO(), stampPalette.ID)
			require.NoError(err)
			assert.Equal(newDescription, newStampPalette.Description)
			assert.Equal(newName, newStampPalette.Name)
		}
	})
}

func TestRepositoryImpl_GetStampPalette(t *testing.T) {
	t.Parallel()
	repo, _, _, user := setupWithUser(t, common2, false)

	t.Run("nil id", func(t *testing.T) {
		t.Parallel()
		assert := assert.New(t)

		_, err := repo.GetStampPalette(context.TODO(), uuid.Nil)
		assert.EqualError(err, repository.ErrNotFound.Error())
	})

	t.Run("not found(UUIDv4)", func(t *testing.T) {
		t.Parallel()
		assert := assert.New(t)

		_, err := repo.GetStampPalette(context.TODO(), uuid.Must(uuid.NewV4()))
		assert.EqualError(err, repository.ErrNotFound.Error())
	})

	t.Run("not found(UUIDv7)", func(t *testing.T) {
		t.Parallel()
		assert := assert.New(t)

		_, err := repo.GetStampPalette(context.TODO(), uuid.Must(uuid.NewV7()))
		assert.EqualError(err, repository.ErrNotFound.Error())
	})

	t.Run("success", func(t *testing.T) {
		t.Parallel()
		assert := assert.New(t)
		createdStampPalette := mustMakeStampPalette(t, repo, rand, rand, make([]uuid.UUID, 0), user.GetID())

		stampPalette, err := repo.GetStampPalette(context.TODO(), createdStampPalette.ID)
		if assert.NoError(err) {
			assert.Equal(createdStampPalette.ID, stampPalette.ID)
			assert.Equal(createdStampPalette.Name, stampPalette.Name)
			assert.Equal(createdStampPalette.Description, stampPalette.Description)
			assert.Equal(createdStampPalette.CreatorID, stampPalette.CreatorID)
		}
	})
}

func TestRepositoryImpl_DeleteStampPalette(t *testing.T) {
	t.Parallel()
	repo, _, _, user := setupWithUser(t, common2, false)

	t.Run("nil id", func(t *testing.T) {
		t.Parallel()
		assert := assert.New(t)

		assert.EqualError(deleteStampPaletteInTx(t, repo, uuid.Nil), repository.ErrNilID.Error())
	})

	t.Run("not found(UUIDv4)", func(t *testing.T) {
		t.Parallel()
		assert := assert.New(t)

		assert.EqualError(deleteStampPaletteInTx(t, repo, uuid.Must(uuid.NewV4())), repository.ErrNotFound.Error())
	})

	t.Run("not found(UUIDv7)", func(t *testing.T) {
		t.Parallel()
		assert := assert.New(t)

		assert.EqualError(deleteStampPaletteInTx(t, repo, uuid.Must(uuid.NewV7())), repository.ErrNotFound.Error())
	})

	t.Run("success", func(t *testing.T) {
		t.Parallel()
		assert := assert.New(t)

		stampPalette := mustMakeStampPalette(t, repo, rand, rand, make([]uuid.UUID, 0), user.GetID())
		if assert.NoError(deleteStampPaletteInTx(t, repo, stampPalette.ID)) {
			_, err := repo.GetStampPalette(context.TODO(), stampPalette.ID)
			assert.EqualError(err, repository.ErrNotFound.Error())
		}
	})
}

func TestRepositoryImpl_GetStampPalettes(t *testing.T) {
	t.Parallel()
	repo, assert, _, user := setupWithUser(t, common2, false)
	otherUser := mustMakeUser(t, repo, rand, false)

	n := 10
	for range 10 {
		mustMakeStampPalette(t, repo, rand, rand, make([]uuid.UUID, 0), user.GetID())
	}
	mustMakeStampPalette(t, repo, rand, rand, make([]uuid.UUID, 0), otherUser.GetID())

	arr, err := repo.GetStampPalettes(context.TODO(), user.GetID())
	if assert.NoError(err) {
		assert.Len(arr, n)
		for _, stampPalette := range arr {
			assert.Equal(user.GetID(), stampPalette.CreatorID)
		}
	}
}

func createStampPaletteInTx(t *testing.T, repo repository.Repository, name, description string, stamps model.UUIDs, userID uuid.UUID) (*model.StampPalette, error) {
	t.Helper()
	var result *model.StampPalette
	err := NewTransactionManager(getDB(repo)).WithinTransaction(t.Context(), func(ctx context.Context) error {
		var err error
		result, err = repo.CreateStampPalette(ctx, name, description, stamps, userID)
		return err
	})
	return result, err
}

func updateStampPaletteInTx(t *testing.T, repo repository.Repository, id uuid.UUID, args repository.UpdateStampPaletteArgs) error {
	t.Helper()
	return NewTransactionManager(getDB(repo)).WithinTransaction(t.Context(), func(ctx context.Context) error {
		_, err := repo.UpdateStampPalette(ctx, id, args)
		return err
	})
}

func deleteStampPaletteInTx(t *testing.T, repo repository.Repository, id uuid.UUID) error {
	t.Helper()
	return NewTransactionManager(getDB(repo)).WithinTransaction(t.Context(), func(ctx context.Context) error {
		_, err := repo.DeleteStampPalette(ctx, id)
		return err
	})
}

func TestStampPaletteServiceWithinTransaction(t *testing.T) {
	r, _, require, user := setupWithUser(t, common2, false)
	uid := user.GetID()
	id := uuid.Must(uuid.NewV7())
	ctx := t.Context()
	_, err := r.CreateStampPalette(ctx, "test", "", model.UUIDs{}, uid)
	require.ErrorIs(err, repository.ErrTransactionRequired)
	_, err = r.UpdateStampPalette(ctx, id, repository.UpdateStampPaletteArgs{})
	require.ErrorIs(err, repository.ErrTransactionRequired)
	_, err = r.DeleteStampPalette(ctx, id)
	require.ErrorIs(err, repository.ErrTransactionRequired)

	tx := NewTransactionManager(getDB(r))
	h := hub.New()
	defer h.Close()
	palettes := stamppalette.NewService(r, tx, h)
	stamps := stamp.NewService(r, tx, h)
	sub := h.Subscribe(8, event.StampCreated, event.StampPaletteCreated, event.StampPaletteUpdated, event.StampPaletteDeleted)
	fid := mustMakeDummyFile(t, r, false).ID
	args := stamp.CreateArgs{Name: "stamp_" + random2.AlphaNumeric(20), FileID: fid, CreatorID: uid}
	rollback := errors.New("rollback")
	err = tx.WithinTransaction(ctx, func(inner context.Context) error {
		created, err := stamps.Create(inner, args)
		require.NoError(err)
		sp, err := palettes.Create(inner, "test", "", model.UUIDs{created.ID}, uid)
		require.NoError(err)
		id = sp.ID
		list, err := palettes.List(inner, uid)
		require.NoError(err)
		require.Len(list, 1)
		return rollback
	})
	require.ErrorIs(err, rollback)
	require.Empty(sub.Receiver)
	_, err = palettes.Get(ctx, id)
	require.ErrorIs(err, stamppalette.ErrNotFound)

	var sid uuid.UUID
	err = tx.WithinTransaction(ctx, func(inner context.Context) error {
		created, err := stamps.Create(inner, args)
		require.NoError(err)
		sid = created.ID
		sp, err := palettes.Create(inner, "test", "", model.UUIDs{sid}, uid)
		require.NoError(err)
		id = sp.ID
		sp.Stamps[0] = uuid.Nil
		require.NoError(palettes.Update(inner, id, stamppalette.UpdateArgs{}))
		require.True(stamppalette.IsArgError(palettes.Update(inner, id, stamppalette.UpdateArgs{Stamps: model.UUIDs{uuid.Must(uuid.NewV7())}})))
		require.NoError(palettes.Update(inner, id, stamppalette.UpdateArgs{Stamps: model.UUIDs{sid, sid}}))
		updated, err := palettes.Get(inner, id)
		require.NoError(err)
		require.Equal(model.UUIDs{sid, sid}, updated.Stamps)
		require.NoError(palettes.Delete(inner, id))
		require.ErrorIs(palettes.Delete(inner, id), stamppalette.ErrNotFound)
		require.Empty(sub.Receiver)
		return nil
	})
	require.NoError(err)
	require.Len(sub.Receiver, 4)
	require.Equal(event.StampCreated, (<-sub.Receiver).Name)
	for _, name := range []string{event.StampPaletteCreated, event.StampPaletteUpdated, event.StampPaletteDeleted} {
		ev := <-sub.Receiver
		require.Equal(name, ev.Name)
		require.Equal(id, ev.Fields["stamp_palette_id"])
		if name == event.StampPaletteUpdated {
			require.Equal(uuid.Nil, ev.Fields["user_id"])
		} else {
			require.Equal(uid, ev.Fields["user_id"])
		}
		if name == event.StampPaletteCreated {
			require.Equal(model.UUIDs{sid}, event.MustPayload[event.StampPaletteCreatedPayload](ev.Fields).StampPalette.Stamps)
		}
	}
}
