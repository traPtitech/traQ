package ogp

import (
	"context"
	"net/url"
	"testing"
	"time"

	"github.com/dyatlov/go-opengraph/opengraph"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/repository"
	ogpparser "github.com/traPtitech/traQ/service/ogp/parser"
	"github.com/traPtitech/traQ/testutils"
)

type stubMetaParser func(*url.URL) (*opengraph.OpenGraph, *ogpparser.DefaultPageMeta, error)

func (f stubMetaParser) ParseMetaForURL(u *url.URL) (*opengraph.OpenGraph, *ogpparser.DefaultPageMeta, error) {
	return f(u)
}

type ogpCacheCall struct {
	url      string
	content  *model.Ogp
	cacheFor time.Duration
}

type stubOgpRepository struct {
	testutils.EmptyTestRepository
	created []ogpCacheCall
}

func (r *stubOgpRepository) GetOgpCache(_ context.Context, _ string) (*model.OgpCache, error) {
	return nil, repository.ErrNotFound
}

func (r *stubOgpRepository) CreateOgpCache(_ context.Context, rawURL string, content *model.Ogp, cacheFor time.Duration) (*model.OgpCache, error) {
	r.created = append(r.created, ogpCacheCall{
		url:      rawURL,
		content:  content,
		cacheFor: cacheFor,
	})

	cache := &model.OgpCache{
		URL:       rawURL,
		Valid:     content != nil,
		ExpiresAt: time.Now().Add(cacheFor),
	}
	if content != nil {
		cache.Content = *content
	}

	return cache, nil
}

func (r *stubOgpRepository) DeleteOgpCache(_ context.Context, _ string) error {
	return nil
}

func (r *stubOgpRepository) DeleteStaleOgpCache(_ context.Context) error {
	return nil
}

func newTestService(t *testing.T, repo *stubOgpRepository, parser metaParser) *ServiceImpl {
	t.Helper()

	svc, err := newServiceImpl(repo, zap.NewNop(), parser)
	require.NoError(t, err)

	t.Cleanup(func() {
		_ = svc.Shutdown()
	})

	return svc
}

func TestServiceImplCacheDuration(t *testing.T) {
	t.Parallel()

	t.Run("positive cache uses DefaultCacheDuration (7 days)", func(t *testing.T) {
		t.Parallel()

		repo := &stubOgpRepository{}
		svc := newTestService(t, repo, stubMetaParser(func(u *url.URL) (*opengraph.OpenGraph, *ogpparser.DefaultPageMeta, error) {
			return &opengraph.OpenGraph{Title: "Example", URL: u.String()}, &ogpparser.DefaultPageMeta{}, nil
		}))

		u, err := url.Parse("https://example.com/")
		require.NoError(t, err)

		res, _, err := svc.GetMeta(context.Background(), u)
		require.NoError(t, err)
		require.NotNil(t, res)
		assert.Equal(t, "Example", res.Title)

		require.Len(t, repo.created, 1)
		assert.NotNil(t, repo.created[0].content)
		assert.Equal(t, DefaultCacheDuration, repo.created[0].cacheFor)
		assert.Equal(t, 7*24*time.Hour, repo.created[0].cacheFor)
	})

	t.Run("negative cache uses DefaultNegativeCacheDuration (1 day)", func(t *testing.T) {
		t.Parallel()

		for _, parseErr := range []error{
			ogpparser.ErrClient,
			ogpparser.ErrParse,
			ogpparser.ErrNetwork,
			ogpparser.ErrContentTypeNotSupported,
			ogpparser.ErrNotAllowed,
		} {
			t.Run(parseErr.Error(), func(t *testing.T) {
				t.Parallel()

				repo := &stubOgpRepository{}
				svc := newTestService(t, repo, stubMetaParser(func(*url.URL) (*opengraph.OpenGraph, *ogpparser.DefaultPageMeta, error) {
					return nil, nil, parseErr
				}))

				u, err := url.Parse("https://example.com/missing")
				require.NoError(t, err)

				res, _, err := svc.GetMeta(context.Background(), u)
				require.NoError(t, err)
				assert.Nil(t, res)

				require.Len(t, repo.created, 1)
				assert.Nil(t, repo.created[0].content)
				assert.Equal(t, DefaultNegativeCacheDuration, repo.created[0].cacheFor)
				assert.Equal(t, 24*time.Hour, repo.created[0].cacheFor)
			})
		}
	})

	t.Run("server error does not create DB cache", func(t *testing.T) {
		t.Parallel()

		repo := &stubOgpRepository{}
		svc := newTestService(t, repo, stubMetaParser(func(*url.URL) (*opengraph.OpenGraph, *ogpparser.DefaultPageMeta, error) {
			return nil, nil, ogpparser.ErrServer
		}))

		u, err := url.Parse("https://example.com/error")
		require.NoError(t, err)

		res, _, err := svc.GetMeta(context.Background(), u)
		require.NoError(t, err)
		assert.Nil(t, res)
		assert.Empty(t, repo.created)
	})
}
