package notification

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/traPtitech/traQ/utils/optional"

	"github.com/gofrs/uuid"
	"github.com/leandro-lugaresi/hub"
	"go.uber.org/zap"

	"github.com/traPtitech/traQ/event"
	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/repository"
	"github.com/traPtitech/traQ/service/fcm"
	"github.com/traPtitech/traQ/service/qall"
	"github.com/traPtitech/traQ/service/viewer"
	"github.com/traPtitech/traQ/service/ws"
	"github.com/traPtitech/traQ/utils/set"
)

type eventHandler func(ns *Service, ev hub.Message)

var handlerMap = map[string]eventHandler{
	event.MessageCreated:                  messageCreatedHandler,
	event.MessageUpdated:                  messageUpdatedHandler,
	event.MessageDeleted:                  messageDeletedHandler,
	event.MessagePinned:                   messagePinnedHandler,
	event.MessageUnpinned:                 messageUnpinnedHandler,
	event.MessageStamped:                  messageStampedHandler,
	event.MessageUnstamped:                messageUnstampedHandler,
	event.ChannelCreated:                  channelCreatedHandler,
	event.ChannelUpdated:                  channelUpdatedHandler,
	event.ChannelDeleted:                  channelDeletedHandler,
	event.ChannelStared:                   channelStaredHandler,
	event.ChannelUnstared:                 channelUnstaredHandler,
	event.ChannelRead:                     channelReadHandler,
	event.ChannelViewersChanged:           channelViewersChangedHandler,
	event.ChannelSubscribersChanged:       channelSubscribersChangedHandler,
	event.ThreadCreated:                   threadCreatedHandler,
	event.ThreadUpdated:                   threadUpdatedHandler,
	event.ThreadSubscribersChanged:        threadSubscribersChangedHandler,
	event.ThreadDefaultSubscribersChanged: threadDefaultSubscribersChangedHandler,
	event.UserCreated:                     userCreatedHandler,
	event.UserUpdated:                     userUpdatedHandler,
	event.UserIconUpdated:                 userIconUpdatedHandler,
	event.UserViewStateChanged:            userViewStateChangedHandler,
	event.UserTagAdded:                    userTagUpdatedHandler,
	event.UserTagRemoved:                  userTagUpdatedHandler,
	event.UserTagUpdated:                  userTagUpdatedHandler,
	event.UserGroupCreated:                userGroupCreatedHandler,
	event.UserGroupUpdated:                userGroupUpdatedHandler,
	event.UserGroupDeleted:                userGroupDeletedHandler,
	event.UserGroupMemberAdded:            userGroupUpdatedHandler,
	event.UserGroupMemberUpdated:          userGroupUpdatedHandler,
	event.UserGroupMemberRemoved:          userGroupUpdatedHandler,
	event.UserGroupAdminAdded:             userGroupUpdatedHandler,
	event.UserGroupAdminRemoved:           userGroupUpdatedHandler,
	event.StampCreated:                    stampCreatedHandler,
	event.StampUpdated:                    stampUpdatedHandler,
	event.StampDeleted:                    stampDeletedHandler,
	event.StampPaletteCreated:             stampPaletteCreatedHandler,
	event.StampPaletteUpdated:             stampPaletteUpdatedHandler,
	event.StampPaletteDeleted:             stampPaletteDeletedHandler,
	event.UserWebRTCv3StateChanged:        userWebRTCv3StateChangedHandler,
	event.ClipFolderCreated:               clipFolderCreatedHandler,
	event.ClipFolderUpdated:               clipFolderUpdatedHandler,
	event.ClipFolderDeleted:               clipFolderDeletedHandler,
	event.ClipFolderMessageDeleted:        clipFolderMessageDeletedHandler,
	event.ClipFolderMessageAdded:          clipFolderMessageAddedHandler,
	event.QallRoomStateChanged:            qallRoomStateChangedHandler,
	event.QallSoundboardItemCreated:       qallSoundboardItemCreatedHandler,
	event.QallSoundboardItemDeleted:       qallSoundboardItemDeletedHandler,
}

func (ns *Service) startConcurrentNotifications() {
	topics := make([]string, 0, len(handlerMap))
	for k := range handlerMap {
		topics = append(topics, k)
	}

	sub := ns.hub.Subscribe(notificationBufferSize, topics...)
	go func() {
		for msg := range sub.Receiver {
			h, ok := handlerMap[msg.Topic()]
			if ok {
				go h(ns, msg)
			}
		}
	}()
}

