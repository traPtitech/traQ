//go:build wireinject

package cmd

import (
	"github.com/google/wire"
	"github.com/leandro-lugaresi/hub"
	"go.uber.org/zap"
	"gorm.io/gorm"

	"github.com/traPtitech/traQ/repository"
	gormrepo "github.com/traPtitech/traQ/repository/gorm"
	"github.com/traPtitech/traQ/router"
	"github.com/traPtitech/traQ/service"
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
	rbac2 "github.com/traPtitech/traQ/service/rbac"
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
	"github.com/traPtitech/traQ/utils/storage"
)

func newServer(hub *hub.Hub, db *gorm.DB, repo repository.Repository, fs storage.FileStorage, logger *zap.Logger, c *Config) (*Server, error) {
	wire.Build(
		gormrepo.NewTransactionManager,
		userservice.NewService,
		webhook.NewService,
		bot.NewManager,
		bot.NewService,
		channel.InitChannelManager,
		fcm.NewDeviceManager,
		file.InitFileManager,
		message.NewCache,
		wire.Bind(new(channel.MessageCache), new(*message.Cache)),
		message.NewMessageManager,
		message.NewReplaceMapper,
		mutil.NewReplacer,
		stamppalette.NewService,
		wire.Bind(new(repository.StampPaletteRepository), new(repository.Repository)),
		stamp.NewService,
		wire.Bind(new(repository.StampRepository), new(repository.Repository)),
		clip.NewService,
		wire.Bind(new(repository.ClipRepository), new(repository.Repository)),
		star.NewService,
		wire.Bind(new(repository.StarRepository), new(repository.Repository)),
		usergroup.NewService,
		tag.NewService,
		wire.Bind(new(repository.UserGroupRepository), new(repository.Repository)),
		wire.Bind(new(repository.TagRepository), new(repository.Repository)),
		counter.NewOnlineCounter,
		counter.NewUnreadMessageCounter,
		counter.NewMessageCounter,
		counter.NewUserCounter,
		counter.NewChannelCounter,
		counter.NewThreadCounter,
		exevent.NewStampThrottler,
		imaging.NewProcessor,
		notification.NewService,
		provideOGPConfig,
		ogp.NewServiceImpl,
		rbac2.New,
		viewer.NewManager,
		webrtcv3.NewManager,
		ws.NewStreamer,
		botWS.NewStreamer,
		gormrepo.NewSessionRepository,
		wire.Bind(new(session.Repository), new(*gormrepo.SessionRepository)),
		session.NewService,
		router.Setup,
		newFCMClientIfAvailable,
		initSearchServiceIfAvailable,
		provideServerOriginString,
		provideFirebaseCredentialsFilePathString,
		provideImageProcessorConfig,
		provideOIDCService,
		provideOAuth2Config,
		oauth2.NewService,
		provideRouterConfig,
		provideESEngineConfig,
		provideQallRoomStateManager,
		provideQallSoundboard,
		wire.Struct(new(service.Services), "*"),
		wire.Struct(new(Server), "L", "SS", "Router", "Hub", "Repo"),
		wire.Bind(new(repository.DeviceRepository), new(repository.Repository)),
		wire.Bind(new(repository.WebhookRepository), new(repository.Repository)),
		wire.Bind(new(repository.FileRepository), new(repository.Repository)),
		wire.Bind(new(repository.OgpCacheRepository), new(repository.Repository)),
	)
	return nil, nil
}
