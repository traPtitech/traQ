package model

import (
	"database/sql/driver"
	"errors"
	"time"

	"github.com/gofrs/uuid"
	"gorm.io/gorm"

	"github.com/traPtitech/traQ/utils/jsonutil"
)

const (
	// DirectMessageChannelRootID ダイレクトメッセージチャンネルの親チャンネルID
	DirectMessageChannelRootID = "aaaaaaaa-aaaa-4aaa-aaaa-aaaaaaaaaaaa"
)

var dmChannelRootUUID = uuid.Must(uuid.FromString(DirectMessageChannelRootID))

// ChannelType チャンネル種別
type ChannelType string

const (
	// ChannelTypePublic 公開チャンネル
	ChannelTypePublic ChannelType = "public"
	// ChannelTypeDM DMチャンネル
	ChannelTypeDM ChannelType = "dm"
	// ChannelTypeThread スレッド
	ChannelTypeThread ChannelType = "thread"
)

// String stringに変換します
func (t ChannelType) String() string {
	return string(t)
}

// Channel チャンネルの構造体
type Channel struct {
	ID        uuid.UUID      `gorm:"type:char(36);not null;primaryKey;index:idx_channel_channels_id_type_is_forced,priority:1"`
	Name      string         `gorm:"type:TEXT COLLATE utf8mb4_bin NOT NULL"`
	NameLower string         `gorm:"->:false;type:TEXT COLLATE utf8mb4_bin GENERATED ALWAYS AS (LOWER(name)) VIRTUAL;uniqueIndex:name_parent,length:191" json:"-"`
	ParentID  uuid.UUID      `gorm:"type:char(36);not null;uniqueIndex:name_parent;index:idx_channels_parent_id_type,priority:1"`
	Topic     string         `gorm:"type:TEXT COLLATE utf8mb4_bin NOT NULL"`
	IsForced  bool           `gorm:"type:boolean;not null;default:false;index:idx_channel_channels_id_type_is_forced,priority:3"`
	Type      ChannelType    `gorm:"type:enum('public','dm','thread');not null;default:public;index:idx_channel_channels_id_type_is_forced,priority:2;index:idx_channels_parent_id_type,priority:2"`
	IsVisible bool           `gorm:"type:boolean;not null;default:false"`
	CreatorID uuid.UUID      `gorm:"type:char(36);not null"`
	UpdaterID uuid.UUID      `gorm:"type:char(36);not null"`
	CreatedAt time.Time      `gorm:"precision:6"`
	UpdatedAt time.Time      `gorm:"precision:6"`
	DeletedAt gorm.DeletedAt `gorm:"precision:6"`

	ChildrenID         []uuid.UUID `gorm:"-"`
	VisibleThreadCount int64       `gorm:"-"`
	TotalThreadCount   int64       `gorm:"-"`
}

// TableName テーブル名を指定するメソッド
func (ch *Channel) TableName() string {
	return "channels"
}

// IsPublic 公開チャンネルかどうかを返します
func (ch *Channel) IsPublic() bool {
	return ch.Type == ChannelTypePublic
}

// IsThread スレッドチャンネルかどうかを返します
func (ch *Channel) IsThread() bool {
	return ch.Type == ChannelTypeThread
}

// IsDMChannel ダイレクトメッセージ用チャンネルかどうかを返します
func (ch *Channel) IsDMChannel() bool {
	return ch.Type == ChannelTypeDM || ch.ParentID == dmChannelRootUUID
}

// CanGetSubscribers このチャンネルから購読者を取得することができるかを返します
func (ch *Channel) CanGetSubscribers() bool {
	return (ch.Type == ChannelTypePublic || ch.Type == ChannelTypeThread) && !ch.IsForced
}

// CanReceiveWebhookMessage このチャンネルがWebhookメッセージを受け取れるかどうかを返します
func (ch *Channel) CanReceiveWebhookMessage() bool {
	return ch.Type == ChannelTypePublic || ch.Type == ChannelTypeThread
}