func messageCreatedHandler(ns *Service, ev hub.Message) {
	p := event.MustPayload[event.MessageCreatedPayload](ev.Fields)
	m := p.Message
	parsed := p.ParseResult
	logger := ns.logger.With(zap.Stringer("messageId", m.ID))

	chID := m.ChannelID
	channel, err := ns.cm.GetChannel(context.Background(), chID)
	if err != nil {
		logger.Error("failed to GetChannel", zap.Error(err), zap.Stringer("channelId", chID))
		return
	}

	isDM := channel.IsDMChannel()
	isThread := channel.IsThread()

	forceNotify := channel.IsForced

	// 投稿ユーザー情報を取得
	mUser, err := ns.repo.GetUser(context.Background(), m.UserID, false)
	if err != nil {
		logger.Error("failed to GetUser", zap.Error(err), zap.Stringer("userId", m.UserID)) // 失敗
		return
	}

	fcmPayload := &fcm.Payload{
		Type: "new_message",
		Icon: fmt.Sprintf("%s/api/v3/public/icon/%s", ns.origin, strings.ReplaceAll(mUser.GetName(), "#", "%23")),
		Tag:  "c:" + m.ChannelID.String(),
	}
	wsEventType := "MESSAGE_CREATED"
	wsPayloadNotCited := map[string]interface{}{
		"id":        m.ID,
		"is_citing": false,
	}
	wsPayloadCited := map[string]interface{}{
		"id":        m.ID,
		"is_citing": true,
	}

	viewers := set.UUID{}       // バックグラウンドを含む対象チャンネル閲覧中のユーザー
	notifiedUsers := set.UUID{} // チャンネル通知購読ユーザー
	markedUsers := set.UUID{}   // チャンネル未読管理ユーザー
	noticeable := set.UUID{}    // noticeableな未読追加対象のユーザー
	citedUsers := set.UUID{}    // メッセージで引用されたメッセージを投稿したユーザー
	dmMembers := set.UUID{}     // isDMの場合 DMのメンバー

	// メッセージボディ作成
	if isDM {
		// DM
		fcmPayload.Title = "@" + mUser.GetResponseDisplayName()
		fcmPayload.Path = "/users/" + mUser.GetName()
		fcmPayload.SetBodyWithEllipsis(parsed.NotificationText())

	} else if isThread {
		// スレッドチャンネル
		parentPath := ns.cm.GetChannelPathFromID(context.Background(), channel.ParentID)
		fcmPayload.Title = "#" + parentPath + "/" + channel.Name
		fcmPayload.Path = "/channels/" + parentPath + "/" + chID.String()
		fcmPayload.SetBodyWithEllipsis(mUser.GetResponseDisplayName() + ": " + parsed.NotificationText())

	} else {
		// 公開チャンネル
		path := ns.cm.GetChannelPathFromID(context.Background(), chID)
		fcmPayload.Title = "#" + path
		fcmPayload.Path = "/channels/" + path
		fcmPayload.SetBodyWithEllipsis(mUser.GetResponseDisplayName() + ": " + parsed.NotificationText())

	}

	if len(parsed.Attachments) > 0 {
		if f, _ := ns.fm.Get(context.Background(), parsed.Attachments[0]); f != nil {
			if ok, _ := f.GetThumbnail(model.ThumbnailTypeImage); ok {
				fcmPayload.Image = optional.From(fmt.Sprintf("%s/api/v3/files/%s/thumbnail", ns.origin, f.GetID()))
			}
		}
	}

	// 対象者計算
	q := repository.UsersQuery{}.Active().NotBot()
	switch {
	case forceNotify: // 強制通知チャンネル
		users, err := ns.repo.GetUserIDs(context.Background(), q)
		if err != nil {
			logger.Error("failed to GetUsers", zap.Error(err)) // 失敗
			return
		}
		notifiedUsers.Add(users...)
		markedUsers.Add(users...)
		noticeable.Add(users...)

	case isDM: // DM
		users, err := ns.repo.GetUserIDs(context.Background(), q.CMemberOf(chID))
		if err != nil {
			logger.Error("failed to GetPrivateChannelMemberIDs", zap.Error(err), zap.Stringer("channelId", m.ChannelID)) // 失敗
			return
		}
		notifiedUsers.Add(users...)
		markedUsers.Add(users...)
		dmMembers.Add(users...)

	default: // 通常チャンネル,スレッドチャンネルメッセージ
		// チャンネル通知購読者取得
		notifyQuery := q.SubscriberAtNotifyLevelOf(chID)
		markQuery := q.SubscriberAtMarkLevelOf(chID)
		if isThread {
			notifyQuery = q.ThreadSubscriberAtNotifyLevelOf(chID)
			markQuery = q.ThreadSubscriberAtMarkLevelOf(chID)
		}
		notify, err := ns.repo.GetUserIDs(context.Background(), notifyQuery)
		if err != nil {
			logger.Error("failed to GetUserIDs", zap.Error(err), zap.Stringer("channelId", m.ChannelID)) // 失敗
			return
		}
		notifiedUsers.Add(notify...)

		// チャンネル未読管理購読者取得
		mark, err := ns.repo.GetUserIDs(context.Background(), markQuery)
		if err != nil {
			logger.Error("failed to GetUserIDs", zap.Error(err), zap.Stringer("channelId", m.ChannelID)) // 失敗
			return
		}
		markedUsers.Add(mark...)

		// ユーザーグループ・メンションユーザー取得
		for _, uid := range parsed.Mentions {
			user, err := ns.repo.GetUser(context.Background(), uid, false)
			if err != nil {
				logger.Error("failed to GetUser", zap.Error(err), zap.Stringer("userId", uid)) // 失敗
				continue
			}
			// 凍結ユーザー / Botの除外
			if !user.IsActive() || user.IsBot() {
				continue
			}

			notifiedUsers.Add(uid)
			markedUsers.Add(uid)
			noticeable.Add(uid)
		}
		for _, gid := range parsed.GroupMentions {
			gs, err := ns.repo.GetUserIDs(context.Background(), q.GMemberOf(gid))
			if err != nil {
				logger.Error("failed to GetUserGroupMemberIDs", zap.Error(err), zap.Stringer("groupId", gid)) // 失敗
				return
			}
			notifiedUsers.Add(gs...)
			markedUsers.Add(gs...)
			noticeable.Add(gs...)
		}
		// スレッドの最初の投稿は、親メッセージへの引用と同じ通知対象にする。
		citationIDs := parsed.Citation
		if p.Thread != nil && p.IsFirstThreadMessage && !slices.Contains(citationIDs, p.Thread.MessageID) {
			citationIDs = append(slices.Clone(citationIDs), p.Thread.MessageID)
		}
		// メッセージを引用されたユーザーへの通知
		for _, mid := range citationIDs {
			m, err := ns.repo.GetMessageByID(context.Background(), mid)
			if err != nil {
				logger.Error("failed to GetMessageByID", zap.Error(err), zap.Stringer("citedMessageId", mid)) // 失敗
				continue
			}
			uid := m.UserID

			user, err := ns.repo.GetUser(context.Background(), uid, false)
			if err != nil {
				logger.Error("failed to GetUser", zap.Error(err), zap.Stringer("userId", uid)) // 失敗
				continue
			}
			// 凍結ユーザー / Botの除外
			if !user.IsActive() || user.IsBot() {
				continue
			}

			us, err := ns.repo.GetNotifyCitation(context.Background(), uid)
			if err != nil {
				logger.Error("failed to GetNotifyCitation", zap.Error(err), zap.Stringer("userId", uid)) // 失敗
				continue
			}

			markedUsers.Add(uid)
			noticeable.Add(uid)
			citedUsers.Add(uid)
			// 引用通知が有効の場合
			if us {
				notifiedUsers.Add(uid)
			}
		}
	}

	// チャンネル閲覧者取得
	for uid, swt := range ns.vm.GetChannelViewers(m.ChannelID) {
		viewers.Add(uid)
		if swt.State >= viewer.StateMonitoring {
			markedUsers.Remove(uid)   // 閲覧中ユーザーは未読管理から外す
			notifiedUsers.Remove(uid) // 閲覧中ユーザーは通知から外す
		}
	}

	// 未読追加
	markedUsers.Remove(m.UserID)

	userNoticeableMap := map[uuid.UUID]bool{}
	for uid := range markedUsers {
		userNoticeableMap[uid] = noticeable.Contains(uid)
	}
	if err := ns.mm.SetMessageUnreads(context.Background(), userNoticeableMap, m.ID); err != nil {
		logger.Error("failed to SetMessageUnreads", zap.Error(err), zap.Stringer("message_id", m.ID)) // 失敗
	}

	// WS送信
	var targetFuncNotCited ws.TargetFunc
	var targetFuncCited ws.TargetFunc
	if isDM {
		targetFuncNotCited = ws.TargetUserSets(dmMembers)
		targetFuncCited = ws.TargetNone()
	} else {
		targetFuncNotCited = ws.And(
			ws.Or(
				ws.TargetUserSets(markedUsers, viewers),
				messageChannelViewers(channel),
				ws.TargetTimelineStreamingEnabled(),
			),
			ws.Not(ws.TargetUserSets(citedUsers)),
		)
		targetFuncCited = ws.TargetUserSets(citedUsers)
	}
	go ns.messageWriter.WriteMessage(wsEventType, wsPayloadNotCited, targetFuncNotCited)
	go ns.messageWriter.WriteMessage(wsEventType, wsPayloadCited, targetFuncCited)

	// FCM送信
	targets := notifiedUsers.Clone()
	targets.Remove(m.UserID)
	ns.fcm.Send(targets, fcmPayload, true)
}

