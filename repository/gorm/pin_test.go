package gorm

import (
	"context"
	"errors"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/traPtitech/traQ/repository"
)

func TestRepositoryImpl_PinMessage(t *testing.T) {
	t.Parallel()
	repo, _, _, user, channel := setupWithUserAndChannel(t, common2, false)
	tx := NewTransactionManager(getDB(repo))
	msg := mustMakeMessage(t, repo, user.GetID(), channel.ID)
	mustMakePin(t, repo, msg.ID, user.GetID())

	for _, tc := range []struct {
		name              string
		messageID, userID uuid.UUID
		want              error
	}{
		{"nil message ID", uuid.Nil, user.GetID(), repository.ErrNilID},
		{"nil user ID (UUIDv4)", uuid.Must(uuid.NewV4()), uuid.Nil, repository.ErrNilID},
		{"nil user ID (UUIDv7)", uuid.Must(uuid.NewV7()), uuid.Nil, repository.ErrNilID},
		{"message not found (UUIDv4)", uuid.Must(uuid.NewV4()), user.GetID(), repository.ErrNotFound},
		{"message not found (UUIDv7)", uuid.Must(uuid.NewV7()), user.GetID(), repository.ErrNotFound},
		{"duplicate", msg.ID, user.GetID(), repository.ErrAlreadyExists},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			err := tx.WithinTransaction(t.Context(), func(ctx context.Context) error {
				_, err := repo.PinMessage(ctx, tc.messageID, tc.userID)
				return err
			})
			assert.ErrorIs(t, err, tc.want)
		})
	}

	t.Run("success", func(t *testing.T) {
		t.Parallel()
		msg := mustMakeMessage(t, repo, user.GetID(), channel.ID)
		err := tx.WithinTransaction(t.Context(), func(ctx context.Context) error {
			pin, err := repo.PinMessage(ctx, msg.ID, user.GetID())
			if err != nil {
				return err
			}
			assert.Equal(t, msg.ID, pin.MessageID)
			assert.Equal(t, channel.ID, pin.Message.ChannelID)
			assert.Equal(t, user.GetID(), pin.UserID)
			assert.NotZero(t, pin.CreatedAt)
			return nil
		})
		require.NoError(t, err)
	})
}

func TestRepositoryImpl_UnpinMessage(t *testing.T) {
	t.Parallel()
	repo, _, _, user, channel := setupWithUserAndChannel(t, common2, false)
	tx := NewTransactionManager(getDB(repo))
	for _, tc := range []struct {
		name string
		id   uuid.UUID
		want error
	}{
		{"nil message ID", uuid.Nil, repository.ErrNilID},
		{"pin not found (UUIDv4)", uuid.Must(uuid.NewV4()), repository.ErrNotFound},
		{"pin not found (UUIDv7)", uuid.Must(uuid.NewV7()), repository.ErrNotFound},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			err := tx.WithinTransaction(t.Context(), func(ctx context.Context) error {
				_, err := repo.UnpinMessage(ctx, tc.id)
				return err
			})
			assert.ErrorIs(t, err, tc.want)
		})
	}

	t.Run("success", func(t *testing.T) {
		t.Parallel()
		msg := mustMakeMessage(t, repo, user.GetID(), channel.ID)
		mustMakePin(t, repo, msg.ID, user.GetID())
		err := tx.WithinTransaction(t.Context(), func(ctx context.Context) error {
			pin, err := repo.UnpinMessage(ctx, msg.ID)
			if err != nil {
				return err
			}
			assert.Equal(t, user.GetID(), pin.UserID)
			assert.Equal(t, msg.ID, pin.MessageID)
			assert.Equal(t, channel.ID, pin.Message.ChannelID)
			return nil
		})
		require.NoError(t, err)
		pins, err := repo.GetPinnedMessageByChannelID(t.Context(), channel.ID)
		require.NoError(t, err)
		assert.Empty(t, pins)
	})
}

