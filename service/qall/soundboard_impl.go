package qall

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/go-audio/wav"
	"github.com/gofrs/uuid"
	"github.com/hajimehoshi/go-mp3"
	"github.com/jfreymuth/oggvorbis"
	"github.com/leandro-lugaresi/hub"
	"github.com/traPtitech/traQ/event"
	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/repository"
	"github.com/traPtitech/traQ/utils/storage"
	"go.uber.org/zap"
)

type soundboardUsecase struct {
	repo repository.SoundboardRepository
	tx   repository.TxManager
	fs   storage.FileStorage
	l    *zap.Logger
	hub  *hub.Hub
}

func NewSoundboardUsecase(repo repository.SoundboardRepository, tx repository.TxManager, fs storage.FileStorage, logger *zap.Logger, hub *hub.Hub) Soundboard {
	return &soundboardUsecase{
		repo: repo, tx: tx,
		fs:  fs,
		l:   logger.Named("soundboard_usecase"),
		hub: hub,
	}
}

func (m *soundboardUsecase) SaveSoundboardItem(ctx context.Context, soundID uuid.UUID, soundName string, contentType string, fileType model.FileType, src io.Reader, stampID *uuid.UUID, creatorID uuid.UUID) error {
	if m.tx.InTransaction(ctx) {
		return repository.ErrNestedTx
	}
	// ファイルを全読み込み
	b, err := io.ReadAll(src)
	if err != nil {
		m.l.Error("failed to read whole src stream", zap.Error(err))
		return err
	}

	// ファイルの秒数をチェック
	if err := checkAudioDuration(b, contentType, 30); err != nil {
		m.l.Error("failed to check audio duration", zap.Error(err))
		return err
	}

	// ファイルを保存
	bytesReader := bytes.NewReader(b)
	err = m.fs.SaveByKey(bytesReader, soundID.String(), "soundboardItem", contentType, fileType)
	if err != nil {
		m.l.Error("failed to save soundboard item", zap.Error(err))
		return err
	}

	// サウンドボードアイテムを作成
	args := repository.CreateSoundboardItemArgs{
		SoundID:   soundID,
		SoundName: soundName,
		StampID:   stampID,
		CreatorID: creatorID,
	}

	err = m.tx.WithinTransaction(ctx, func(ctx context.Context) error { return m.repo.CreateSoundboardItem(ctx, args) })
	if err != nil {
		if cleanupErr := m.fs.DeleteByKey(soundID.String(), fileType); cleanupErr != nil {
			m.l.Error("failed to clean up soundboard item", zap.Error(cleanupErr))
		}
		return err
	}
	if m.hub != nil {
		event.Publish(m.hub, event.QallSoundboardItemCreatedPayload{SoundID: soundID, Name: soundName, CreatorID: creatorID})
	}
	return nil
}

func (m *soundboardUsecase) ListItems(ctx context.Context) ([]*model.SoundboardItem, error) {
	return m.repo.GetAllSoundboardItems(ctx)
}

func (m *soundboardUsecase) GetURL(soundID uuid.UUID) (string, error) {
	return m.fs.GenerateAccessURL(soundID.String(), model.FileTypeSoundboardItem)
}

func (m *soundboardUsecase) DeleteSoundboardItem(ctx context.Context, soundID uuid.UUID) error {
	if m.tx.InTransaction(ctx) {
		return repository.ErrNestedTx
	}
	err := m.fs.DeleteByKey(soundID.String(), model.FileTypeSoundboardItem)
	if err != nil {
		m.l.Error("failed to delete soundboard item", zap.Error(err))
		return err
	}

	err = m.tx.WithinTransaction(ctx, func(ctx context.Context) error { return m.repo.DeleteSoundboardItem(ctx, soundID) })
	if err == nil && m.hub != nil {
		event.Publish(m.hub, event.QallSoundboardItemDeletedPayload{SoundID: soundID})
	}
	return err
}

// checkAudioDuration は拡張子(ext)に基づいて対応ライブラリを使い、秒数をチェックする
// mp3 / wav / ogg に対応し、それ以外は "we only support mp3, wav, ogg" エラー
func checkAudioDuration(fileBytes []byte, contentType string, maxSeconds float64) error {
	switch contentType {
	case "audio/mpeg", "audio/mp3":
		dur, err := getMp3Duration(fileBytes)
		if err != nil {
			return fmt.Errorf("mp3 decode error: %w", err)
		}
		if dur > maxSeconds {
			return fmt.Errorf("audio is too long (%.1f sec). Must be <= %.0f", dur, maxSeconds)
		}
		return nil

	case "audio/wav", "audio/x-wav":
		dur, err := getWavDuration(fileBytes)
		if err != nil {
			return fmt.Errorf("wav decode error: %w", err)
		}
		if dur > maxSeconds {
			return fmt.Errorf("audio is too long (%.1f sec). Must be <= %.0f", dur, maxSeconds)
		}
		return nil

	case "audio/ogg":
		dur, err := getOggDuration(fileBytes)
		if err != nil {
			return fmt.Errorf("ogg decode error: %w", err)
		}
		if dur > maxSeconds {
			return fmt.Errorf("audio is too long (%.1f sec). Must be <= %.0f", dur, maxSeconds)
		}
		return nil

	default:
		return errors.New("we only support .mp3, .wav, .ogg")
	}
}

// getMp3Duration returns duration in seconds for MP3
func getMp3Duration(data []byte) (float64, error) {
	r := bytes.NewReader(data)
	decoder, err := mp3.NewDecoder(r)
	if err != nil {
		return 0, err
	}
	// decoder.Length() はサンプル数
	// decoder.SampleRate() はサンプリングレート(例: 44100)
	sampleRate := float64(decoder.SampleRate())
	totalSamples := float64(decoder.Length())
	if sampleRate <= 0 {
		return 0, errors.New("invalid mp3 sample rate")
	}
	seconds := totalSamples / sampleRate
	return seconds, nil
}

// getWavDuration returns duration in seconds for WAV
func getWavDuration(data []byte) (float64, error) {
	r := bytes.NewReader(data)
	wavDecoder := wav.NewDecoder(r)
	buf, err := wavDecoder.FullPCMBuffer()
	if err != nil {
		return 0, err
	}
	if buf == nil || buf.Format == nil {
		return 0, errors.New("invalid wav format or buffer")
	}
	sampleRate := float64(buf.Format.SampleRate)
	sampleCount := float64(len(buf.Data)) // PCMBufferのサンプル数
	if sampleRate <= 0 {
		return 0, errors.New("invalid wav sample rate")
	}
	seconds := sampleCount / sampleRate
	return seconds, nil
}

// getOggDuration returns duration in seconds for OGG(Vorbis)
func getOggDuration(data []byte) (float64, error) {
	r := bytes.NewReader(data)
	stream, err := oggvorbis.NewReader(r)
	if err != nil {
		return 0, err
	}
	sampleRate := float64(stream.SampleRate())
	sampleCount := float64(stream.Length()) // Total samples
	if sampleRate <= 0 {
		return 0, errors.New("invalid ogg sample rate")
	}
	seconds := sampleCount / sampleRate
	return seconds, nil
}
