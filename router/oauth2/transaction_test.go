package oauth2

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/repository"
	"github.com/traPtitech/traQ/service/oauth2"
)

func TestTokenExchangeOnce(t *testing.T) {
	t.Parallel()
	env := Setup(t, db1)
	ctx := t.Context()
	userID := uuid.Must(uuid.NewV7())
	client, err := env.OAuth2.CreateClient(ctx, oauth2.CreateClientArgs{
		DeveloperID: userID, CallbackURL: "http://example.com", Scopes: model.AccessScopes{"read": {}},
	})
	require.NoError(t, err)
	auth := env.MakeAuthorizeData(t, client.ID, userID)
	exchange := func(fn func() (*oauth2.IssuedToken, error)) *oauth2.IssuedToken {
		t.Helper()
		start := make(chan struct{})
		var wg sync.WaitGroup
		var issued [2]*oauth2.IssuedToken
		var errs [2]error
		for i := range issued {
			wg.Go(func() {
				<-start
				issued[i], errs[i] = fn()
			})
		}
		close(start)
		wg.Wait()
		require.ElementsMatch(t, []error{nil, oauth2.ErrInvalidGrant}, errs[:])
		for i, err := range errs {
			if err == nil {
				require.NotNil(t, issued[i])
				require.NotEmpty(t, issued[i].RefreshToken)
				return issued[i]
			}
		}
		return nil
	}

	first := exchange(func() (*oauth2.IssuedToken, error) {
		return env.OAuth2.ExchangeAuthorizationCode(ctx, &oauth2.ClientCredentials{ID: client.ID}, auth.Code, auth.RedirectURI, "")
	})
	second := exchange(func() (*oauth2.IssuedToken, error) {
		return env.OAuth2.RefreshToken(ctx, nil, first.RefreshToken, "")
	})
	tokens, err := env.OAuth2.ListUserTokens(ctx, userID)
	require.NoError(t, err)
	require.Len(t, tokens, 1)
	assert.Equal(t, second.AccessToken, tokens[0].AccessToken)
}

func TestRefreshRejectsNestedTransaction(t *testing.T) {
	t.Parallel()
	env := Setup(t, db1)
	ctx := t.Context()
	userID := uuid.Must(uuid.NewV7())
	client, err := env.OAuth2.CreateClient(ctx, oauth2.CreateClientArgs{
		DeveloperID: userID, Scopes: model.AccessScopes{"read": {}, "write": {}},
	})
	require.NoError(t, err)
	old := env.IssueToken(t, client, userID, true)
	err = env.TX.WithinTransaction(ctx, func(ctx context.Context) error {
		_, err := env.OAuth2.RefreshToken(ctx, nil, old.RefreshToken, "read")
		return err
	})
	require.ErrorIs(t, err, repository.ErrNestedTx)
	_, err = env.Repository.GetTokenByRefresh(ctx, old.RefreshToken)
	require.NoError(t, err)
}

type failRefreshAfterDelete struct {
	repository.Repository
	err error
}

func (r failRefreshAfterDelete) DeleteTokenByID(ctx context.Context, id uuid.UUID) error {
	if err := r.Repository.DeleteTokenByID(ctx, id); err != nil {
		return err
	}
	return r.err
}

func TestRefreshRollsBackReplacement(t *testing.T) {
	t.Parallel()
	env := Setup(t, db1)
	ctx := t.Context()
	userID := uuid.Must(uuid.NewV7())
	client, err := env.OAuth2.CreateClient(ctx, oauth2.CreateClientArgs{
		DeveloperID: userID, Scopes: model.AccessScopes{"read": {}},
	})
	require.NoError(t, err)
	old := env.IssueToken(t, client, userID, true)
	abort := errors.New("after revocation")
	uc := oauth2.NewUsecase(failRefreshAfterDelete{env.Repository, abort}, env.TX, nil, oauth2.Config{IsRefreshEnabled: true, AccessTokenExp: 3600})
	issued, err := uc.RefreshToken(ctx, nil, old.RefreshToken, "read")
	require.ErrorIs(t, err, abort)
	require.Nil(t, issued)
	tokens, err := env.OAuth2.ListUserTokens(ctx, userID)
	require.NoError(t, err)
	require.Len(t, tokens, 1)
	require.Equal(t, old.ID, tokens[0].ID)
	require.Equal(t, old.RefreshToken, tokens[0].RefreshToken)
}
