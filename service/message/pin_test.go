package message

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"github.com/golang/mock/gomock"
	"github.com/leandro-lugaresi/hub"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/traPtitech/traQ/event"
	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/repository"
	"github.com/traPtitech/traQ/service/channel/mock_channel"
	"github.com/traPtitech/traQ/testutils"
)

func TestManager_ListPins(t *testing.T) {
	t.Parallel()
	m, _, repo, _ := setupM(gomock.NewController(t))
	channelID := uuid.Must(uuid.NewV7())
	pins := []*model.Pin{{MessageID: uuid.Must(uuid.NewV7())}}
	repo.MockPinRepository.EXPECT().GetPinnedMessageByChannelID(t.Context(), channelID).Return(pins, nil)

	got, err := m.ListPins(t.Context(), channelID)
	require.NoError(t, err)
	assert.Equal(t, pins, got)
}

func TestManager_PinAfterCommit(t *testing.T) {
	t.Parallel()
	for _, op := range []string{"Pin", "Unpin"} {
		for _, rollback := range []bool{false, true} {
			name := op + "/commit"
			if rollback {
				name = op + "/rollback"
			}
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				ctrl := gomock.NewController(t)
				repo := NewMockRepo(ctrl)
				cm := mock_channel.NewMockManager(ctrl)
				tx := &testutils.TransactionManager{}
				h := hub.New()
				defer h.Close()
				events := h.Subscribe(4, event.MessagePinned, event.MessageUnpinned).Receiver
				m, err := NewMessageManager(repo, cm, zap.NewNop(), tx, h, NewCache(repo))
				require.NoError(t, err)

				id, channelID, userID := uuid.Must(uuid.NewV7()), uuid.Must(uuid.NewV7()), uuid.Must(uuid.NewV7())
				msg := &model.Message{ID: id, ChannelID: channelID}
				createdAt := time.Now().Add(-time.Hour)
				pin := &model.Pin{MessageID: id, Message: *msg, CreatedAt: createdAt}
				topic, kind := event.MessagePinned, model.ChannelEventPinAdded
				if op == "Unpin" {
					msg.Pin = pin
					topic, kind = event.MessageUnpinned, model.ChannelEventPinRemoved
				}

				// 共有キャッシュが残っていても TX 内で再取得する。
				repo.MockMessageRepository.EXPECT().GetMessageByID(gomock.Any(), id).Return(msg, nil)
				cached, err := m.Get(t.Context(), id)
				require.NoError(t, err)
				abort := errors.New("outer transaction aborted")
				err = tx.WithinTransaction(t.Context(), func(ctx context.Context) error {
					repo.MockMessageRepository.EXPECT().GetMessageByID(ctx, id).Return(msg, nil)
					cm.EXPECT().IsArchivedChannel(ctx, channelID).Return(false, nil)
					if op == "Pin" {
						repo.MockPinRepository.EXPECT().GetPinnedMessageByChannelID(ctx, channelID).Return(nil, nil)
						repo.MockPinRepository.EXPECT().PinMessage(ctx, id, userID).Return(pin, nil)
						got, err := m.Pin(ctx, id, userID)
						require.NoError(t, err)
						require.Equal(t, pin, got)
						// 呼び出し元が戻り値を書き換えても、通知と履歴の内容は変わらない。
						*got = model.Pin{}
					} else {
						repo.MockPinRepository.EXPECT().UnpinMessage(ctx, id).Return(pin, nil)
						require.NoError(t, m.Unpin(ctx, id, userID))
					}

					require.NoError(t, m.Wait(t.Context()))
					require.Empty(t, events)
					got, err := m.Get(t.Context(), id)
					require.NoError(t, err)
					require.Same(t, cached, got)
					if rollback {
						return abort
					}
					detail := model.ChannelEventDetail{"userId": userID, "messageId": id}
					timestamp := gomock.Eq(createdAt)
					if op == "Unpin" {
						timestamp = gomock.Not(createdAt)
					}
					repo.MockChannelRepository.EXPECT().RecordChannelEvent(gomock.Any(), channelID, kind, detail, timestamp).Return(nil)
					return nil
				})
				require.NoError(t, m.Wait(t.Context()))
				if rollback {
					require.ErrorIs(t, err, abort)
					assert.Empty(t, events)
					got, err := m.Get(t.Context(), id)
					require.NoError(t, err)
					assert.Same(t, cached, got)
					return
				}
				require.NoError(t, err)
				require.Len(t, events, 1)
				e := <-events
				assert.Equal(t, topic, e.Name)
				assert.Equal(t, hub.Fields{"message_id": id, "channel_id": channelID}, e.Fields)
				repo.MockMessageRepository.EXPECT().GetMessageByID(gomock.Any(), id).Return(msg, nil)
				got, err := m.Get(t.Context(), id)
				require.NoError(t, err)
				assert.NotSame(t, cached, got)
			})
		}
	}
}

