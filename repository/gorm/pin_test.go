package gorm

import (
	"context"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/stretchr/testify/assert"

	"github.com/traPtitech/traQ/repository"
)

func TestRepositoryImpl_PinMessage(t *testing.T) {
	t.Parallel()
	repo, _, _, user, channel := setupWithUserAndChannel(t, common2, false)

	t.Run("nil id (message)", func(t *testing.T) {
		t.Parallel()

		_, err := writes(repo).PinMessage(context.TODO(), uuid.Nil, user.GetID())
		assert.Error(t, err)
	})
	t.Run("nil id (user - UUIDv4)", func(t *testing.T) {
		t.Parallel()

		_, err := writes(repo).PinMessage(context.TODO(), uuid.Must(uuid.NewV4()), uuid.Nil)
		assert.Error(t, err)
	})
	t.Run("nil id (user - UUIDv7)", func(t *testing.T) {
		t.Parallel()

		_, err := writes(repo).PinMessage(context.TODO(), uuid.Must(uuid.NewV7()), uuid.Nil)
		assert.Error(t, err)
	})

	t.Run("message not found(UUIDv4)", func(t *testing.T) {
		t.Parallel()

		_, err := writes(repo).PinMessage(context.TODO(), uuid.Must(uuid.NewV4()), user.GetID())
		assert.EqualError(t, err, repository.ErrNotFound.Error())
	})

	t.Run("message not found(UUIDv7)", func(t *testing.T) {
		t.Parallel()

		_, err := writes(repo).PinMessage(context.TODO(), uuid.Must(uuid.NewV7()), user.GetID())
		assert.EqualError(t, err, repository.ErrNotFound.Error())
	})

	t.Run("success", func(t *testing.T) {
		t.Parallel()
		testMessage := mustMakeMessage(t, repo, user.GetID(), channel.ID)

		p, err := writes(repo).PinMessage(context.TODO(), testMessage.ID, user.GetID())
		if assert.NoError(t, err) {
			assert.EqualValues(t, testMessage.ID, p.MessageID)
		}
	})

	t.Run("duplicate", func(t *testing.T) {
		t.Parallel()
		testMessage := mustMakeMessage(t, repo, user.GetID(), channel.ID)
		mustMakePin(t, repo, testMessage.ID, user.GetID())

		_, err := writes(repo).PinMessage(context.TODO(), testMessage.ID, user.GetID())
		assert.EqualError(t, err, repository.ErrAlreadyExists.Error())
	})
}

func TestRepositoryImpl_UnpinMessage(t *testing.T) {
	t.Parallel()
	repo, _, _, user, channel := setupWithUserAndChannel(t, common2, false)

	t.Run("nil id", func(t *testing.T) {
		t.Parallel()

		_, err := writes(repo).UnpinMessage(context.TODO(), uuid.Nil)
		assert.Error(t, err)
	})
	t.Run("pin not found(UUIDv4)", func(t *testing.T) {
		t.Parallel()

		_, err := writes(repo).PinMessage(context.TODO(), uuid.Must(uuid.NewV4()), user.GetID())
		assert.EqualError(t, err, repository.ErrNotFound.Error())
	})
	t.Run("pin not found(UUIDv7)", func(t *testing.T) {
		t.Parallel()

		_, err := writes(repo).PinMessage(context.TODO(), uuid.Must(uuid.NewV7()), user.GetID())
		assert.EqualError(t, err, repository.ErrNotFound.Error())
	})

	t.Run("success", func(t *testing.T) {
		t.Parallel()
		testMessage := mustMakeMessage(t, repo, user.GetID(), channel.ID)
		mustMakePin(t, repo, testMessage.ID, user.GetID())

		pin, err := writes(repo).UnpinMessage(context.TODO(), testMessage.ID)
		if assert.NoError(t, err) {
			assert.EqualValues(t, user.GetID(), pin.UserID)
			assert.EqualValues(t, testMessage.ID, pin.MessageID)
		}
	})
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
