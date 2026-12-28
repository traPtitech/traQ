package fcm

import (
	"context"

	"github.com/gofrs/uuid"

	"github.com/traPtitech/traQ/repository"
	"github.com/traPtitech/traQ/utils/set"
)

// DeviceManager は通知送信の有効・無効にかかわらずデバイス登録を管理する。
type DeviceManager struct {
	repo repository.DeviceRepository
	tx   repository.TransactionManager
}

func NewDeviceManager(repo repository.DeviceRepository, tx repository.TransactionManager) *DeviceManager {
	return &DeviceManager{repo: repo, tx: tx}
}

// InvalidTokenError は空のトークンや他のユーザーが登録済みのトークンを表す。
type InvalidTokenError struct {
	message string
}

func (e *InvalidTokenError) Error() string {
	return e.message
}

func (m *DeviceManager) RegisterDevice(ctx context.Context, userID uuid.UUID, token string) error {
	return m.tx.WithinTransaction(ctx, func(ctx context.Context) error {
		err := m.repo.RegisterDevice(ctx, userID, token)
		if repository.IsArgError(err) {
			return &InvalidTokenError{message: err.Error()}
		}
		return err
	})
}

func (m *DeviceManager) GetDeviceTokens(ctx context.Context, userIDs set.UUID) (map[uuid.UUID][]string, error) {
	return m.repo.GetDeviceTokens(ctx, userIDs)
}

func (m *DeviceManager) DeleteDeviceTokens(ctx context.Context, tokens []string) error {
	return m.tx.WithinTransaction(ctx, func(ctx context.Context) error { return m.repo.DeleteDeviceTokens(ctx, tokens) })
}
