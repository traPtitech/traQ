package gorm

import (
	"context"
	"database/sql"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/repository"
	"github.com/traPtitech/traQ/utils/random"
)

func transactionTag() *model.Tag {
	return &model.Tag{ID: mustGenerateUUID(false), Name: random.AlphaNumeric(20)}
}

func tagCount(t *testing.T, db *gorm.DB, tag *model.Tag) int {
	t.Helper()
	return count(t, db.Model(&model.Tag{}).Where("id = ?", tag.ID))
}

func TestTransactionManager(t *testing.T) {
	r := repositories[common]
	manager := NewTransactionManager(r.db)
	ctx := t.Context()
	insert := func(ctx context.Context, tag *model.Tag) error {
		tx, err := r.RequireTx(ctx)
		if err != nil {
			return err
		}
		return tx.Create(tag).Error
	}

	t.Run("outside transaction", func(t *testing.T) {
		require.False(t, manager.InTransaction(ctx))
		var called int
		manager.AfterCommit(ctx, func() { called++ })
		require.Equal(t, 1, called)

		tag := transactionTag()
		require.ErrorIs(t, insert(ctx, tag), repository.ErrTransactionRequired)
		assert.Same(t, ctx, r.DB(ctx).Statement.Context)
		assert.Equal(t, 0, tagCount(t, r.DB(ctx), tag))
	})

	t.Run("nested transaction shares writes and callbacks", func(t *testing.T) {
		tag := transactionTag()
		var calls []string
		other := NewTransactionManager(r.db.Session(&gorm.Session{}))
		err := manager.WithinTransaction(ctx, func(outer context.Context) error {
			require.True(t, manager.InTransaction(outer))
			tx, err := r.RequireTx(outer)
			require.NoError(t, err)
			manager.AfterCommit(outer, func() {
				assert.Equal(t, 1, tagCount(t, r.DB(ctx), tag))
				calls = append(calls, "first")
			})

			type key struct{}
			derived := context.WithValue(outer, key{}, "value")
			err = other.WithinTransaction(derived, func(inner context.Context) error {
				require.True(t, other.InTransaction(inner))
				innerTx, err := r.RequireTx(inner)
				require.NoError(t, err)
				assert.Same(t, tx.Statement.ConnPool, innerTx.Statement.ConnPool)
				assert.Same(t, inner, innerTx.Statement.Context)
				assert.Equal(t, "value", r.DB(inner).Statement.Context.Value(key{}))
				require.NoError(t, innerTx.Create(tag).Error)
				other.AfterCommit(inner, func() { calls = append(calls, "second") })
				return nil
			})
			require.NoError(t, err)
			assert.Equal(t, 1, tagCount(t, r.DB(outer), tag))
			assert.Equal(t, 0, tagCount(t, r.DB(ctx), tag))
			manager.AfterCommit(outer, func() { calls = append(calls, "third") })
			assert.Empty(t, calls)
			return nil
		})
		require.NoError(t, err)
		assert.Equal(t, []string{"first", "second", "third"}, calls)
		assert.Equal(t, 1, tagCount(t, r.DB(ctx), tag))
	})

	t.Run("begin failure", func(t *testing.T) {
		cancelled, cancel := context.WithCancel(ctx)
		cancel()
		err := manager.WithinTransaction(cancelled, func(context.Context) error {
			t.Fatal("unexpected call")
			return nil
		})
		assert.ErrorIs(t, err, context.Canceled)
	})

	failure := errors.New("failure")
	for _, tc := range []struct {
		name string
		want error
		fail func(*gorm.DB) error
	}{
		{"outer error", failure, func(*gorm.DB) error { return failure }},
		{"panic", nil, func(*gorm.DB) error { panic(failure) }},
		// 先に SQL トランザクションを終了させ、最外側の Commit で ErrTxDone を発生させる。
		{"commit failure", sql.ErrTxDone, func(tx *gorm.DB) error { return tx.Rollback().Error }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tag := transactionTag()
			var calls int
			run := func() error {
				return manager.WithinTransaction(ctx, func(outer context.Context) error {
					manager.AfterCommit(outer, func() { calls++ })
					err := manager.WithinTransaction(outer, func(inner context.Context) error {
						manager.AfterCommit(inner, func() { calls++ })
						return insert(inner, tag)
					})
					require.NoError(t, err)
					assert.Equal(t, 1, tagCount(t, r.DB(outer), tag))
					return tc.fail(r.DB(outer))
				})
			}
			if tc.want == nil {
				require.PanicsWithValue(t, failure, func() { _ = run() })
			} else {
				require.ErrorIs(t, run(), tc.want)
			}
			assert.Zero(t, calls)
			assert.Equal(t, 0, tagCount(t, r.DB(ctx), tag))
		})
	}

	t.Run("callback panic after commit", func(t *testing.T) {
		tag := transactionTag()
		require.PanicsWithValue(t, failure, func() {
			_ = manager.WithinTransaction(ctx, func(txCtx context.Context) error {
				manager.AfterCommit(txCtx, func() { panic(failure) })
				return insert(txCtx, tag)
			})
		})
		assert.Equal(t, 1, tagCount(t, r.DB(ctx), tag))
	})
}

