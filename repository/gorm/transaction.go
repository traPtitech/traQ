package gorm

import (
	"context"
	"database/sql"
	"fmt"

	"gorm.io/gorm"

	"github.com/traPtitech/traQ/repository"
)

type transactionManager struct {
	db *gorm.DB
}

// NewTransactionManager は db を使うトランザクションマネージャーを生成する。
func NewTransactionManager(db *gorm.DB) repository.TransactionManager {
	return &transactionManager{db: db}
}

type transactionKey struct{}

type transaction struct {
	pool        gorm.ConnPool
	tx          *gorm.DB
	isolation   sql.IsolationLevel
	afterCommit []func()
	done        bool
}

func transactionFromContext(ctx context.Context, db *gorm.DB) (*transaction, error) {
	state, _ := ctx.Value(transactionKey{}).(*transaction)
	if state == nil {
		return nil, nil
	}
	// WithContext や Session で作った別の *gorm.DB でも同じ接続プールなら参加できる。
	if state.pool != db.Statement.ConnPool {
		return nil, fmt.Errorf("different database: %w", repository.ErrTransactionRequired)
	}
	if state.done {
		return state, sql.ErrTxDone
	}
	return state, nil
}

func (m *transactionManager) InTransaction(ctx context.Context) bool {
	return ctx.Value(transactionKey{}) != nil
}

func (m *transactionManager) WithinTransaction(ctx context.Context, fn func(context.Context) error, opts ...repository.TransactionOption) error {
	var options sql.TxOptions
	for _, opt := range opts {
		opt(&options)
	}
	state, err := transactionFromContext(ctx, m.db)
	if err != nil {
		return err
	}
	if state != nil {
		if len(opts) > 0 && options.Isolation != state.isolation {
			return fmt.Errorf("nested transaction requested %s isolation, outer transaction uses %s", options.Isolation, state.isolation)
		}
		return fn(ctx)
	}

	var callbacks []func()
	err = m.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		state := &transaction{pool: m.db.Statement.ConnPool, tx: tx, isolation: options.Isolation}
		defer func() {
			// 終了後も ctx に印を残し、通常接続へのフォールバックを防ぐ。
			state.done = true
			state.afterCommit = nil
		}()
		if err := fn(context.WithValue(ctx, transactionKey{}, state)); err != nil {
			return err
		}
		callbacks = state.afterCommit
		return nil
	}, &options)
	if err != nil {
		return err
	}
	for _, callback := range callbacks {
		callback()
	}
	return nil
}

func (m *transactionManager) AfterCommit(ctx context.Context, fn func()) {
	state, err := transactionFromContext(ctx, m.db)
	if err != nil {
		panic(err)
	}
	if state == nil {
		fn()
		return
	}
	state.afterCommit = append(state.afterCommit, fn)
}

// DBProvider は注入された DB と同じ接続プールの TX を ctx から解決する。
type DBProvider struct {
	db *gorm.DB
}

func NewDBProvider(db *gorm.DB) DBProvider {
	return DBProvider{db: db}
}

// DB は ctx のトランザクションを使い、TX 外でのみ通常接続を返す。
func (r *DBProvider) DB(ctx context.Context) *gorm.DB {
	state, err := transactionFromContext(ctx, r.db)
	db := r.db
	if state != nil {
		db = state.tx
	}
	db = db.WithContext(ctx)
	if err != nil {
		_ = db.AddError(err)
	}
	return db
}

// RequireTx は更新やロックに必要なトランザクションを取得する。
func (r *DBProvider) RequireTx(ctx context.Context) (*gorm.DB, error) {
	state, err := transactionFromContext(ctx, r.db)
	if err != nil {
		return nil, err
	}
	if state == nil {
		return nil, repository.ErrTransactionRequired
	}
	return state.tx.WithContext(ctx), nil
}
