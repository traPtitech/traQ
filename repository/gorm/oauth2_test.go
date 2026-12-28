package gorm

import (
	"context"
	"errors"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/repository"
	"github.com/traPtitech/traQ/utils/optional"
	"github.com/traPtitech/traQ/utils/random"
)

func TestOAuth2RequiresTransaction(t *testing.T) {
	t.Parallel()
	repo, _, _ := setup(t, common2)
	ctx := t.Context()
	id := uuid.Must(uuid.NewV7())
	client := &model.OAuth2Client{ID: random.AlphaNumeric(36), CreatorID: id}
	auth := &model.OAuth2Authorize{Code: random.AlphaNumeric(36), ClientID: client.ID, UserID: id}
	want := repository.ErrTransactionRequired
	assert.ErrorIs(t, repo.SaveClient(ctx, client), want)
	assert.ErrorIs(t, repo.UpdateClient(ctx, client.ID, repository.UpdateClientArgs{}), want)
	assert.ErrorIs(t, repo.DeleteClient(ctx, client.ID), want)
	assert.ErrorIs(t, repo.SaveAuthorize(ctx, auth), want)
	_, err := repo.GetAuthorizeForUpdate(ctx, auth.Code)
	assert.ErrorIs(t, err, want)
	assert.ErrorIs(t, repo.DeleteAuthorize(ctx, auth.Code), want)
	token, err := repo.IssueToken(ctx, client, id, "", nil, 1000, true)
	assert.ErrorIs(t, err, want)
	assert.Nil(t, token)
	_, err = repo.GetTokenByIDForUpdate(ctx, id)
	assert.ErrorIs(t, err, want)
	assert.ErrorIs(t, repo.DeleteTokenByID(ctx, id), want)
	assert.ErrorIs(t, repo.DeleteTokenByAccess(ctx, auth.Code), want)
	assert.ErrorIs(t, repo.DeleteTokenByRefresh(ctx, auth.Code), want)
	assert.ErrorIs(t, repo.DeleteTokenByUser(ctx, id), want)
	assert.ErrorIs(t, repo.DeleteTokenByClient(ctx, client.ID), want)
	assert.ErrorIs(t, repo.DeleteUserTokensByClient(ctx, id, client.ID), want)

	_, err = repo.GetClient(ctx, client.ID)
	assert.ErrorIs(t, err, repository.ErrNotFound)
	_, err = repo.GetAuthorize(ctx, auth.Code)
	assert.ErrorIs(t, err, repository.ErrNotFound)
	tokens, err := repo.GetTokensByUser(ctx, id)
	require.NoError(t, err)
	assert.Empty(t, tokens)
}

func TestOAuth2Transaction(t *testing.T) {
	t.Parallel()
	repo, _, _ := setup(t, common2)
	tx := NewTransactionManager(getDB(repo))
	userID := uuid.Must(uuid.NewV7())
	client := &model.OAuth2Client{ID: random.AlphaNumeric(36), CreatorID: userID}
	auth := &model.OAuth2Authorize{Code: random.AlphaNumeric(36), ClientID: client.ID, UserID: userID}
	var token *model.OAuth2Token
	require.NoError(t, tx.WithinTransaction(t.Context(), func(ctx context.Context) error {
		if err := repo.SaveClient(ctx, client); err != nil {
			return err
		}
		if err := repo.SaveAuthorize(ctx, auth); err != nil {
			return err
		}
		var err error
		token, err = repo.IssueToken(ctx, client, userID, "", model.AccessScopes{"read": {}}, 1000, true)
		return err
	}))

	rollback := errors.New("rollback")
	err := tx.WithinTransaction(t.Context(), func(ctx context.Context) error {
		if err := repo.UpdateClient(ctx, client.ID, repository.UpdateClientArgs{Name: optional.From("updated")}); err != nil {
			return err
		}
		got, err := repo.GetClient(ctx, client.ID)
		if err != nil {
			return err
		}
		assert.Equal(t, "updated", got.Name)
		if err := repo.DeleteClient(ctx, client.ID); err != nil {
			return err
		}
		clients, err := repo.GetClients(ctx, repository.GetClientsQuery{}.IsDevelopedBy(userID))
		assert.NoError(t, err)
		assert.Empty(t, clients)
		_, err = repo.GetAuthorize(ctx, auth.Code)
		assert.ErrorIs(t, err, repository.ErrNotFound)
		_, err = repo.GetTokenByID(ctx, token.ID)
		assert.ErrorIs(t, err, repository.ErrNotFound)
		_, err = repo.GetTokenByAccess(ctx, token.AccessToken)
		assert.ErrorIs(t, err, repository.ErrNotFound)
		_, err = repo.GetTokenByRefresh(ctx, token.RefreshToken)
		assert.ErrorIs(t, err, repository.ErrNotFound)
		tokens, err := repo.GetTokensByUser(ctx, userID)
		assert.NoError(t, err)
		assert.Empty(t, tokens)
		deleted, err := repo.GetTokenByIDWithDeleted(ctx, token.ID)
		if err != nil {
			return err
		}
		assert.True(t, deleted.DeletedAt.Valid)
		return rollback
	})
	require.ErrorIs(t, err, rollback)

	got, err := repo.GetClient(t.Context(), client.ID)
	require.NoError(t, err)
	assert.Equal(t, client.Name, got.Name)
	_, err = repo.GetAuthorize(t.Context(), auth.Code)
	assert.NoError(t, err)
	_, err = repo.GetTokenByRefresh(t.Context(), token.RefreshToken)
	assert.NoError(t, err)
}
