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
	"github.com/traPtitech/traQ/service/tag"
	"github.com/traPtitech/traQ/utils/random"
)

func TestTagServiceWithinTransaction(t *testing.T) {
	t.Parallel()
	repo, _, _, user := setupWithUser(t, common2, false)
	tx := NewTransactionManager(getDB(repo))
	h := hub.New()
	defer h.Close()
	sub := h.Subscribe(8, event.UserTagAdded, event.UserTagUpdated, event.UserTagRemoved)
	tags := tag.NewService(repo, tx, h)
	ctx := t.Context()
	name := random.AlphaNumeric(20)
	id := user.GetID()
	var tagID uuid.UUID
	rollback := errors.New("rollback")
	err := tx.WithinTransaction(ctx, func(inner context.Context) error {
		ut, err := tags.Add(inner, id, name)
		require.NoError(t, err)
		tagID = ut.GetTagID()
		require.NoError(t, tags.ChangeLock(inner, id, tagID, true))
		require.ErrorIs(t, tags.Remove(inner, id, tagID), tag.ErrLocked)
		got, err := tags.ListByUser(inner, id)
		require.NoError(t, err)
		require.Len(t, got, 1)
		require.True(t, got[0].GetIsLocked())
		_, users, err := tags.GetWithUsers(inner, tagID)
		require.NoError(t, err)
		require.Equal(t, []uuid.UUID{id}, users)
		_, _, err = tags.GetWithUsers(ctx, tagID)
		require.ErrorIs(t, err, tag.ErrNotFound)
		require.Empty(t, sub.Receiver)
		return rollback
	})
	require.ErrorIs(t, err, rollback)
	require.Empty(t, sub.Receiver)
	_, _, err = tags.GetWithUsers(ctx, tagID)
	require.ErrorIs(t, err, tag.ErrNotFound)
	_, err = tags.GetUserTag(ctx, id, tagID)
	require.ErrorIs(t, err, tag.ErrNotFound)
}

func TestTagServiceConcurrentCreation(t *testing.T) {
	t.Parallel()
	repo, _, _, user := setupWithUser(t, common2, false)
	users := []uuid.UUID{user.GetID(), mustMakeUser(t, repo, rand, false).GetID(), mustMakeUser(t, repo, rand, false).GetID()}
	h := hub.New()
	defer h.Close()
	tags := tag.NewService(repo, NewTransactionManager(getDB(repo)), h)
	name := random.AlphaNumeric(20)
	ctx := t.Context()
	results := make([]model.UserTag, len(users))
	errs := make([]error, len(users))
	runConcurrently(len(users), func(i int) {
		results[i], errs[i] = tags.Add(ctx, users[i], name)
	})
	for i, err := range errs {
		require.NoError(t, err)
		require.Equal(t, users[i], results[i].GetUserID())
		require.Equal(t, name, results[i].GetTag())
		require.Equal(t, results[0].GetTagID(), results[i].GetTagID())
	}
	_, ids, err := tags.GetWithUsers(ctx, results[0].GetTagID())
	require.NoError(t, err)
	require.ElementsMatch(t, users, ids)
}
