package gorm

import (
	"context"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/stretchr/testify/assert"

	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/repository"
	random2 "github.com/traPtitech/traQ/utils/random"
)

func TestRepositoryImpl_AddUserTag(t *testing.T) {
	t.Parallel()
	repo, assert, _, user := setupWithUser(t, common2, false)
	tx := NewTransactionManager(getDB(repo))

	tag := mustMakeTag(t, repo, rand)
	assert.NoError(tx.WithinTransaction(t.Context(), func(ctx context.Context) error {
		return repo.AddUserTag(ctx, user.GetID(), tag.ID)
	}))
	assert.Error(tx.WithinTransaction(t.Context(), func(ctx context.Context) error {
		return repo.AddUserTag(ctx, user.GetID(), tag.ID)
	}))
	assert.Error(tx.WithinTransaction(t.Context(), func(ctx context.Context) error {
		return repo.AddUserTag(ctx, user.GetID(), uuid.Nil)
	}))
}

func TestRepositoryImpl_ChangeUserTagLock(t *testing.T) {
	t.Parallel()
	repo, assert, require, user := setupWithUser(t, common2, false)
	tx := NewTransactionManager(getDB(repo))

	tag := mustMakeTag(t, repo, rand)
	mustAddTagToUser(t, repo, user.GetID(), tag.ID)

	if assert.NoError(tx.WithinTransaction(t.Context(), func(ctx context.Context) error {
		return repo.ChangeUserTagLock(ctx, user.GetID(), tag.ID, true)
	})) {
		tag, err := repo.GetUserTag(context.TODO(), user.GetID(), tag.ID)
		require.NoError(err)
		assert.True(tag.GetIsLocked())
	}

	if assert.NoError(tx.WithinTransaction(t.Context(), func(ctx context.Context) error {
		return repo.ChangeUserTagLock(ctx, user.GetID(), tag.ID, false)
	})) {
		tag, err := repo.GetUserTag(context.TODO(), user.GetID(), tag.ID)
		require.NoError(err)
		assert.False(tag.GetIsLocked())
	}

	assert.Error(tx.WithinTransaction(t.Context(), func(ctx context.Context) error {
		return repo.ChangeUserTagLock(ctx, uuid.Nil, tag.ID, true)
	}))
}

func TestRepositoryImpl_DeleteUserTag(t *testing.T) {
	t.Parallel()
	repo, _, _, user := setupWithUser(t, common2, false)
	tx := NewTransactionManager(getDB(repo))

	tag := mustMakeTag(t, repo, rand)
	mustAddTagToUser(t, repo, user.GetID(), tag.ID)
	tag2 := mustMakeTag(t, repo, rand)
	mustAddTagToUser(t, repo, user.GetID(), tag2.ID)

	t.Run("Success", func(t *testing.T) {
		t.Parallel()
		assert := assert.New(t)

		if assert.NoError(tx.WithinTransaction(t.Context(), func(ctx context.Context) error {
			_, err := repo.DeleteUserTag(ctx, user.GetID(), tag.ID)
			return err
		})) {
			_, err := repo.GetUserTag(context.TODO(), user.GetID(), tag.ID)
			assert.Error(err)
		}

		_, err := repo.GetUserTag(context.TODO(), user.GetID(), tag2.ID)
		assert.NoError(err)
	})

	t.Run("nil", func(t *testing.T) {
		t.Parallel()

		assert.Error(t, tx.WithinTransaction(t.Context(), func(ctx context.Context) error {
			_, err := repo.DeleteUserTag(ctx, uuid.Nil, tag.ID)
			return err
		}))
	})
}

func TestRepositoryImpl_GetUserTagsByUserID(t *testing.T) {
	t.Parallel()
	repo, _, _, user := setupWithUser(t, common2, false)

	var createdTags []string
	for range 10 {
		tag := mustMakeTag(t, repo, rand)
		mustAddTagToUser(t, repo, user.GetID(), tag.ID)
		createdTags = append(createdTags, tag.Name)
	}

	t.Run("has", func(t *testing.T) {
		t.Parallel()
		assert := assert.New(t)

		tags, err := repo.GetUserTagsByUserID(context.TODO(), user.GetID())
		if assert.NoError(err) {
			temp := make([]string, len(tags))
			for i, v := range tags {
				temp[i] = v.GetTag()
			}
			assert.ElementsMatch(temp, createdTags)
		}
	})

	t.Run("has no", func(t *testing.T) {
		t.Parallel()
		assert := assert.New(t)

		tags, err := repo.GetUserTagsByUserID(context.TODO(), uuid.Nil)
		if assert.NoError(err) {
			assert.Empty(tags)
		}
	})
}

