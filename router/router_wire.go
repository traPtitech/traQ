//go:build wireinject

package router

import (
	"github.com/google/wire"
	"github.com/leandro-lugaresi/hub"
	"go.uber.org/zap"

	"github.com/traPtitech/traQ/router/oauth2"
	v1 "github.com/traPtitech/traQ/router/v1"
	v3 "github.com/traPtitech/traQ/router/v3"
	"github.com/traPtitech/traQ/service"
	"github.com/traPtitech/traQ/utils/message"
)

func newRouter(hub *hub.Hub, ss *service.Services, logger *zap.Logger, config *Config) *Router {
	wire.Build(
		service.ProviderSet,
		newEcho,
		message.NewNonceManager,
		v1.NewEmojiCache,
		provideOAuth2Config,
		provideV3Config,
		wire.Struct(new(v1.Handlers), "*"),
		wire.Struct(new(v3.Handlers), "*"),
		wire.Struct(new(oauth2.Handler), "*"),
		wire.Struct(new(Router), "*"),
	)
	return nil
}
