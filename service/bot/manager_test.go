package bot

import (
	"context"
	"errors"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/golang/mock/gomock"
	"github.com/leandro-lugaresi/hub"
	"github.com/stretchr/testify/require"

	"github.com/traPtitech/traQ/event"
	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/repository"
	"github.com/traPtitech/traQ/repository/mock_repository"
	"github.com/traPtitech/traQ/testutils"
	"github.com/traPtitech/traQ/utils/optional"
)

func TestBotAfterCommit(t *testing.T) {
	t.Parallel()
	for _, rollback := range []bool{false, true} {
		name := "commit"
		if rollback {
			name = "rollback"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ctrl := gomock.NewController(t)
			bots := mock_repository.NewMockBotRepository(ctrl)
			users := mock_repository.NewMockUserRepository(ctrl)
			tx := &testutils.TransactionManager{}
			h := hub.New()
			defer h.Close()
			events := h.Subscribe(32, event.UserCreated, event.BotCreated, event.UserUpdated, event.BotUpdated, event.BotJoined, event.BotLeft, event.BotStateChanged, event.BotPingRequest, event.BotDeleted).Receiver
			m := NewManager(&testutils.EmptyTestRepository{BotRepository: bots, UserRepository: users}, tx, h)
			id, uid, cid := uuid.Must(uuid.NewV7()), uuid.Must(uuid.NewV7()), uuid.Must(uuid.NewV7())
			user := &model.User{ID: uid, Name: "BOT_test"}
			b := model.Bot{ID: id, BotUserID: uid, Mode: model.BotModeWebSocket, State: model.BotActive, SubscribeEvents: model.BotEventTypes{}}
			token := &model.OAuth2Token{ID: uuid.Must(uuid.NewV7())}
			abort := errors.New("abort")
			err := tx.WithinTransaction(t.Context(), func(ctx context.Context) error {
				users.EXPECT().GetUserByName(ctx, user.Name, false).Return(nil, repository.ErrNotFound)
				created := b
				created.SubscribeEvents = b.SubscribeEvents.Clone()
				bots.EXPECT().CreateBot(ctx, "test", "", "", uuid.Nil, uuid.Nil, b.Mode, b.State, "").Return(&repository.CreatedBot{Bot: &created, User: user, Token: token}, nil)
				got, tok, err := m.Create(ctx, CreateArgs{Name: "test", Mode: b.Mode})
				require.NoError(t, err)
				require.Equal(t, token, tok)
				m.RequestActivation(ctx, got)
				got.SubscribeEvents["new"] = struct{}{}
				got.ID = uuid.Nil

				for _, tc := range []struct {
					args   UpdateArgs
					result repository.BotUpdateResult
				}{
					{UpdateArgs{}, repository.BotUpdateResult{}},
					{UpdateArgs{Bio: optional.From("bio")}, repository.BotUpdateResult{BotUserID: uid, UserUpdated: true}},
					{UpdateArgs{Description: optional.From("desc")}, repository.BotUpdateResult{BotUpdated: true}},
				} {
					bots.EXPECT().UpdateBot(ctx, id, repository.UpdateBotArgs(tc.args)).Return(tc.result, nil)
					require.NoError(t, m.Update(ctx, id, tc.args))
				}
				for _, changed := range []bool{true, false} {
					bots.EXPECT().ChangeBotState(ctx, id, model.BotPaused).Return(changed, nil)
					require.NoError(t, m.ChangeState(ctx, id, model.BotPaused))
					bots.EXPECT().AddBotToChannel(ctx, id, cid).Return(changed, nil)
					require.NoError(t, m.JoinChannel(ctx, id, cid))
				}
				for _, changed := range []bool{true, false} {
					bots.EXPECT().RemoveBotFromChannel(ctx, id, cid).Return(changed, nil)
					require.NoError(t, m.LeaveChannel(ctx, id, cid))
				}
				bots.EXPECT().ReissueBotTokens(ctx, id).Return(&model.Bot{ID: id, State: model.BotPaused}, token, nil)
				reissued, _, err := m.ReissueTokens(ctx, id)
				require.NoError(t, err)
				reissued.State = model.BotActive
				bots.EXPECT().DeleteBot(ctx, id).Return(nil)
				require.NoError(t, m.Delete(ctx, id))
				require.Empty(t, events)
				if rollback {
					return abort
				}
				return nil
			})
			if rollback {
				require.ErrorIs(t, err, abort)
				require.Empty(t, events)
				return
			}
			require.NoError(t, err)
			want := []event.Payload{
				event.UserCreatedPayload{UserID: uid, User: user},
				event.BotCreatedPayload{BotID: id, Bot: &b},
				event.BotPingRequestPayload{BotID: id, Bot: &b},
				event.UserUpdatedPayload{UserID: uid},
				event.BotUpdatedPayload{BotID: id},
				event.BotUpdatedPayload{BotID: id},
				event.BotStateChangedPayload{BotID: id, State: model.BotPaused},
				event.BotJoinedPayload{BotID: id, ChannelID: cid},
				event.BotLeftPayload{BotID: id, ChannelID: cid},
				event.BotStateChangedPayload{BotID: id, State: model.BotPaused},
				event.BotDeletedPayload{BotID: id},
			}
			require.Len(t, events, len(want))
			for _, p := range want {
				got := <-events
				require.Equal(t, p.TopicName(), got.Name)
				require.Equal(t, event.FieldsOf(p), got.Fields)
			}
		})
	}
}

func TestBotCommitFailure(t *testing.T) {
	t.Parallel()
	bots := mock_repository.NewMockBotRepository(gomock.NewController(t))
	tx := &testutils.TransactionManager{CommitErr: errors.New("commit failed")}
	h := hub.New()
	defer h.Close()
	events := h.Subscribe(1, event.BotStateChanged).Receiver
	m := NewManager(&testutils.EmptyTestRepository{BotRepository: bots}, tx, h)
	id := uuid.Must(uuid.NewV7())
	bots.EXPECT().ReissueBotTokens(gomock.Any(), id).Return(&model.Bot{ID: id}, &model.OAuth2Token{}, nil)
	b, token, err := m.ReissueTokens(t.Context(), id)
	require.ErrorIs(t, err, tx.CommitErr)
	require.Nil(t, b)
	require.Nil(t, token)
	require.Empty(t, events)
}
