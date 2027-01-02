//go:generate mockgen -source=$GOFILE -destination=mock_$GOPACKAGE/mock_$GOFILE
package repository

import (
	"context"
	"time"

	"github.com/gofrs/uuid"

	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/utils/optional"
)

// ChangeChannelSubscriptionArgs チャンネル購読変更引数
type ChangeChannelSubscriptionArgs struct {
	Subscription map[uuid.UUID]model.ChannelSubscribeLevel
	KeepOffLevel bool
	Replace      bool
}

// UpdateChannelArgs チャンネル情報更新引数
type UpdateChannelArgs struct {
	UpdaterID          uuid.UUID
	Name               optional.Of[string]
	Topic              optional.Of[string]
	Visibility         optional.Of[bool]
	ForcedNotification optional.Of[bool]
	Parent             optional.Of[uuid.UUID]
}

// UpdateThreadArgs スレッド情報更新引数
type UpdateThreadArgs struct {
	UpdaterID  uuid.UUID
	Name       optional.Of[string]
	Visibility optional.Of[bool]
}

// ChannelEventInput は履歴の内容。ID と記録時刻は保存時に決定する。
type ChannelEventInput struct {
	ChannelID uuid.UUID
	EventType model.ChannelEventType
	Detail    model.ChannelEventDetail
}

// ChannelEventsQuery GetChannelEvents用クエリ
type ChannelEventsQuery struct {
	Channel   uuid.UUID
	Since     optional.Of[time.Time]
	Until     optional.Of[time.Time]
	Inclusive bool
	Limit     int
	Offset    int
	Asc       bool
}

// SortOrder は取得結果の並び順を指定する。
type SortOrder uint8

const (
	SortOrderAsc SortOrder = iota + 1
	SortOrderDesc
)

// ThreadChannelsQuery は親チャンネル直下のスレッドの取得条件。
type ThreadChannelsQuery struct {
	ParentID        uuid.UUID
	IncludeArchived bool
	Limit           int
	Offset          int
	CreatedAtOrder  SortOrder
}

// ChannelSubscriptionQuery GetChannelSubscriptions用クエリ
type ChannelSubscriptionQuery struct {
	UserID    optional.Of[uuid.UUID]
	ChannelID optional.Of[uuid.UUID]
	Level     model.ChannelSubscribeLevel
}

func (q ChannelSubscriptionQuery) SetUser(id uuid.UUID) ChannelSubscriptionQuery {
	q.UserID = optional.From(id)
	return q
}

func (q ChannelSubscriptionQuery) SetChannel(id uuid.UUID) ChannelSubscriptionQuery {
	q.ChannelID = optional.From(id)
	return q
}

func (q ChannelSubscriptionQuery) SetLevel(level model.ChannelSubscribeLevel) ChannelSubscriptionQuery {
	q.Level = level
	return q
}

type CreatedThread struct {
	Thread        *model.Thread
	OldParent     *model.Message
	Parent        *model.Message
	SubscriberIDs []uuid.UUID
}

