package gorm

import (
	"context"
	"database/sql"
	"errors"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/traPtitech/traQ/event"
	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/repository"
	"github.com/traPtitech/traQ/service/bot"
	"github.com/traPtitech/traQ/service/session"
	"github.com/traPtitech/traQ/service/stamp"
	"github.com/traPtitech/traQ/service/webhook"
	"github.com/traPtitech/traQ/utils/optional"
	"github.com/traPtitech/traQ/utils/random"
)

// Inspect both sides of the real commit before control returns to the usecase.
type observedTx struct {
	repository.TxManager
	before func(context.Context) error
	after  func()
}

func (o observedTx) WithinTransaction(ctx context.Context, fn func(context.Context) error, opts ...*sql.TxOptions) error {
	err := o.TxManager.WithinTransaction(ctx, func(inner context.Context) error {
		if err := fn(inner); err != nil {
			return err
		}
		return o.before(inner)
	}, opts...)
	o.after()
	return err
}

func TestStampCachesFollowCommit(t *testing.T) {
	ctx := t.Context()
	base, _, err := NewGormRepository(getDB(repositories[common]), zap.NewNop(), false)
	require.NoError(t, err)
	r := withEvents(t, base)
	tx := NewTxManager(r.db)
	st := mustMakeStamp(t, r, rand, mustMakeUser(t, r, rand, false).GetID())
	newName := "x" + random.AlphaNumeric(16)
	args := stamp.UpdateArgs{Name: optional.From(newName)}
	_, err = r.UpdateStamp(ctx, st.ID, repository.UpdateStampArgs(args))
	require.ErrorIs(t, err, repository.ErrTxRequired)
	sub := r.hub.Subscribe(2, event.StampUpdated)
	check := func(c context.Context, name string, thumbnail bool) {
		t.Helper()
		s, err := r.GetStamp(c, st.ID)
		require.NoError(t, err)
		require.Equal(t, name, s.Name)
		for _, kind := range []repository.StampType{repository.StampTypeAll, repository.StampTypeOriginal} {
			list, err := r.GetAllStampsWithThumbnail(c, kind)
			require.NoError(t, err)
			found := false
			for _, item := range list.Value() {
				if item.ID == st.ID {
					require.Equal(t, name, item.Name)
					require.Equal(t, thumbnail, item.HasThumbnail)
					found = true
				}
			}
			require.True(t, found)
		}
	}
	check(ctx, st.Name, true)
	primed, err := r.GetAllStampsWithThumbnail(ctx, repository.StampTypeAll)
	require.NoError(t, err)
	abort := errors.New("abort")
	observer := observedTx{TxManager: tx, before: func(inner context.Context) error {
		check(inner, newName, true)
		check(ctx, st.Name, true)
		require.Empty(t, sub.Receiver)
		return abort
	}, after: func() {
		require.Empty(t, sub.Receiver)
		check(ctx, st.Name, true)
	}}
	require.ErrorIs(t, stamp.NewUsecase(r, observer, r.hub).Update(ctx, st.ID, args), abort)
	again, err := r.GetAllStampsWithThumbnail(ctx, repository.StampTypeAll)
	require.NoError(t, err)
	require.Same(t, primed, again)
	require.Empty(t, sub.Receiver)
	observer.before = func(inner context.Context) error {
		check(inner, newName, true)
		check(ctx, st.Name, true)
		return nil
	}
	observer.after = func() {
		require.Empty(t, sub.Receiver)
		check(ctx, newName, true)
	}
	require.NoError(t, stamp.NewUsecase(r, observer, r.hub).Update(ctx, st.ID, args))
	require.Len(t, sub.Receiver, 1)
	require.NoError(t, tx.WithinTransaction(ctx, func(inner context.Context) error {
		if err := r.DeleteFileThumbnail(inner, st.FileID, model.ThumbnailTypeImage); err != nil {
			return err
		}
		check(inner, newName, false)
		check(ctx, newName, true)
		return nil
	}))
	check(ctx, newName, false)
	require.ErrorIs(t, tx.WithinTransaction(ctx, func(inner context.Context) error {
		if err := r.DeleteStamp(inner, st.ID); err != nil {
			return err
		}
		exists, err := r.StampExists(inner, st.ID)
		require.NoError(t, err)
		require.False(t, exists)
		return abort
	}), abort)
	check(ctx, newName, false)
}

