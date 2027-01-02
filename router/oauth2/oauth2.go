package oauth2

import (
	"github.com/labstack/echo/v5"
	"go.uber.org/zap"

	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/router/extension"
	"github.com/traPtitech/traQ/router/middlewares"
	"github.com/traPtitech/traQ/service/oauth2"
	sessionservice "github.com/traPtitech/traQ/service/session"
	userservice "github.com/traPtitech/traQ/service/user"
)

const (
	grantTypeAuthorizationCode = "authorization_code"
	grantTypePassword          = "password"
	grantTypeClientCredentials = "client_credentials"
	grantTypeRefreshToken      = "refresh_token"

	errInvalidRequest          = "invalid_request"
	errUnauthorizedClient      = "unauthorized_client"
	errAccessDenied            = "access_denied"
	errUnsupportedResponseType = "unsupported_response_type"
	errInvalidScope            = "invalid_scope"
	errServerError             = "server_error"
	errInvalidClient           = "invalid_client"
	errInvalidGrant            = "invalid_grant"
	errUnsupportedGrantType    = "unsupported_grant_type"
	errLoginRequired           = "login_required"
	errConsentRequired         = "consent_required"

	oauth2ContextSession = "oauth2_context"
	authScheme           = "Bearer"
)

var (
	supportedResponseTypes = []string{"code"}
	supportedResponseModes = []string{"query"}
	supportedScopes        = model.SupportedAccessScopes()
	supportedGrantTypes    = []string{
		grantTypeAuthorizationCode,
		grantTypePassword,
		grantTypeClientCredentials,
		grantTypeRefreshToken,
	}
	supportedCodeChallengeMethods = []string{"plain", "S256"}
)

type Handler struct {
	Users    *userservice.Usecase
	OAuth2   *oauth2.Usecase
	Logger   *zap.Logger
	Sessions *sessionservice.Usecase
	Config
}

type Config struct {
	// Origin サーバーオリジン (e.g. https://q.trap.jp)
	Origin string
}

func (h *Handler) Setup(e *echo.Group, authenticate echo.MiddlewareFunc) {
	e.GET("/authorize", h.AuthorizationEndpointHandler)
	e.POST("/authorize/decide", h.AuthorizationDecideHandler, authenticate, middlewares.BlockBot())
	e.POST("/authorize", h.AuthorizationEndpointHandler)
	e.POST("/token", h.TokenEndpointHandler)
	e.POST("/revoke", h.RevokeTokenEndpointHandler)
	e.GET("/oidc/discovery", h.OIDCDiscovery)
}

// L ロガーを返します
func (h *Handler) L(c *echo.Context) *zap.Logger {
	return h.Logger.With(zap.String("requestId", extension.GetRequestID(c)))
}
