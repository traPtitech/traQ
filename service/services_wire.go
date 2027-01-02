//go:build wireinject

package service

import (
	"github.com/google/wire"
)

var ProviderSet = wire.NewSet(wire.FieldsOf(new(*Services),
	"Users",
	"Sessions",
	"BOT",
	"BotUsecase",
	"UserGroups",
	"Tags",
	"ChannelUsecase",
	"OnlineCounter",
	"UnreadMessageCounter",
	"MessageCounter",
	"UserCounter",
	"ChannelCounter",
	"ThreadCounter",
	"StampThrottler",
	"FCM",
	"FCMDevices",
	"FileUsecase",
	"Imaging",
	"MessageUsecase",
	"Replacer",
	"StampPaletteUsecase",
	"StampUsecase",
	"ClipUsecase",
	"StarUsecase",
	"Notification",
	"OAuth2",
	"OGP",
	"OIDC",
	"RBAC",
	"Search",
	"ViewerManager",
	"WebhookUsecase",
	"WebRTCv3",
	"WS",
	"BotWS",
	"QallRoomStateManager",
	"QallSoundBoard",
))