// IsArchived アーカイブされているチャンネルかどうか
func (ch *Channel) IsArchived() bool {
	return !ch.IsVisible
}

// UsersPrivateChannel UsersPrivateChannelsの構造体
type UsersPrivateChannel struct {
	UserID    uuid.UUID `gorm:"type:char(36);not null;primaryKey"`
	ChannelID uuid.UUID `gorm:"type:char(36);not null;primaryKey"`

	User    User    `gorm:"constraint:users_private_channels_user_id_users_id_foreign,OnUpdate:CASCADE,OnDelete:CASCADE"`
	Channel Channel `gorm:"constraint:users_private_channels_channel_id_channels_id_foreign,OnUpdate:CASCADE,OnDelete:CASCADE"`
}

// TableName テーブル名を指定するメソッド
func (upc *UsersPrivateChannel) TableName() string {
	return "users_private_channels"
}

// ChannelSubscribeLevel チャンネル購読レベル
type ChannelSubscribeLevel int

// ChannelSubscribeLevelInherit スレッドの通知設定を上位の設定から継承する。
const ChannelSubscribeLevelInherit ChannelSubscribeLevel = -1

const (
	// ChannelSubscribeLevelNone レベル：無し
	ChannelSubscribeLevelNone ChannelSubscribeLevel = iota
	// ChannelSubscribeLevelMark レベル：未読管理のみ
	ChannelSubscribeLevelMark
	// ChannelSubscribeLevelMarkAndNotify レベル：未読管理＋通知
	ChannelSubscribeLevelMarkAndNotify
)

func (v ChannelSubscribeLevel) Int() int {
	return int(v)
}

// UserSubscribeChannel ユーザー・通知チャンネル対構造体
type UserSubscribeChannel struct {
	UserID    uuid.UUID `gorm:"type:char(36);not null;primaryKey"`
	ChannelID uuid.UUID `gorm:"type:char(36);not null;primaryKey"`
	Mark      bool      `gorm:"type:boolean;not null;default:false"`
	Notify    bool      `gorm:"type:boolean;not null;default:false"`

	User    User    `gorm:"constraint:users_subscribe_channels_user_id_users_id_foreign,OnUpdate:CASCADE,OnDelete:CASCADE"`
	Channel Channel `gorm:"constraint:users_subscribe_channels_channel_id_channels_id_foreign,OnUpdate:CASCADE,OnDelete:CASCADE"`
}

// TableName UserNotifiedChannel構造体のテーブル名
func (*UserSubscribeChannel) TableName() string {
	return "users_subscribe_channels"
}

// GetLevel 購読レベルを返します
func (usc *UserSubscribeChannel) GetLevel() ChannelSubscribeLevel {
	switch {
	case usc.Notify:
		return ChannelSubscribeLevelMarkAndNotify
	case usc.Mark:
		return ChannelSubscribeLevelMark
	default:
		return ChannelSubscribeLevelNone
	}
}

// UserThreadSubscriptionDefault ユーザー・親チャンネルごとのスレッドのデフォルト購読設定
type UserThreadSubscriptionDefault struct {
	UserID    uuid.UUID             `gorm:"type:char(36);not null;primaryKey"`
	ChannelID uuid.UUID             `gorm:"type:char(36);not null;primaryKey"`
	Level     ChannelSubscribeLevel `gorm:"type:tinyint;not null"`

	User    User    `gorm:"constraint:user_thread_subscription_defaults_user_id_users_id_foreign,OnUpdate:CASCADE,OnDelete:CASCADE"`
	Channel Channel `gorm:"constraint:user_thread_subscription_defaults_channel_id_channels_id_foreign,OnUpdate:CASCADE,OnDelete:CASCADE"`
}

// TableName UserThreadSubscriptionDefault構造体のテーブル名
func (*UserThreadSubscriptionDefault) TableName() string {
	return "user_thread_subscription_defaults"
}