// messageChannelViewers 投稿チャンネルと、スレッドの場合はその親チャンネルの閲覧者を対象にします。
func messageChannelViewers(ch *model.Channel) ws.TargetFunc {
	if ch.IsThread() {
		return ws.TargetChannelViewers(ch.ID, ch.ParentID)
	}
	return ws.TargetChannelViewers(ch.ID)
}

func messageUpdatedHandler(ns *Service, ev hub.Message) {
	p := event.MustPayload[event.MessageUpdatedPayload](ev.Fields)
	cid := p.Message.ChannelID
	wsEventType := "MESSAGE_UPDATED"
	wsPayload := map[string]interface{}{
		"id": p.MessageID,
	}

	ch, err := ns.cm.GetChannel(context.Background(), cid)

	if err != nil {
		ns.logger.Error("failed to GetChannel", zap.Error(err), zap.Stringer("channel_id", cid)) // 失敗
		return
	}

	var targetFunc ws.TargetFunc
	if ch.IsPublic() || ch.IsThread() {
		// 公開チャンネル または Thread
		targetFunc = ws.Or(
			messageChannelViewers(ch),
			ws.TargetTimelineStreamingEnabled(),
		)
	} else {
		// DM
		targetFunc = ws.TargetChannelViewers(cid)
	}

	go ns.messageWriter.WriteMessage(wsEventType, wsPayload, targetFunc)
}