func TestIndirectUserCacheInvalidation(t *testing.T) {
	for _, kind := range []string{"bot", "webhook"} {
		t.Run(kind, func(t *testing.T) {
			ctx := t.Context()
			r := isolatedEvents(t)
			tx := NewTxManager(r.db)
			uid := mustMakeUser(t, r, rand, false).GetID()
			var id uuid.UUID
			var update func(repository.TxManager) error
			var remove func() error
			if kind == "bot" {
				uc := bot.NewUsecase(r, tx, r.hub)
				b, _, err := uc.Create(ctx, bot.CreateArgs{Name: random.AlphaNumeric(10), DisplayName: "before", CreatorID: uid, Mode: model.BotModeHTTP})
				require.NoError(t, err)
				id = b.BotUserID
				update = func(m repository.TxManager) error {
					return bot.NewUsecase(r, m, r.hub).Update(ctx, b.ID, bot.UpdateArgs{DisplayName: optional.From("after"), Bio: optional.From("updated")})
				}
				remove = func() error { return uc.Delete(ctx, b.ID) }
			} else {
				uc := webhook.NewUsecase(r, tx, r.hub)
				w, err := uc.Create(ctx, webhook.CreateArgs{Name: "before", CreatorID: uid, ChannelID: mustMakeChannel(t, r, rand).ID, IconFileID: mustMakeDummyFile(t, r, false).ID})
				require.NoError(t, err)
				id = w.GetBotUserID()
				update = func(m repository.TxManager) error {
					return webhook.NewUsecase(r, m, r.hub).Update(ctx, w.GetID(), webhook.UpdateArgs{Name: optional.From("after")})
				}
				remove = func() error { return uc.Delete(ctx, w.GetID()) }
			}
			check := func(c context.Context, name string, active bool) {
				t.Helper()
				for _, profile := range []bool{false, true} {
					u, err := r.GetUser(c, id, profile)
					require.NoError(t, err)
					require.Equal(t, name, u.GetDisplayName())
					require.Equal(t, active, u.IsActive())
					if kind == "bot" && profile && name == "after" {
						require.Equal(t, "updated", u.GetBio())
					}
				}
			}
			check(ctx, "before", true)
			sub := r.hub.Subscribe(4, event.UserUpdated, event.BotUpdated, event.WebhookUpdated)
			abort := errors.New("abort")
			observer := observedTx{TxManager: tx, before: func(inner context.Context) error {
				require.Empty(t, sub.Receiver)
				check(inner, "after", true)
				check(ctx, "before", true)
				return abort
			}, after: func() { check(ctx, "before", true) }}
			require.ErrorIs(t, update(observer), abort)
			require.Empty(t, sub.Receiver)
			observer.before = func(context.Context) error { return nil }
			observer.after = func() {
				require.Empty(t, sub.Receiver)
				check(ctx, "after", true)
			}
			require.NoError(t, update(observer))
			require.Len(t, sub.Receiver, 2)
			require.Equal(t, event.UserUpdated, (<-sub.Receiver).Name)
			require.NoError(t, remove())
			check(ctx, "after", false)
		})
	}
}

func TestSessionTransactionBoundary(t *testing.T) {
	ctx := t.Context()
	r := isolatedEvents(t)
	tx := NewTxManager(r.db)
	repo := r.Repository
	uc := session.NewUsecase(repo, tx)
	s, err := uc.IssueSession(ctx, mustMakeUser(t, r, rand, false).GetID(), map[string]any{"key": "before"})
	require.NoError(t, err)
	_, err = repo.GetSessionByTokenForUpdate(ctx, s.Token())
	require.ErrorIs(t, err, repository.ErrTxRequired)
	require.ErrorIs(t, repo.DeleteSessionByToken(ctx, s.Token()), repository.ErrTxRequired)
	abort := errors.New("abort")
	failing := session.NewUsecase(repo, observedTx{TxManager: tx, before: func(inner context.Context) error {
		v, err := s.Get(inner, "key")
		require.NoError(t, err)
		require.Equal(t, "after", v)
		return abort
	}, after: func() {}})
	other, err := failing.GetSessionByToken(ctx, s.Token())
	require.NoError(t, err)
	require.ErrorIs(t, other.Set(ctx, "key", "after"), abort)
	v, err := other.Get(ctx, "key")
	require.NoError(t, err)
	require.Equal(t, "before", v)
	require.ErrorIs(t, tx.WithinTransaction(ctx, func(inner context.Context) error { return s.Delete(inner, "key") }), repository.ErrNestedTx)
	require.NoError(t, s.Set(ctx, "key", "after"))
	reloaded, err := uc.GetSessionByToken(ctx, s.Token())
	require.NoError(t, err)
	v, err = reloaded.Get(ctx, "key")
	require.NoError(t, err)
	require.Equal(t, "after", v)
	require.NoError(t, uc.RevokeSessionsByUserID(ctx, s.UserID()))
	_, err = uc.GetSessionByToken(ctx, s.Token())
	require.ErrorIs(t, err, session.ErrSessionNotFound)
}
