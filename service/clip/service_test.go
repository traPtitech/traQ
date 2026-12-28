package clip

import (
	"context"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/leandro-lugaresi/hub"
	"github.com/stretchr/testify/require"

	"github.com/traPtitech/traQ/event"
	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/repository"
	"github.com/traPtitech/traQ/testutils"
)

type clipStore struct {
	repository.ClipRepository
}

func (clipStore) AddClipFolderMessage(_ context.Context, folderID, messageID uuid.UUID) (*model.ClipFolderMessage, uuid.UUID, error) {
	return &model.ClipFolderMessage{
		FolderID: folderID, MessageID: messageID,
		Message: model.Message{
			ID: messageID, Stamps: []model.MessageStamp{{Count: 1}},
			Pin:    &model.Pin{MessageID: messageID},
			Thread: &model.Thread{MessageID: messageID},
		},
	}, uuid.Must(uuid.NewV7()), nil
}

func TestAddMessageSnapshotsPayload(t *testing.T) {
	h := hub.New()
	defer h.Close()
	sub := h.Subscribe(1, event.ClipFolderMessageAdded)
	tx := &testutils.TransactionManager{}
	s := NewService(clipStore{}, tx, h)
	folderID, id := uuid.Must(uuid.NewV7()), uuid.Must(uuid.NewV7())
	err := tx.WithinTransaction(t.Context(), func(ctx context.Context) error {
		clip, err := s.AddMessage(ctx, folderID, id)
		require.NoError(t, err)
		clip.Message.Stamps[0].Count = 2
		clip.Message.Pin.MessageID = uuid.Nil
		clip.Message.Thread.MessageID = uuid.Nil
		require.Empty(t, sub.Receiver)
		return nil
	})
	require.NoError(t, err)
	require.Len(t, sub.Receiver, 1)
	msg := event.MustPayload[event.ClipFolderMessageAddedPayload]((<-sub.Receiver).Fields).ClipFolderMessage.Message
	require.Equal(t, 1, msg.Stamps[0].Count)
	require.Equal(t, id, msg.Pin.MessageID)
	require.Equal(t, id, msg.Thread.MessageID)
}
