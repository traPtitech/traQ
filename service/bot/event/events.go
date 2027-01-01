package event

import "github.com/traPtitech/traQ/model"

const (
	// Ping Pingイベント
	Ping model.BotEventType = "PING"
	// Joined チャンネル参加イベント
	Joined model.BotEventType = "JOINED"
	// Left チャンネル退出イベント
	Left model.BotEventType = "LEFT"
	// MessageCreated メッセージ作成イベント
	MessageCreated model.BotEventType = "MESSAGE_CREATED"
	// MessageDeleted メッセージ削除イベント
	MessageDeleted model.BotEventType = "MESSAGE_DELETED"
	// MessageUpdated メッセージ編集イベント
	MessageUpdated model.BotEventType = "MESSAGE_UPDATED"
	// BotMessageStampsUpdated BOTメッセージスタンプ更新イベント
	BotMessageStampsUpdated model.BotEventType = "BOT_MESSAGE_STAMPS_UPDATED"
	// MentionMessageCreated メンションメッセージ作成イベント
	MentionMessageCreated model.BotEventType = "MENTION_MESSAGE_CREATED"
	// DirectMessageCreated ダイレクトメッセージ作成イベント
	DirectMessageCreated model.BotEventType = "DIRECT_MESSAGE_CREATED"
	// DirectMessageUpdated ダイレクトメッセージ編集イベント
	DirectMessageUpdated model.BotEventType = "DIRECT_MESSAGE_UPDATED"
	// DirectMessageDeleted ダイレクトメッセージ削除イベント
	DirectMessageDeleted model.BotEventType = "DIRECT_MESSAGE_DELETED"
	// ChannelCreated チャンネル作成イベント
	ChannelCreated model.BotEventType = "CHANNEL_CREATED"
	// ChannelTopicChanged チャンネルトピック変更イベント
	ChannelTopicChanged model.BotEventType = "CHANNEL_TOPIC_CHANGED"
	// ThreadCreated スレッド作成イベント
	ThreadCreated model.BotEventType = "THREAD_CREATED"
	// ThreadUpdated スレッド更新イベント
	ThreadUpdated model.BotEventType = "THREAD_UPDATED"
	// ThreadJoined スレッド参加イベント
	ThreadJoined model.BotEventType = "THREAD_JOINED"
	// ThreadLeft スレッド退出イベント
	ThreadLeft model.BotEventType = "THREAD_LEFT"
	// ThreadMessageCreated スレッド内メッセージ作成イベント
	ThreadMessageCreated model.BotEventType = "THREAD_MESSAGE_CREATED"
	// ThreadMessageUpdated スレッド内メッセージ編集イベント
	ThreadMessageUpdated model.BotEventType = "THREAD_MESSAGE_UPDATED"
	// ThreadMessageDeleted スレッド内メッセージ削除イベント
	ThreadMessageDeleted model.BotEventType = "THREAD_MESSAGE_DELETED"
	// UserCreated ユーザー作成イベント
	UserCreated model.BotEventType = "USER_CREATED"
	// UserActivated ユーザー凍結解除イベント
	UserActivated model.BotEventType = "USER_ACTIVATED"
	// StampCreated スタンプ作成イベント
	StampCreated model.BotEventType = "STAMP_CREATED"
	// StampUpdated スタンプ更新イベント
	StampUpdated model.BotEventType = "STAMP_UPDATED"
	// StampDeleted スタンプ削除イベント
	StampDeleted model.BotEventType = "STAMP_DELETED"
	// TagAdded タグ追加イベント
	TagAdded model.BotEventType = "TAG_ADDED"
	// TagRemoved タグ削除イベント
	TagRemoved model.BotEventType = "TAG_REMOVED"
	// UserGroupCreated グループ作成イベント
	UserGroupCreated model.BotEventType = "USER_GROUP_CREATED"
	// UserGroupUpdated グループ更新イベント
	UserGroupUpdated model.BotEventType = "USER_GROUP_UPDATED"
	// UserGroupDeleted グループ削除イベント
	UserGroupDeleted model.BotEventType = "USER_GROUP_DELETED"
	// UserGroupMemberAdded グループメンバー追加イベント
	UserGroupMemberAdded model.BotEventType = "USER_GROUP_MEMBER_ADDED"
	// UserGroupMemberUpdated グループメンバー更新イベント
	UserGroupMemberUpdated model.BotEventType = "USER_GROUP_MEMBER_UPDATED"
	// UserGroupMemberRemoved グループメンバー削除イベント
	UserGroupMemberRemoved model.BotEventType = "USER_GROUP_MEMBER_REMOVED"
	// UserGroupAdminAdded グループ管理者追加イベント
	UserGroupAdminAdded model.BotEventType = "USER_GROUP_ADMIN_ADDED"
	// UserGroupAdminRemoved グループ管理者削除イベント
	UserGroupAdminRemoved model.BotEventType = "USER_GROUP_ADMIN_REMOVED"
)

var Types model.BotEventTypes

func init() {
	Types = model.BotEventTypes{}
	for _, t := range []model.BotEventType{
		// ここに全てのBOTイベントを入れてください
		Ping,
		Joined,
		Left,
		MessageCreated,
		MessageDeleted,
		MessageUpdated,
		BotMessageStampsUpdated,
		MentionMessageCreated,
		DirectMessageCreated,
		DirectMessageUpdated,
		DirectMessageDeleted,
		ChannelCreated,
		ChannelTopicChanged,
		ThreadCreated,
		ThreadUpdated,
		ThreadJoined,
		ThreadLeft,
		ThreadMessageCreated,
		ThreadMessageUpdated,
		ThreadMessageDeleted,
		UserCreated,
		UserActivated,
		StampCreated,
		StampUpdated,
		StampDeleted,
		TagAdded,
		TagRemoved,
		UserGroupCreated,
		UserGroupUpdated,
		UserGroupDeleted,
		UserGroupMemberAdded,
		UserGroupMemberUpdated,
		UserGroupMemberRemoved,
		UserGroupAdminAdded,
		UserGroupAdminRemoved,
	} {
		Types[t] = struct{}{}
	}
}
