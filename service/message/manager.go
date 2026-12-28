//go:generate mockgen -source=$GOFILE -destination=mock_$GOPACKAGE/mock_$GOFILE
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
	ErrForbiddenDelete      = errors.New("forbidden to delete message")
	ErrForbiddenRemoveStamp = errors.New("forbidden to remove stamps")
)

type TimelineQuery struct {
	User    uuid.UUID
	Channel uuid.UUID
	// ChannelsSubscribedByUser 指定したユーザーが購読しているチャンネルのメッセージを指定
	ChannelsSubscribedByUser uuid.UUID
	Since                    optional.Of[time.Time]
	Until                    optional.Of[time.Time]
	Inclusive                bool
	Limit                    int
	Offset                   int
	Asc                      bool
	ExcludeDMs               bool
	DisablePreload           bool
}

type ChannelLatestMessagesQuery struct {
	SubscribedByUser optional.Of[uuid.UUID]
	Limit            int
	Since            optional.Of[time.Time]
}

type ReadChannelQuery struct {
	ChannelID uuid.UUID
	UserID    uuid.UUID
	Until     optional.Of[uuid.UUID]
}

type Manager interface {
	// GetUserUnreadChannels ユーザーの未読チャンネルを返します。
	GetUserUnreadChannels(ctx context.Context, userID uuid.UUID) ([]*model.UserUnreadChannel, error)
	// SetMessageUnreads 各ユーザーの未読と自分宛かどうかを設定します。
	SetMessageUnreads(ctx context.Context, userNoticeableMap map[uuid.UUID]bool, messageID uuid.UUID) error
	// ReadChannel は Until を含む範囲を既読にします。省略時はチャンネル全体が対象です。
	ReadChannel(ctx context.Context, query ReadChannelQuery) error

	// InvalidateCache 指定したIDのメッセージのキャッシュを破棄します
	InvalidateCache(id uuid.UUID)
	// Get 指定したIDのメッセージを取得します
	//
	// 成功した場合、メッセージとnilを返します。
	// 存在しないメッセージを指定した場合、ErrNotFoundを返します。
	// DBによるエラーを返すことがあります。
	Get(ctx context.Context, id uuid.UUID) (Message, error)
	// GetIn 指定したIDのメッセージをキャッシュを経由せずに取得します。
	// accessibleTo を指定すると、そのユーザーが閲覧できるメッセージに限定します。
	// 未指定の場合は閲覧権限を確認しません。
	// 取得できたメッセージを、各IDが最初に指定された順に1件ずつ返します。
	GetIn(ctx context.Context, ids []uuid.UUID, accessibleTo optional.Of[uuid.UUID]) ([]Message, error)
	// GetTimeline タイムラインを取得します
	//
	// 成功した場合、タイムラインとnilを返します。
	// DBによるエラーを返すことがあります。
	GetTimeline(ctx context.Context, query TimelineQuery) (Timeline, error)
	// GetChannelLatestMessages 公開チャンネルとスレッドごとの最新投稿を簡易形式で返します。
	GetChannelLatestMessages(ctx context.Context, query ChannelLatestMessagesQuery) ([]Message, error)
	// Create メッセージを作成します
	//
	// 成功した場合、メッセージとnilを返します。
	// アーカイブされているチャンネルを指定すると、ErrChannelArchivedを返します。
	// DBによるエラーを返すことがあります。
	Create(ctx context.Context, channelID, userID uuid.UUID, content string) (Message, error)
	// CreateDM ダイレクトメッセージを作成します
	//
	// 成功した場合、メッセージとnilを返します。
	// DBによるエラーを返すことがあります。
	CreateDM(ctx context.Context, from, to uuid.UUID, content string) (Message, error)
	// Edit 指定したメッセージを編集します
	//
	// 成功した場合、nilを返します。
	// アーカイブされているチャンネルを指定すると、ErrChannelArchivedを返します。
	// 存在しないメッセージを指定した場合、ErrNotFoundを返します。
	// DBによるエラーを返すことがあります。
	Edit(ctx context.Context, id uuid.UUID, content string) error
	// DeleteAs 投稿者、または投稿元 Bot・Webhook の作成者に限り削除します。
	DeleteAs(ctx context.Context, id, requesterID uuid.UUID) error
	// Delete 指定したメッセージを削除します
	//
	// 成功した場合、nilを返します。
	// アーカイブされているチャンネルを指定すると、ErrChannelArchivedを返します。
	// 存在しないメッセージを指定した場合、ErrNotFoundを返します。
	// DBによるエラーを返すことがあります。
	Delete(ctx context.Context, id uuid.UUID) error
	// ListPins 指定したチャンネルのピン留めを全て取得します。
	ListPins(ctx context.Context, channelID uuid.UUID) ([]*model.Pin, error)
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
