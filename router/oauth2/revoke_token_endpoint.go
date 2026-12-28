package oauth2

import (
	"net/http"

	"github.com/labstack/echo/v5"

	"github.com/traPtitech/traQ/router/extension/herror"
)

// RevokeTokenEndpointHandler トークン無効化エンドポイントのハンドラ
func (h *Handler) RevokeTokenEndpointHandler(c *echo.Context) error {
	var req struct {
		Token string `form:"token"`
	}
	if err := c.Bind(&req); err != nil {
		return herror.BadRequest(err)
	}

	if err := h.OAuth2.RevokeToken(c.Request().Context(), req.Token); err != nil {
		return herror.InternalServerError(err)
	}

	return c.NoContent(http.StatusOK)
}