func messageDeletedHandler(ns *Service, ev hub.Message) {
	p := event.MustPayload[event.MessageDeletedPayload](ev.Fields)
	cid := p.Message.ChannelID
	wsEventType := "MESSAGE_DELETED"
	wsPayload := map[string]interface{}{
		"id": p.MessageID,
	}

	ch, err := ns.cm.GetChannel(context.Background(), cid)

	if err != nil {
		ns.logger.Error("failed to GetChannel", zap.Error(err), zap.Stringer("channel_id", cid)) // 失敗
		return
	}

	var targetFunc ws.TargetFunc
	if ch.IsPublic() || ch.IsThread() {
		// 公開チャンネル または Thread
		targetFunc = ws.Or(
			messageChannelViewers(ch),
			ws.TargetTimelineStreamingEnabled(),
		)
	} else {
		// DM
		targetFunc = ws.TargetChannelViewers(cid)
	}

	go ns.messageWriter.WriteMessage(wsEventType, wsPayload, targetFunc)
}

func messagePinnedHandler(ns *Service, ev hub.Message) {
	p := event.MustPayload[event.MessagePinnedPayload](ev.Fields)
	channelViewerMulticast(ns, p.ChannelID,
		"MESSAGE_PINNED",
		map[string]interface{}{
			"message_id": p.MessageID,
			"channel_id": p.ChannelID,
		},
	)
}

func messageUnpinnedHandler(ns *Service, ev hub.Message) {
	p := event.MustPayload[event.MessageUnpinnedPayload](ev.Fields)
	channelViewerMulticast(ns, p.ChannelID,
		"MESSAGE_UNPINNED",
		map[string]interface{}{
			"message_id": p.MessageID,
			"channel_id": p.ChannelID,
		},
	)
}

func messageStampedHandler(ns *Service, ev hub.Message) {
	p := event.MustPayload[event.MessageStampedPayload](ev.Fields)
	messageViewerMulticast(ns, p.MessageID,
		"MESSAGE_STAMPED",
		map[string]interface{}{
			"message_id": p.MessageID,
			"user_id":    p.UserID,
			"stamp_id":   p.StampID,
			"count":      p.Count,
			"created_at": p.CreatedAt,
		},
	)
}

