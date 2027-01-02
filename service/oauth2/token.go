package oauth2

import (
	"context"
	"errors"

	"github.com/gofrs/uuid"
	"github.com/golang-jwt/jwt/v5"

	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/repository"
	"github.com/traPtitech/traQ/utils"
	jwt2 "github.com/traPtitech/traQ/utils/jwt"
)

var (
	ErrInvalidClient        = errors.New("invalid client")
	ErrClientAuthentication = errors.New("client authentication failed")
	ErrUnauthorizedClient   = errors.New("unauthorized client")
	ErrInvalidGrant         = errors.New("invalid grant")
	ErrGrantAuthentication  = errors.New("grant authentication failed")
	ErrInvalidScope         = errors.New("invalid scope")
	ErrInvalidVerifier      = errors.New("invalid code verifier")
)

type ClientCredentials struct {
	ID     string
	Secret string
}

// IssuedToken はクライアントに返せるトークンと、要求と異なる場合のスコープを持つ。
type IssuedToken struct {
	AccessToken  string
	ExpiresIn    int
	RefreshToken string
	IDToken      string
	Scope        string
}

// ResolveScopes は要求と実際に付与できるスコープを返す。省略時は全てを付与する。
func ResolveScopes(raw string, allowed model.AccessScopes) (requested, granted model.AccessScopes, err error) {
	requested.FromString(raw)
	if err := requested.Validate(); err != nil {
		return nil, nil, ErrInvalidScope
	}
	if len(requested) == 0 {
		return requested, allowed, nil
	}
	granted = model.AccessScopes{}
	for scope := range requested {
		if allowed.Contains(scope) {
			granted.Add(scope)
		}
	}
	if len(granted) == 0 {
		return nil, nil, ErrInvalidScope
	}
	return requested, granted, nil
}

func (s *Usecase) grantClient(ctx context.Context, id string) (*model.OAuth2Client, error) {
	client, err := s.GetClient(ctx, id)
	if errors.Is(err, ErrNotFound) {
		return nil, ErrInvalidClient
	}
	return client, err
}

func (s *Usecase) ExchangeAuthorizationCode(ctx context.Context, credentials *ClientCredentials, code, redirectURI, verifier string) (*IssuedToken, error) {
	// 検証に失敗したコードも再利用できないよう、先に取得と削除を確定する。
	var auth *model.OAuth2Authorize
	err := s.tx.WithinTransaction(ctx, func(ctx context.Context) error {
		var err error
		auth, err = s.repo.GetAuthorizeForUpdate(ctx, code)
		if errors.Is(err, repository.ErrNotFound) {
			return ErrInvalidGrant
		}
		if err != nil {
			return err
		}
		return s.repo.DeleteAuthorize(ctx, auth.Code)
	})
	if err != nil {
		return nil, err
	}
	if auth.IsExpired() {
		return nil, ErrInvalidGrant
	}
	client, err := s.grantClient(ctx, auth.ClientID)
	if err != nil {
		return nil, err
	}
	if credentials == nil {
		return nil, ErrInvalidClient
	}
	if client.ID != credentials.ID || (client.Confidential && client.Secret != credentials.Secret) {
		return nil, ErrClientAuthentication
	}
	if auth.RedirectURI != redirectURI {
		return nil, ErrGrantAuthentication
	}
	if ok, _ := auth.ValidatePKCE(verifier); !ok {
		return nil, ErrInvalidVerifier
	}
	return s.issueToken(ctx, client, auth.UserID, auth.Scopes, auth.OriginalScopes, true, auth.Nonce)
}

func (s *Usecase) PasswordGrant(ctx context.Context, credentials *ClientCredentials, username, password, scope string) (*IssuedToken, error) {
	if credentials == nil {
		return nil, ErrInvalidClient
	}
	client, err := s.grantClient(ctx, credentials.ID)
	if err != nil {
		return nil, err
	}
	if client.Confidential && client.Secret != credentials.Secret {
		return nil, ErrClientAuthentication
	}
	user, err := s.repo.GetUserByName(ctx, username, false)
	if errors.Is(err, repository.ErrNotFound) {
		return nil, ErrGrantAuthentication
	}
	if err != nil {
		return nil, err
	}
	if user.Authenticate(password) != nil {
		return nil, ErrGrantAuthentication
	}
	requested, granted, err := ResolveScopes(scope, client.Scopes)
	if err != nil {
		return nil, err
	}
	return s.issueToken(ctx, client, user.GetID(), granted, requested, true, "")
}