// ChannelRepository チャンネルリポジトリ。チャンネルと購読設定の変更にはトランザクションが必要です。
type ChannelRepository interface {
	// GetPublicChannels 全ての公開チャンネルを返します
	GetPublicChannels(ctx context.Context) ([]*model.Channel, error)
	// CreateChannel 公開チャンネルを作成します。
	CreateChannel(ctx context.Context, ch model.Channel) (*model.Channel, error)
	// CreateThread スレッドを作成し、更新後の親メッセージと購読変更を返します。
	//
	// チャンネル名または親メッセージが重複する場合、ErrAlreadyExistsを返します
	CreateThread(ctx context.Context, ch model.Channel, th model.Thread) (*CreatedThread, error)
	// UpdateChannel 指定したチャンネルの情報を変更します
	//
	// 存在しないチャンネルを指定した場合、ErrNotFoundを返します。
	UpdateChannel(ctx context.Context, channelID uuid.UUID, args UpdateChannelArgs) (*model.Channel, error)
	// UpdateThread 指定したスレッドの情報を変更します。
	//
	// 存在しないチャンネルを指定した場合、ErrNotFoundを返します。
	// 同じ親を持つチャンネルまたはスレッドと名前が重複する場合、ErrAlreadyExistsを返します
	UpdateThread(ctx context.Context, channelID uuid.UUID, args UpdateThreadArgs) (*model.Thread, error)
	// ArchiveChannels 指定したチャンネルと、それらを親に持つスレッドをアーカイブします
	ArchiveChannels(ctx context.Context, ids []uuid.UUID) ([]*model.Channel, error)
	// GetChannel 指定したチャンネルを取得します
	//
	// 存在しないチャンネルを指定した場合、ErrNotFoundを返します。
	GetChannel(ctx context.Context, channelID uuid.UUID) (*model.Channel, error)
	// GetChannelForShare は変更を防ぐためトランザクション内で共有ロックを取得します。
	GetChannelForShare(ctx context.Context, channelID uuid.UUID) (*model.Channel, error)
	// GetChannelForUpdate は更新・件数制限の判定前に排他ロックを取得します。
	GetChannelForUpdate(ctx context.Context, channelID uuid.UUID) (*model.Channel, error)
	// GetThread 指定したスレッドチャンネルの親メッセージ情報を取得します
	//
	// 親メッセージとの関連が存在しない場合、ErrNotFoundを返します。
	GetThread(ctx context.Context, channelID uuid.UUID) (*model.Thread, error)
	// GetThreadNames 指定した親チャンネル直下のスレッド名とIDを取得します。
	GetThreadNames(ctx context.Context, parentID uuid.UUID) (map[string]uuid.UUID, error)
	// GetThreadChannels 指定した親チャンネル直下のスレッドを作成日時順で取得します。
	GetThreadChannels(ctx context.Context, query ThreadChannelsQuery) ([]*model.Thread, error)
	// GetThreadIDs 指定した親チャンネル直下の全スレッドのIDをアーカイブ済みも含めて取得します。
	GetThreadIDs(ctx context.Context, parentID uuid.UUID) ([]uuid.UUID, error)
	// GetOrCreateDMChannel はペア競合時に ErrDMPairConflict を返します。呼び出し元は新しいトランザクションで再試行します。
	GetOrCreateDMChannel(ctx context.Context, user1, user2 uuid.UUID) (ch *model.Channel, created bool, err error)
	// GetDirectMessageChannel 指定したユーザー間のDMチャンネル取得します
	//
	// 存在しなかった場合、ErrNotFoundを返します。
	GetDirectMessageChannel(ctx context.Context, user1, user2 uuid.UUID) (*model.Channel, error)
	// GetDirectMessageChannelMapping 指定したユーザーのDMチャンネルのマッピングを取得します
	GetDirectMessageChannelMapping(ctx context.Context, userID uuid.UUID) ([]*model.DMChannelMapping, error)
	// GetPrivateChannelMemberIDs 指定したプライベートチャンネルのメンバーのUUIDを取得します
	GetPrivateChannelMemberIDs(ctx context.Context, channelID uuid.UUID) ([]uuid.UUID, error)
	// ChangeChannelSubscription ユーザーのチャンネルの購読を変更します
	//
	// channelIDにuuid.Nilを指定した場合、ErrNilIDを返します。
	// 存在しないユーザーを指定した場合は無視されます。
	ChangeChannelSubscription(ctx context.Context, channelID uuid.UUID, args ChangeChannelSubscriptionArgs) (on []uuid.UUID, off []uuid.UUID, err error)
	// GetChannelSubscriptions 指定したクエリに基づいてチャンネル購読情報を取得します
	GetChannelSubscriptions(ctx context.Context, query ChannelSubscriptionQuery) ([]*model.UserSubscribeChannel, error)
	// GetThreadSubscribers 継承設定を含めてスレッドの通知購読者のID一覧を取得します。
	// threadIDがNilの場合はErrNilID、スレッドが存在しない場合はErrNotFoundを返します。
	GetThreadSubscribers(ctx context.Context, threadID uuid.UUID) ([]uuid.UUID, error)
	// ChangeThreadSubscription スレッドの通知購読設定を一括変更し、通知対象になった・外れたユーザーを返します。
	// changed は継承から明示設定への変更も含むイベント通知先です。
	// Subscriptionには0または2を指定します。0は変更前に通知対象だったユーザーだけに適用します。
	// Replaceの場合は指定外の通知購読者も0にします。存在しないユーザーは無視します。
	ChangeThreadSubscription(ctx context.Context, threadID uuid.UUID, args ChangeChannelSubscriptionArgs) (on, off, changed []uuid.UUID, err error)
	// GetThreadSubscriptionDefaults ユーザーの明示的なスレッドのデフォルト購読設定を取得します。
	GetThreadSubscriptionDefaults(ctx context.Context, userID uuid.UUID) ([]*model.UserThreadSubscriptionDefault, error)
	// SetThreadSubscriptionDefault デフォルト購読レベルを設定します。-1 は設定を削除します。
	// IDがNilの場合はErrNilID、levelが-1〜2以外の場合はArgumentErrorを返します。
	SetThreadSubscriptionDefault(ctx context.Context, userID, channelID uuid.UUID, level model.ChannelSubscribeLevel) (changed bool, err error)
	// GetThreadSubscriptions ユーザーの明示的なスレッド購読設定を取得します。IDがNilの場合はErrNilIDを返します。
	GetThreadSubscriptions(ctx context.Context, userID uuid.UUID) ([]*model.UserThreadSubscription, error)
	// GetThreadSubscription 指定したスレッドの明示的な購読設定を取得します。
	// IDがNilの場合はErrNilID、設定が存在しない場合はErrNotFoundを返します。
	GetThreadSubscription(ctx context.Context, userID, channelID uuid.UUID) (*model.UserThreadSubscription, error)
	// SetThreadSubscription 購読レベルを設定します。-1 は設定を削除します。
	// IDがNilの場合はErrNilID、levelが-1〜2以外の場合はArgumentErrorを返します。
	SetThreadSubscription(ctx context.Context, userID, channelID uuid.UUID, level model.ChannelSubscribeLevel) (changed bool, err error)
	// GetChannelEvents 指定したクエリでチャンネルイベントを取得します
	//
	// 負のoffset, limitは無視されます。
	// 指定した範囲内にlimitを超えてイベントが存在していた場合、trueを返します。
	GetChannelEvents(ctx context.Context, query ChannelEventsQuery) (events []*model.ChannelEvent, more bool, err error)
	// GetChannelStats 指定したチャンネルの統計情報を取得します
	//
	// 存在しないチャンネルを指定した場合、ErrNotFoundを返します。
	GetChannelStats(ctx context.Context, channelID uuid.UUID, excludeDeletedMessages bool) (*model.ChannelStats, error)
	// RecordChannelEvents は本体の更新と同じトランザクションで履歴を記録する。
	RecordChannelEvents(ctx context.Context, events []ChannelEventInput) error
	// IsChildPresent 指定した名前,親チャンネルに該当する子チャンネル(含スレッド)が存在するかを返します。
	IsChildPresent(ctx context.Context, name string, parent uuid.UUID) (bool, error)
}
