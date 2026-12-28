package middlewares

import (
	"github.com/gofrs/uuid"
	"github.com/labstack/echo/v5"

	"github.com/traPtitech/traQ/router/consts"
	"github.com/traPtitech/traQ/router/extension/herror"
	"github.com/traPtitech/traQ/service/bot"
	"github.com/traPtitech/traQ/service/channel"
	"github.com/traPtitech/traQ/service/clip"
	"github.com/traPtitech/traQ/service/file"
	"github.com/traPtitech/traQ/service/message"
	"github.com/traPtitech/traQ/service/oauth2"
	"github.com/traPtitech/traQ/service/stamp"
	"github.com/traPtitech/traQ/service/stamppalette"
	userservice "github.com/traPtitech/traQ/service/user"
	"github.com/traPtitech/traQ/service/usergroup"
	"github.com/traPtitech/traQ/service/webhook"
)

// ParamRetriever リクエストパスパラメータで指定された各種エンティティをService から取得するミドルウェア
type ParamRetriever struct {
	cm channel.Manager
	mm message.Manager
	fm file.Manager
}

// NewParamRetriever ParamRetrieverを生成
func NewParamRetriever(cm channel.Manager, fm file.Manager, mm message.Manager) *ParamRetriever {
	return &ParamRetriever{cm: cm, fm: fm, mm: mm}
}

func (pr *ParamRetriever) byString(param string, key string, f func(c *echo.Context, v string) (interface{}, error)) echo.MiddlewareFunc {
	return func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c *echo.Context) error {
			r, err := f(c, c.Param(param))
			if err != nil {
				return pr.error(err)
			}

			c.Set(key, r)
			return next(c)
		}
	}
}

func (pr *ParamRetriever) byUUID(param string, key string, f func(c *echo.Context, v uuid.UUID) (interface{}, error)) echo.MiddlewareFunc {
	return pr.byString(param, key, func(c *echo.Context, v string) (interface{}, error) {
		u, err := uuid.FromString(v)
		if err != nil || u == uuid.Nil {
			return nil, herror.NotFound()
		}
		return f(c, u)
	})
}

func (pr *ParamRetriever) checkOnlyByUUID(param string, f func(c *echo.Context, v uuid.UUID) (bool, error)) echo.MiddlewareFunc {
	return func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c *echo.Context) error {
			v, err := uuid.FromString(c.Param(param))
			if err != nil {
				return herror.NotFound()
			}

			ok, err := f(c, v)
			if err != nil {
				return pr.error(err)
			}
			if !ok {
				return herror.NotFound()
			}

			return next(c)
		}
	}
}

func (pr *ParamRetriever) error(err error) error {
	switch err.(type) {
	case *echo.HTTPError:
		return err
	case *herror.InternalError:
		return err
	default:
		switch err {
		case oauth2.ErrNotFound, userservice.ErrNotFound:
			return herror.NotFound()
		case channel.ErrChannelNotFound:
			return herror.NotFound()
		case file.ErrNotFound:
			return herror.NotFound()
		case usergroup.ErrNotFound, webhook.ErrNotFound, bot.ErrNotFound, message.ErrNotFound, clip.ErrNotFound, stamp.ErrNotFound, stamppalette.ErrNotFound:
			return herror.NotFound()
		}
		return herror.InternalServerError(err)
	}
}

// GroupID リクエストURLの`groupID`パラメータからGroupを取り出す
func (pr *ParamRetriever) GroupID(groups *usergroup.Service) echo.MiddlewareFunc {
	return pr.byUUID(consts.ParamGroupID, consts.KeyParamGroup, func(c *echo.Context, v uuid.UUID) (interface{}, error) {
		return groups.Get(c.Request().Context(), v)
	})
}

// MessageID リクエストURLの`messageID`パラメータからMessageを取り出す
func (pr *ParamRetriever) MessageID() echo.MiddlewareFunc {
	return pr.byUUID(consts.ParamMessageID, consts.KeyParamMessage, func(c *echo.Context, v uuid.UUID) (interface{}, error) {
		return pr.mm.Get(c.Request().Context(), v)
	})
}

