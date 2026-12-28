package star

import (
	"errors"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/leandro-lugaresi/hub"
	"github.com/stretchr/testify/require"

	"github.com/traPtitech/traQ/event"
	"github.com/traPtitech/traQ/testutils"
)

func TestCommitFailureSkipsEvents(t *testing.T) {
	h := hub.New()
	defer h.Close()
	sub := h.Subscribe(2, event.ChannelStared, event.ChannelUnstared)
	tx := &testutils.TransactionManager{CommitErr: errors.New("commit failed")}
	s := NewService(testutils.NewTestRepository(), tx, h)
	uid, cid := uuid.Must(uuid.NewV7()), uuid.Must(uuid.NewV7())
	require.ErrorIs(t, s.Add(t.Context(), uid, cid), tx.CommitErr)
	require.ErrorIs(t, s.Remove(t.Context(), uid, cid), tx.CommitErr)
	require.Empty(t, sub.Receiver)
}
