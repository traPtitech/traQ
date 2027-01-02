package gorm

import (
	"context"
	"crypto/sha1"
	"fmt"
	"time"

	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/repository"
)

func getURLHash(url string) (string, error) {
	hash := sha1.New()
	_, _ = hash.Write([]byte(url))
	return fmt.Sprintf("%x", hash.Sum(nil)), nil
}

// CreateOgpCache implements OgpCacheRepository interface.
func (repo *Repository) CreateOgpCache(ctx context.Context, url string, content *model.Ogp, cacheFor time.Duration) (*model.OgpCache, error) {
	tx, err := repo.requireTx(ctx)
	if err != nil {
		return nil, err
	}
	urlHash, err := getURLHash(url)
	if err != nil {
		return nil, err
	}

	ogpCache := &model.OgpCache{
		URL:       url,
		URLHash:   urlHash,
		Content:   model.Ogp{},
		Valid:     content != nil,
		ExpiresAt: time.Now().Add(cacheFor),
	}

	if content != nil {
		ogpCache.Content = *content
	}

	if err := tx.Create(ogpCache).Error; err != nil {
		return nil, err
	}
	return ogpCache, nil
}

// GetOgpCache implements OgpCacheRepository interface.
func (repo *Repository) GetOgpCache(ctx context.Context, url string) (c *model.OgpCache, err error) {
	urlHash, err := getURLHash(url)
	if err != nil {
		return nil, err
	}

	c = &model.OgpCache{}
	if err = repo.dbFor(ctx).Take(c, &model.OgpCache{URL: url, URLHash: urlHash}).Error; err != nil {
		return nil, convertError(err)
	}
	return c, nil
}

// DeleteOgpCache implements OgpCacheRepository interface.
func (repo *Repository) DeleteOgpCache(ctx context.Context, url string) error {
	tx, err := repo.requireTx(ctx)
	if err != nil {
		return err
	}
	urlHash, err := getURLHash(url)
	if err != nil {
		return err
	}
	// URL は一意制約がないため、従来の Take と同じく 1 件だけ削除する。
	result := tx.Where(&model.OgpCache{URL: url, URLHash: urlHash}).Limit(1).Delete(&model.OgpCache{})
	if result.Error != nil {
		return convertError(result.Error)
	}
	if result.RowsAffected == 0 {
		return repository.ErrNotFound
	}
	return nil
}

// DeleteStaleOgpCache implements OgpCacheRepository interface.
func (repo *Repository) DeleteStaleOgpCache(ctx context.Context) error {
	tx, err := repo.requireTx(ctx)
	if err != nil {
		return err
	}
	return tx.
		Where("expires_at < ?", time.Now()).
		Delete(&model.OgpCache{}).
		Error
}