func (s *Usecase) ClientCredentialsGrant(ctx context.Context, credentials *ClientCredentials, scope string) (*IssuedToken, error) {
	if credentials == nil {
		return nil, ErrInvalidClient
	}
	client, err := s.grantClient(ctx, credentials.ID)
	if err != nil {
		return nil, err
	}
	if !client.Confidential {
		return nil, ErrUnauthorizedClient
	}
	if client.Secret != credentials.Secret {
		return nil, ErrClientAuthentication
	}
	requested, granted, err := ResolveScopes(scope, client.Scopes)
	if err != nil {
		return nil, err
	}
	return s.issueToken(ctx, client, uuid.Nil, granted, requested, false, "")
}

func (s *Usecase) RefreshToken(ctx context.Context, credentials *ClientCredentials, refreshToken, scope string) (*IssuedToken, error) {
	// refresh_token のインデックスをロックすると新トークンの INSERT と競合する。
	// 先に主キーを特定し、TX の最初に行をロックして有効性を再確認する。
	current, err := s.repo.GetTokenByRefresh(ctx, refreshToken)
	if errors.Is(err, repository.ErrNotFound) {
		return nil, ErrInvalidGrant
	}
	if err != nil {
		return nil, err
	}

	var issued *IssuedToken
	err = s.tx.WithinTransaction(ctx, func(ctx context.Context) error {
		token, err := s.repo.GetTokenByIDForUpdate(ctx, current.ID)
		if errors.Is(err, repository.ErrNotFound) {
			return ErrInvalidGrant
		}
		if err != nil {
			return err
		}
		if !token.IsRefreshEnabled() || token.RefreshToken != current.RefreshToken {
			return ErrInvalidGrant
		}
		client, err := s.grantClient(ctx, token.ClientID)
		if err != nil {
			return err
		}
		if client.Confidential {
			if credentials == nil {
				return ErrInvalidClient
			}
			if client.ID != credentials.ID || client.Secret != credentials.Secret {
				return ErrClientAuthentication
			}
		}
		_, granted, err := ResolveScopes(scope, token.Scopes)
		if err != nil {
			return err
		}
		issued, err = s.issueTokenInTx(ctx, client, token.UserID, granted, token.Scopes, true, "")
		if err != nil {
			return err
		}
		return s.repo.DeleteTokenByID(ctx, token.ID)
	})
	if err != nil {
		return nil, err
	}
	return issued, nil
}

func (s *Usecase) issueToken(ctx context.Context, client *model.OAuth2Client, userID uuid.UUID, scopes, originalScopes model.AccessScopes, refreshAllowed bool, nonce string) (*IssuedToken, error) {
	var issued *IssuedToken
	err := s.tx.WithinTransaction(ctx, func(ctx context.Context) error {
		var err error
		issued, err = s.issueTokenInTx(ctx, client, userID, scopes, originalScopes, refreshAllowed, nonce)
		return err
	})
	if err != nil {
		return nil, err
	}
	return issued, nil
}

func (s *Usecase) issueTokenInTx(ctx context.Context, client *model.OAuth2Client, userID uuid.UUID, scopes, originalScopes model.AccessScopes, refreshAllowed bool, nonce string) (*IssuedToken, error) {
	isOIDC := scopes.Contains("openid")
	// OIDCでは offline_access に対応していないためリフレッシュトークンは発行しない。
	refresh := s.config.IsRefreshEnabled && refreshAllowed && !isOIDC
	var issued IssuedToken

	token, err := s.repo.IssueToken(ctx, client, userID, client.RedirectURI, scopes, s.config.AccessTokenExp, refresh)
	if err != nil {
		return nil, err
	}
	issued.AccessToken = token.AccessToken
	issued.ExpiresIn = token.ExpiresIn
	if len(originalScopes) != len(token.Scopes) {
		issued.Scope = token.Scopes.String()
	}
	if token.IsRefreshEnabled() {
		issued.RefreshToken = token.RefreshToken
	}
	if isOIDC {
		issued.IDToken, err = s.issueIDToken(ctx, client, token, userID, nonce)
	}
	if err != nil {
		return nil, err
	}
	return &issued, nil
}

func (s *Usecase) issueIDToken(ctx context.Context, client *model.OAuth2Client, token *model.OAuth2Token, userID uuid.UUID, nonce string) (string, error) {
	// Base claims
	claims := jwt.MapClaims{
		"iss": s.config.Origin,
		"sub": userID.String(),
		"aud": client.ID,
		"exp": token.Deadline().Unix(),
		"iat": token.CreatedAt.Unix(),
	}
	if len(nonce) > 0 {
		claims["nonce"] = nonce
	}
	// Extra claims according to scopes (profile)
	userInfo, err := s.oidc.GetUserInfo(ctx, userID, token.Scopes)
	if err != nil {
		return "", err
	}
	claims = utils.MergeMap(userInfo, claims)
	// Sign to JWT
	return jwt2.Sign(claims)
}
