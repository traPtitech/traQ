package migration

import (
	"github.com/go-gormigrate/gormigrate/v2"

	"github.com/traPtitech/traQ/model"
)

// Migrations 全てのデータベースマイグレーション
//
// 新たなマイグレーションを行う場合は、この配列の末尾に必ず追加すること
func Migrations() []*gormigrate.Migration {
	return []*gormigrate.Migration{
		v1(),        // インデックスidx_messages_deleted_atの削除とidx_messages_channel_id_deleted_at_created_atの追加
		v2(),        // RBAC周りのリフォーム
		v3(),        // チャンネルイベント履歴
		v4(),        // Webhook, Bot外部キー
		v5(),        // Mute, 旧Clip削除
		v6(),        // ユーザーグループ拡張
		v7(),        // ファイルメタ拡張
		v8(),        // チャンネル購読拡張
		v9(),        // ユーザーテーブル拡張
		v10(),       // パーミッション周りの調整
		v11(),       // クリップ機能の追加
		v12(),       // カスタムスタンプパレットの追加
		v13(),       // パーミッション調整・インデックス付与
		v14(),       // パーミッション不足修正
		v15(),       // 外部ログイン機能追加
		v16(),       // パーミッション修正
		v17(),       // ユーザーホームチャンネル
		v18(),       // インデックス追加
		v19(),       // httpセッション管理テーブル変更
		v20(),       // パーミッション周りの調整
		v21(),       // OGPキャッシュ追加
		v22(),       // BOTへのWebRTCパーミッションの付与
		v23(),       // 複合インデックス追加
		v24(),       // ユーザー設定追加
		v25(),       // FileMetaにIsAnimatedImageを追加
		v26(),       // FileMetaからThumbnail情報を分離
		v27(),       // Gorm v2移行: FKの追加、FKのリネーム、一部フィールドのデータ型変更、idx_messages_channel_idの削除
		v28(),       // ユーザーグループにアイコンを追加
		v29(),       // BotにModeを追加、WebSocket Modeを追加
		v30(),       // bot_event_logsにresultを追加
		v31(),       // お気に入りスタンプパーミッション削除（削除忘れ）
		v32(),       // ユーザーの表示名上限を32文字に
		v33(),       // 未読テーブルにチャンネルIDカラムを追加 / インデックス類の更新 / 不要なレコードの削除
		v34(),       // 未読テーブルのcreated_atカラムをメッセージテーブルを元に更新 / カラム名を変更
		v35(),       // OIDC実装のため、openid, profileロール、get_oidc_userinfo権限を追加
		v36(),       // delete_my_stampパーミッションを追加
		v37(),       // サウンドボードアイテム追加
		v38(),       // v37で作ったサウンドボードアイテムのテーブル名変更
		v39(),       // OAuth Client Credentials Grantの対応のため、clientロールを追加
		v40(),       // delete_my_stampパーミッションを削除
		v41(),       // ユーザーグループ名受付規則変更に伴う既存ユーザーグループ名の更新
		v42(),       // get_my_stamp_recommendationsパーミッションの追加とmessages_stampsテーブルへの (user_id, updated_at) の複合インデックスの追加
		v43(),       // messages_stampsテーブルのインデックス (user_id, updated_at) を (user_id, updated_at, stamp_id) に変更
		v43_2(),     // スタンプ名が"0x"で始まるときに、1文字目を"_"に変更。加えて、変更後に他のスタンプ名が一致する場合は_3などの接尾辞を追加。
		v20261014(), // qallロールを追加
		vThread1(),  // スレッド機能: channels.type 追加・threads テーブル追加
		vThread2(),  // スレッド機能: user_thread_subscription_defaults テーブル追加
		vThread3(),  // スレッド機能: user_thread_subscriptions テーブル追加
		vThread4(),  // 親チャンネル配下のスレッド検索用インデックスを追加
		vThread5(),  // 同じ親を持つチャンネル・スレッドの名前を大文字小文字を区別せずに一意にする
		vThread6(),  // 既存のシステムロールにスレッド編集権限を追加
	}
}

// AllTables 最新のスキーマの全テーブルモデル
//
// 最新のスキーマの全テーブルのモデル構造体を記述すること
func AllTables() []interface{} {
	return []interface{}{
		&model.ChannelEvent{},
		&model.UserRole{},
		&model.RolePermission{},
		&model.DMChannelMapping{},
		&model.ChannelLatestMessage{},
		&model.BotEventLog{},
		&model.BotJoinChannel{},
		&model.Bot{},
		&model.OAuth2Client{},
		&model.OAuth2Authorize{},
		&model.OAuth2Token{},
		&model.MessageReport{},
		&model.WebhookBot{},
		&model.Stamp{},
		&model.UsersTag{},
		&model.Unread{},
		&model.Star{},
		&model.Device{},
		&model.Pin{},
		&model.FileACLEntry{},
		&model.FileThumbnail{},
		&model.FileMeta{},
		&model.UsersPrivateChannel{},
		&model.UserSubscribeChannel{},
		&model.UserThreadSubscriptionDefault{},
		&model.UserThreadSubscription{},
		&model.Tag{},
		&model.ArchivedMessage{},
		&model.ClipFolderMessage{},
		&model.Message{},
		&model.StampPalette{},
		&model.UserGroup{},
		&model.UserGroupAdmin{},
		&model.UserGroupMember{},
		&model.ExternalProviderUser{},
		&model.UserProfile{},
		&model.Channel{},
		&model.Thread{},
		&model.ClipFolder{},
		&model.UserSettings{},
		&model.User{},
		&model.MessageStamp{},
		&model.SessionRecord{},
		&model.OgpCache{},
		&model.SoundboardItem{},
	}
}