// UserThreadSubscription ユーザー・スレッドチャンネルごとの購読設定
type UserThreadSubscription struct {
	UserID    uuid.UUID             `gorm:"type:char(36);not null;primaryKey"`
	ChannelID uuid.UUID             `gorm:"type:char(36);not null;primaryKey"`
	Level     ChannelSubscribeLevel `gorm:"type:tinyint;not null"`

	User    User    `gorm:"constraint:user_thread_subscriptions_user_id_users_id_foreign,OnUpdate:CASCADE,OnDelete:CASCADE"`
	Channel Channel `gorm:"constraint:user_thread_subscriptions_channel_id_channels_id_foreign,OnUpdate:CASCADE,OnDelete:CASCADE"`
}

// TableName UserThreadSubscription構造体のテーブル名
func (*UserThreadSubscription) TableName() string {
	return "user_thread_subscriptions"
}

// DMChannelMapping ダイレクトメッセージチャンネルとユーザーのマッピング
type DMChannelMapping struct {
	ChannelID uuid.UUID `gorm:"type:char(36);not null;primaryKey"`
	User1     uuid.UUID `gorm:"type:char(36);not null;uniqueIndex:user1_user2"`
	User2     uuid.UUID `gorm:"type:char(36);not null;uniqueIndex:user1_user2"`

	Channel *Channel `gorm:"constraint:dm_channel_mappings_channel_id_channels_id_foreign,OnUpdate:CASCADE,OnDelete:CASCADE"`
	U1      *User    `gorm:"constraint:dm_channel_mappings_user_one_users_id_foreign,OnUpdate:CASCADE,OnDelete:CASCADE;foreignKey:User1"` // NOTE: constraint nameに数字が入るとgormにinvalid name扱いされてしまう
	U2      *User    `gorm:"constraint:dm_channel_mappings_user_two_users_id_foreign,OnUpdate:CASCADE,OnDelete:CASCADE;foreignKey:User2"`
}

// TableName DMChannelMapping構造体のテーブル名
func (*DMChannelMapping) TableName() string {
	return "dm_channel_mappings"
}

// Thread スレッド
type Thread struct {
	ChannelID uuid.UUID `gorm:"type:char(36);not null;primaryKey"`
	MessageID uuid.UUID `gorm:"type:char(36);not null;uniqueIndex:idx_threads_message_id"`

	Channel *Channel `gorm:"constraint:threads_channel_id_channels_id_foreign,OnUpdate:CASCADE,OnDelete:CASCADE"`
	Message *Message `gorm:"constraint:threads_message_id_messages_id_foreign,OnUpdate:CASCADE,OnDelete:CASCADE"`
}

// TableName Thread構造体のテーブル名
func (*Thread) TableName() string {
	return "threads"
}

// ChannelEventType チャンネルイベントタイプ
type ChannelEventType string

// String stringに変換します
func (t ChannelEventType) String() string {
	return string(t)
}

