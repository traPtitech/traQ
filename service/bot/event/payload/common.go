package payload

import (
	"time"

	"github.com/gofrs/uuid"

	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/utils/message"
)

// Base 全イベントに埋め込まれるペイロード
type Base struct {
	EventTime time.Time `json:"eventTime"`
}

func MakeBase(et time.Time) Base {
	return Base{
		EventTime: et,
	}
}

type Message struct {
	ID        uuid.UUID               `json:"id"`
	User      User                    `json:"user"`
	ChannelID uuid.UUID               `json:"channelId"`
	ThreadID  *uuid.UUID              `json:"threadId"` // このメッセージを起点とするスレッドのID
	Text      string                  `json:"text"`
	PlainText string                  `json:"plainText"`
	Embedded  []*message.EmbeddedInfo `json:"embedded"`
	CreatedAt time.Time               `json:"createdAt"`
	UpdatedAt time.Time               `json:"updatedAt"`
}

func MakeMessage(message *model.Message, user model.UserInfo, embedded []*message.EmbeddedInfo, plain string) Message {
	var threadID *uuid.UUID
	if message.Thread != nil {
		threadID = &message.Thread.ChannelID
	}
	return Message{
		ID:        message.ID,
		User:      MakeUser(user),
		ChannelID: message.ChannelID,
		ThreadID:  threadID,
		Text:      message.Text,
		PlainText: plain,
		Embedded:  embedded,
		CreatedAt: message.CreatedAt,
		UpdatedAt: message.UpdatedAt,
	}
}

type Channel struct {
	ID        uuid.UUID `json:"id"`
	Name      string    `json:"name"`
	Path      string    `json:"path"`
	ParentID  uuid.UUID `json:"parentId"`
	Creator   User      `json:"creator"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

func MakeChannel(ch *model.Channel, path string, user model.UserInfo) Channel {
	return Channel{
		ID:        ch.ID,
		Name:      ch.Name,
		Path:      "#" + path,
		ParentID:  ch.ParentID,
		Creator:   MakeUser(user),
		CreatedAt: ch.CreatedAt,
		UpdatedAt: ch.UpdatedAt,
	}
}

type Thread struct {
	ID              uuid.UUID `json:"id"`
	Name            string    `json:"name"`
	ParentChannelID uuid.UUID `json:"parentChannelId"`
	ParentMessageID uuid.UUID `json:"parentMessageId"`
	Creator         User      `json:"creator"`
	Archived        bool      `json:"archived"`
	CreatedAt       time.Time `json:"createdAt"`
	UpdatedAt       time.Time `json:"updatedAt"`
}

func MakeThread(th *model.Thread, creator model.UserInfo) Thread {
	ch := th.Channel
	return Thread{
		ID:              ch.ID,
		Name:            ch.Name,
		ParentChannelID: ch.ParentID,
		ParentMessageID: th.MessageID,
		Creator:         MakeUser(creator),
		Archived:        ch.IsArchived(),
		CreatedAt:       ch.CreatedAt,
		UpdatedAt:       ch.UpdatedAt,
	}
}

type User struct {
	ID          uuid.UUID `json:"id"`
	Name        string    `json:"name"`
	DisplayName string    `json:"displayName"`
	IconID      uuid.UUID `json:"iconId"`
	Bot         bool      `json:"bot"`
}

func MakeUser(user model.UserInfo) User {
	if user == nil {
		return User{}
	}

	payload := User{
		ID:          user.GetID(),
		Name:        user.GetName(),
		DisplayName: user.GetResponseDisplayName(),
		IconID:      user.GetIconFileID(),
		Bot:         user.IsBot(),
	}
	return payload
}

type GroupMember struct {
	GroupID uuid.UUID `json:"groupId"`
	UserID  uuid.UUID `json:"userId"`
}

func MakeGroupMember(groupID, userID uuid.UUID) GroupMember {
	return GroupMember{
		GroupID: groupID,
		UserID:  userID,
	}
}

type UserGroupAdmin GroupMember

func MakeUserGroupAdmin(groupID, userID uuid.UUID) UserGroupAdmin {
	return UserGroupAdmin{
		GroupID: groupID,
		UserID:  userID,
	}
}

type UserGroupMember struct {
	GroupMember
	Role string `json:"role"`
}

func MakeUserGroupMember(groupID, userID uuid.UUID, role string) UserGroupMember {
	return UserGroupMember{
		GroupMember: GroupMember{
			GroupID: groupID,
			UserID:  userID,
		},
		Role: role,
	}
}

type UserGroup struct {
	ID          uuid.UUID          `json:"id"`
	Name        string             `json:"name"`
	Description string             `json:"description"`
	Type        string             `json:"type"`
	Icon        uuid.UUID          `json:"icon"`
	Admins      []*UserGroupAdmin  `json:"admins"`
	Members     []*UserGroupMember `json:"members"`
	CreatedAt   time.Time          `json:"createdAt"`
	UpdatedAt   time.Time          `json:"updatedAt"`
}

func MakeUserGroup(group *model.UserGroup) UserGroup {
	admins := make([]*UserGroupAdmin, len(group.Admins))
	for i, admin := range group.Admins {
		a := MakeUserGroupAdmin(admin.GroupID, admin.UserID)
		admins[i] = &a
	}
	members := make([]*UserGroupMember, len(group.Members))
	for i, member := range group.Members {
		m := MakeUserGroupMember(member.GroupID, member.UserID, member.Role)
		members[i] = &m
	}
	return UserGroup{
		ID:          group.ID,
		Name:        group.Name,
		Description: group.Description,
		Type:        group.Type,
		Icon:        group.Icon,
		Admins:      admins,
		Members:     members,
		CreatedAt:   group.CreatedAt,
		UpdatedAt:   group.UpdatedAt,
	}
}
