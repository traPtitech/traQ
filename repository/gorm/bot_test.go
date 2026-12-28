package gorm

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"github.com/stretchr/testify/require"

	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/repository"
	"github.com/traPtitech/traQ/utils/optional"
	"github.com/traPtitech/traQ/utils/random"
)

func TestBotRequiresTransaction(t *testing.T) {
	t.Parallel()
	repo, _, _, creator, ch := setupWithUserAndChannel(t, common2, false)
	ctx := t.Context()
	id := uuid.Must(uuid.NewV7())
	name := random.AlphaNumeric(16)
	_, err := repo.CreateBot(ctx, name, "test", "", uuid.Nil, creator.GetID(), model.BotModeHTTP, model.BotInactive, "")
	require.ErrorIs(t, err, repository.ErrTransactionRequired)
	_, err = repo.GetUserByName(ctx, "BOT_"+name, false)
	require.ErrorIs(t, err, repository.ErrNotFound)
	_, err = repo.UpdateBot(ctx, id, repository.UpdateBotArgs{})
	require.ErrorIs(t, err, repository.ErrTransactionRequired)
	_, err = repo.ChangeBotState(ctx, id, model.BotActive)
	require.ErrorIs(t, err, repository.ErrTransactionRequired)
	_, _, err = repo.ReissueBotTokens(ctx, id)
	require.ErrorIs(t, err, repository.ErrTransactionRequired)
	require.ErrorIs(t, repo.DeleteBot(ctx, id), repository.ErrTransactionRequired)
	_, err = repo.AddBotToChannel(ctx, id, ch.ID)
	require.ErrorIs(t, err, repository.ErrTransactionRequired)
	_, err = repo.RemoveBotFromChannel(ctx, id, ch.ID)
	require.ErrorIs(t, err, repository.ErrTransactionRequired)
	require.ErrorIs(t, repo.WriteBotEventLog(ctx, &model.BotEventLog{RequestID: id, BotID: id}), repository.ErrTransactionRequired)
	require.ErrorIs(t, repo.PurgeBotEventLogs(ctx, time.Now()), repository.ErrTransactionRequired)
}

func TestBotTransaction(t *testing.T) {
	t.Parallel()
	repo, _, _, creator, ch := setupWithUserAndChannel(t, common2, false)
	tx := NewTransactionManager(getDB(repo))
	name := random.AlphaNumeric(16)
	var created *repository.CreatedBot
	err := tx.WithinTransaction(t.Context(), func(ctx context.Context) error {
		var err error
		created, err = repo.CreateBot(ctx, name, "test", "", uuid.Nil, creator.GetID(), model.BotModeHTTP, model.BotInactive, "")
		if err != nil {
			return err
		}
		b, err := repo.GetBotByCode(ctx, created.Bot.BotCode)
		require.NoError(t, err)
		require.Equal(t, created.User.ID, b.BotUserID)
		require.Equal(t, created.Token.ID, b.AccessTokenID)
		return nil
	})
	require.NoError(t, err)
	id := created.Bot.ID

	// 同時に状態を変更しても、変更ありを返すのは一つだけ。
	var changes atomic.Int32
	errs := make([]error, 4)
	runConcurrently(len(errs), func(i int) {
		errs[i] = tx.WithinTransaction(t.Context(), func(ctx context.Context) error {
			changed, err := repo.ChangeBotState(ctx, id, model.BotActive)
			if changed {
				changes.Add(1)
			}
			return err
		})
	})
	for _, err := range errs {
		require.NoError(t, err)
	}
	require.EqualValues(t, 1, changes.Load())

	abort := errors.New("rollback")
	err = tx.WithinTransaction(t.Context(), func(ctx context.Context) error {
		result, err := repo.UpdateBot(ctx, id, repository.UpdateBotArgs{})
		require.NoError(t, err)
		require.False(t, result.BotUpdated || result.UserUpdated)
		result, err = repo.UpdateBot(ctx, id, repository.UpdateBotArgs{DisplayName: optional.From("new"), Bio: optional.From("bio"), WebhookURL: optional.From("https://example.com")})
		require.NoError(t, err)
		require.Equal(t, repository.BotUpdateResult{BotUserID: created.User.ID, BotUpdated: true, UserUpdated: true}, result)
		b, err := repo.GetBotByBotUserID(ctx, created.User.ID)
		require.NoError(t, err)
		require.Equal(t, model.BotPaused, b.State)
		b, token, err := repo.ReissueBotTokens(ctx, id)
		require.NoError(t, err)
		require.NotEqual(t, created.Token.ID, token.ID)
		require.Equal(t, token.ID, b.AccessTokenID)
		for _, want := range []bool{true, false} {
			changed, err := repo.AddBotToChannel(ctx, id, ch.ID)
			require.NoError(t, err)
			require.Equal(t, want, changed)
		}
		ids, err := repo.GetParticipatingChannelIDsByBot(ctx, id)
		require.NoError(t, err)
		require.Equal(t, []uuid.UUID{ch.ID}, ids)
		list, err := repo.GetBots(ctx, repository.BotsQuery{}.CMemberOf(ch.ID))
		require.NoError(t, err)
		require.Len(t, list, 1)
		for _, want := range []bool{true, false} {
			changed, err := repo.RemoveBotFromChannel(ctx, id, ch.ID)
			require.NoError(t, err)
			require.Equal(t, want, changed)
		}
		log := &model.BotEventLog{RequestID: uuid.Must(uuid.NewV7()), BotID: id, DateTime: time.Now().AddDate(-2, 0, 0)}
		require.NoError(t, repo.WriteBotEventLog(ctx, log))
		logs, err := repo.GetBotEventLogs(ctx, id, 10, 0)
		require.NoError(t, err)
		require.Len(t, logs, 1)
		require.NoError(t, repo.PurgeBotEventLogs(ctx, time.Now().AddDate(-1, 0, 0)))
		logs, err = repo.GetBotEventLogs(ctx, id, 10, 0)
		require.NoError(t, err)
		require.Empty(t, logs)
		require.NoError(t, repo.DeleteBot(ctx, id))
		_, err = repo.GetBotByID(ctx, id)
		require.ErrorIs(t, err, repository.ErrNotFound)
		return abort
	})
	require.ErrorIs(t, err, abort)
	b, err := repo.GetBotByID(t.Context(), id)
	require.NoError(t, err)
	require.Equal(t, model.BotActive, b.State)
	require.Equal(t, created.Token.ID, b.AccessTokenID)
	_, err = repo.GetTokenByID(t.Context(), b.AccessTokenID)
	require.NoError(t, err)
	u, err := repo.GetUser(t.Context(), b.BotUserID, true)
	require.NoError(t, err)
	require.True(t, u.IsActive())
	require.Equal(t, "test", u.GetDisplayName())
}
