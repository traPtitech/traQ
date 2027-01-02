package gorm

import (
	"context"
	"errors"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/leandro-lugaresi/hub"
	"github.com/stretchr/testify/require"

	"github.com/traPtitech/traQ/event"
	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/repository"
	"github.com/traPtitech/traQ/service/star"
)

func TestStarRepository(t *testing.T) {
	t.Parallel()
	r, _, _, u, ch := setupWithUserAndChannel(t, common2, false)
	uid, cid := u.GetID(), ch.ID
	ctx := t.Context()
	require.ErrorIs(t, r.AddStar(ctx, uid, cid), repository.ErrTxRequired)
	_, err := r.RemoveStar(ctx, uid, cid)
	require.ErrorIs(t, err, repository.ErrTxRequired)
	tx := NewTxManager(getDB(r))
	require.NoError(t, tx.WithinTransaction(ctx, func(inner context.Context) error {
		for _, pair := range [][2]uuid.UUID{{uuid.Nil, cid}, {uid, uuid.Nil}} {
			require.ErrorIs(t, r.AddStar(inner, pair[0], pair[1]), repository.ErrNilID)
			_, err := r.RemoveStar(inner, pair[0], pair[1])
			require.ErrorIs(t, err, repository.ErrNilID)
		}
		for range 2 {
			require.NoError(t, r.AddStar(inner, uid, cid))
		}
		ids, err := r.GetStaredChannels(inner, uid)
		require.NoError(t, err)
		require.Equal(t, []uuid.UUID{cid}, ids)
		for _, want := range []bool{true, false} {
			removed, err := r.RemoveStar(inner, uid, cid)
			require.NoError(t, err)
			require.Equal(t, want, removed)
		}
		return nil
	}))
	ids, err := r.GetStaredChannels(ctx, uid)
	require.NoError(t, err)
	require.Empty(t, ids)
}

func TestStarUsecaseTransactions(t *testing.T) {
	t.Parallel()
	r, _, _, u, ch := setupWithUserAndChannel(t, common2, false)
	uid, cid := u.GetID(), ch.ID
	tx := NewTxManager(getDB(r))
	h := hub.New()
	defer h.Close()
	s := star.NewUsecase(r, tx, h)
	sub := h.Subscribe(8, event.ChannelStared, event.ChannelUnstared)
	ctx := t.Context()
	rollback := errors.New("rollback")
	require.ErrorIs(t, tx.WithinTransaction(ctx, func(inner context.Context) error {
		require.ErrorIs(t, s.Add(inner, uid, cid), repository.ErrNestedTx)
		require.NoError(t, r.AddStar(inner, uid, cid))
		return rollback
	}), rollback)
	require.Empty(t, sub.Receiver)
	ids, err := s.List(ctx, uid)
	require.NoError(t, err)
	require.Empty(t, ids)
	for range 2 {
		require.NoError(t, s.Add(ctx, uid, cid))
		require.Equal(t, 1, count(t, getDB(r).Model(model.Star{}).Where(model.Star{UserID: uid})))
	}
	for range 2 {
		require.NoError(t, s.Remove(ctx, uid, cid))
		require.Zero(t, count(t, getDB(r).Model(model.Star{}).Where(model.Star{UserID: uid, ChannelID: cid})))
	}
	require.Len(t, sub.Receiver, 3)
	for _, want := range []string{event.ChannelStared, event.ChannelStared, event.ChannelUnstared} {
		ev := <-sub.Receiver
		require.Equal(t, want, ev.Name)
		require.Equal(t, uid, ev.Fields["user_id"])
		require.Equal(t, cid, ev.Fields["channel_id"])
	}
}

func TestRepositoryImpl_GetStaredChannels(t *testing.T) {
	t.Parallel()
	repo, assert, require, user, _ := setupWithUserAndChannel(t, common2, false)

	n := 5
	for range n {
		ch := mustMakeChannel(t, repo, rand)
		require.NoError(NewTxManager(getDB(repo)).WithinTransaction(t.Context(), func(ctx context.Context) error { return repo.AddStar(ctx, user.GetID(), ch.ID) }))
	}

	ch, err := repo.GetStaredChannels(context.TODO(), user.GetID())
	if assert.NoError(err) {
		assert.Len(ch, n)
	}

	ch, err = repo.GetStaredChannels(context.TODO(), uuid.Nil)
	if assert.NoError(err) {
		assert.Len(ch, 0)
	}
}