// ClientID リクエストURLの`clientID`パラメータからOAuth2Clientを取り出す
func (pr *ParamRetriever) ClientID(clients *oauth2.Service) echo.MiddlewareFunc {
	return pr.byString(consts.ParamClientID, consts.KeyParamClient, func(c *echo.Context, v string) (interface{}, error) {
		return clients.GetClient(c.Request().Context(), v)
	})
}

// BotID リクエストURLの`botID`パラメータからBotを取り出す
func (pr *ParamRetriever) BotID(bots *bot.Manager) echo.MiddlewareFunc {
	return pr.byUUID(consts.ParamBotID, consts.KeyParamBot, func(c *echo.Context, v uuid.UUID) (interface{}, error) {
		return bots.Get(c.Request().Context(), v)
	})
}

// ChannelID リクエストURLの`channelID`パラメータからChannelを取り出す
func (pr *ParamRetriever) ChannelID() echo.MiddlewareFunc {
	return pr.byUUID(consts.ParamChannelID, consts.KeyParamChannel, func(c *echo.Context, v uuid.UUID) (interface{}, error) {
		return pr.cm.GetChannel(c.Request().Context(), v)
	})
}

// FileID リクエストURLの`fileID`パラメータからFileを取り出す
func (pr *ParamRetriever) FileID() echo.MiddlewareFunc {
	return pr.byUUID(consts.ParamFileID, consts.KeyParamFile, func(c *echo.Context, v uuid.UUID) (interface{}, error) {
		return pr.fm.Get(c.Request().Context(), v)
	})
}

// WebhookID リクエストURLの`webhookID`パラメータからBotを取り出す
func (pr *ParamRetriever) WebhookID(webhooks *webhook.Service) echo.MiddlewareFunc {
	return pr.byUUID(consts.ParamWebhookID, consts.KeyParamWebhook, func(c *echo.Context, v uuid.UUID) (interface{}, error) {
		return webhooks.Get(c.Request().Context(), v)
	})
}

// StampID リクエストURLの`stampID`パラメータからStampを取り出します
func (pr *ParamRetriever) StampID(stamps *stamp.Service, checkOnly bool) echo.MiddlewareFunc {
	if checkOnly {
		return pr.checkOnlyByUUID(consts.ParamStampID, func(c *echo.Context, v uuid.UUID) (bool, error) {
			return stamps.Exists(c.Request().Context(), v)
		})
	}
	return pr.byUUID(consts.ParamStampID, consts.KeyParamStamp, func(c *echo.Context, v uuid.UUID) (interface{}, error) {
		return stamps.Get(c.Request().Context(), v)
	})
}

// StampPalettesID リクエストURLの`paletteID`パラメータからStampPaletteを取り出す
func (pr *ParamRetriever) StampPalettesID(palettes *stamppalette.Service) echo.MiddlewareFunc {
	return pr.byUUID(consts.ParamStampPaletteID, consts.KeyParamStampPalette, func(c *echo.Context, v uuid.UUID) (interface{}, error) {
		return palettes.Get(c.Request().Context(), v)
	})
}

// UserID リクエストURLの`userID`パラメータからUserを取り出す
func (pr *ParamRetriever) UserID(users *userservice.Service, checkOnly bool) echo.MiddlewareFunc {
	if checkOnly {
		return pr.checkOnlyByUUID(consts.ParamUserID, func(c *echo.Context, v uuid.UUID) (bool, error) {
			return users.Exists(c.Request().Context(), v)
		})
	}
	return pr.byUUID(consts.ParamUserID, consts.KeyParamUser, func(c *echo.Context, v uuid.UUID) (interface{}, error) {
		return users.GetWithProfile(c.Request().Context(), v)
	})
}

// ClipFolderID リクエストURLの`folderID`パラメータからClipFolderを取り出す
func (pr *ParamRetriever) ClipFolderID(clips *clip.Service) echo.MiddlewareFunc {
	return pr.byUUID(consts.ParamClipFolderID, consts.KeyParamClipFolder, func(c *echo.Context, v uuid.UUID) (interface{}, error) {
		return clips.GetFolder(c.Request().Context(), v)
	})
}
