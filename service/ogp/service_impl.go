package ogp

import (
	"context"
	"net/url"
	"time"

	"github.com/lthibault/jitterbug/v2"
	"github.com/motoki317/sc"
	"go.uber.org/zap"

	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/repository"
	ogpparser "github.com/traPtitech/traQ/service/ogp/parser"
)

const (
	inMemCacheSize = 1000
	inMemCacheTime = 1 * time.Minute
)

type fetchResult struct {
	ogp       *model.Ogp
	expiresAt time.Time
}

type ServiceImpl struct {
	parser *ogpparser.Parser
	repo   repository.OgpCacheRepository
	tx     repository.TransactionManager
	logger *zap.Logger

	cachePurger *jitterbug.Ticker
	serviceDone chan struct{}
	purgerDone  chan struct{}
	inMemCache  *sc.Cache[string, fetchResult]
}

func NewServiceImpl(repo repository.OgpCacheRepository, tx repository.TransactionManager, logger *zap.Logger, config Config) (Service, error) {
	s := &ServiceImpl{
		parser: ogpparser.NewParser(config, logger),
		repo:   repo,
		tx:     tx,
		logger: logger,

		cachePurger: jitterbug.New(time.Hour*24, &jitterbug.Uniform{
			Min: time.Hour * 23,
		}),
		serviceDone: make(chan struct{}),
		purgerDone:  make(chan struct{}),
	}
	s.inMemCache = sc.NewMust(s.getMetaOrCreate, inMemCacheTime, inMemCacheTime, sc.WithLRUBackend(inMemCacheSize))
	if err := s.start(); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *ServiceImpl) start() error {
	go func() {
		defer close(s.purgerDone)
		for {
			select {
			case _, ok := <-s.cachePurger.C:
				if !ok {
					return
				}
				if err := s.tx.WithinTransaction(context.Background(), s.repo.DeleteStaleOgpCache); err != nil {
					s.logger.Error("an error occurred while deleting stale ogp caches", zap.Error(err))
				}
			case <-s.serviceDone:
				return
			}
		}
	}()

	s.logger.Info("OGP service started")
	return nil
}

func (s *ServiceImpl) Shutdown() error {
	s.cachePurger.Stop()
	close(s.serviceDone)
	<-s.purgerDone
	return nil
}

func (s *ServiceImpl) GetMeta(ctx context.Context, url *url.URL) (ogp *model.Ogp, expiresAt time.Time, err error) {
	var res fetchResult
	if s.tx.InTransaction(ctx) {
		res, err = s.getMetaOrCreate(ctx, url.String())
	} else {
		res, err = s.inMemCache.Get(ctx, url.String())
	}
	if err != nil {
		return nil, time.Time{}, err
	}
	return res.ogp, res.expiresAt, nil
}

// getMetaOrCreate OGP情報をDBのキャッシュから取得し、存在しなかった場合はリクエストを飛ばし新たに作成します。
func (s *ServiceImpl) getMetaOrCreate(ctx context.Context, urlStr string) (res fetchResult, err error) {
	cache, err := s.repo.GetOgpCache(ctx, urlStr)
	if err != nil && err != repository.ErrNotFound {
		return fetchResult{}, err
	}

	// インメモリキャッシュ分厳しく判定する
	now := time.Now().Add(inMemCacheTime)
	isCacheHit := err == nil && now.Before(cache.ExpiresAt)
	isCacheExpired := err == nil && !now.Before(cache.ExpiresAt)
	if isCacheHit {
		if cache.Valid {
			// 通常のキャッシュヒット
			return fetchResult{&cache.Content, cache.ExpiresAt}, nil
		}
		// ネガティブキャッシュヒット
		return fetchResult{nil, cache.ExpiresAt}, nil
	}
	if isCacheExpired {
		if err := s.tx.WithinTransaction(ctx, func(ctx context.Context) error { return s.repo.DeleteOgpCache(ctx, urlStr) }); err != nil && err != repository.ErrNotFound {
			return fetchResult{}, err
		}
	}

	// キャッシュが存在しなかったか期限切れだったので、リクエストを飛ばす
	u, err := url.Parse(urlStr)
	if err != nil {
		return fetchResult{}, err
	}

	og, meta, err := s.parser.ParseMetaForURL(u)
	var content *model.Ogp

	if err == nil {
		content = s.parser.MergeDefaultPageMetaAndOpenGraph(og, meta)
	}

	duration := cacheDuration(meta, err)
	if duration == 0 {
		return fetchResult{content, time.Now().Add(inMemCacheTime)}, nil
	}

	err = s.tx.WithinTransaction(ctx, func(ctx context.Context) error {
		var err error
		cache, err = s.repo.CreateOgpCache(ctx, urlStr, content, duration)
		return err
	})
	if err != nil {
		return fetchResult{}, err
	}

	return fetchResult{content, cache.ExpiresAt}, nil
}

// 0 の場合はインメモリキャッシュだけを使う。
func cacheDuration(meta *ogpparser.DefaultPageMeta, err error) time.Duration {
	switch err {
	case nil:
		if meta.RetrySoon {
			return 0
		}

		return DefaultCacheDuration
	case ogpparser.ErrClient, ogpparser.ErrParse, ogpparser.ErrNetwork, ogpparser.ErrContentTypeNotSupported, ogpparser.ErrNotAllowed:
		return DefaultNegativeCacheDuration
	default:
		return 0
	}
}

func (s *ServiceImpl) DeleteCache(ctx context.Context, url *url.URL) error {
	key := url.String()
	return s.tx.WithinTransaction(ctx, func(ctx context.Context) error {
		err := s.repo.DeleteOgpCache(ctx, key)
		// キャッシュが見つからなかった場合でも、削除されてはいるので正常とみなす
		if err != nil && err != repository.ErrNotFound {
			return err
		}

		s.tx.AfterCommit(ctx, func() {
			s.inMemCache.Forget(key)
		})
		return nil
	})
}