func TestRepositoryImpl_PinRequiresTransaction(t *testing.T) {
	t.Parallel()
	repo, _, _, user, channel := setupWithUserAndChannel(t, common2, false)
	msg := mustMakeMessage(t, repo, user.GetID(), channel.ID)
	ctx := t.Context()

	_, err := repo.PinMessage(ctx, msg.ID, user.GetID())
	require.ErrorIs(t, err, repository.ErrTransactionRequired)
	pins, err := repo.GetPinnedMessageByChannelID(ctx, channel.ID)
	require.NoError(t, err)
	require.Empty(t, pins)

	mustMakePin(t, repo, msg.ID, user.GetID())
	_, err = repo.UnpinMessage(ctx, msg.ID)
	require.ErrorIs(t, err, repository.ErrTransactionRequired)
	pins, err = repo.GetPinnedMessageByChannelID(ctx, channel.ID)
	require.NoError(t, err)
	require.Len(t, pins, 1)
	assert.Equal(t, msg.ID, pins[0].MessageID)
}

func TestRepositoryImpl_PinRollback(t *testing.T) {
	t.Parallel()
	repo, _, _, user, channel := setupWithUserAndChannel(t, common2, false)
	tx := NewTransactionManager(getDB(repo))
	first := mustMakeMessage(t, repo, user.GetID(), channel.ID)
	second := mustMakeMessage(t, repo, user.GetID(), channel.ID)
	mustMakePin(t, repo, first.ID, user.GetID())

	abort := errors.New("abort")
	err := tx.WithinTransaction(t.Context(), func(ctx context.Context) error {
		if _, err := repo.UnpinMessage(ctx, first.ID); err != nil {
			return err
		}
		if _, err := repo.PinMessage(ctx, second.ID, user.GetID()); err != nil {
			return err
		}
		pins, err := repo.GetPinnedMessageByChannelID(ctx, channel.ID)
		if err != nil {
			return err
		}
		if assert.Len(t, pins, 1) {
			assert.Equal(t, second.ID, pins[0].MessageID)
		}
		return abort
	})
	require.ErrorIs(t, err, abort)
	pins, err := repo.GetPinnedMessageByChannelID(t.Context(), channel.ID)
	require.NoError(t, err)
	require.Len(t, pins, 1)
	assert.Equal(t, first.ID, pins[0].MessageID)
}

func TestRepositoryImpl_GetPinnedMessageByChannelID(t *testing.T) {
	t.Parallel()
	repo, assert, _, user, channel := setupWithUserAndChannel(t, common2, false)

	testMessage := mustMakeMessage(t, repo, user.GetID(), channel.ID)
	mustMakePin(t, repo, testMessage.ID, user.GetID())

	pins, err := repo.GetPinnedMessageByChannelID(context.TODO(), channel.ID)
	if assert.NoError(err) {
		assert.Len(pins, 1)
	}

	pins, err = repo.GetPinnedMessageByChannelID(context.TODO(), uuid.Nil)
	if assert.NoError(err) {
		assert.Empty(pins)
	}
}

func TestRepositoryImpl_PinConcurrently(t *testing.T) {
	t.Parallel()
	repo, _, _, user, channel := setupWithUserAndChannel(t, common2, false)
	tx := NewTransactionManager(getDB(repo))
	msg := mustMakeMessage(t, repo, user.GetID(), channel.ID)

	errs := make([]error, 2)
	runConcurrently(len(errs), func(i int) {
		errs[i] = tx.WithinTransaction(t.Context(), func(ctx context.Context) error {
			_, err := repo.PinMessage(ctx, msg.ID, user.GetID())
			return err
		})
	})
	require.ElementsMatch(t, []error{nil, repository.ErrAlreadyExists}, errs)

	runConcurrently(len(errs), func(i int) {
		errs[i] = tx.WithinTransaction(t.Context(), func(ctx context.Context) error {
			_, err := repo.UnpinMessage(ctx, msg.ID)
			return err
		})
	})
	require.ElementsMatch(t, []error{nil, repository.ErrNotFound}, errs)
	pins, err := repo.GetPinnedMessageByChannelID(t.Context(), channel.ID)
	require.NoError(t, err)
	assert.Empty(t, pins)
}
