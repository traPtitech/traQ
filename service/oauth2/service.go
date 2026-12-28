package oauth2

import (
	"context"
	"errors"

	"github.com/gofrs/uuid"

	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/repository"
	"github.com/traPtitech/traQ/service/oidc"
	"github.com/traPtitech/traQ/utils/optional"
	"github.com/traPtitech/traQ/utils/random"
)

type Service struct {
	repo   repository.Repository
	tx     repository.TransactionManager
	oidc   *oidc.Service
	config Config
}

type Config struct {
	Origin           string
	AccessTokenExp   int // 秒
	IsRefreshEnabled bool
}

func NewService(repo repository.Repository, tx repository.TransactionManager, oidcService *oidc.Service, config Config) *Service {
	return &Service{repo: repo, tx: tx, oidc: oidcService, config: config}
}

var ErrNotFound = errors.New("not found")

func (s *Service) GetClient(ctx context.Context, id string) (*model.OAuth2Client, error) {
	client, err := s.repo.GetClient(ctx, id)
	if errors.Is(err, repository.ErrNotFound) {
		return nil, ErrNotFound
	}
	return client, err
}

func (s *Service) ListClients(ctx context.Context, developerID optional.Of[uuid.UUID]) ([]*model.OAuth2Client, error) {
	return s.repo.GetClients(ctx, repository.GetClientsQuery{DeveloperID: developerID})
}

type CreateClientArgs struct {
	Name         string
	Description  string
	Confidential bool
	DeveloperID  uuid.UUID
	CallbackURL  string
	Scopes       model.AccessScopes
}

func (s *Service) CreateClient(ctx context.Context, args CreateClientArgs) (*model.OAuth2Client, error) {
	client := &model.OAuth2Client{
		ID:           random.SecureAlphaNumeric(36),
		Secret:       random.SecureAlphaNumeric(36),
		Name:         args.Name,
		Description:  args.Description,
		Confidential: args.Confidential,
		CreatorID:    args.DeveloperID,
		RedirectURI:  args.CallbackURL,
		Scopes:       args.Scopes,
	}
	err := s.tx.WithinTransaction(ctx, func(ctx context.Context) error {
		return s.repo.SaveClient(ctx, client)
	})
	if err != nil {
		return nil, err
	}
	return client, nil
}

type UpdateClientArgs struct {
	Name         optional.Of[string]
	Description  optional.Of[string]
	Confidential optional.Of[bool]
	DeveloperID  optional.Of[uuid.UUID]
	CallbackURL  optional.Of[string]
}

type InvalidDeveloperError struct {
	Message string
}

func (e *InvalidDeveloperError) Error() string { return e.Message }

func (s *Service) UpdateClient(ctx context.Context, id string, args UpdateClientArgs) error {
	return s.tx.WithinTransaction(ctx, func(ctx context.Context) error {
		err := s.repo.UpdateClient(ctx, id, repository.UpdateClientArgs{
			Name:         args.Name,
			Description:  args.Description,
			Confidential: args.Confidential,
			DeveloperID:  args.DeveloperID,
			CallbackURL:  args.CallbackURL,
		})
		if repository.IsArgError(err) {
			return &InvalidDeveloperError{Message: err.Error()}
		}
		return err
	})
}

func (s *Service) DeleteClient(ctx context.Context, id string) error {
	return s.tx.WithinTransaction(ctx, func(ctx context.Context) error {
		return s.repo.DeleteClient(ctx, id)
	})
}

func (s *Service) ListUserTokens(ctx context.Context, userID uuid.UUID) ([]*model.OAuth2Token, error) {
	return s.repo.GetTokensByUser(ctx, userID)
}

func (s *Service) RevokeClientTokens(ctx context.Context, userID uuid.UUID, clientID string) error {
	return s.tx.WithinTransaction(ctx, func(ctx context.Context) error {
		return s.repo.DeleteUserTokensByClient(ctx, userID, clientID)
	})
}

func (s *Service) RevokeUserToken(ctx context.Context, userID, tokenID uuid.UUID) error {
	return s.tx.WithinTransaction(ctx, func(ctx context.Context) error {
		token, err := s.repo.GetTokenByID(ctx, tokenID)
		if errors.Is(err, repository.ErrNotFound) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if token.UserID != userID {
			return ErrNotFound
		}
		return s.repo.DeleteTokenByAccess(ctx, token.AccessToken)
	})
}

func (s *Service) RevokeToken(ctx context.Context, token string) error {
	if token == "" {
		return nil
	}
	return s.tx.WithinTransaction(ctx, func(ctx context.Context) error {
		if err := s.repo.DeleteTokenByAccess(ctx, token); err != nil {
			return err
		}
		return s.repo.DeleteTokenByRefresh(ctx, token)
	})
}

// AuthenticateAccessToken は有効な Bearer トークンだけを返す。
func (s *Service) AuthenticateAccessToken(ctx context.Context, access string) (*model.OAuth2Token, error) {
	token, err := s.repo.GetTokenByAccess(ctx, access)
	if errors.Is(err, repository.ErrNotFound) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if token.IsExpired() {
		return nil, ErrNotFound
	}
	return token, nil
}
