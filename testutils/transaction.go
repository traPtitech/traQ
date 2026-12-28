package testutils

import (
	"context"

	"github.com/traPtitech/traQ/repository"
)

// TransactionManager はインメモリのテストで TX のネストと確定後処理を再現する。
// Repository の状態はロールバックしない。
type TransactionManager struct {
	CommitErr error
}

func (tx *TransactionManager) InTransaction(ctx context.Context) bool {
	return ctx.Value(tx) != nil
}

func (tx *TransactionManager) WithinTransaction(ctx context.Context, fn func(context.Context) error, _ ...repository.TransactionOption) error {
	if tx.InTransaction(ctx) {
		return fn(ctx)
	}
	var callbacks []func()
	if err := fn(context.WithValue(ctx, tx, &callbacks)); err != nil {
		return err
	}
	if tx.CommitErr != nil {
		return tx.CommitErr
	}
	for _, callback := range callbacks {
		callback()
	}
	return nil
}

func (tx *TransactionManager) AfterCommit(ctx context.Context, fn func()) {
	if callbacks, ok := ctx.Value(tx).(*[]func()); ok {
		*callbacks = append(*callbacks, fn)
		return
	}
	fn()
}
