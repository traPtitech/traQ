package webhook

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

func TestWebhookAfterCommit(t *testing.T) {
	t.Parallel()
	for _, rollback := range []bool{false, true} {
		name := "commit"
		if rollback {
			name = "rollback"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			repo := mock_repository.NewMockWebhookRepository(gomock.NewController(t))
			tx := &testutils.TransactionManager{}
			h := hub.New()
			defer h.Close()
			events := h.Subscribe(16, event.UserCreated, event.WebhookCreated, event.UserUpdated, event.WebhookUpdated, event.WebhookDeleted).Receiver
			s := NewService(repo, tx, h)
			id, uid := uuid.Must(uuid.NewV7()), uuid.Must(uuid.NewV7())
			u := model.User{ID: uid, DisplayName: "test", Profile: &model.UserProfile{UserID: uid}}
			w := model.WebhookBot{ID: id, BotUserID: uid, BotUser: u}
			abort := errors.New("abort")
			err := tx.WithinTransaction(t.Context(), func(ctx context.Context) error {
				created := w
				profile := *u.Profile
				created.BotUser.Profile = &profile
				repo.EXPECT().CreateWebhook(ctx, "test", "", uuid.Nil, uuid.Nil, uuid.Nil, "").Return(&created, nil)
				got, err := s.Create(ctx, CreateArgs{Name: "test"})
				require.NoError(t, err)
				require.Equal(t, id, got.GetID())
				got.(*model.WebhookBot).BotUser.Profile.Bio = "changed"
				got.(*model.WebhookBot).ID = uuid.Nil

				for _, tc := range []struct {
					args   UpdateArgs
					result repository.WebhookUpdateResult
				}{
					{UpdateArgs{}, repository.WebhookUpdateResult{}},
					{UpdateArgs{Name: optional.From("new")}, repository.WebhookUpdateResult{BotUserID: uid, UserUpdated: true}},
					{UpdateArgs{Description: optional.From("desc")}, repository.WebhookUpdateResult{WebhookUpdated: true}},
					{UpdateArgs{Name: optional.From("both"), Secret: optional.From("secret")}, repository.WebhookUpdateResult{BotUserID: uid, UserUpdated: true, WebhookUpdated: true}},
				} {
					repo.EXPECT().UpdateWebhook(ctx, id, repository.UpdateWebhookArgs(tc.args)).Return(tc.result, nil)
					require.NoError(t, s.Update(ctx, id, tc.args))
				}
				repo.EXPECT().DeleteWebhook(ctx, id).Return(nil)
				require.NoError(t, s.Delete(ctx, id))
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
				event.UserCreatedPayload{UserID: uid, User: &u},
				event.WebhookCreatedPayload{WebhookID: id, Webhook: &w},
				event.UserUpdatedPayload{UserID: uid},
				event.WebhookUpdatedPayload{WebhookID: id},
				event.WebhookUpdatedPayload{WebhookID: id},
				event.UserUpdatedPayload{UserID: uid},
				event.WebhookUpdatedPayload{WebhookID: id},
				event.WebhookDeletedPayload{WebhookID: id},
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

func TestWebhookFailure(t *testing.T) {
	t.Parallel()
	repo := mock_repository.NewMockWebhookRepository(gomock.NewController(t))
	tx := &testutils.TransactionManager{CommitErr: errors.New("commit failed")}
	h := hub.New()
	defer h.Close()
	events := h.Subscribe(4, event.UserCreated, event.WebhookCreated, event.WebhookUpdated, event.UserUpdated).Receiver
	s := NewService(repo, tx, h)
	id := uuid.Must(uuid.NewV7())
	repo.EXPECT().CreateWebhook(gomock.Any(), "name", "", uuid.Nil, uuid.Nil, uuid.Nil, "").Return(&model.WebhookBot{ID: id}, nil)
	w, err := s.Create(t.Context(), CreateArgs{Name: "name"})
	require.ErrorIs(t, err, tx.CommitErr)
	require.Nil(t, w)
	repo.EXPECT().UpdateWebhook(gomock.Any(), id, repository.UpdateWebhookArgs{}).Return(repository.WebhookUpdateResult{}, repository.ArgError("args.CreatorID", "invalid User"))
	err = s.Update(t.Context(), id, UpdateArgs{})
	require.ErrorAs(t, err, new(*InvalidArgumentError))
	require.EqualError(t, err, "invalid User")
	repo.EXPECT().GetWebhook(t.Context(), id).Return(nil, repository.ErrNotFound)
	_, err = s.Get(t.Context(), id)
	require.ErrorIs(t, err, ErrNotFound)
	require.Empty(t, events)
}
