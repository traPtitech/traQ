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
	"github.com/traPtitech/traQ/service/qall"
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
		gormrepo.NewTxManager,
		userservice.NewUsecase,
		webhook.NewUsecase,
		bot.NewUsecase,
		bot.NewService,
		channel.NewUsecase,
		fcm.NewDeviceUsecase,
		file.NewUsecase,
		wire.Bind(new(channel.Resolver), new(channel.Usecase)),
		message.NewUsecase,
		message.NewReplaceMapper,
		mutil.NewReplacer,
		stamppalette.NewUsecase,
		wire.Bind(new(repository.StampPaletteRepository), new(repository.Repository)),
		stamp.NewUsecase,
		wire.Bind(new(repository.StampRepository), new(repository.Repository)),
		clip.NewUsecase,
		wire.Bind(new(repository.ClipRepository), new(repository.Repository)),
		star.NewUsecase,
		wire.Bind(new(repository.StarRepository), new(repository.Repository)),
		usergroup.NewUsecase,
		tag.NewUsecase,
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
		ogp.NewUsecase,
		rbac2.New,
		viewer.NewManager,
		webrtcv3.NewManager,
		ws.NewStreamer,
		botWS.NewStreamer,
		wire.Bind(new(repository.SessionRepository), new(repository.Repository)),
		session.NewUsecase,
		router.Setup,
		newFCMClientIfAvailable,
		initSearchServiceIfAvailable,
		provideServerOriginString,
		provideFirebaseCredentialsFilePathString,
		provideImageProcessorConfig,
		provideOIDCService,
		provideOAuth2Config,
		oauth2.NewUsecase,
		provideRouterConfig,
		provideESEngineConfig,
		provideQallRoomStateManager,
		qall.NewSoundboardUsecase,
		wire.Bind(new(repository.SoundboardRepository), new(repository.Repository)),
		wire.Struct(new(service.Services), "*"),
		wire.Struct(new(Server), "L", "SS", "Router", "Hub", "Repo"),
		wire.Bind(new(repository.DeviceRepository), new(repository.Repository)),
		wire.Bind(new(repository.WebhookRepository), new(repository.Repository)),
		wire.Bind(new(repository.FileRepository), new(repository.Repository)),
		wire.Bind(new(repository.OgpCacheRepository), new(repository.Repository)),
	)
	return nil, nil
}
