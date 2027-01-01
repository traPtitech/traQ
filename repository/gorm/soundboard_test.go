package gorm

import (
	"context"
	"testing"

	"github.com/gofrs/uuid"

	"github.com/traPtitech/traQ/repository"
)

func TestRepositoryImpl_GetSoundboardItem(t *testing.T) {
	t.Parallel()
	repo, assert, require, user := setupWithUser(t, common3, false)

	ids := []uuid.UUID{uuid.Must(uuid.NewV7()), uuid.Must(uuid.NewV7())}
	for _, id := range ids {
		require.NoError(repo.CreateSoundboardItem(context.TODO(), repository.CreateSoundboardItemArgs{
			SoundID:   id,
			SoundName: id.String()[:20],
			CreatorID: user.GetID(),
		}))
	}

	for _, id := range ids {
		item, err := repo.GetSoundboardItem(context.TODO(), id)
		if assert.NoError(err) {
			assert.Equal(id, item.ID)
			assert.Equal(id.String()[:20], item.Name)
			assert.Equal(user.GetID(), item.CreatorID)
		}
	}

	for _, id := range []uuid.UUID{uuid.Nil, uuid.Must(uuid.NewV7())} {
		_, err := repo.GetSoundboardItem(context.TODO(), id)
		assert.ErrorIs(err, repository.ErrNotFound)
	}
}
