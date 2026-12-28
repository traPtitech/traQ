package repository

import (
	"context"
	"database/sql"
	"errors"
)

// ErrTransactionRequired は対象の DB のトランザクションがない場合に返す。
var ErrTransactionRequired = errors.New("transaction required")

// TransactionManager はトランザクションとコミット後の処理を管理する。
type TransactionManager interface {
	// InTransaction は ctx が TX に紐づいているかを返す。接続の妥当性は RequireTx で検証する。
	InTransaction(ctx context.Context) bool

	// WithinTransaction は既存のトランザクションがあればそれに参加する。
	// 最外側まで伝播したエラーまたは panic でロールバックする。
	// fn に渡された ctx は fn の実行中に限り同期的に使う。
	WithinTransaction(ctx context.Context, fn func(context.Context) error, opts ...TransactionOption) error

	// AfterCommit はコミット成功後に登録順で fn を実行する。TX 外では即時実行する。
	// 別の DB や終了済みの TX の ctx を渡すと panic する。
	AfterCommit(ctx context.Context, fn func())
}

// TransactionOption はトランザクション開始時の設定を変更する。
type TransactionOption func(*sql.TxOptions)

// WithIsolation は分離レベルを指定する。ネスト時は外側と同じ値だけ指定できる。
func WithIsolation(level sql.IsolationLevel) TransactionOption {
	return func(opts *sql.TxOptions) {
		opts.Isolation = level
	}
}