func TestManager_PinFailures(t *testing.T) {
	t.Parallel()
	commitErr := errors.New("commit failed")
	for _, tc := range []struct {
		name      string
		unpin     bool
		writeErr  error
		commitErr error
		want      error
	}{
		{name: "pin duplicate", writeErr: repository.ErrAlreadyExists, want: ErrAlreadyExists},
		{name: "pin not found", writeErr: repository.ErrNotFound, want: ErrNotFound},
		{name: "unpin not found", unpin: true, writeErr: repository.ErrNotFound, want: ErrNotFound},
		{name: "pin commit failed", commitErr: commitErr, want: commitErr},
		{name: "unpin commit failed", unpin: true, commitErr: commitErr, want: commitErr},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ctrl := gomock.NewController(t)
			repo := NewMockRepo(ctrl)
			cm := mock_channel.NewMockManager(ctrl)
			h := hub.New()
			defer h.Close()
			events := h.Subscribe(4, event.MessagePinned, event.MessageUnpinned).Receiver
			tx := &testutils.TransactionManager{CommitErr: tc.commitErr}
			m, err := NewMessageManager(repo, cm, zap.NewNop(), tx, h, NewCache(repo))
			require.NoError(t, err)
			id, channelID, userID := uuid.Must(uuid.NewV7()), uuid.Must(uuid.NewV7()), uuid.Must(uuid.NewV7())
			msg := &model.Message{ID: id, ChannelID: channelID}
			pin := &model.Pin{MessageID: id, Message: *msg}
			if tc.unpin {
				msg.Pin = pin
			}

			repo.MockMessageRepository.EXPECT().GetMessageByID(gomock.Any(), id).Return(msg, nil).Times(2)
			cached, err := m.Get(t.Context(), id)
			require.NoError(t, err)
			cm.EXPECT().IsArchivedChannel(gomock.Any(), channelID).Return(false, nil)
			if tc.unpin {
				repo.MockPinRepository.EXPECT().UnpinMessage(gomock.Any(), id).Return(pin, tc.writeErr)
				err = m.Unpin(t.Context(), id, userID)
			} else {
				repo.MockPinRepository.EXPECT().GetPinnedMessageByChannelID(gomock.Any(), channelID).Return(nil, nil)
				repo.MockPinRepository.EXPECT().PinMessage(gomock.Any(), id, userID).Return(pin, tc.writeErr)
				var got *model.Pin
				got, err = m.Pin(t.Context(), id, userID)
				assert.Nil(t, got)
			}
			assert.ErrorIs(t, err, tc.want)
			require.NoError(t, m.Wait(t.Context()))
			assert.Empty(t, events)
			got, err := m.Get(t.Context(), id)
			require.NoError(t, err)
			assert.Same(t, cached, got)
		})
	}
}

func TestManager_PinLimit(t *testing.T) {
	t.Parallel()
	m, cm, repo, _ := setupM(gomock.NewController(t))
	msg := &model.Message{ID: uuid.Must(uuid.NewV7()), ChannelID: uuid.Must(uuid.NewV7())}
	repo.MockMessageRepository.EXPECT().GetMessageByID(gomock.Any(), msg.ID).Return(msg, nil)
	cm.EXPECT().IsArchivedChannel(gomock.Any(), msg.ChannelID).Return(false, nil)
	repo.MockPinRepository.EXPECT().GetPinnedMessageByChannelID(gomock.Any(), msg.ChannelID).Return(make([]*model.Pin, PinLimit), nil)

	pin, err := m.Pin(t.Context(), msg.ID, uuid.Must(uuid.NewV7()))
	assert.Nil(t, pin)
	assert.ErrorIs(t, err, ErrPinLimitExceeded)
}
