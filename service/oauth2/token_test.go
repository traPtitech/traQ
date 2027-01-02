package oauth2

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"github.com/golang-jwt/jwt/v5"
	"github.com/golang/mock/gomock"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/repository/mock_repository"
	"github.com/traPtitech/traQ/service/oidc"
	"github.com/traPtitech/traQ/testutils"
	jwt2 "github.com/traPtitech/traQ/utils/jwt"
)

func TestRefreshTokenFailure(t *testing.T) {
	t.Parallel()
	failure := errors.New("failed to refresh")
	for _, stage := range []string{"delete", "commit"} {
		t.Run(stage, func(t *testing.T) {
			t.Parallel()
			mock := mock_repository.NewMockOAuth2Repository(gomock.NewController(t))
			repo := &testutils.EmptyTestRepository{OAuth2Repository: mock}
			tx := &testutils.TransactionManager{}
			var deleteErr error
			if stage == "commit" {
				tx.CommitErr = failure
			} else {
				deleteErr = failure
			}
			service := NewUsecase(repo, tx, nil, Config{AccessTokenExp: 100, IsRefreshEnabled: true})
			userID := uuid.Must(uuid.NewV7())
			client := &model.OAuth2Client{ID: "client"}
			scopes := model.AccessScopes{"read": {}}
			old := &model.OAuth2Token{
				ID: uuid.Must(uuid.NewV7()), ClientID: client.ID, UserID: userID,
				RefreshEnabled: true, RefreshToken: "old", Scopes: scopes,
			}
			gomock.InOrder(
				mock.EXPECT().GetTokenByRefresh(gomock.Any(), "old").Return(old, nil),
				mock.EXPECT().GetTokenByIDForUpdate(gomock.Any(), old.ID).Return(old, nil),
				mock.EXPECT().GetClient(gomock.Any(), client.ID).Return(client, nil),
				mock.EXPECT().IssueToken(gomock.Any(), client, userID, "", scopes, 100, true).Return(&model.OAuth2Token{AccessToken: "new", Scopes: scopes}, nil),
				mock.EXPECT().DeleteTokenByID(gomock.Any(), old.ID).Return(deleteErr),
			)
			issued, err := service.RefreshToken(t.Context(), nil, "old", "")
			assert.ErrorIs(t, err, failure)
			assert.Nil(t, issued)
		})
	}
}

func TestOIDCAuthorizationCode(t *testing.T) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	der, err := x509.MarshalECPrivateKey(key)
	require.NoError(t, err)
	require.NoError(t, jwt2.SetupSigner(pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: der})))

	mock := mock_repository.NewMockOAuth2Repository(gomock.NewController(t))
	repo := testutils.NewTestRepository()
	repo.OAuth2Repository = mock
	const origin = "https://example.com"
	service := NewUsecase(repo, &testutils.TransactionManager{}, oidc.NewOIDCService(repo, origin, testutils.NewTestRBAC()), Config{
		Origin: origin, AccessTokenExp: 300, IsRefreshEnabled: true,
	})
	userID := uuid.Must(uuid.NewV7())
	repo.Users[userID] = model.User{ID: userID, Name: "example"}
	client := &model.OAuth2Client{ID: "client", RedirectURI: origin + "/callback"}
	scopes := model.AccessScopes{"openid": {}}
	auth := &model.OAuth2Authorize{
		Code: "code", ClientID: client.ID, UserID: userID, Nonce: "nonce", RedirectURI: client.RedirectURI,
		Scopes: scopes, OriginalScopes: scopes, CreatedAt: time.Now(), ExpiresIn: 60,
	}
	token := &model.OAuth2Token{UserID: userID, Scopes: scopes, CreatedAt: time.Now(), ExpiresIn: 300}
	gomock.InOrder(
		mock.EXPECT().GetAuthorizeForUpdate(gomock.Any(), auth.Code).Return(auth, nil),
		mock.EXPECT().DeleteAuthorize(gomock.Any(), auth.Code),
		mock.EXPECT().GetClient(gomock.Any(), client.ID).Return(client, nil),
		mock.EXPECT().IssueToken(gomock.Any(), client, userID, client.RedirectURI, scopes, 300, false).Return(token, nil),
	)
	issued, err := service.ExchangeAuthorizationCode(t.Context(), &ClientCredentials{ID: client.ID}, auth.Code, client.RedirectURI, "")
	require.NoError(t, err)
	assert.Empty(t, issued.RefreshToken)
	claims := jwt.MapClaims{}
	_, err = jwt.ParseWithClaims(issued.IDToken, claims, func(*jwt.Token) (any, error) {
		return &key.PublicKey, nil
	}, jwt.WithValidMethods([]string{"ES256"}), jwt.WithIssuer(origin), jwt.WithAudience(client.ID), jwt.WithSubject(userID.String()))
	require.NoError(t, err)
	assert.Equal(t, auth.Nonce, claims["nonce"])
	assert.Equal(t, "example", claims["preferred_username"])
}
