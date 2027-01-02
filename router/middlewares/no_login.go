package middlewares

import (
	"github.com/labstack/echo/v5"

	"github.com/traPtitech/traQ/router/extension/herror"
	"github.com/traPtitech/traQ/router/session"
	sessionservice "github.com/traPtitech/traQ/service/session"
	userservice "github.com/traPtitech/traQ/service/user"
)

// NoLogin セッションが既に存在するリクエストを拒否するミドルウェア
func NoLogin(sessions *sessionservice.Usecase, users *userservice.Usecase) echo.MiddlewareFunc {
	return func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c *echo.Context) error {
			if len(c.Request().Header.Get(echo.HeaderAuthorization)) > 0 {
				return herror.BadRequest("Authorization Header must not be set. Please logout once.")
			}

			sess, err := session.Get(c, sessions)
			if err != nil {
				return herror.InternalServerError(err)
			}
			if sess != nil && sess.LoggedIn() {
				user, err := users.Get(c.Request().Context(), sess.UserID())
				if err != nil {
					return herror.InternalServerError(err)
				}
				if !user.IsActive() {
					return herror.Forbidden("this account is currently suspended")
				}
				return herror.BadRequest("You have already logged in. Please logout once.")
			}

			return next(c)
		}
	}
}
