package user

import (
	"context"
	"errors"
	"testing"
	"time"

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

func TestUpdateAfterCommit(t *testing.T) {
	id, icon := uuid.Must(uuid.NewV7()), uuid.Must(uuid.NewV7())
	active := optional.From(model.UserAccountStatusActive)
	online := optional.From(time.Now())
	password := optional.From("test")
	for _, tc := range []struct {
		name   string
		args   UpdateArgs
		topics []string
	}{
		{"empty", UpdateArgs{}, nil},
		{"password", UpdateArgs{Password: password}, nil},
		{"last online", UpdateArgs{LastOnline: online}, nil},
		{"password and last online", UpdateArgs{Password: password, LastOnline: online}, []string{event.UserUpdated}},
		{"icon", UpdateArgs{IconFileID: optional.From(icon)}, []string{event.UserIconUpdated}},
		{"icon and bio", UpdateArgs{IconFileID: optional.From(icon), Bio: optional.From("")}, []string{event.UserUpdated}},
		{"activate", UpdateArgs{UserState: active}, []string{event.UserActivated, event.UserUpdated}},
		{"activate and icon", UpdateArgs{UserState: active, IconFileID: optional.From(icon)}, []string{event.UserActivated, event.UserUpdated}},
		{"deactivate", UpdateArgs{UserState: optional.From(model.UserAccountStatusDeactivated)}, []string{event.UserUpdated}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := hub.New()
			defer h.Close()
			sub := h.Subscribe(4, event.UserUpdated, event.UserIconUpdated, event.UserActivated)
			r := mock_repository.NewMockUserRepository(gomock.NewController(t))
			tx := &testutils.TransactionManager{}
			users := NewService(testutils.EmptyTestRepository{UserRepository: r}, tx, h)
			updated := &model.User{ID: id, Status: tc.args.UserState.V}
			err := tx.WithinTransaction(t.Context(), func(ctx context.Context) error {
				r.EXPECT().UpdateUser(ctx, id, repository.UpdateUserArgs(tc.args)).Return(updated, nil)
				require.NoError(t, users.Update(ctx, id, tc.args))
				require.Empty(t, sub.Receiver)
				if tc.name != "empty" {
					r.EXPECT().InvalidateUserCache(id).Do(func(uuid.UUID) {
						require.Empty(t, sub.Receiver)
					})
				}
				return nil
			})
			require.NoError(t, err)
			require.Len(t, sub.Receiver, len(tc.topics))
			for _, topic := range tc.topics {
				msg := <-sub.Receiver
				require.Equal(t, topic, msg.Topic())
				switch topic {
				case event.UserActivated:
					require.Equal(t, updated, msg.Fields["user"])
				case event.UserIconUpdated:
					require.Equal(t, hub.Fields{"user_id": id, "file_id": icon}, msg.Fields)
				default:
					require.Equal(t, hub.Fields{"user_id": id}, msg.Fields)
				}
			}
		})
	}
}

func TestCommitFailure(t *testing.T) {
	h := hub.New()
	defer h.Close()
	sub := h.Subscribe(4, event.UserCreated, event.UserUpdated)
	r := mock_repository.NewMockUserRepository(gomock.NewController(t))
	tx := &testutils.TransactionManager{CommitErr: errors.New("commit failed")}
	users := NewService(testutils.EmptyTestRepository{UserRepository: r}, tx, h)
	u := &model.User{ID: uuid.Must(uuid.NewV7())}
	r.EXPECT().CreateUser(gomock.Any(), gomock.Any()).Return(u, nil)
	created, err := users.Create(t.Context(), CreateArgs{Name: "test"})
	require.ErrorIs(t, err, tx.CommitErr)
	require.Nil(t, created)
	r.EXPECT().UpdateUser(gomock.Any(), u.ID, gomock.Any()).Return(u, nil)
	err = users.Update(t.Context(), u.ID, UpdateArgs{DisplayName: optional.From("test")})
	require.ErrorIs(t, err, tx.CommitErr)
	require.Empty(t, sub.Receiver)
}
