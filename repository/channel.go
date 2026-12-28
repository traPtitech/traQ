//go:generate mockgen -source=$GOFILE -destination=mock_$GOPACKAGE/mock_$GOFILE
package repository

import (
	"context"
	"time"

	"github.com/gofrs/uuid"

	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/utils/optional"
	"github.com/traPtitech/traQ/utils/set"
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

// UpdateChannelArgs スレッド情報更新引数
type UpdateThreadArgs struct {
	UpdaterID  uuid.UUID
	Name       optional.Of[string]
	Visibility optional.Of[bool]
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

// GetThreadChannelQuery GetThreadChannel用クエリ
type ThreadChannelSort string

const (
	ThreadChannelSortCreatedAtAsc  ThreadChannelSort = "createdAt"
	ThreadChannelSortCreatedAtDesc ThreadChannelSort = "-createdAt"
)

type GetThreadChannelQuery struct {
	Archived  bool
	Limit     int
	Offset    int
	Sort      ThreadChannelSort
	ChannelID uuid.UUID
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

// ChannelStats チャンネル統計情報
type ChannelStats struct {
	TotalMessageCount int64 `json:"totalMessageCount"`
	Stamps            []struct {
		ID    uuid.UUID `json:"id"`
		Count int64     `json:"count"`
		Total int64     `json:"total"`
	} `json:"stamps"`
	Users []struct {
		ID           uuid.UUID `json:"id"`
		MessageCount int64     `json:"messageCount"`
	} `json:"users"`
	DateTime time.Time `json:"datetime"`
}

// ThreadCreation はスレッド作成時の親メッセージの変化も返す。
type ThreadCreation struct {
	Thread        *model.Thread
	Before, After *model.Message
}

// ChannelRepository チャンネルリポジトリ
type ChannelRepository interface {
	// GetPublicChannels 全ての公開チャンネルを返します
	GetPublicChannels(ctx context.Context) ([]*model.Channel, error)
	// CreateChannel チャンネルを作成します
	//
	// channelType が model.ChannelTypeDM の場合、privateMembersに1人または2人のユーザーが入っている必要があります。
	CreateChannel(ctx context.Context, ch model.Channel, privateMembers set.UUID, channelType model.ChannelType) (*model.Channel, error)
	// CreateThread スレッドを作成します
	//
	// チャンネル名または親メッセージが重複する場合、ErrAlreadyExistsを返します
	CreateThread(ctx context.Context, ch model.Channel, th model.Thread) (*ThreadCreation, error)
	// UpdateChannel 指定したチャンネルの情報を変更します
	//
	// 存在しないチャンネルを指定した場合、ErrNotFoundを返します。
	UpdateChannel(ctx context.Context, channelID uuid.UUID, args UpdateChannelArgs) (*model.Channel, error)
	// UpdateThread 指定したスレッドの情報を変更します。
	//
	// 存在しないチャンネルを指定した場合、ErrNotFoundを返します。
	// 同じ親を持つチャンネルまたはスレッドと名前が重複する場合、ErrAlreadyExistsを返します
	UpdateThread(ctx context.Context, channelID uuid.UUID, args UpdateThreadArgs) (*model.Channel, error)
	// ArchiveChannels 指定したチャンネルと、それらを親に持つスレッドをアーカイブします
	ArchiveChannels(ctx context.Context, ids []uuid.UUID) ([]*model.Channel, error)
	// GetChannel 指定したチャンネルを取得します
	//
	// 存在しないチャンネルを指定した場合、ErrNotFoundを返します。
	GetChannel(ctx context.Context, channelID uuid.UUID) (*model.Channel, error)
	// GetThread 指定したスレッドチャンネルの親メッセージ情報を取得します
	//
	// 親メッセージとの関連が存在しない場合、ErrNotFoundを返します。
	GetThread(ctx context.Context, channelID uuid.UUID) (*model.Thread, error)
	// GetThreadNames 指定した親チャンネル直下のスレッド名とIDを取得します。
	GetThreadNames(ctx context.Context, parentID uuid.UUID) (map[string]uuid.UUID, error)
	// GetThreadChannels 指定したクエリのスレッド一覧を取得します。
	GetThreadChannels(ctx context.Context, query GetThreadChannelQuery) ([]*model.Thread, error)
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
	// Subscriptionには0または2を指定します。0は変更前に通知対象だったユーザーだけに適用します。
	// Replaceの場合は指定外の通知購読者も0にします。存在しないユーザーは無視します。
	// changed は継承から明示設定への変更を含む。通知対象の増減とは別に返す。
	ChangeThreadSubscription(ctx context.Context, threadID uuid.UUID, args ChangeChannelSubscriptionArgs) (on, off, changed []uuid.UUID, err error)
	// GetThreadSubscriptionDefault は未設定の場合 -1 を返します。
	GetThreadSubscriptionDefault(ctx context.Context, userID, channelID uuid.UUID) (model.ChannelSubscribeLevel, error)
	// GetThreadSubscriptionDefaults ユーザーの明示的なスレッドのデフォルト購読設定を取得します。
	GetThreadSubscriptionDefaults(ctx context.Context, userID uuid.UUID) ([]*model.UserThreadSubscriptionDefault, error)
	// SetThreadSubscriptionDefault デフォルト購読レベルを設定して変更前のレベル（未設定なら -1）を返します。-1 は設定を削除します。
	// IDがNilの場合はErrNilID、levelが-1〜2以外の場合はArgumentErrorを返します。
	SetThreadSubscriptionDefault(ctx context.Context, userID, channelID uuid.UUID, level int) (previous int, err error)
	// GetThreadSubscriptions ユーザーの明示的なスレッド購読設定を取得します。IDがNilの場合はErrNilIDを返します。
	GetThreadSubscriptions(ctx context.Context, userID uuid.UUID) ([]*model.UserThreadSubscription, error)
	// GetThreadSubscription 指定したスレッドの明示的な購読設定を取得します。
	// IDがNilの場合はErrNilID、設定が存在しない場合はErrNotFoundを返します。
	GetThreadSubscription(ctx context.Context, userID, channelID uuid.UUID) (*model.UserThreadSubscription, error)
	// SetThreadSubscription 購読レベルを設定して変更前のレベル（未設定なら -1）を返します。-1 は設定を削除します。
	// IDがNilの場合はErrNilID、levelが-1〜2以外の場合はArgumentErrorを返します。
	SetThreadSubscription(ctx context.Context, userID, channelID uuid.UUID, level int) (previous int, err error)
	// GetChannelEvents 指定したクエリでチャンネルイベントを取得します
	//
	// 負のoffset, limitは無視されます。
	// 指定した範囲内にlimitを超えてイベントが存在していた場合、trueを返します。
	GetChannelEvents(ctx context.Context, query ChannelEventsQuery) (events []*model.ChannelEvent, more bool, err error)
	// GetChannelStats 指定したチャンネルの統計情報を取得します
	//
	// 存在しないチャンネルを指定した場合、ErrNotFoundを返します。
	GetChannelStats(ctx context.Context, channelID uuid.UUID, excludeDeletedMessages bool) (*ChannelStats, error)
	// RecordChannelEvent チャンネルイベントを記録します
	RecordChannelEvent(ctx context.Context, channelID uuid.UUID, eventType model.ChannelEventType, detail model.ChannelEventDetail, datetime time.Time) error
	// IsChildPresent 指定した名前,親チャンネルに該当する子チャンネル(含スレッド)が存在するかを返します。
	IsChildPresent(ctx context.Context, name string, parent uuid.UUID) (bool, error)
}
