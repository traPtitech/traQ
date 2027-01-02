package qall

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/go-audio/audio"
	"github.com/go-audio/wav"
	"github.com/gofrs/uuid"
	"github.com/golang/mock/gomock"
	"github.com/leandro-lugaresi/hub"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/repository"
	"github.com/traPtitech/traQ/repository/mock_repository"
	"github.com/traPtitech/traQ/utils/storage/mock_storage"
	"go.uber.org/zap"
)

func setupSoundboardTest(t *testing.T) (*gomock.Controller, *mock_repository.MockSoundboardRepository, *mock_storage.MockFileStorage, *hub.Hub, *soundboardManager) {
	ctrl := gomock.NewController(t)
	mockRepo := mock_repository.NewMockSoundboardRepository(ctrl)
	mockStorage := mock_storage.NewMockFileStorage(ctrl)
	h := hub.New()
	logger := zap.NewNop()

	manager, _ := NewSoundboardManager(mockRepo, mockStorage, logger, h)
	impl, ok := manager.(*soundboardManager)
	assert.True(t, ok)

	return ctrl, mockRepo, mockStorage, h, impl
}

func TestSoundboardManager_GetURL(t *testing.T) {
	t.Parallel()

	t.Run("success", func(t *testing.T) {
		t.Parallel()
		ctrl, mockRepo, mockStorage, _, manager := setupSoundboardTest(t)
		defer ctrl.Finish()

		soundID := uuid.Must(uuid.NewV7())
		expectedURL := "https://example.com/soundboard/123.mp3"
		mockRepo.EXPECT().
			GetSoundboardItem(gomock.Any(), soundID).
			Return(&model.SoundboardItem{ID: soundID}, nil).
			Times(1)

		// GenerateAccessURLが呼ばれることを期待
		mockStorage.EXPECT().
			GenerateAccessURL(soundID.String(), model.FileTypeSoundboardItem).
			Return(expectedURL, nil).
			Times(1)

		// テスト実行
		url, err := manager.GetURL(context.TODO(), soundID)
		assert.NoError(t, err)
		assert.Equal(t, expectedURL, url)
	})

	t.Run("storage_error", func(t *testing.T) {
		t.Parallel()
		ctrl, mockRepo, mockStorage, _, manager := setupSoundboardTest(t)
		defer ctrl.Finish()

		soundID := uuid.Must(uuid.NewV7())
		mockErr := errors.New("storage error")

		mockRepo.EXPECT().
			GetSoundboardItem(gomock.Any(), soundID).
			Return(&model.SoundboardItem{ID: soundID}, nil).
			Times(1)
		mockStorage.EXPECT().
			GenerateAccessURL(soundID.String(), model.FileTypeSoundboardItem).
			Return("", mockErr).
			Times(1)

		// テスト実行
		_, err := manager.GetURL(context.TODO(), soundID)
		assert.Error(t, err)
		assert.Equal(t, mockErr, err)
	})

	t.Run("storage_without_urls", func(t *testing.T) {
		t.Parallel()
		ctrl, mockRepo, mockStorage, _, manager := setupSoundboardTest(t)
		defer ctrl.Finish()

		soundID := uuid.Must(uuid.NewV7())
		mockRepo.EXPECT().
			GetSoundboardItem(gomock.Any(), soundID).
			Return(&model.SoundboardItem{ID: soundID}, nil).
			Times(1)
		mockStorage.EXPECT().
			GenerateAccessURL(soundID.String(), model.FileTypeSoundboardItem).
			Return("", nil).
			Times(1)

		_, err := manager.GetURL(context.TODO(), soundID)
		assert.Error(t, err)
	})

	t.Run("not_found", func(t *testing.T) {
		t.Parallel()
		ctrl, mockRepo, _, _, manager := setupSoundboardTest(t)
		defer ctrl.Finish()

		soundID := uuid.Must(uuid.NewV7())
		mockRepo.EXPECT().
			GetSoundboardItem(gomock.Any(), soundID).
			Return(nil, repository.ErrNotFound).
			Times(1)

		_, err := manager.GetURL(context.TODO(), soundID)
		assert.ErrorIs(t, err, ErrSoundNotFound)
	})

	t.Run("repository_error", func(t *testing.T) {
		t.Parallel()
		ctrl, mockRepo, _, _, manager := setupSoundboardTest(t)
		defer ctrl.Finish()

		soundID := uuid.Must(uuid.NewV7())
		mockErr := errors.New("repository error")
		mockRepo.EXPECT().
			GetSoundboardItem(gomock.Any(), soundID).
			Return(nil, mockErr).
			Times(1)

		_, err := manager.GetURL(context.TODO(), soundID)
		assert.Equal(t, mockErr, err)
	})
}