func messageUnstampedHandler(ns *Service, ev hub.Message) {
	p := event.MustPayload[event.MessageUnstampedPayload](ev.Fields)
	messageViewerMulticast(ns, p.MessageID,
		"MESSAGE_UNSTAMPED",
		map[string]interface{}{
			"message_id": p.MessageID,
			"user_id":    p.UserID,
			"stamp_id":   p.StampID,
		},
	)
}

func channelCreatedHandler(ns *Service, ev hub.Message) {
	p := event.MustPayload[event.ChannelCreatedPayload](ev.Fields)
	channelHandler(ns, p.ChannelID, p.Private, "CHANNEL_CREATED")
}

func channelUpdatedHandler(ns *Service, ev hub.Message) {
	p := event.MustPayload[event.ChannelUpdatedPayload](ev.Fields)
	channelHandler(ns, p.ChannelID, p.Private, "CHANNEL_UPDATED")
}

func channelDeletedHandler(ns *Service, ev hub.Message) {
	p := event.MustPayload[event.ChannelDeletedPayload](ev.Fields)
	channelHandler(ns, p.ChannelID, p.Private, "CHANNEL_DELETED")
}

func channelStaredHandler(ns *Service, ev hub.Message) {
	p := event.MustPayload[event.ChannelStaredPayload](ev.Fields)
	userMulticast(ns, p.UserID,
		"CHANNEL_STARED",
		map[string]interface{}{
			"id": p.ChannelID,
		},
	)
}

func channelUnstaredHandler(ns *Service, ev hub.Message) {
	p := event.MustPayload[event.ChannelUnstaredPayload](ev.Fields)
	userMulticast(ns, p.UserID,
		"CHANNEL_UNSTARED",
		map[string]interface{}{
			"id": p.ChannelID,
		},
	)
}

func channelReadHandler(ns *Service, ev hub.Message) {
	p := event.MustPayload[event.ChannelReadPayload](ev.Fields)
	body := map[string]interface{}{"id": p.ChannelID}

	if p.Until.Valid {
		body["until"] = p.Until.V
	}

	userMulticast(ns, p.UserID, "MESSAGE_READ", body)
}

func channelViewersChangedHandler(ns *Service, ev hub.Message) {
	cid := ev.Fields["channel_id"].(uuid.UUID)
	channelViewerMulticast(ns, cid,
		"CHANNEL_VIEWERS_CHANGED",
		map[string]interface{}{
			"id":      cid,
			"viewers": viewer.ConvertToArray(ev.Fields["viewers"].(map[uuid.UUID]viewer.StateWithTime)),
		},
	)
}

func channelSubscribersChangedHandler(ns *Service, ev hub.Message) {
	p := event.MustPayload[event.ChannelSubscribersChangedPayload](ev.Fields)
	ns.messageWriter.WriteMessage(
		"CHANNEL_SUBSCRIBERS_CHANGED",
		map[string]interface{}{"id": p.ChannelID},
		subscriptionChangeTarget(ns, p.ChannelID, p.SubscriberIDs, true),
	)
}

func threadSubscribersChangedHandler(ns *Service, ev hub.Message) {
	p := event.MustPayload[event.ThreadSubscribersChangedPayload](ev.Fields)
	ns.messageWriter.WriteMessage(
		"THREAD_SUBSCRIBERS_CHANGED",
		map[string]interface{}{"id": p.ChannelID},
		subscriptionChangeTarget(ns, p.ChannelID, p.SubscriberIDs, false),
	)
}

func threadDefaultSubscribersChangedHandler(ns *Service, ev hub.Message) {
	p := event.MustPayload[event.ThreadDefaultSubscribersChangedPayload](ev.Fields)
	ns.messageWriter.WriteMessage(
		"THREAD_DEFAULT_SUBSCRIBERS_CHANGED",
		map[string]interface{}{"id": p.ChannelID},
		subscriptionChangeTarget(ns, p.ChannelID, p.SubscriberIDs, true),
	)
}

