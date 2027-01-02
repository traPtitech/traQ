package service

import (
	"github.com/traPtitech/traQ/service/bot"
	botWS "github.com/traPtitech/traQ/service/bot/ws"
	"github.com/traPtitech/traQ/service/channel"
	"github.com/traPtitech/traQ/service/clip"
	"github.com/traPtitech/traQ/service/counter"
	"github.com/traPtitech/traQ/service/exevent"
	"github.com/traPtitech/traQ/service/fcm"
	"github.com/traPtitech/traQ/service/file"
	"github.com/traPtitech/traQ/service/imaging"
	"github.com/traPtitech/traQ/service/message"
	"github.com/traPtitech/traQ/service/notification"
	"github.com/traPtitech/traQ/service/oauth2"
	"github.com/traPtitech/traQ/service/ogp"
	"github.com/traPtitech/traQ/service/oidc"
	"github.com/traPtitech/traQ/service/qall"
	"github.com/traPtitech/traQ/service/rbac"
	"github.com/traPtitech/traQ/service/search"
	"github.com/traPtitech/traQ/service/session"
	"github.com/traPtitech/traQ/service/stamp"
	"github.com/traPtitech/traQ/service/stamppalette"
	"github.com/traPtitech/traQ/service/star"
	"github.com/traPtitech/traQ/service/tag"
	userservice "github.com/traPtitech/traQ/service/user"
	"github.com/traPtitech/traQ/service/usergroup"
	"github.com/traPtitech/traQ/service/viewer"
	"github.com/traPtitech/traQ/service/webhook"
	"github.com/traPtitech/traQ/service/webrtcv3"
	"github.com/traPtitech/traQ/service/ws"
	mutil "github.com/traPtitech/traQ/utils/message"
)

type Services struct {
	Replacer             *mutil.Replacer
	Users                *userservice.Usecase
	Sessions             *session.Usecase
	StampPaletteUsecase  *stamppalette.Usecase
	StampUsecase         *stamp.Usecase
	ClipUsecase          *clip.Usecase
	StarUsecase          *star.Usecase
	UserGroups           *usergroup.Usecase
	Tags                 *tag.Usecase
	BOT                  bot.Service
	BotUsecase           *bot.Usecase
	ChannelUsecase       channel.Usecase
	OnlineCounter        *counter.OnlineCounter
	UnreadMessageCounter counter.UnreadMessageCounter
	MessageCounter       counter.MessageCounter
	UserCounter          counter.UserCounter
	ChannelCounter       counter.ChannelCounter
	ThreadCounter        counter.ThreadCounter
	StampThrottler       *exevent.StampThrottler
	FCM                  fcm.Client
	FCMDevices           *fcm.DeviceUsecase
	FileUsecase          file.Usecase
	Imaging              imaging.Processor
	MessageUsecase       message.Usecase
	Notification         *notification.Service
	OAuth2               *oauth2.Usecase
	OGP                  ogp.Usecase
	OIDC                 *oidc.Service
	RBAC                 rbac.RBAC
	Search               search.Engine
	ViewerManager        *viewer.Manager
	WebhookUsecase       *webhook.Usecase
	WebRTCv3             *webrtcv3.Manager
	WS                   *ws.Streamer
	BotWS                *botWS.Streamer
	QallRoomStateManager qall.RoomStateManager
	QallSoundBoard       qall.Soundboard
}
