package gorm

import (
	"context"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/repository"
	"github.com/traPtitech/traQ/service/channel"
	"github.com/traPtitech/traQ/service/message"
)

// Repository tests exercise individual writes in a real transaction.
// Event assertions go through the corresponding application service.
type testWrites struct{ r repository.Repository }

func writes(r repository.Repository) testWrites { return testWrites{r} }

func (w testWrites) run(ctx context.Context, fn func(context.Context) error) error {
	return NewTxManager(getDB(w.r)).WithinTransaction(ctx, fn)
}

func channelsForTest(t *testing.T, r repository.Repository) channel.Usecase {
	t.Helper()
	cm, err := channel.NewUsecase(r, NewTxManager(getDB(r)), zap.NewNop(), eventBus(t, r))
	require.NoError(t, err)
	t.Cleanup(cm.Wait)
	return cm
}

func messagesForTest(t *testing.T, r repository.Repository) message.Usecase {
	t.Helper()
	mm := message.NewUsecase(r, NewTxManager(getDB(r)), zap.NewNop(), eventBus(t, r))
	return mm
}

func (w testWrites) CreateChannel(ctx context.Context, ch model.Channel) (result *model.Channel, err error) {
	err = w.run(ctx, func(ctx context.Context) error {
		result, err = w.r.CreateChannel(ctx, ch)
		return err
	})
	return
}

func (w testWrites) UpdateChannel(ctx context.Context, id uuid.UUID, args repository.UpdateChannelArgs) (result *model.Channel, err error) {
	err = w.run(ctx, func(ctx context.Context) error {
		result, err = w.r.UpdateChannel(ctx, id, args)
		return err
	})
	return
}

func (w testWrites) UpdateThread(ctx context.Context, id uuid.UUID, args repository.UpdateThreadArgs) (result *model.Thread, err error) {
	err = w.run(ctx, func(ctx context.Context) error {
		result, err = w.r.UpdateThread(ctx, id, args)
		return err
	})
	return
}

func (w testWrites) ArchiveChannels(ctx context.Context, ids []uuid.UUID) (result []*model.Channel, err error) {
	err = w.run(ctx, func(ctx context.Context) error {
		result, err = w.r.ArchiveChannels(ctx, ids)
		return err
	})
	return
}

func (w testWrites) CreateThread(ctx context.Context, ch model.Channel, th model.Thread) (*model.Thread, error) {
	var result *repository.CreatedThread
	err := w.run(ctx, func(ctx context.Context) error {
		var err error
		result, err = w.r.CreateThread(ctx, ch, th)
		return err
	})
	if err != nil {
		return nil, err
	}
	return result.Thread, nil
}

func (w testWrites) CreateMessage(ctx context.Context, userID, channelID uuid.UUID, text string) (*model.Message, error) {
	var result *repository.CreatedMessage
	err := w.run(ctx, func(ctx context.Context) error {
		var err error
		result, err = w.r.CreateMessage(ctx, userID, channelID, text)
		return err
	})
	if err != nil {
		return nil, err
	}
	return result.Message, nil
}

func (w testWrites) UpdateMessage(ctx context.Context, id uuid.UUID, text string) error {
	return w.run(ctx, func(ctx context.Context) error {
		_, err := w.r.UpdateMessage(ctx, id, text)
		return err
	})
}

func (w testWrites) ReadChannel(ctx context.Context, query repository.ReadChannelQuery) error {
	return w.run(ctx, func(ctx context.Context) error {
		_, err := w.r.ReadChannel(ctx, query)
		return err
	})
}

func (w testWrites) DeleteMessage(ctx context.Context, id uuid.UUID) error {
	return w.run(ctx, func(ctx context.Context) error {
		_, err := w.r.DeleteMessage(ctx, id)
		return err
	})
}

func (w testWrites) PinMessage(ctx context.Context, id, userID uuid.UUID) (result *model.Pin, err error) {
	err = w.run(ctx, func(ctx context.Context) error {
		result, err = w.r.PinMessage(ctx, id, userID)
		return err
	})
	return
}

func (w testWrites) UnpinMessage(ctx context.Context, id uuid.UUID) (result *model.Pin, err error) {
	err = w.run(ctx, func(ctx context.Context) error {
		result, err = w.r.UnpinMessage(ctx, id)
		return err
	})
	return
}

func (w testWrites) AddStampToMessage(ctx context.Context, id, stampID, userID uuid.UUID, count int) (result *model.MessageStamp, err error) {
	err = w.run(ctx, func(ctx context.Context) error {
		result, err = w.r.AddStampToMessage(ctx, id, stampID, userID, count)
		return err
	})
	return
}

func (w testWrites) RemoveStampsFromMessage(ctx context.Context, id, stampID uuid.UUID, userIDs []uuid.UUID) error {
	return w.run(ctx, func(ctx context.Context) error {
		_, err := w.r.RemoveStampsFromMessage(ctx, id, stampID, userIDs)
		return err
	})
}

func (w testWrites) ChangeChannelSubscription(ctx context.Context, id uuid.UUID, args repository.ChangeChannelSubscriptionArgs) (on, off []uuid.UUID, err error) {
	err = w.run(ctx, func(ctx context.Context) error {
		on, off, err = w.r.ChangeChannelSubscription(ctx, id, args)
		return err
	})
	return
}

func (w testWrites) ChangeThreadSubscription(ctx context.Context, id uuid.UUID, args repository.ChangeChannelSubscriptionArgs) (on, off []uuid.UUID, err error) {
	err = w.run(ctx, func(ctx context.Context) error {
		on, off, _, err = w.r.ChangeThreadSubscription(ctx, id, args)
		return err
	})
	return
}
