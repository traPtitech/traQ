package oauth2

import (
	"net/http"

	vd "github.com/go-ozzo/ozzo-validation/v4"
	"github.com/labstack/echo/v5"
	"go.uber.org/zap"

	"github.com/traPtitech/traQ/router/extension"
	"github.com/traPtitech/traQ/service/oauth2"
)

type oauth2ErrorResponse struct {
	ErrorType        string `json:"error"`
	ErrorDescription string `json:"error_description,omitempty"`
	ErrorURI         string `json:"error_uri,omitempty"`
}

type tokenResponse struct {
	AccessToken  string `json:"access_token"`
	TokenType    string `json:"token_type"`
	ExpiresIn    int    `json:"expires_in,omitempty"`
	RefreshToken string `json:"refresh_token,omitempty"`
	IDToken      string `json:"id_token,omitempty"`
	Scope        string `json:"scope,omitempty"`
}

// TokenEndpointHandler トークンエンドポイントのハンドラ
func (h *Handler) TokenEndpointHandler(c *echo.Context) error {
	c.Response().Header().Set("Cache-Control", "no-store")
	c.Response().Header().Set("Pragma", "no-cache")

	switch c.FormValue("grant_type") {
	case grantTypeAuthorizationCode:
		return h.tokenEndpointAuthorizationCodeHandler(c)
	case grantTypePassword:
		return h.tokenEndpointPasswordHandler(c)
	case grantTypeClientCredentials:
		return h.tokenEndpointClientCredentialsHandler(c)
	case grantTypeRefreshToken:
		return h.tokenEndpointRefreshTokenHandler(c)
	default:
		return c.JSON(http.StatusBadRequest, oauth2ErrorResponse{ErrorType: errUnsupportedGrantType})
	}
}

func clientCredentials(c *echo.Context, clientID, secret string) *oauth2.ClientCredentials {
	if id, password, ok := c.Request().BasicAuth(); ok {
		return &oauth2.ClientCredentials{ID: id, Secret: password}
	}
	if clientID == "" {
		return nil
	}
	return &oauth2.ClientCredentials{ID: clientID, Secret: secret}
}

func (h *Handler) tokenResult(c *echo.Context, token *oauth2.IssuedToken, err error) error {
	switch err {
	case nil:
		return c.JSON(http.StatusOK, tokenResponse{
			AccessToken:  token.AccessToken,
			TokenType:    authScheme,
			ExpiresIn:    token.ExpiresIn,
			RefreshToken: token.RefreshToken,
			IDToken:      token.IDToken,
			Scope:        token.Scope,
		})
	case oauth2.ErrInvalidClient:
		return c.JSON(http.StatusBadRequest, oauth2ErrorResponse{ErrorType: errInvalidClient})
	case oauth2.ErrClientAuthentication:
		return c.JSON(http.StatusUnauthorized, oauth2ErrorResponse{ErrorType: errInvalidClient})
	case oauth2.ErrUnauthorizedClient:
		return c.JSON(http.StatusUnauthorized, oauth2ErrorResponse{ErrorType: errUnauthorizedClient})
	case oauth2.ErrInvalidGrant:
		return c.JSON(http.StatusBadRequest, oauth2ErrorResponse{ErrorType: errInvalidGrant})
	case oauth2.ErrGrantAuthentication:
		return c.JSON(http.StatusUnauthorized, oauth2ErrorResponse{ErrorType: errInvalidGrant})
	case oauth2.ErrInvalidScope:
		return c.JSON(http.StatusBadRequest, oauth2ErrorResponse{ErrorType: errInvalidScope})
	case oauth2.ErrInvalidVerifier:
		return c.JSON(http.StatusBadRequest, oauth2ErrorResponse{ErrorType: errInvalidRequest})
	default:
		h.L(c).Error(err.Error(), zap.Error(err))
		return c.JSON(http.StatusInternalServerError, oauth2ErrorResponse{ErrorType: errServerError})
	}
}

