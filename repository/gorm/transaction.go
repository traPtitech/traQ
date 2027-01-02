package gorm

import (
	"context"
	"database/sql"
	"sync"
	"sync/atomic"

	"github.com/gofrs/uuid"
	"gorm.io/gorm"

	"github.com/traPtitech/traQ/repository"
)

type txManager struct{ db *gorm.DB }

func NewTxManager(db *gorm.DB) repository.TxManager { return &txManager{db} }

type txKey struct{}

// Track only the cache keys touched by this transaction. A rollback drops
// the set without invalidating any committed reads.
type transaction struct {
	db       *gorm.DB
	pool     gorm.ConnPool
	closed   atomic.Bool
	mu       sync.Mutex
	users    map[*Repository]map[uuid.UUID]struct{}
	stamps   map[*stampRepository]struct{}
	sessions map[*sessionCache]map[string]struct{}
	messages map[*messageCache]map[uuid.UUID]struct{}
}

func currentTx(ctx context.Context) *transaction {
	tx, _ := ctx.Value(txKey{}).(*transaction)
	return tx
}

func (m *txManager) WithinTransaction(ctx context.Context, fn func(context.Context) error, opts ...*sql.TxOptions) error {
	if currentTx(ctx) != nil {
		return repository.ErrNestedTx
	}
	tx := &transaction{
		pool:     m.db.Statement.ConnPool,
		users:    make(map[*Repository]map[uuid.UUID]struct{}),
		stamps:   make(map[*stampRepository]struct{}),
		sessions: make(map[*sessionCache]map[string]struct{}),
		messages: make(map[*messageCache]map[uuid.UUID]struct{}),
	}
	err := m.db.WithContext(ctx).Transaction(func(db *gorm.DB) error {
		tx.db = db
		defer tx.closed.Store(true)
		return fn(context.WithValue(ctx, txKey{}, tx))
	}, opts...)
	if err != nil {
		return err
	}
	tx.mu.Lock()
	defer tx.mu.Unlock()
	for r, ids := range tx.users {
		for id := range ids {
			r.forgetUser(id)
		}
	}
	for r := range tx.stamps {
		r.purgeCache()
	}
	for cache, tokens := range tx.sessions {
		for token := range tokens {
			cache.Forget(token)
		}
	}
	for cache, ids := range tx.messages {
		for id := range ids {
			cache.Forget(id)
		}
	}
	return nil
}

// Never fall back to an autocommit connection for an invalid transaction
// context. Use a fresh GORM session so the error stays local to this call.
func scopedDB(ctx context.Context, db *gorm.DB, required bool) *gorm.DB {
	tx := currentTx(ctx)
	if tx == nil && !required {
		return db.WithContext(ctx)
	}
	if tx == nil || tx.pool != db.Statement.ConnPool || tx.closed.Load() {
		invalid := db.WithContext(ctx)
		invalid.Error = repository.ErrTxRequired
		return invalid
	}
	return tx.db.WithContext(ctx)
}

func (repo *Repository) dbFor(ctx context.Context) *gorm.DB {
	return scopedDB(ctx, repo.db, false)
}

func (repo *Repository) requireTx(ctx context.Context) (*gorm.DB, error) {
	db := scopedDB(ctx, repo.db, true)
	return db, db.Error
}

func (repo *Repository) withRequiredTx(ctx context.Context, fn func(*gorm.DB) error) error {
	tx, err := repo.requireTx(ctx)
	if err != nil {
		return err
	}
	return fn(tx)
}

func (repo *Repository) invalidateMessage(ctx context.Context, id uuid.UUID) {
	tx := currentTx(ctx)
	tx.mu.Lock()
	defer tx.mu.Unlock()
	ids := tx.messages[repo.messages]
	if ids == nil {
		ids = make(map[uuid.UUID]struct{})
		tx.messages[repo.messages] = ids
	}
	ids[id] = struct{}{}
}

func (repo *Repository) invalidateUser(ctx context.Context, id uuid.UUID) {
	tx := currentTx(ctx)
	tx.mu.Lock()
	defer tx.mu.Unlock()
	ids := tx.users[repo]
	if ids == nil {
		ids = make(map[uuid.UUID]struct{})
		tx.users[repo] = ids
	}
	ids[id] = struct{}{}
}

func (r *stampRepository) invalidateStamps(ctx context.Context) {
	tx := currentTx(ctx)
	tx.mu.Lock()
	defer tx.mu.Unlock()
	tx.stamps[r] = struct{}{}
}

func (m *txManager) InTransaction(ctx context.Context) bool { return currentTx(ctx) != nil }