const (
	// ChannelEventTopicChanged チャンネルイベント トピック変更
	//
	// 	userId 変更者UUID
	// 	before 変更前トピック
	// 	after  変更後トピック
	ChannelEventTopicChanged = ChannelEventType("TopicChanged")
	// ChannelEventSubscribersChanged チャンネルイベント 購読者変更
	//
	// 	userId 変更者UUID
	// 	on     オンにしたユーザーのUUIDの配列
	// 	off    オフにしたユーザーのUUIDの配列
	ChannelEventSubscribersChanged = ChannelEventType("SubscribersChanged")
	// ChannelEventPinAdded チャンネルイベント ピン追加
	//
	// 	userId    変更者UUID
	// 	messageId メッセージUUID
	ChannelEventPinAdded = ChannelEventType("PinAdded")
	// ChannelEventPinRemoved チャンネルイベント ピン削除
	//
	// 	userId    変更者UUID
	// 	messageId メッセージUUID
	ChannelEventPinRemoved = ChannelEventType("PinRemoved")
	// ChannelEventNameChanged チャンネルイベント 名前変更
	//
	// 	userId 変更者UUID
	// 	before 変更前名前
	// 	after  変更後名前
	ChannelEventNameChanged = ChannelEventType("NameChanged")
	// ChannelEventParentChanged チャンネルイベント 親チャンネル変更
	//
	// 	userId 変更者UUID
	// 	before 変更前親チャンネルUUID
	// 	after  変更後親チャンネルUUID
	ChannelEventParentChanged = ChannelEventType("ParentChanged")
	// ChannelEventVisibilityChanged チャンネルイベント 可視状態変更
	//
	// 	userId     変更者UUID
	// 	visibility 可視状態
	ChannelEventVisibilityChanged = ChannelEventType("VisibilityChanged")
	// ChannelEventForcedNotificationChanged チャンネルイベント 強制通知変更
	//
	// 	userId 変更者UUID
	// 	force  強制状態
	ChannelEventForcedNotificationChanged = ChannelEventType("ForcedNotificationChanged")
	// ChannelEventChildCreated チャンネルイベント 子チャンネル作成
	//
	// 	userId    作成者UUID
	// 	channelId チャンネルUUID
	ChannelEventChildCreated = ChannelEventType("ChildCreated")
)

// ChannelEventDetail チャンネルイベント詳細
type ChannelEventDetail map[string]interface{}

// Value database/sql/driver.Valuer 実装
func (ced ChannelEventDetail) Value() (driver.Value, error) {
	return jsonutil.MarshalToString(ced)
}

// Scan database/sql.Scanner 実装
func (ced *ChannelEventDetail) Scan(src interface{}) error {
	*ced = ChannelEventDetail{}
	switch s := src.(type) {
	case nil:
		return nil
	case string:
		return jsonutil.Unmarshal([]byte(s), ced)
	case []byte:
		return jsonutil.Unmarshal(s, ced)
	default:
		return errors.New("failed to scan ChannelEventDetail")
	}
}

// ChannelEvent チャンネルイベント
type ChannelEvent struct {
	EventID   uuid.UUID          `gorm:"type:char(36);not null;primaryKey" json:"-"`
	ChannelID uuid.UUID          `gorm:"type:char(36);not null;index:idx_channel_events_channel_id_date_time,priority:1;index:idx_channel_events_channel_id_event_type_date_time,priority:1" json:"-"`
	EventType ChannelEventType   `gorm:"type:varchar(30);not null;index:idx_channel_events_channel_id_event_type_date_time,priority:2" json:"type"`
	Detail    ChannelEventDetail `gorm:"type:TEXT COLLATE utf8mb4_bin NOT NULL" json:"detail"`
	DateTime  time.Time          `gorm:"precision:6;index:idx_channel_events_channel_id_date_time,priority:2;index:idx_channel_events_channel_id_event_type_date_time,priority:3" json:"datetime"`

	Channel *Channel `gorm:"constraint:channel_events_channel_id_channels_id_foreign,OnUpdate:CASCADE,OnDelete:CASCADE" json:"-"`
}

// TableName テーブル名
func (*ChannelEvent) TableName() string {
	return "channel_events"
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

// UserUnreadChannel ユーザーの未読チャンネル構造体
type UserUnreadChannel struct {
	ChannelID       uuid.UUID `json:"channelId"`
	ParentID        uuid.UUID `json:"parentId"`
	Name            string    `json:"name"`
	Count           int       `json:"count"`
	Noticeable      bool      `json:"noticeable"`
	Since           time.Time `json:"since"`
	UpdatedAt       time.Time `json:"updatedAt"`
	OldestMessageID uuid.UUID `json:"oldestMessageId"`
	LatestMessageID uuid.UUID `json:"latestMessageId"`
}
