package ogp

import (
	"context"
	"errors"
	"net/url"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/repository"
	ogpparser "github.com/traPtitech/traQ/service/ogp/parser"
	"github.com/traPtitech/traQ/testutils"
)

func TestCacheDuration(t *testing.T) {
	require.Equal(t, 7*24*time.Hour, cacheDuration(&ogpparser.DefaultPageMeta{}, nil))
	require.Zero(t, cacheDuration(&ogpparser.DefaultPageMeta{RetrySoon: true}, nil))
	require.Zero(t, cacheDuration(nil, ogpparser.ErrServer))
	require.Zero(t, cacheDuration(nil, ogpparser.ErrTemporary))

	for _, err := range []error{
		ogpparser.ErrClient, ogpparser.ErrParse, ogpparser.ErrNetwork,
		ogpparser.ErrContentTypeNotSupported, ogpparser.ErrNotAllowed,
	} {
		require.Equal(t, 24*time.Hour, cacheDuration(nil, err), err.Error())
	}
}

type cacheRepo struct {
	repository.OgpCacheRepository
	reads     int
	deleteErr error
}

func (r *cacheRepo) GetOgpCache(context.Context, string) (*model.OgpCache, error) {
	r.reads++
	return &model.OgpCache{Valid: true, Content: model.Ogp{Title: "cached"}, ExpiresAt: time.Now().Add(time.Hour)}, nil
}

func (r *cacheRepo) DeleteOgpCache(context.Context, string) error {
	return r.deleteErr
}

func TestDeleteCacheAfterCommit(t *testing.T) {
	t.Parallel()
	tx := &testutils.TransactionManager{}
	repo := &cacheRepo{}
	s, err := NewServiceImpl(repo, tx, zap.NewNop(), Config{})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, s.Shutdown()) })
	u := &url.URL{Scheme: "https", Host: "example.com"}
	checkReads := func(want int) {
		t.Helper()
		meta, _, err := s.GetMeta(t.Context(), u)
		require.NoError(t, err)
		require.Equal(t, "cached", meta.Title)
		require.Equal(t, want, repo.reads)
	}

	checkReads(1)
	commitErr := errors.New("commit failed")
	tx.CommitErr = commitErr
	err = tx.WithinTransaction(t.Context(), func(ctx context.Context) error {
		return s.DeleteCache(ctx, u)
	})
	require.ErrorIs(t, err, commitErr)
	checkReads(1)

	tx.CommitErr = nil
	repo.deleteErr = repository.ErrNotFound
	err = tx.WithinTransaction(t.Context(), func(ctx context.Context) error {
		require.NoError(t, s.DeleteCache(ctx, u))
		checkReads(1)
		return nil
	})
	require.NoError(t, err)
	checkReads(2)

	repo.deleteErr = context.Canceled
	require.ErrorIs(t, s.DeleteCache(t.Context(), u), context.Canceled)
	checkReads(2)
	repo.deleteErr = nil
	require.NoError(t, s.DeleteCache(t.Context(), u))
	checkReads(3)
}

func TestGetMetaBypassesSharedCacheInsideTransaction(t *testing.T) {
	t.Parallel()
	tx := &testutils.TransactionManager{}
	repo := &cacheRepo{}
	s, err := NewServiceImpl(repo, tx, zap.NewNop(), Config{})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, s.Shutdown()) })
	u := &url.URL{Scheme: "https", Host: "example.com"}
	read := func(ctx context.Context) error {
		_, _, err := s.GetMeta(ctx, u)
		return err
	}
	require.NoError(t, read(t.Context()))
	require.NoError(t, tx.WithinTransaction(t.Context(), read))
	require.Equal(t, 2, repo.reads)
	require.NoError(t, read(t.Context()))
	require.Equal(t, 2, repo.reads)
}