func subscriptionChangeTarget(ns *Service, channelID uuid.UUID, userIDs []uuid.UUID, includeThreads bool) ws.TargetFunc {
	channelIDs := set.UUID{channelID: struct{}{}}
	changedUsers := set.UUIDSetFromArray(userIDs)

	if includeThreads {
		ids, err := ns.repo.GetThreadIDs(context.Background(), channelID)
		if err != nil {
			ns.logger.Error("failed to GetThreadIDs", zap.Error(err), zap.Stringer("channel_id", channelID))
		} else {
			channelIDs.Add(ids...)
		}
	}

	return func(s ws.Session) bool {
		viewedChannel, _ := s.ViewState()
		return channelIDs.Contains(viewedChannel) || changedUsers.Contains(s.UserID())
	}
}

func threadCreatedHandler(ns *Service, ev hub.Message) {
	p := event.MustPayload[event.ThreadCreatedPayload](ev.Fields)
	broadcastThread(ns, "THREAD_CREATED", p.Thread)
}

func threadUpdatedHandler(ns *Service, ev hub.Message) {
	p := event.MustPayload[event.ThreadUpdatedPayload](ev.Fields)
	broadcastThread(ns, "THREAD_UPDATED", p.Thread)
}

func broadcastThread(ns *Service, eventType string, thread *model.Thread) {
	broadcast(ns, eventType, map[string]uuid.UUID{
		"id":              thread.ChannelID,
		"parentChannelId": thread.Channel.ParentID,
		"parentMessageId": thread.MessageID,
	})
}

func userCreatedHandler(ns *Service, ev hub.Message) {
	broadcast(ns,
		"USER_JOINED",
		map[string]interface{}{
			"id": event.MustPayload[event.UserCreatedPayload](ev.Fields).UserID,
		},
	)
}

func userUpdatedHandler(ns *Service, ev hub.Message) {
	broadcast(ns,
		"USER_UPDATED",
		map[string]interface{}{
			"id": event.MustPayload[event.UserUpdatedPayload](ev.Fields).UserID,
		},
	)
}

func userIconUpdatedHandler(ns *Service, ev hub.Message) {
	broadcast(ns,
		"USER_ICON_UPDATED",
		map[string]interface{}{
			"id": event.MustPayload[event.UserIconUpdatedPayload](ev.Fields).UserID,
		},
	)
}

func userViewStateChangedHandler(ns *Service, ev hub.Message) {
	type ViewState struct {
		Key       string    `json:"key"`
		ChannelID uuid.UUID `json:"channelId"`
		State     string    `json:"state"`
	}
	viewStates := make([]ViewState, 0)
	for connKey, state := range ev.Fields["view_states"].(map[string]viewer.StateWithChannel) {
		viewStates = append(viewStates, ViewState{
			Key:       connKey,
			ChannelID: state.ChannelID,
			State:     state.State.String(),
		})
	}

	uid := ev.Fields["user_id"].(uuid.UUID)
	userMulticast(ns, uid,
		"USER_VIEWSTATE_CHANGED",
		map[string]interface{}{
			"view_states": viewStates,
		},
	)
}

func userTagUpdatedHandler(ns *Service, ev hub.Message) {
	var userID, tagID uuid.UUID
	switch ev.Name {
	case event.UserTagAdded:
		p := event.MustPayload[event.UserTagAddedPayload](ev.Fields)
		userID, tagID = p.UserID, p.TagID
	case event.UserTagUpdated:
		p := event.MustPayload[event.UserTagUpdatedPayload](ev.Fields)
		userID, tagID = p.UserID, p.TagID
	case event.UserTagRemoved:
		p := event.MustPayload[event.UserTagRemovedPayload](ev.Fields)
		userID, tagID = p.UserID, p.TagID
	default:
		panic("unexpected topic: " + ev.Name)
	}
	broadcast(ns,
		"USER_TAGS_UPDATED",
		map[string]interface{}{
			"id":     userID,
			"tag_id": tagID,
		},
	)
}

func userGroupCreatedHandler(ns *Service, ev hub.Message) {
	broadcast(ns,
		"USER_GROUP_CREATED",
		map[string]interface{}{
			"id": event.MustPayload[event.UserGroupCreatedPayload](ev.Fields).GroupID,
		},
	)
}

