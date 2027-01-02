package testutils

import (
	"context"
	"database/sql"

	"github.com/traPtitech/traQ/repository"
)

// TransactionManager simulates a commit failure without a database.
type TransactionManager struct{ CommitErr error }

func (tx *TransactionManager) InTransaction(ctx context.Context) bool { return ctx.Value(tx) != nil }
func (tx *TransactionManager) WithinTransaction(ctx context.Context, fn func(context.Context) error, _ ...*sql.TxOptions) error {
	if tx.InTransaction(ctx) {
		return repository.ErrNestedTx
	}
	if err := fn(context.WithValue(ctx, tx, true)); err != nil {
		return err
	}
	return tx.CommitErr
}
