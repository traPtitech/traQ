package message

import (
	"context"
	"errors"
	"time"

	"github.com/gofrs/uuid"

	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/utils/optional"
)

var (
	ErrNotFound             = errors.New("not found")
	ErrAlreadyExists        = errors.New("already exists")
	ErrChannelArchived      = errors.New("channel archived")
	ErrPinLimitExceeded     = errors.New("the pin limit exceeded")
	ErrForbiddenRemoveStamp = errors.New("forbidden to remove stamps")
)

// ListOptions はメッセージ一覧の取得範囲と並び順を指定する。
type ListOptions struct {
	Since     optional.Of[time.Time]
	Until     optional.Of[time.Time]
	Inclusive bool
	Limit     int
	Offset    int
	Asc       bool
}

// ListResult は取得したメッセージと続きの有無を表す。
type ListResult struct {
	Messages []*model.Message
	HasMore  bool
}

// DetailOptions はメッセージ本文から取得する関連情報を指定する。
type DetailOptions struct {
	IncludeAttachments bool
	IncludeQuotes      bool
}

type DetailedMessage struct {
	Message     *model.Message
	Attachments []*model.FileMeta
	Quotes      []*QuotedMessage
}

type QuotedMessage struct {
	Message     *model.Message
	Attachments []*model.FileMeta
}

// ActivityOptions は購読外のチャンネルを含めるか、各チャンネルの最新の投稿に絞るかを指定する。
type ActivityOptions struct {
	Limit      int
	All        bool
	PerChannel bool
}

type Manager interface {
	// Get 指定したIDのメッセージを取得します
	//
	// 成功した場合、メッセージとnilを返します。
	// 存在しないメッセージを指定した場合、ErrNotFoundを返します。
	// DBによるエラーを返すことがあります。
	Get(ctx context.Context, id uuid.UUID) (*model.Message, error)
	// GetIn 指定したIDのメッセージをすべて取得します
	// 存在チェックはせず、存在するメッセージだけを返します。
	// キャッシュをバイパスすることに気をつけてください。
	//
	// 成功した場合、メッセージとnilを返します。
	// DBによるエラーを返すことがあります。
	GetIn(ctx context.Context, ids []uuid.UUID) ([]*model.Message, error)
	// ListByChannel チャンネルのメッセージと続きの有無を返します。
	ListByChannel(ctx context.Context, channelID uuid.UUID, opts ListOptions) (ListResult, error)
	// ListByWebhook Webhook が投稿したメッセージと続きの有無を返します。
	ListByWebhook(ctx context.Context, webhook model.Webhook, opts ListOptions) (ListResult, error)
	// ListActivity 公開チャンネルの直近7日間のメッセージを返します。
	ListActivity(ctx context.Context, userID uuid.UUID, opts ActivityOptions) ([]*model.Message, error)
	// ResolveDetails は取得済みのメッセージに、リクエストしたユーザーが閲覧できる添付と引用を付加します。
	ResolveDetails(ctx context.Context, requesterID uuid.UUID, messages []*model.Message, opts DetailOptions) ([]*DetailedMessage, error)
	// Create メッセージを作成します
	//
	// 成功した場合、メッセージとnilを返します。
	// アーカイブされているチャンネルを指定すると、ErrChannelArchivedを返します。
	// DBによるエラーを返すことがあります。
	Create(ctx context.Context, channelID, userID uuid.UUID, content string) (*model.Message, error)
	// CreateDM ダイレクトメッセージを作成します
	//
	// 成功した場合、メッセージとnilを返します。
	// DBによるエラーを返すことがあります。
	CreateDM(ctx context.Context, from, to uuid.UUID, content string) (*model.Message, error)
	// Edit 指定したメッセージを編集します
	//
	// 成功した場合、nilを返します。
	// アーカイブされているチャンネルを指定すると、ErrChannelArchivedを返します。
	// 存在しないメッセージを指定した場合、ErrNotFoundを返します。
	// DBによるエラーを返すことがあります。
	Edit(ctx context.Context, id uuid.UUID, content string) error
	// Delete 指定したメッセージを削除します
	//
	// 成功した場合、nilを返します。
	// アーカイブされているチャンネルを指定すると、ErrChannelArchivedを返します。
	// 存在しないメッセージを指定した場合、ErrNotFoundを返します。
	// DBによるエラーを返すことがあります。
	Delete(ctx context.Context, id uuid.UUID) error
	// Pin 指定したユーザーによって指定したメッセージをピン留めします
	//
	// 成功した場合は、ピンとnilを返します。
	// 既にピンされている場合は、ErrAlreadyExistsを返します。
	// アーカイブされているチャンネルを指定すると、ErrChannelArchivedを返します。
	// 存在しないメッセージを指定した場合は、ErrNotFoundを返します。
	// チャンネルに既に上限数以上のメッセージがピン留めされていた場合、ErrPinLimitExceededを返します。
	// DBによるエラーを返すことがあります。
	Pin(ctx context.Context, id uuid.UUID, userID uuid.UUID) (*model.Pin, error)
	// Unpin 指定したユーザーによって指定したメッセージのピン留めを外します
	//
	// 成功した場合は、nilを返します。
	// 既にピンが無い場合は、ErrNotFoundを返します。
	// アーカイブされているチャンネルを指定すると、ErrChannelArchivedを返します。
	// 存在しないメッセージを指定した場合は、ErrNotFoundを返します。
	// DBによるエラーを返すことがあります。
	Unpin(ctx context.Context, id uuid.UUID, userID uuid.UUID) error
	// AddStamps 指定したメッセージに指定したユーザーの指定したスタンプを追加します
	//
	// 成功した場合、そのメッセージスタンプとnilを返します。
	// アーカイブされているチャンネルを指定すると、ErrChannelArchivedを返します。
	// 存在しないメッセージを指定した場合は、ErrNotFoundを返します。
	// DBによるエラーを返すことがあります。
	AddStamps(ctx context.Context, id, stampID, userID uuid.UUID, n int) (*model.MessageStamp, error)
	// RemoveStamps 指定したメッセージから指定したスタンプを削除します
	// userIDsが空の場合はリクエストしたユーザーのスタンプを削除します。
	// 自分以外のuserIDsを指定して削除できるのは、そのメッセージの投稿者であるBotのみです。
	//
	// 成功した場合、或いは既に削除されていた場合、nilを返します。
	// アーカイブされているチャンネルを指定すると、ErrChannelArchivedを返します。
	// 存在しないメッセージを指定した場合は、ErrNotFoundを返します。
	// スタンプを削除する権限がない場合は、ErrForbiddenRemoveStampを返します。
	// DBによるエラーを返すことがあります。
	RemoveStamps(ctx context.Context, id, stampID, requesterID uuid.UUID, userIDs []uuid.UUID) error

	Wait(ctx context.Context) error
}
