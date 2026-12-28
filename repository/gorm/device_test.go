package gorm

import (
	"context"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/stretchr/testify/assert"

	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/repository"
	random2 "github.com/traPtitech/traQ/utils/random"
	"github.com/traPtitech/traQ/utils/set"
)

func registerDevice(t *testing.T, repo repository.Repository, userID uuid.UUID, token string) error {
	t.Helper()
	return NewTransactionManager(getDB(repo)).WithinTransaction(t.Context(), func(ctx context.Context) error {
		return repo.RegisterDevice(ctx, userID, token)
	})
}

func TestDeviceTransaction(t *testing.T) {
	t.Parallel()
	repo, _, require, user := setupWithUser(t, common, false)
	tx := NewTransactionManager(getDB(repo))
	id := user.GetID()
	users := set.UUID{id: {}}
	token := random2.AlphaNumeric(20)
	require.ErrorIs(repo.RegisterDevice(t.Context(), id, token), repository.ErrTransactionRequired)
	tokens, err := repo.GetDeviceTokens(t.Context(), users)
	require.NoError(err)
	require.Empty(tokens)
	err = tx.WithinTransaction(t.Context(), func(ctx context.Context) error {
		require.NoError(repo.RegisterDevice(ctx, id, token))
		tokens, err := repo.GetDeviceTokens(ctx, users)
		require.NoError(err)
		require.Equal([]string{token}, tokens[id])
		return context.Canceled
	})
	require.ErrorIs(err, context.Canceled)
	tokens, err = repo.GetDeviceTokens(t.Context(), users)
	require.NoError(err)
	require.Empty(tokens)

	require.NoError(registerDevice(t, repo, id, token))
	err = tx.WithinTransaction(t.Context(), func(ctx context.Context) error {
		require.NoError(repo.DeleteDeviceTokens(ctx, []string{token}))
		return context.Canceled
	})
	require.ErrorIs(err, context.Canceled)
	tokens, err = repo.GetDeviceTokens(t.Context(), users)
	require.NoError(err)
	require.Equal([]string{token}, tokens[id])
}

func TestRepositoryImpl_RegisterDevice(t *testing.T) {
	t.Parallel()
	repo, assert, _ := setup(t, common)

	id1 := mustMakeUser(t, repo, rand, false).GetID()
	id2 := mustMakeUser(t, repo, rand, false).GetID()
	id3 := mustMakeUser(t, repo, rand, true).GetID()
	id4 := mustMakeUser(t, repo, rand, true).GetID()

	token1 := random2.AlphaNumeric(20)
	token2 := random2.AlphaNumeric(20)
	token3 := random2.AlphaNumeric(20)
	token4 := random2.AlphaNumeric(20)

	cases := []struct {
		user  uuid.UUID
		token string
		error bool
	}{
		{id1, token1, false},
		{id2, token2, false},
		{id2, token2, false},
		{id3, token3, false},
		{id4, token4, false},
		{id1, token2, true},
		{uuid.Nil, token2, true},
		{id1, "", true},
	}

	for _, v := range cases {
		err := registerDevice(t, repo, v.user, v.token)
		if v.error {
			assert.Error(err)
		} else {
			assert.NoError(err)
		}
	}

	assert.EqualValues(4, count(t, getDB(repo).Model(model.Device{}).Where("user_id IN (?, ? ,? , ?)", id1, id2, id3, id4)))
}

func TestRepositoryImpl_DeleteDeviceTokens(t *testing.T) {
	t.Parallel()
	repo, assert, require := setup(t, common)

	id1 := mustMakeUser(t, repo, rand, false).GetID()
	id2 := mustMakeUser(t, repo, rand, false).GetID()
	id3 := mustMakeUser(t, repo, rand, false).GetID()
	id4 := mustMakeUser(t, repo, rand, true).GetID()

	token1 := random2.AlphaNumeric(20)
	token2 := random2.AlphaNumeric(20)
	token3 := random2.AlphaNumeric(20)
	token4 := random2.AlphaNumeric(20)
	token5 := random2.AlphaNumeric(20)
	token6 := random2.AlphaNumeric(20)
	token7 := random2.AlphaNumeric(20)

	err := registerDevice(t, repo, id1, token1)
	require.NoError(err)
	err = registerDevice(t, repo, id2, token2)
	require.NoError(err)
	err = registerDevice(t, repo, id1, token3)
	require.NoError(err)
	err = registerDevice(t, repo, id1, token4)
	require.NoError(err)
	err = registerDevice(t, repo, id3, token5)
	require.NoError(err)
	err = registerDevice(t, repo, id4, token6)
	require.NoError(err)
	err = registerDevice(t, repo, id4, token7)
	require.NoError(err)

	cases := []struct {
		tokens []string
		expect int
	}{
		{[]string{token2}, 6},         // v7単体
		{[]string{token6}, 5},         // v4単体
		{[]string{}, 5},               // 空配列
		{[]string{token1, token5}, 3}, // v7 2つ
		{[]string{token4, token7}, 1}, //v4 とv7 1つずつ
		{[]string{token3, token2, token6}, 0},
	}
	for _, v := range cases {
		assert.NoError(NewTransactionManager(getDB(repo)).WithinTransaction(t.Context(), func(ctx context.Context) error {
			return repo.DeleteDeviceTokens(ctx, v.tokens)
		}))
		assert.EqualValues(v.expect, count(t, getDB(repo).Model(model.Device{}).Where("user_id IN (?, ?, ?, ?)", id1, id2, id3, id4)))
	}
}

func TestRepositoryImpl_GetDeviceTokens(t *testing.T) {
	t.Parallel()
	repo, _, require := setup(t, common)

	id1 := mustMakeUser(t, repo, rand, false).GetID()
	id2 := mustMakeUser(t, repo, rand, false).GetID()
	id3 := mustMakeUser(t, repo, rand, true).GetID()

	token1 := random2.AlphaNumeric(20)
	token2 := random2.AlphaNumeric(20)
	token3 := random2.AlphaNumeric(20)
	token4 := random2.AlphaNumeric(20)

	err := registerDevice(t, repo, id1, token1)
	require.NoError(err)
	err = registerDevice(t, repo, id2, token2)
	require.NoError(err)
	err = registerDevice(t, repo, id1, token3)
	require.NoError(err)
	err = registerDevice(t, repo, id3, token4)
	require.NoError(err)

	cases := []struct {
		name   string
		users  []uuid.UUID
		expect int
	}{
		{"id1", []uuid.UUID{id1}, 2},
		{"id2", []uuid.UUID{id2}, 1},
		{"id1, id2", []uuid.UUID{id1, id2}, 3},
		{"id3", []uuid.UUID{id3}, 1},
		{"id1, id3", []uuid.UUID{id1, id3}, 3},
		{"nil", []uuid.UUID{}, 0},
	}

	for _, v := range cases {
		v := v
		t.Run(v.name, func(t *testing.T) {
			t.Parallel()
			assert := assert.New(t)
			devs, err := repo.GetDeviceTokens(context.TODO(), set.UUIDSetFromArray(v.users))
			if assert.NoError(err) {
				n := 0
				for _, arr := range devs {
					n += len(arr)
				}
				assert.EqualValues(v.expect, n)
			}
		})
	}
}
