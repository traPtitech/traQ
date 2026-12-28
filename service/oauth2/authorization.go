package oauth2

import (
	"context"
	"errors"
	"time"

	"github.com/gofrs/uuid"

	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/utils/random"
)

var ErrConsentRequired = errors.New("consent required")

func (s *Service) IsActiveUser(ctx context.Context, userID uuid.UUID) (bool, error) {
	user, err := s.repo.GetUser(ctx, userID, false)
	if err != nil {
		return false, err
	}
	return user.IsActive(), nil
}

type Authorization struct {
	ClientID            string
	UserID              uuid.UUID
	RedirectURI         string
	Scopes              model.AccessScopes
	OriginalScopes      model.AccessScopes
	CodeChallenge       string
	CodeChallengeMethod string
	Nonce               string
}

// IssueAuthorizationCode は prompt=none の場合、要求スコープ全体への同意を確認する。
func (s *Service) IssueAuthorizationCode(ctx context.Context, args Authorization, silent bool) (string, error) {
	data := &model.OAuth2Authorize{
		Code:                random.SecureAlphaNumeric(36),
		ClientID:            args.ClientID,
		UserID:              args.UserID,
		CreatedAt:           time.Now(),
		ExpiresIn:           60 * 5,
		RedirectURI:         args.RedirectURI,
		Scopes:              args.Scopes,
		OriginalScopes:      args.OriginalScopes,
		CodeChallenge:       args.CodeChallenge,
		CodeChallengeMethod: args.CodeChallengeMethod,
		Nonce:               args.Nonce,
	}
	err := s.tx.WithinTransaction(ctx, func(ctx context.Context) error {
		if silent {
			tokens, err := s.ListUserTokens(ctx, args.UserID)
			if err != nil {
				return err
			}
			if !args.hasConsent(tokens) {
				return ErrConsentRequired
			}
		}
		return s.repo.SaveAuthorize(ctx, data)
	})
	if err != nil {
		return "", err
	}
	return data.Code, nil
}

func (a Authorization) hasConsent(tokens []*model.OAuth2Token) bool {
	required := a.OriginalScopes
	if len(required) == 0 {
		required = a.Scopes
	}
	for _, token := range tokens {
		if token.ClientID == a.ClientID && len(token.GetAvailableScopes(required)) == len(required) {
			return true
		}
	}
	return false
}
