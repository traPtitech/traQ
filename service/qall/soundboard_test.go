package qall

import (
	"bytes"
	"context"
	"errors"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/golang/mock/gomock"
	"github.com/leandro-lugaresi/hub"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/traPtitech/traQ/event"
	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/repository"
	"github.com/traPtitech/traQ/repository/mock_repository"
	"github.com/traPtitech/traQ/testutils"
	"github.com/traPtitech/traQ/utils/storage/mock_storage"
	"go.uber.org/zap"
)

func setupSoundboardTest(t *testing.T) (*gomock.Controller, *mock_repository.MockSoundboardRepository, *mock_storage.MockFileStorage, *hub.Hub, *soundboardUsecase) {
	ctrl := gomock.NewController(t)
	mockRepo := mock_repository.NewMockSoundboardRepository(ctrl)
	mockStorage := mock_storage.NewMockFileStorage(ctrl)
	h := hub.New()
	logger := zap.NewNop()

	sounds := NewSoundboardUsecase(mockRepo, &testutils.TransactionManager{}, mockStorage, logger, h)
	impl, ok := sounds.(*soundboardUsecase)
	assert.True(t, ok)

	return ctrl, mockRepo, mockStorage, h, impl
}

func TestSoundboardUsecase_ListItems(t *testing.T) {
	t.Parallel()
	_, repo, _, h, sounds := setupSoundboardTest(t)
	defer h.Close()
	items := []*model.SoundboardItem{{ID: uuid.Must(uuid.NewV7())}}
	repo.EXPECT().GetAllSoundboardItems(t.Context()).Return(items, nil)
	got, err := sounds.ListItems(t.Context())
	assert.NoError(t, err)
	assert.Equal(t, items, got)
}

func TestSoundboardUsecase_GetURL(t *testing.T) {
	t.Parallel()

	t.Run("success", func(t *testing.T) {
		t.Parallel()
		ctrl, _, mockStorage, _, sounds := setupSoundboardTest(t)
		defer ctrl.Finish()

		soundID := uuid.Must(uuid.NewV7())
		expectedURL := "https://example.com/soundboard/123.mp3"

		// GenerateAccessURLが呼ばれることを期待
		mockStorage.EXPECT().
			GenerateAccessURL(soundID.String(), model.FileTypeSoundboardItem).
			Return(expectedURL, nil).
			Times(1)

		// テスト実行
		url, err := sounds.GetURL(soundID)
		assert.NoError(t, err)
		assert.Equal(t, expectedURL, url)
	})

	t.Run("storage_error", func(t *testing.T) {
		t.Parallel()
		ctrl, _, mockStorage, _, sounds := setupSoundboardTest(t)
		defer ctrl.Finish()

		soundID := uuid.Must(uuid.NewV7())
		mockErr := errors.New("storage error")

		mockStorage.EXPECT().
			GenerateAccessURL(soundID.String(), model.FileTypeSoundboardItem).
			Return("", mockErr).
			Times(1)

		// テスト実行
		_, err := sounds.GetURL(soundID)
		assert.Error(t, err)
		assert.Equal(t, mockErr, err)
	})
}

func TestSoundboardUsecase_DeleteSoundboardItem(t *testing.T) {
	t.Parallel()

	t.Run("success", func(t *testing.T) {
		t.Parallel()
		ctrl, mockRepo, mockStorage, _, sounds := setupSoundboardTest(t)
		defer ctrl.Finish()

		soundID := uuid.Must(uuid.NewV7())

		// DeleteByKeyが呼ばれることを期待
		mockStorage.EXPECT().
			DeleteByKey(soundID.String(), model.FileTypeSoundboardItem).
			Return(nil).
			Times(1)

		// DeleteSoundboardItemが呼ばれることを期待
		mockRepo.EXPECT().
			DeleteSoundboardItem(gomock.Any(), soundID).
			Return(nil).
			Times(1)

		// テスト実行
		err := sounds.DeleteSoundboardItem(context.TODO(), soundID)
		assert.NoError(t, err)
	})

	t.Run("repository_error", func(t *testing.T) {
		t.Parallel()
		ctrl, mockRepo, mockStorage, _, sounds := setupSoundboardTest(t)
		defer ctrl.Finish()

		soundID := uuid.Must(uuid.NewV7())
		mockErr := errors.New("repository error")

		mockStorage.EXPECT().
			DeleteByKey(soundID.String(), model.FileTypeSoundboardItem).
			Return(nil).
			Times(1)

		mockRepo.EXPECT().
			DeleteSoundboardItem(gomock.Any(), soundID).
			Return(mockErr).
			Times(1)

		// テスト実行
		err := sounds.DeleteSoundboardItem(context.TODO(), soundID)
		assert.Error(t, err)
		assert.Equal(t, mockErr, err)
	})

	t.Run("storage_error", func(t *testing.T) {
		t.Parallel()
		ctrl, _, mockStorage, _, sounds := setupSoundboardTest(t)
		defer ctrl.Finish()

		soundID := uuid.Must(uuid.NewV7())
		mockErr := errors.New("storage error")

		mockStorage.EXPECT().
			DeleteByKey(soundID.String(), model.FileTypeSoundboardItem).
			Return(mockErr).
			Times(1)

		// テスト実行
		err := sounds.DeleteSoundboardItem(context.TODO(), soundID)
		assert.Error(t, err)
		assert.Equal(t, mockErr, err)
	})
}

