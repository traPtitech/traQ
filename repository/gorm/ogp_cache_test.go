package gorm

import (
	"context"
	"testing"
	"time"

	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/repository"
)

func TestOgpCache(t *testing.T) {
	t.Parallel()
	repo, _, require := setup(t, common)
	tx := NewTransactionManager(getDB(repo))
	url := "https://example.com/" + mustGenerateUUID(false).String()
	content := &model.Ogp{Title: "cached"}
	err := tx.WithinTransaction(t.Context(), func(ctx context.Context) error {
		require.ErrorIs(repo.DeleteOgpCache(ctx, url), repository.ErrNotFound)
		cache, err := repo.CreateOgpCache(ctx, url, content, time.Hour)
		require.NoError(err)
		saved, err := repo.GetOgpCache(ctx, url)
		require.NoError(err)
		require.Equal(cache.ID, saved.ID)
		require.True(saved.Valid)
		require.Equal(*content, saved.Content)
		_, err = repo.CreateOgpCache(ctx, url, nil, time.Hour)
		require.NoError(err)
		require.NoError(repo.DeleteOgpCache(ctx, url))
		_, err = repo.GetOgpCache(ctx, url)
		require.NoError(err)
		require.NoError(repo.DeleteOgpCache(ctx, url))
		require.ErrorIs(repo.DeleteOgpCache(ctx, url), repository.ErrNotFound)
		_, err = repo.CreateOgpCache(ctx, url, nil, -time.Hour)
		require.NoError(err)
		negative, err := repo.GetOgpCache(ctx, url)
		require.NoError(err)
		require.False(negative.Valid)
		require.NoError(repo.DeleteStaleOgpCache(ctx))
		_, err = repo.GetOgpCache(ctx, url)
		require.ErrorIs(err, repository.ErrNotFound)
		_, err = repo.CreateOgpCache(ctx, url, content, time.Hour)
		require.NoError(err)
		return context.Canceled
	})
	require.ErrorIs(err, context.Canceled)
	_, err = repo.GetOgpCache(t.Context(), url)
	require.ErrorIs(err, repository.ErrNotFound)
}