func userGroupUpdatedHandler(ns *Service, ev hub.Message) {
	var groupID uuid.UUID
	switch ev.Name {
	case event.UserGroupUpdated:
		groupID = event.MustPayload[event.UserGroupUpdatedPayload](ev.Fields).GroupID
	case event.UserGroupMemberAdded:
		groupID = event.MustPayload[event.UserGroupMemberAddedPayload](ev.Fields).GroupID
	case event.UserGroupMemberUpdated:
		groupID = event.MustPayload[event.UserGroupMemberUpdatedPayload](ev.Fields).GroupID
	case event.UserGroupMemberRemoved:
		groupID = event.MustPayload[event.UserGroupMemberRemovedPayload](ev.Fields).GroupID
	case event.UserGroupAdminAdded:
		groupID = event.MustPayload[event.UserGroupAdminAddedPayload](ev.Fields).GroupID
	case event.UserGroupAdminRemoved:
		groupID = event.MustPayload[event.UserGroupAdminRemovedPayload](ev.Fields).GroupID
	default:
		panic("unexpected topic: " + ev.Name)
	}
	broadcast(ns,
		"USER_GROUP_UPDATED",
		map[string]interface{}{
			"id": groupID,
		},
	)
}

func userGroupDeletedHandler(ns *Service, ev hub.Message) {
	broadcast(ns,
		"USER_GROUP_DELETED",
		map[string]interface{}{
			"id": event.MustPayload[event.UserGroupDeletedPayload](ev.Fields).GroupID,
		},
	)
}

func stampCreatedHandler(ns *Service, ev hub.Message) {
	broadcast(ns,
		"STAMP_CREATED",
		map[string]interface{}{
			"id": event.MustPayload[event.StampCreatedPayload](ev.Fields).StampID,
		},
	)
}

func stampUpdatedHandler(ns *Service, ev hub.Message) {
	broadcast(ns,
		"STAMP_UPDATED",
		map[string]interface{}{
			"id": event.MustPayload[event.StampUpdatedPayload](ev.Fields).StampID,
		},
	)
}

func stampDeletedHandler(ns *Service, ev hub.Message) {
	broadcast(ns,
		"STAMP_DELETED",
		map[string]interface{}{
			"id": event.MustPayload[event.StampDeletedPayload](ev.Fields).StampID,
		},
	)
}

func stampPaletteCreatedHandler(ns *Service, ev hub.Message) {
	p := event.MustPayload[event.StampPaletteCreatedPayload](ev.Fields)
	userMulticast(ns, p.UserID,
		"STAMP_PALETTE_CREATED",
		map[string]interface{}{
			"id": p.StampPaletteID,
		},
	)
}

func stampPaletteUpdatedHandler(ns *Service, ev hub.Message) {
	p := event.MustPayload[event.StampPaletteUpdatedPayload](ev.Fields)
	userMulticast(ns, p.UserID,
		"STAMP_PALETTE_UPDATED",
		map[string]interface{}{
			"id": p.StampPaletteID,
		},
	)
}

func stampPaletteDeletedHandler(ns *Service, ev hub.Message) {
	p := event.MustPayload[event.StampPaletteDeletedPayload](ev.Fields)
	userMulticast(ns, p.UserID,
		"STAMP_PALETTE_DELETED",
		map[string]interface{}{
			"id": p.StampPaletteID,
		},
	)
}

func userWebRTCv3StateChangedHandler(ns *Service, ev hub.Message) {
	type StateSession struct {
		State     string `json:"state"`
		SessionID string `json:"sessionId"`
	}
	sessions := make([]StateSession, 0)
	for session, state := range ev.Fields["sessions"].(map[string]string) {
		sessions = append(sessions, StateSession{State: state, SessionID: session})
	}

	broadcast(ns,
		"USER_WEBRTC_STATE_CHANGED",
		map[string]interface{}{
			"user_id":    ev.Fields["user_id"].(uuid.UUID),
			"channel_id": ev.Fields["channel_id"].(uuid.UUID),
			"sessions":   sessions,
		},
	)
}

func qallRoomStateChangedHandler(ns *Service, ev hub.Message) {
	broadcast(ns,
		"QALL_ROOM_STATE_CHANGED",
		map[string]interface{}{
			"roomStates": ev.Fields["roomStates"].([]qall.RoomWithParticipants),
		},
	)
}

func qallSoundboardItemCreatedHandler(ns *Service, ev hub.Message) {
	p := event.MustPayload[event.QallSoundboardItemCreatedPayload](ev.Fields)
	broadcast(ns,
		"QALL_SOUNDBOARD_ITEM_CREATED",
		map[string]interface{}{
			"sound_id":   p.SoundID,
			"name":       p.Name,
			"creator_id": p.CreatorID,
		},
	)
}