func TestNewSoundboardUsecase(t *testing.T) {
	t.Parallel()
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	t.Run("success", func(t *testing.T) {
		t.Parallel()
		mockRepo := mock_repository.NewMockSoundboardRepository(ctrl)
		mockStorage := mock_storage.NewMockFileStorage(ctrl)
		h := hub.New()
		logger := zap.NewNop()

		// テスト実行
		sounds := NewSoundboardUsecase(mockRepo, &testutils.TransactionManager{}, mockStorage, logger, h)

		// 検証
		assert.NotNil(t, sounds)

		// 型アサーションを行い、適切な型が返されていることを確認
		_, ok := sounds.(*soundboardUsecase)
		assert.True(t, ok)
	})
}

func TestDeleteSoundboardEventAfterCommit(t *testing.T) {
	t.Parallel()
	_, repo, storage, h, sounds := setupSoundboardTest(t)
	defer h.Close()
	sub := h.Subscribe(2, event.QallSoundboardItemDeleted)
	id := uuid.Must(uuid.NewV7())
	storage.EXPECT().DeleteByKey(id.String(), model.FileTypeSoundboardItem).Return(nil).Times(2)
	repo.EXPECT().DeleteSoundboardItem(gomock.Any(), id).Return(nil).Times(2)
	fail := errors.New("outer transaction failed")
	remove := func(result error) error {
		sounds.tx = &testutils.TransactionManager{CommitErr: result}
		return sounds.DeleteSoundboardItem(t.Context(), id)
	}
	assert.ErrorIs(t, remove(fail), fail)
	assert.Empty(t, sub.Receiver)
	assert.NoError(t, remove(nil))
	if assert.Len(t, sub.Receiver, 1) {
		assert.Equal(t, id, (<-sub.Receiver).Fields["sound_id"])
	}
}

func TestCreateSoundboardEventAfterCommit(t *testing.T) {
	t.Parallel()
	_, repo, storage, h, sounds := setupSoundboardTest(t)
	defer h.Close()
	sub := h.Subscribe(2, event.QallSoundboardItemCreated)
	id, creator := uuid.Must(uuid.NewV7()), uuid.Must(uuid.NewV7())
	// Mono 8 kHz PCM with two silent samples.
	const wav = "RIFF\x28\x00\x00\x00WAVEfmt \x10\x00\x00\x00\x01\x00\x01\x00\x40\x1f\x00\x00\x80\x3e\x00\x00\x02\x00\x10\x00data\x04\x00\x00\x00\x00\x00\x00\x00"
	storage.EXPECT().SaveByKey(gomock.Any(), id.String(), "soundboardItem", "audio/wav", model.FileTypeSoundboardItem).Return(nil).Times(2)
	storage.EXPECT().DeleteByKey(id.String(), model.FileTypeSoundboardItem).Return(nil)
	repo.EXPECT().CreateSoundboardItem(gomock.Any(), repository.CreateSoundboardItemArgs{SoundID: id, SoundName: "test", CreatorID: creator}).Return(nil).Times(2)
	save := func(result error) error {
		sounds.tx = &testutils.TransactionManager{CommitErr: result}
		return sounds.SaveSoundboardItem(t.Context(), id, "test", "audio/wav", model.FileTypeSoundboardItem, bytes.NewBufferString(wav), nil, creator)
	}
	failure := errors.New("commit failed")
	require.ErrorIs(t, save(failure), failure)
	require.Empty(t, sub.Receiver)
	require.NoError(t, save(nil))
	require.Len(t, sub.Receiver, 1)
	require.Equal(t, hub.Fields{"sound_id": id, "name": "test", "creator_id": creator}, (<-sub.Receiver).Fields)
}
