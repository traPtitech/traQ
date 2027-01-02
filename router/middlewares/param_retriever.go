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
	"github.com/traPtitech/traQ/service/oauth2"
	"github.com/traPtitech/traQ/service/stamp"
	"github.com/traPtitech/traQ/service/stamppalette"
	userservice "github.com/traPtitech/traQ/service/user"
	"github.com/traPtitech/traQ/service/usergroup"
	"github.com/traPtitech/traQ/service/webhook"
)

func byString(param string, key string, f func(c *echo.Context, v string) (interface{}, error)) echo.MiddlewareFunc {
	return func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c *echo.Context) error {
			r, err := f(c, c.Param(param))
			if err != nil {
				return paramError(err)
			}

			c.Set(key, r)
			return next(c)
		}
	}
}

func byUUID(param string, key string, f func(c *echo.Context, v uuid.UUID) (interface{}, error)) echo.MiddlewareFunc {
	return byString(param, key, func(c *echo.Context, v string) (interface{}, error) {
		u, err := uuid.FromString(v)
		if err != nil || u == uuid.Nil {
			return nil, herror.NotFound()
		}
		return f(c, u)
	})
}

func checkOnlyByUUID(param string, f func(c *echo.Context, v uuid.UUID) (bool, error)) echo.MiddlewareFunc {
	return func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c *echo.Context) error {
			v, err := uuid.FromString(c.Param(param))
			if err != nil {
				return herror.NotFound()
			}

			ok, err := f(c, v)
			if err != nil {
				return paramError(err)
			}
			if !ok {
				return herror.NotFound()
			}

			return next(c)
		}
	}
}

func paramError(err error) error {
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
		case usergroup.ErrNotFound, webhook.ErrNotFound, bot.ErrNotFound, clip.ErrNotFound, stamp.ErrNotFound, stamppalette.ErrNotFound:
			return herror.NotFound()
		}
		return herror.InternalServerError(err)
	}
}

// GroupID リクエストURLの`groupID`パラメータからGroupを取り出す
func GroupID(groups *usergroup.Usecase) echo.MiddlewareFunc {
	return byUUID(consts.ParamGroupID, consts.KeyParamGroup, func(c *echo.Context, v uuid.UUID) (interface{}, error) {
		return groups.Get(c.Request().Context(), v)
	})
}

// ClientID リクエストURLの`clientID`パラメータからOAuth2Clientを取り出す
func ClientID(clients *oauth2.Usecase) echo.MiddlewareFunc {
	return byString(consts.ParamClientID, consts.KeyParamClient, func(c *echo.Context, v string) (interface{}, error) {
		return clients.GetClient(c.Request().Context(), v)
	})
}

// BotID リクエストURLの`botID`パラメータからBotを取り出す
func BotID(bots *bot.Usecase) echo.MiddlewareFunc {
	return byUUID(consts.ParamBotID, consts.KeyParamBot, func(c *echo.Context, v uuid.UUID) (interface{}, error) {
		return bots.Get(c.Request().Context(), v)
	})
}

// ChannelID リクエストURLの`channelID`パラメータからChannelを取り出す
func ChannelID(channels channel.Usecase) echo.MiddlewareFunc {
	return byUUID(consts.ParamChannelID, consts.KeyParamChannel, func(c *echo.Context, v uuid.UUID) (interface{}, error) {
		return channels.GetChannel(c.Request().Context(), v)
	})
}

// FileID リクエストURLの`fileID`パラメータからFileを取り出す
func FileID(files file.Usecase) echo.MiddlewareFunc {
	return byUUID(consts.ParamFileID, consts.KeyParamFile, func(c *echo.Context, v uuid.UUID) (interface{}, error) {
		return files.Get(c.Request().Context(), v)
	})
}

// WebhookID リクエストURLの`webhookID`パラメータからWebhookを取り出す
func WebhookID(webhooks *webhook.Usecase) echo.MiddlewareFunc {
	return byUUID(consts.ParamWebhookID, consts.KeyParamWebhook, func(c *echo.Context, v uuid.UUID) (interface{}, error) {
		return webhooks.Get(c.Request().Context(), v)
	})
}

// StampID リクエストURLの`stampID`パラメータからStampを取り出します
func StampID(stamps *stamp.Usecase, checkOnly bool) echo.MiddlewareFunc {
	if checkOnly {
		return checkOnlyByUUID(consts.ParamStampID, func(c *echo.Context, v uuid.UUID) (bool, error) {
			return stamps.Exists(c.Request().Context(), v)
		})
	}
	return byUUID(consts.ParamStampID, consts.KeyParamStamp, func(c *echo.Context, v uuid.UUID) (interface{}, error) {
		return stamps.Get(c.Request().Context(), v)
	})
}

// StampPalettesID リクエストURLの`paletteID`パラメータからStampPaletteを取り出す
func StampPalettesID(palettes *stamppalette.Usecase) echo.MiddlewareFunc {
	return byUUID(consts.ParamStampPaletteID, consts.KeyParamStampPalette, func(c *echo.Context, v uuid.UUID) (interface{}, error) {
		return palettes.Get(c.Request().Context(), v)
	})
}

// UserID リクエストURLの`userID`パラメータからUserを取り出す
func UserID(users *userservice.Usecase) echo.MiddlewareFunc {
	return byUUID(consts.ParamUserID, consts.KeyParamUser, func(c *echo.Context, v uuid.UUID) (interface{}, error) {
		return users.GetWithProfile(c.Request().Context(), v)
	})
}

// ClipFolderID リクエストURLの`folderID`パラメータからClipFolderを取り出す
func ClipFolderID(clips *clip.Usecase) echo.MiddlewareFunc {
	return byUUID(consts.ParamClipFolderID, consts.KeyParamClipFolder, func(c *echo.Context, v uuid.UUID) (interface{}, error) {
		return clips.GetFolder(c.Request().Context(), v)
	})
}