func qallSoundboardItemDeletedHandler(ns *Service, ev hub.Message) {
	p := event.MustPayload[event.QallSoundboardItemDeletedPayload](ev.Fields)
	broadcast(ns,
		"QALL_SOUNDBOARD_ITEM_DELETED",
		map[string]interface{}{
			"sound_id": p.SoundID,
		},
	)
}

func clipFolderCreatedHandler(ns *Service, ev hub.Message) {
	p := event.MustPayload[event.ClipFolderCreatedPayload](ev.Fields)
	userMulticast(ns, p.UserID,
		"CLIP_FOLDER_CREATED",
		map[string]interface{}{
			"id": p.ClipFolderID,
		},
	)
}

func clipFolderUpdatedHandler(ns *Service, ev hub.Message) {
	p := event.MustPayload[event.ClipFolderUpdatedPayload](ev.Fields)
	userMulticast(ns, p.UserID,
		"CLIP_FOLDER_UPDATED",
		map[string]interface{}{
			"id": p.ClipFolderID,
		},
	)
}

func clipFolderDeletedHandler(ns *Service, ev hub.Message) {
	p := event.MustPayload[event.ClipFolderDeletedPayload](ev.Fields)
	userMulticast(ns, p.UserID,
		"CLIP_FOLDER_DELETED",
		map[string]interface{}{
			"id": p.ClipFolderID,
		},
	)
}

func clipFolderMessageDeletedHandler(ns *Service, ev hub.Message) {
	p := event.MustPayload[event.ClipFolderMessageDeletedPayload](ev.Fields)
	userMulticast(ns, p.UserID,
		"CLIP_FOLDER_MESSAGE_DELETED",
		map[string]interface{}{
			"folder_id":  p.ClipFolderID,
			"message_id": p.ClipFolderMessageID,
		},
	)
}

func clipFolderMessageAddedHandler(ns *Service, ev hub.Message) {
	p := event.MustPayload[event.ClipFolderMessageAddedPayload](ev.Fields)
	userMulticast(ns, p.UserID,
		"CLIP_FOLDER_MESSAGE_ADDED",
		map[string]interface{}{
			"folder_id":  p.ClipFolderID,
			"message_id": p.ClipFolderMessageID,
		},
	)
}

func channelHandler(ns *Service, cid uuid.UUID, private bool, eventType string) {
	if private {
		members, err := ns.cm.GetDMChannelMembers(context.Background(), cid)
		if err != nil {
			ns.logger.Error("failed to GetDMChannelMembers", zap.Error(err), zap.Stringer("channelId", cid))
			return
		}

		switch len(members) {
		case 1:
			go ns.messageWriter.WriteMessage(eventType, map[string]interface{}{
				"id":         cid,
				"dm_user_id": members[0],
			}, ws.TargetUsers(members[0]))
		case 2:
			go ns.messageWriter.WriteMessage(eventType, map[string]interface{}{
				"id":         cid,
				"dm_user_id": members[0],
			}, ws.TargetUsers(members[1]))
			go ns.messageWriter.WriteMessage(eventType, map[string]interface{}{
				"id":         cid,
				"dm_user_id": members[1],
			}, ws.TargetUsers(members[0]))
		default:
			ns.logger.Error("private channel event not defined", zap.Stringer("cid", cid))
		}
	} else {
		go ns.messageWriter.WriteMessage(eventType, map[string]interface{}{
			"id": cid,
		}, ws.TargetAll())
	}
}

func channelViewerMulticast(ns *Service, cid uuid.UUID, wsEventType string, wsPayload interface{}) {
	go ns.messageWriter.WriteMessage(wsEventType, wsPayload, ws.TargetChannelViewers(cid))
}

func messageViewerMulticast(ns *Service, mid uuid.UUID, wsEventType string, wsPayload interface{}) {
	m, err := ns.mm.Get(context.Background(), mid)
	if err != nil {
		ns.logger.Error("failed to GetMessageByID", zap.Error(err), zap.Stringer("messageId", mid)) // 失敗
		return
	}
	channelViewerMulticast(ns, m.ChannelID, wsEventType, wsPayload)
}

func broadcast(ns *Service, wsEventType string, wsPayload interface{}) {
	go ns.messageWriter.WriteMessage(wsEventType, wsPayload, ws.TargetAll())
}

func userMulticast(ns *Service, userID uuid.UUID, wsEventType string, wsPayload interface{}) {
	go ns.messageWriter.WriteMessage(wsEventType, wsPayload, ws.TargetUsers(userID))
}
