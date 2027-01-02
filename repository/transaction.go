package repository

import (
	"context"
	"database/sql"
	"errors"
)

var (
	ErrTxRequired     = errors.New("transaction required")
	ErrNestedTx       = errors.New("nested transaction")
	ErrDMPairConflict = errors.New("direct message pair already exists")
)

// TxManager propagates a transaction through the callback context.
// The callback must finish all work before returning. Its context may only
// be used with repositories on the same database connection pool.
// A nil return guarantees that commit and cache invalidation have completed.
type TxManager interface {
	InTransaction(ctx context.Context) bool
	WithinTransaction(ctx context.Context, fn func(context.Context) error, opts ...*sql.TxOptions) error
}
