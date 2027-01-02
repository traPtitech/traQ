//go:generate mockgen -source=$GOFILE -destination=mock_$GOPACKAGE/mock_$GOFILE
package repository

import (
	"context"

	"github.com/gofrs/uuid"

	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/utils/optional"
)

// UpdateWebhookArgs Webhook情報更新引数
type UpdateWebhookArgs struct {
	Name        optional.Of[string]
	Description optional.Of[string]
	ChannelID   optional.Of[uuid.UUID]
	Secret      optional.Of[string]
	CreatorID   optional.Of[uuid.UUID]
}

// WebhookUpdateResult は更新対象になったレコードを表す。
type WebhookUpdateResult struct {
	BotUserID      uuid.UUID
	WebhookUpdated bool
	UserUpdated    bool
}

// WebhookRepository Webhookボットリポジトリ。書き込みにはトランザクションが必要。
type WebhookRepository interface {
	// CreateWebhook Webhookを作成します
	//
	// 成功した場合、Webhookとnilを返します。
	// 引数に問題がある場合、ArgumentErrorを返します。
	// DBによるエラーを返すことがあります。
	CreateWebhook(ctx context.Context, name, description string, channelID, iconFileID, creatorID uuid.UUID, secret string) (*model.WebhookBot, error)
	// UpdateWebhook Webhookを更新します
	//
	// 成功した場合、更新結果を返します。
	// 存在しないWebhookの場合、ErrNotFoundを返します。
	// 更新内容に問題がある場合、ArgumentErrorを返します。
	// idにuuid.Nilを指定した場合、ErrNilIDを返します。
	// DBによるエラーを返すことがあります。
	UpdateWebhook(ctx context.Context, id uuid.UUID, args UpdateWebhookArgs) (WebhookUpdateResult, error)
	// DeleteWebhook Webhookを削除します
	//
	// 成功した場合、nilを返します。WebhookのUserはstatusがdeactivatedになります。
	// 既に存在しなかった場合、ErrNotFoundを返します。
	// idにuuid.Nilを指定した場合、ErrNilIDを返します。
	// DBによるエラーを返すことがあります。
	DeleteWebhook(ctx context.Context, id uuid.UUID) error
	// GetWebhook 指定したWebhookを取得します
	//
	// 成功した場合、Webhookとnilを返します。
	// 存在しなかった場合、ErrNotFoundを返します。
	// DBによるエラーを返すことがあります。
	GetWebhook(ctx context.Context, id uuid.UUID) (model.Webhook, error)
	// GetWebhookByBotUserID 指定したユーザーUUIDをもつWebhookを取得します
	//
	// 成功した場合、Webhookとnilを返します。
	// 存在しなかった場合、ErrNotFoundを返します。
	// DBによるエラーを返すことがあります。
	GetWebhookByBotUserID(ctx context.Context, id uuid.UUID) (model.Webhook, error)
	// GetAllWebhooks Webhookを全て取得します
	//
	// 成功した場合、Webhookの配列とnilを返します。
	// DBによるエラーを返すことがあります。
	GetAllWebhooks(ctx context.Context) ([]model.Webhook, error)
	// GetWebhooksByCreator 指定した制作者のWebhookを全て取得します
	//
	// 成功した場合、Webhookの配列とnilを返します。
	// 存在しないユーザーを指定した場合は空配列とnilを返します。
	// DBによるエラーを返すことがあります。
	GetWebhooksByCreator(ctx context.Context, creatorID uuid.UUID) ([]model.Webhook, error)
}