func TestSoundboardManager_DeleteSoundboardItem(t *testing.T) {
	t.Parallel()

	t.Run("success", func(t *testing.T) {
		t.Parallel()
		ctrl, mockRepo, mockStorage, _, manager := setupSoundboardTest(t)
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
		err := manager.DeleteSoundboardItem(context.TODO(), soundID)
		assert.NoError(t, err)
	})

	t.Run("repository_error", func(t *testing.T) {
		t.Parallel()
		ctrl, mockRepo, mockStorage, _, manager := setupSoundboardTest(t)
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
		err := manager.DeleteSoundboardItem(context.TODO(), soundID)
		assert.Error(t, err)
		assert.Equal(t, mockErr, err)
	})

	t.Run("storage_error", func(t *testing.T) {
		t.Parallel()
		ctrl, _, mockStorage, _, manager := setupSoundboardTest(t)
		defer ctrl.Finish()

		soundID := uuid.Must(uuid.NewV7())
		mockErr := errors.New("storage error")

		mockStorage.EXPECT().
			DeleteByKey(soundID.String(), model.FileTypeSoundboardItem).
			Return(mockErr).
			Times(1)

		// テスト実行
		err := manager.DeleteSoundboardItem(context.TODO(), soundID)
		assert.Error(t, err)
		assert.Equal(t, mockErr, err)
	})
}

func TestNewSoundboardManager(t *testing.T) {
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
		manager, err := NewSoundboardManager(mockRepo, mockStorage, logger, h)

		// 検証
		assert.NoError(t, err)
		assert.NotNil(t, manager)

		// 型アサーションを行い、適切な型が返されていることを確認
		_, ok := manager.(*soundboardManager)
		assert.True(t, ok)
	})
}

func TestCheckAudioDuration(t *testing.T) {
	t.Parallel()

	stereoWav := func(t *testing.T, seconds int) []byte {
		t.Helper()
		const sampleRate, channels = 8000, 2
		file, err := os.Create(filepath.Join(t.TempDir(), "sound.wav"))
		require.NoError(t, err)
		encoder := wav.NewEncoder(file, sampleRate, 16, channels, 1)
		require.NoError(t, encoder.Write(&audio.IntBuffer{
			Format:         &audio.Format{NumChannels: channels, SampleRate: sampleRate},
			Data:           make([]int, sampleRate*channels*seconds),
			SourceBitDepth: 16,
		}))
		require.NoError(t, encoder.Close())
		require.NoError(t, file.Close())
		data, err := os.ReadFile(file.Name())
		require.NoError(t, err)
		return data
	}

	t.Run("stereo wav", func(t *testing.T) {
		t.Parallel()
		data := stereoWav(t, 20)
		assert.NoError(t, checkAudioDuration(data, "audio/wav", 20))
		assert.ErrorContains(t, checkAudioDuration(data, "audio/wav", 19), "too long (20.0 sec)")
	})

	t.Run("mp3", func(t *testing.T) {
		t.Parallel()
		// 1秒の音声。エンコーダーが前後に無音を足すので、少し長くなる
		data, err := os.ReadFile("testdata/1s.mp3")
		require.NoError(t, err)
		seconds, err := getMp3Duration(data)
		assert.NoError(t, err)
		assert.Greater(t, seconds, 1.0)
		assert.NoError(t, checkAudioDuration(data, "audio/mpeg", 1))
		assert.ErrorContains(t, checkAudioDuration(data, "audio/mpeg", 0.8), "too long")
	})
}
