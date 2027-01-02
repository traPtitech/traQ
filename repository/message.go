//go:generate mockgen -source=$GOFILE -destination=mock_$GOPACKAGE/mock_$GOFILE
package repository

import (
	"context"
	"time"

	"github.com/gofrs/uuid"

	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/utils/optional"
)

// MessagesQuery GetMessages用クエリ
type MessagesQuery struct {
	IDIn optional.Of[[]uuid.UUID]
	// AccessibleTo 指定ユーザーが閲覧できるチャンネルのメッセージに限定する
	AccessibleTo optional.Of[uuid.UUID]
	User         uuid.UUID
	Channel      uuid.UUID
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

// ChannelLatestMessagesQuery GetChannelLatestMessages用クエリ
type ChannelLatestMessagesQuery struct {
	// SubscribedByUser 指定したユーザーが購読しているチャンネル
	SubscribedByUser optional.Of[uuid.UUID]
	Limit            int
	Since            optional.Of[time.Time]
}

// ReadChannelQuery は Until に指定したメッセージを既読範囲に含める。
type ReadChannelQuery struct {
	ChannelID uuid.UUID
	UserID    uuid.UUID
	Until     optional.Of[uuid.UUID]
}

type ReadChannelResult struct {
	Count          int
	UntilCreatedAt time.Time
}

// MessageRepository メッセージリポジトリ
type MessageRepository interface {
	// CreateMessage メッセージを作成します
	//
	// 成功した場合、メッセージとnilを返します。
	// 引数にuuid.Nilを指定するとErrNilIDを返します。
	// DBによるエラーを返すことがあります。
	CreateMessage(ctx context.Context, userID, channelID uuid.UUID, text string) (*CreatedMessage, error)
	// UpdateMessage 指定したメッセージを更新します
	//
	// 成功した場合、更新後のメッセージを返します。
	// 存在しないメッセージを指定した場合、ErrNotFoundを返します。
	// 引数にuuid.Nilを指定するとErrNilIDを返します。
	// DBによるエラーを返すことがあります。
	UpdateMessage(ctx context.Context, messageID uuid.UUID, text string) (*model.Message, error)
	// DeleteMessage 指定したメッセージを削除します
	//
	// 成功した場合、削除日時を含むメッセージと削除した未読情報を返します。
	// 存在しないメッセージを指定した場合、ErrNotFoundを返します。
	// 引数にuuid.Nilを指定するとErrNilIDを返します。
	// DBによるエラーを返すことがあります。
	DeleteMessage(ctx context.Context, messageID uuid.UUID) (*DeletedMessage, error)
	// GetMessageByID 指定したメッセージを取得します
	//
	// 成功した場合、メッセージとnilを返します。
	// 存在しないメッセージを指定した場合、ErrNotFoundを返します。
	// DBによるエラーを返すことがあります。
	GetMessageByID(ctx context.Context, messageID uuid.UUID) (*model.Message, error)
	// GetMessageForUpdate トランザクション内でメッセージ本体だけをロックして取得します。
	// 関連データの読み込みによるスナップショットの確定を避けます。
	GetMessageForUpdate(ctx context.Context, messageID uuid.UUID) (*model.Message, error)
	// GetMessages 指定したクエリでメッセージを取得します
	//
	// 成功した場合、メッセージの配列を返します。負のoffset, limitは無視されます。
	// 指定した範囲内にlimitを超えてメッセージが存在していた場合、trueを返します。
	// DBによるエラーを返すことがあります。
	GetMessages(ctx context.Context, query MessagesQuery) (messages []*model.Message, more bool, err error)
	// GetUpdatedMessagesAfter 指定した時間より後に更新されたメッセージを取得します
	//
	// 成功した場合、updatedAtで昇順ソートされたメッセージの配列を返します。
	// 指定した範囲内にlimitを超えてメッセージが存在していた場合、trueを返します。
	// DBによるエラーを返すことがあります。
	GetUpdatedMessagesAfter(ctx context.Context, after time.Time, limit int) (messages []*model.Message, more bool, err error)
	// GetDeletedMessagesAfter 指定した時間より後に削除されたメッセージを取得します
	//
	// 成功した場合、deletedAtで昇順ソートされたメッセージの配列を返します。
	// 指定した範囲内にlimitを超えてメッセージが存在していた場合、trueを返します。
	// DBによるエラーを返すことがあります。
	GetDeletedMessagesAfter(ctx context.Context, after time.Time, limit int) (messages []*model.Message, more bool, err error)
	// SetMessageUnreads ユーザーの集合について、指定したメッセージを未読にします
	//
	// 成功した場合、nilを返します。
	// userNoticeableMap には、未読を追加するユーザーと、指定した各ユーザーに対しそのメッセージが noticeable (自分宛のメッセージが含まれているか) かどうかのマッピングを指定します。
	// 引数にuuid.Nilを指定するもしくは引数中の要素にuuid.Nilが含まれるものを指定すると ErrNilID を返します。
	// DBによるエラーを返すことがあります。
	SetMessageUnreads(ctx context.Context, userNoticeableMap map[uuid.UUID]bool, messageID uuid.UUID) ([]*model.Unread, error)
	// GetUnreadMessagesByUserID 指定したユーザーの未読メッセージをすべて取得します
	//
	// 成功した場合、メッセージの配列とnilを返します。
	// 存在しないユーザーを指定した場合、空配列とnilを返します。
	// DBによるエラーを返すことがあります。
	GetUnreadMessagesByUserID(ctx context.Context, userID uuid.UUID) ([]*model.Message, error)
	// ReadChannel は指定した範囲の未読を削除します。Until の省略時はチャンネル全体が対象です。
	// 指定した境界が対象チャンネルに存在しない場合は ErrNotFound を返します。
	ReadChannel(ctx context.Context, query ReadChannelQuery) (*ReadChannelResult, error)
	// GetUserUnreadChannels 指定したユーザーの未読チャンネル一覧を取得します
	//
	// 成功した場合、UserUnreadChannelの配列とnilを返します。
	// 存在しないユーザーを指定した場合、空配列とnilを返します。
	// DBによるエラーを返すことがあります。
	GetUserUnreadChannels(ctx context.Context, userID uuid.UUID) ([]*model.UserUnreadChannel, error)
	// GetChannelLatestMessages 全てのパブリックチャンネルの最新のメッセージの一覧を取得します
	//
	// 成功した場合、メッセージの配列とnilを返します。非正のlimitは無視されます。
	// DBによるエラーを返すことがあります。
	GetChannelLatestMessages(ctx context.Context, query ChannelLatestMessagesQuery) ([]*model.Message, error)
	// AddStampToMessage 指定したメッセージに指定したユーザーの指定したスタンプを追加します
	//
	// 成功した場合、そのメッセージスタンプとnilを返します。
	// 引数にuuid.Nilを指定するとErrNilIDを返します。
	// DBによるエラーを返すことがあります。
	AddStampToMessage(ctx context.Context, messageID, stampID, userID uuid.UUID, count int) (ms *model.MessageStamp, err error)
	// RemoveStampsFromMessage 指定したメッセージから指定したユーザー達の指定したスタンプを全て削除します
	//
	// 実際に削除したスタンプを返します。
	// 引数にuuid.Nil、または空のuserIDsを指定するとErrNilIDを返します。
	// DBによるエラーを返すことがあります。
	RemoveStampsFromMessage(ctx context.Context, messageID, stampID uuid.UUID, userIDs []uuid.UUID) ([]model.MessageStamp, error)
}

type DeletedMessage struct {
	Message *model.Message
	Unreads []*model.Unread
}

type CreatedMessage struct {
	Message              *model.Message
	Thread               *model.Thread
	IsFirstThreadMessage bool
}
