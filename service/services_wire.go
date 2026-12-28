//go:build wireinject

package service

import (
	"github.com/google/wire"
)

var ProviderSet = wire.NewSet(wire.FieldsOf(new(*Services),
	"Users",
	"BOT",
	"BotManager",
	"UserGroups",
	"Tags",
	"ChannelManager",
	"OnlineCounter",
	"UnreadMessageCounter",
	"MessageCounter",
	"UserCounter",
	"ChannelCounter",
	"ThreadCounter",
	"StampThrottler",
	"FCM",
	"FCMDevices",
	"FileManager",
	"Imaging",
	"MessageManager",
	"Replacer",
	"StampPaletteService",
	"StampService",
	"ClipService",
	"StarService",
	"Notification",
	"OAuth2",
	"OGP",
	"OIDC",
	"RBAC",
	"Search",
	"ViewerManager",
	"WebhookService",
	"WebRTCv3",
	"WS",
	"BotWS",
	"QallRoomStateManager",
	"QallSoundBoard",
))
