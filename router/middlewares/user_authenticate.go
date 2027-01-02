package middlewares

import (
	"context"

	"github.com/gofrs/uuid"
	"github.com/labstack/echo/v5"

	"github.com/traPtitech/traQ/router/consts"
	"github.com/traPtitech/traQ/router/extension/ctxkey"
	"github.com/traPtitech/traQ/router/extension/herror"
	"github.com/traPtitech/traQ/router/session"
	"github.com/traPtitech/traQ/service/oauth2"
	sessionservice "github.com/traPtitech/traQ/service/session"
	userservice "github.com/traPtitech/traQ/service/user"
)

const authScheme = "Bearer"

// UserAuthenticate リクエスト認証ミドルウェア
func UserAuthenticate(users *userservice.Usecase, tokens *oauth2.Usecase, sessions *sessionservice.Usecase) echo.MiddlewareFunc {
	return func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c *echo.Context) error {
			var uid uuid.UUID

			if ah := c.Request().Header.Get(echo.HeaderAuthorization); len(ah) > 0 {
				// AuthorizationヘッダーがあるためOAuth2で検証

				// Authorizationスキーム検証
				l := len(authScheme)
				if len(ah) <= l+1 || ah[:l] != authScheme {
					return herror.Unauthorized("invalid authorization scheme")
				}

				// OAuth2 Token検証
				token, err := tokens.AuthenticateAccessToken(c.Request().Context(), ah[l+1:])
				if err != nil {
					switch err {
					case oauth2.ErrNotFound:
						return herror.Unauthorized("invalid token")
					default:
						return herror.InternalServerError(err)
					}
				}

				c.Set(consts.KeyOAuth2AccessScopes, token.Scopes)
				if token.UserID == uuid.Nil {
					// client credentials grant の場合ユーザーが存在しない
					c.Set(consts.KeyUser, nil)
					c.Set(consts.KeyUserID, uuid.Nil)
					return next(c)
				}
				uid = token.UserID
			} else {
				// Authorizationヘッダーがないためセッションを確認する
				sess, err := session.Get(c, sessions)
				if err != nil {
					return herror.InternalServerError(err)
				}
				if sess == nil || !sess.LoggedIn() {
					return herror.Unauthorized("You are not logged in")
				}

				uid = sess.UserID()
			}

			// ユーザー取得
			user, err := users.GetWithProfile(c.Request().Context(), uid)
			if err != nil {
				return herror.InternalServerError(err)
			}

			// ユーザーアカウント状態を確認
			if !user.IsActive() {
				return herror.Forbidden("this account is currently suspended")
			}

			c.Set(consts.KeyUser, user)
			c.Set(consts.KeyUserID, user.GetID())
			c.SetRequest(c.Request().WithContext(context.WithValue(c.Request().Context(), ctxkey.UserID, user.GetID()))) // SSEストリーマーで使う
			return next(c)
		}
	}
}