type tokenEndpointAuthorizationCodeHandlerRequest struct {
	Code         string `form:"code"`
	RedirectURI  string `form:"redirect_uri"`
	ClientID     string `form:"client_id"`
	ClientSecret string `form:"client_secret"`
	CodeVerifier string `form:"code_verifier"`
}

func (r tokenEndpointAuthorizationCodeHandlerRequest) Validate() error {
	return vd.ValidateStruct(&r,
		vd.Field(&r.Code, vd.Required),
	)
}

func (h *Handler) tokenEndpointAuthorizationCodeHandler(c *echo.Context) error {
	var req tokenEndpointAuthorizationCodeHandlerRequest
	if err := extension.BindAndValidate(c, &req); err != nil {
		return c.JSON(http.StatusBadRequest, oauth2ErrorResponse{ErrorType: errInvalidRequest})
	}
	credentials := clientCredentials(c, req.ClientID, req.ClientSecret)
	token, err := h.OAuth2.ExchangeAuthorizationCode(c.Request().Context(), credentials, req.Code, req.RedirectURI, req.CodeVerifier)
	return h.tokenResult(c, token, err)
}

type tokenEndpointPasswordHandlerRequest struct {
	Scope        string `form:"scope"`
	Username     string `form:"username"`
	Password     string `form:"password"`
	ClientID     string `form:"client_id"`
	ClientSecret string `form:"client_secret"`
}

func (r tokenEndpointPasswordHandlerRequest) Validate() error {
	return vd.ValidateStruct(&r,
		vd.Field(&r.Username, vd.Required),
		vd.Field(&r.Password, vd.Required),
	)
}

func (h *Handler) tokenEndpointPasswordHandler(c *echo.Context) error {
	var req tokenEndpointPasswordHandlerRequest
	if err := extension.BindAndValidate(c, &req); err != nil {
		return c.JSON(http.StatusBadRequest, oauth2ErrorResponse{ErrorType: errInvalidRequest})
	}
	credentials := clientCredentials(c, req.ClientID, req.ClientSecret)
	token, err := h.OAuth2.PasswordGrant(c.Request().Context(), credentials, req.Username, req.Password, req.Scope)
	return h.tokenResult(c, token, err)
}

func (h *Handler) tokenEndpointClientCredentialsHandler(c *echo.Context) error {
	var req struct {
		Scope        string `form:"scope"`
		ClientID     string `form:"client_id"`
		ClientSecret string `form:"client_secret"`
	}
	if err := extension.BindAndValidate(c, &req); err != nil {
		return c.JSON(http.StatusBadRequest, oauth2ErrorResponse{ErrorType: errInvalidRequest})
	}
	credentials := clientCredentials(c, req.ClientID, req.ClientSecret)
	token, err := h.OAuth2.ClientCredentialsGrant(c.Request().Context(), credentials, req.Scope)
	return h.tokenResult(c, token, err)
}

type tokenEndpointRefreshTokenHandlerRequest struct {
	Scope        string `form:"scope"`
	RefreshToken string `form:"refresh_token"`
	ClientID     string `form:"client_id"`
	ClientSecret string `form:"client_secret"`
}

func (r tokenEndpointRefreshTokenHandlerRequest) Validate() error {
	return vd.ValidateStruct(&r,
		vd.Field(&r.RefreshToken, vd.Required),
	)
}

func (h *Handler) tokenEndpointRefreshTokenHandler(c *echo.Context) error {
	var req tokenEndpointRefreshTokenHandlerRequest
	if err := extension.BindAndValidate(c, &req); err != nil {
		return c.JSON(http.StatusBadRequest, oauth2ErrorResponse{ErrorType: errInvalidRequest})
	}
	credentials := clientCredentials(c, req.ClientID, req.ClientSecret)
	token, err := h.OAuth2.RefreshToken(c.Request().Context(), credentials, req.RefreshToken, req.Scope)
	return h.tokenResult(c, token, err)
}
