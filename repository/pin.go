//go:generate mockgen -source=$GOFILE -destination=mock_$GOPACKAGE/mock_$GOFILE
package repository

import (
	"context"

	"github.com/gofrs/uuid"

	"github.com/traPtitech/traQ/model"
)

// PinRepository ピンリポジトリ
type PinRepository interface {
	// PinMessage 指定したユーザーによって指定したメッセージをピン留めします
	PinMessage(ctx context.Context, messageID, userID uuid.UUID) (*model.Pin, error)
	// UnpinMessage 指定したユーザーによって指定したピン留めを削除します
	UnpinMessage(ctx context.Context, messageID uuid.UUID) (*model.Pin, error)
	// GetPinnedMessageIDs ピン留めの重複と上限の判定用にIDのみ取得します。
	GetPinnedMessageIDs(ctx context.Context, channelID uuid.UUID) ([]uuid.UUID, error)
	// GetPinnedMessageByChannelID 指定したチャンネルのピン留めを全て取得します
	GetPinnedMessageByChannelID(ctx context.Context, channelID uuid.UUID) ([]*model.Pin, error)
}