func TestTransactionIsolation(t *testing.T) {
	r := repositories[common]
	manager := NewTransactionManager(r.db)
	ctx := t.Context()
	for _, level := range []sql.IsolationLevel{sql.LevelReadCommitted, sql.LevelRepeatableRead} {
		t.Run(level.String(), func(t *testing.T) {
			tag := transactionTag()
			err := manager.WithinTransaction(ctx, func(outer context.Context) error {
				require.Equal(t, 0, tagCount(t, r.DB(outer), tag))
				require.NoError(t, r.DB(ctx).Create(tag).Error)
				check := func(inner context.Context) error {
					want := 0
					if level == sql.LevelReadCommitted {
						want = 1
					}
					assert.Equal(t, want, tagCount(t, r.DB(inner), tag))
					return nil
				}
				require.NoError(t, manager.WithinTransaction(outer, check))
				require.NoError(t, manager.WithinTransaction(outer, check, repository.WithIsolation(level)))
				err := manager.WithinTransaction(outer, func(context.Context) error {
					t.Fatal("conflicting isolation accepted")
					return nil
				}, repository.WithIsolation(sql.LevelSerializable))
				require.Error(t, err)
				return nil
			}, repository.WithIsolation(level))
			require.NoError(t, err)
		})
	}
}

func TestTransactionInvalidContext(t *testing.T) {
	r := repositories[common]
	manager := NewTransactionManager(r.db)
	check := func(ctx context.Context, repo *Repository, want error) {
		t.Helper()
		m := NewTransactionManager(repo.db)
		tag := transactionTag()
		tx, err := repo.RequireTx(ctx)
		assert.Nil(t, tx)
		assert.ErrorIs(t, err, want)
		if want == sql.ErrTxDone {
			assert.NotSame(t, repo.db.Statement.ConnPool, repo.DB(ctx).Statement.ConnPool)
		}
		assert.ErrorIs(t, repo.DB(ctx).Create(tag).Error, want)
		assert.ErrorIs(t, m.WithinTransaction(ctx, func(context.Context) error {
			t.Fatal("unexpected transaction")
			return nil
		}), want)
		assert.Panics(t, func() { m.AfterCommit(ctx, func() { t.Error("unexpected callback") }) })
		assert.Equal(t, 0, tagCount(t, repo.DB(t.Context()), tag))
	}

	var expired context.Context
	err := manager.WithinTransaction(t.Context(), func(ctx context.Context) error {
		expired = ctx
		check(ctx, repositories[common2], repository.ErrTransactionRequired)
		manager.AfterCommit(ctx, func() { check(ctx, r, sql.ErrTxDone) })
		return nil
	})
	require.NoError(t, err)
	check(expired, r, sql.ErrTxDone)

	failure := errors.New("rollback")
	err = manager.WithinTransaction(t.Context(), func(ctx context.Context) error {
		expired = ctx
		return failure
	})
	require.ErrorIs(t, err, failure)
	check(expired, r, sql.ErrTxDone)
}

func TestMaintenanceWritesRequireTransaction(t *testing.T) {
	t.Parallel()
	r := repositories[common]
	ctx := t.Context()
	id := mustGenerateUUID(false)
	assert.ErrorIs(t, r.DeleteDeviceTokens(ctx, []string{"missing"}), repository.ErrTransactionRequired)
	assert.ErrorIs(t, r.DeleteFileThumbnail(ctx, id, model.ThumbnailTypeImage), repository.ErrTransactionRequired)
	assert.ErrorIs(t, r.CreateUserRoles(ctx, &model.UserRole{}), repository.ErrTransactionRequired)
	assert.ErrorIs(t, r.CreateMessageReport(ctx, id, id, "report"), repository.ErrTransactionRequired)
	assert.ErrorIs(t, r.DeleteSoundboardItem(ctx, id), repository.ErrTransactionRequired)
	_, err := r.CreateOgpCache(ctx, "https://example.com/", nil, 0)
	assert.ErrorIs(t, err, repository.ErrTransactionRequired)
	assert.ErrorIs(t, r.DeleteOgpCache(ctx, "https://example.com/"), repository.ErrTransactionRequired)
	assert.ErrorIs(t, r.DeleteStaleOgpCache(ctx), repository.ErrTransactionRequired)
}
