package stamppalette

import (
	"context"
	"errors"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/leandro-lugaresi/hub"
	"github.com/stretchr/testify/require"

	"github.com/traPtitech/traQ/event"
	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/repository"
	"github.com/traPtitech/traQ/testutils"
)

type paletteStore struct {
	repository.StampPaletteRepository
}

func (paletteStore) CreateStampPalette(_ context.Context, name, description string, stamps model.UUIDs, userID uuid.UUID) (*model.StampPalette, error) {
	return &model.StampPalette{ID: uuid.Must(uuid.NewV7()), Name: name, Description: description, Stamps: stamps, CreatorID: userID}, nil
}

func TestCreateCommitFailure(t *testing.T) {
	h := hub.New()
	defer h.Close()
	sub := h.Subscribe(1, event.StampPaletteCreated)
	tx := &testutils.TransactionManager{CommitErr: errors.New("commit failed")}
	s := NewService(paletteStore{}, tx, h)
	created, err := s.Create(t.Context(), "test", "", model.UUIDs{}, uuid.Must(uuid.NewV7()))
	require.ErrorIs(t, err, tx.CommitErr)
	require.Nil(t, created)
	require.Empty(t, sub.Receiver)
}
