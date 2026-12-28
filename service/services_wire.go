//go:build wireinject

package service

import (
	"github.com/google/wire"
)

var ProviderSet = wire.NewSet(wire.FieldsOf(new(*Services),
	"Users",
	"BOT",
	"ChannelManager",
	"OnlineCounter",
	"UnreadMessageCounter",
	"MessageCounter",
	"UserCounter",
	"ChannelCounter",
	"ThreadCounter",
	"StampThrottler",
	"FCM",
	"FileManager",
	"Imaging",
	"MessageManager",
	"Replacer",
	"Notification",
	"OGP",
	"OIDC",
	"RBAC",
	"Search",
	"ViewerManager",
	"WebRTCv3",
	"WS",
	"BotWS",
	"QallRoomStateManager",
	"QallSoundBoard",
))
