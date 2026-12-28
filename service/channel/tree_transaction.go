package channel

import (
	"context"
	"sync"
)

// treeUpdate は共有ツリーと、コミット時に一度だけ適用する変更を持つ。
type treeUpdate struct {
	*treeImpl
	apply func()
}

// 公開ツリーへの書き込みを検証から反映まで直列化する。
// 読み手は DB の処理中も直前に確定したツリーを参照できる。
func (m *managerImpl) writeTree(ctx context.Context, fn func(context.Context, *treeUpdate) error) error {
	if m.tx.InTransaction(ctx) {
		return ErrNestedTreeUpdate
	}

	m.writer.Lock()
	unlock := sync.OnceFunc(m.writer.Unlock)
	defer unlock() // BEGIN・更新・COMMIT の失敗時や panic 時も解放する。

	return m.tx.WithinTransaction(ctx, func(ctx context.Context) error {
		tree := &treeUpdate{treeImpl: m.T}
		// 各操作が登録するイベント発行より先にツリーを反映し、ロックを解放する。
		m.tx.AfterCommit(ctx, func() {
			defer unlock()
			if tree.apply != nil {
				m.T.Lock()
				defer m.T.Unlock()
				tree.apply()
			}
		})
		return fn(ctx, tree)
	})
}