func TestRepositoryImpl_GetUserTag(t *testing.T) {
	t.Parallel()
	repo, _, _, user := setupWithUser(t, common2, false)

	tag := mustMakeTag(t, repo, rand)
	mustAddTagToUser(t, repo, user.GetID(), tag.ID)

	t.Run("found", func(t *testing.T) {
		t.Parallel()
		assert := assert.New(t)

		ut, err := repo.GetUserTag(context.TODO(), user.GetID(), tag.ID)
		if assert.NoError(err) {
			assert.Equal(user.GetID(), ut.GetUserID())
			assert.Equal(tag.ID, ut.GetTagID())
			assert.False(ut.GetIsLocked())
			assert.NotZero(ut.GetCreatedAt())
			assert.NotZero(ut.GetUpdatedAt())
			assert.NotZero(ut.GetTag())
		}
	})

	t.Run("not found", func(t *testing.T) {
		t.Parallel()
		assert := assert.New(t)

		_, err := repo.GetUserTag(context.TODO(), user.GetID(), uuid.Nil)
		assert.Error(err)
	})
}

func TestRepositoryImpl_GetUserIDsByTagID(t *testing.T) {
	t.Parallel()
	repo, _, _ := setup(t, common2)

	tag := mustMakeTag(t, repo, rand)
	for range 10 {
		mustAddTagToUser(t, repo, mustMakeUser(t, repo, rand, false).GetID(), tag.ID)
	}

	t.Run("found", func(t *testing.T) {
		t.Parallel()
		assert := assert.New(t)

		ids, err := repo.GetUserIDsByTagID(context.TODO(), tag.ID)
		if assert.NoError(err) {
			assert.Len(ids, 10)
		}
	})

	t.Run("not found", func(t *testing.T) {
		t.Parallel()
		assert := assert.New(t)

		ids, err := repo.GetUserIDsByTagID(context.TODO(), uuid.Nil)
		if assert.NoError(err) {
			assert.Len(ids, 0)
		}
	})
}

func TestRepositoryImpl_GetTagByID(t *testing.T) {
	t.Parallel()
	repo, assert, _ := setup(t, common2)

	tag := mustMakeTag(t, repo, rand)

	r, err := repo.GetTagByID(context.TODO(), tag.ID)
	if assert.NoError(err) {
		assert.Equal(tag.Name, r.Name)
	}

	_, err = repo.GetTagByID(context.TODO(), uuid.Must(uuid.NewV4()))
	assert.Error(err)

	_, err = repo.GetTagByID(context.TODO(), uuid.Must(uuid.NewV7()))
	assert.Error(err)

	_, err = repo.GetTagByID(context.TODO(), uuid.Nil)
	assert.Error(err)
}

func TestRepositoryImpl_GetOrCreateTagByName(t *testing.T) {
	t.Parallel()
	repo, assert, _ := setup(t, common2)

	s := random2.AlphaNumeric(20)
	tag := mustMakeTag(t, repo, s)

	r, err := runInTx(t, repo, func(ctx context.Context) (*model.Tag, error) { return repo.GetOrCreateTag(ctx, s) })
	if assert.NoError(err) {
		assert.Equal(tag.ID, r.ID)
	}

	b := random2.AlphaNumeric(20)
	r, err = runInTx(t, repo, func(ctx context.Context) (*model.Tag, error) { return repo.GetOrCreateTag(ctx, b) })
	if assert.NoError(err) {
		assert.NotZero(r.ID)
		assert.Equal(b, r.Name)
		assert.NotZero(r.CreatedAt)
		assert.NotZero(r.UpdatedAt)
	}

	_, err = runInTx(t, repo, func(ctx context.Context) (*model.Tag, error) { return repo.GetOrCreateTag(ctx, "") })
	assert.Error(err)

	_, err = runInTx(t, repo, func(ctx context.Context) (*model.Tag, error) {
		return repo.GetOrCreateTag(ctx, random2.AlphaNumeric(31))
	})
	assert.Error(err)
}

func TestRepositoryImpl_TagRequiresTransaction(t *testing.T) {
	t.Parallel()
	repo, _, require, user := setupWithUser(t, common2, false)
	ctx := t.Context()
	id := user.GetID()
	tag := mustMakeTag(t, repo, rand)
	name := random2.AlphaNumeric(20)
	_, err := repo.GetOrCreateTag(ctx, name)
	require.ErrorIs(err, repository.ErrTransactionRequired)
	var count int64
	require.NoError(getDB(repo).Model(&model.Tag{}).Where("name = ?", name).Count(&count).Error)
	require.Zero(count)
	require.ErrorIs(repo.AddUserTag(ctx, id, tag.ID), repository.ErrTransactionRequired)
	_, err = repo.GetUserTag(ctx, id, tag.ID)
	require.ErrorIs(err, repository.ErrNotFound)
	mustAddTagToUser(t, repo, id, tag.ID)
	_, err = repo.GetUserTagForUpdate(ctx, id, tag.ID)
	require.ErrorIs(err, repository.ErrTransactionRequired)
	require.ErrorIs(repo.ChangeUserTagLock(ctx, id, tag.ID, true), repository.ErrTransactionRequired)
	_, err = repo.DeleteUserTag(ctx, id, tag.ID)
	require.ErrorIs(err, repository.ErrTransactionRequired)
	got, err := repo.GetUserTag(ctx, id, tag.ID)
	require.NoError(err)
	require.False(got.GetIsLocked())
}
