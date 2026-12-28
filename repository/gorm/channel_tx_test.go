package gorm

import (
	"context"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"github.com/stretchr/testify/require"

	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/repository"
	"github.com/traPtitech/traQ/utils/optional"
	"github.com/traPtitech/traQ/utils/set"
)

func changeChannelSubscriptionInTx(ctx context.Context, r repository.Repository, id uuid.UUID, args repository.ChangeChannelSubscriptionArgs) (on, off []uuid.UUID, err error) {
	err = NewTransactionManager(getDB(r)).WithinTransaction(ctx, func(ctx context.Context) error {
		on, off, err = r.ChangeChannelSubscription(ctx, id, args)
		return err
	})
	return
}

func changeThreadSubscriptionInTx(ctx context.Context, r repository.Repository, id uuid.UUID, args repository.ChangeChannelSubscriptionArgs) (on, off []uuid.UUID, err error) {
	err = NewTransactionManager(getDB(r)).WithinTransaction(ctx, func(ctx context.Context) error {
		on, off, _, err = r.ChangeThreadSubscription(ctx, id, args)
		return err
	})
	return
}

func setThreadSubscriptionInTx(ctx context.Context, r repository.Repository, userID, id uuid.UUID, level int) error {
	return NewTransactionManager(getDB(r)).WithinTransaction(ctx, func(ctx context.Context) error {
		_, err := r.SetThreadSubscription(ctx, userID, id, level)
		return err
	})
}

func setThreadSubscriptionDefaultInTx(ctx context.Context, r repository.Repository, userID, id uuid.UUID, level int) error {
	return NewTransactionManager(getDB(r)).WithinTransaction(ctx, func(ctx context.Context) error {
		_, err := r.SetThreadSubscriptionDefault(ctx, userID, id, level)
		return err
	})
}

func createChannelInTx(ctx context.Context, r repository.Repository, ch model.Channel, members set.UUID, kind model.ChannelType) (result *model.Channel, err error) {
	err = NewTransactionManager(getDB(r)).WithinTransaction(ctx, func(ctx context.Context) error {
		result, err = r.CreateChannel(ctx, ch, members, kind)
		return err
	})
	return
}

func createThreadInTx(ctx context.Context, r repository.Repository, ch model.Channel, thread model.Thread) (result *model.Thread, err error) {
	err = NewTransactionManager(getDB(r)).WithinTransaction(ctx, func(ctx context.Context) error {
		creation, err := r.CreateThread(ctx, ch, thread)
		if err == nil {
			result = creation.Thread
		}
		return err
	})
	return
}

func updateChannelInTx(ctx context.Context, r repository.Repository, id uuid.UUID, args repository.UpdateChannelArgs) (result *model.Channel, err error) {
	err = NewTransactionManager(getDB(r)).WithinTransaction(ctx, func(ctx context.Context) error {
		result, err = r.UpdateChannel(ctx, id, args)
		return err
	})
	return
}

func updateThreadInTx(ctx context.Context, r repository.Repository, id uuid.UUID, args repository.UpdateThreadArgs) (result *model.Channel, err error) {
	err = NewTransactionManager(getDB(r)).WithinTransaction(ctx, func(ctx context.Context) error {
		result, err = r.UpdateThread(ctx, id, args)
		return err
	})
	return
}

func archiveChannelsInTx(ctx context.Context, r repository.Repository, ids []uuid.UUID) (result []*model.Channel, err error) {
	err = NewTransactionManager(getDB(r)).WithinTransaction(ctx, func(ctx context.Context) error {
		result, err = r.ArchiveChannels(ctx, ids)
		return err
	})
	return
}

func TestChannelWritesRequireTransaction(t *testing.T) {
	r, _, _, u, ch := setupWithUserAndChannel(t, common2, false)
	ctx := t.Context()
	msg := mustMakeMessage(t, r, u.GetID(), ch.ID)
	_, err := r.CreateChannel(ctx, model.Channel{Name: "child", ParentID: ch.ID}, nil, model.ChannelTypePublic)
	require.ErrorIs(t, err, repository.ErrTransactionRequired)
	_, err = r.CreateThread(ctx, model.Channel{Name: "thread", ParentID: ch.ID}, model.Thread{MessageID: msg.ID})
	require.ErrorIs(t, err, repository.ErrTransactionRequired)
	_, err = r.UpdateChannel(ctx, ch.ID, repository.UpdateChannelArgs{Topic: optional.From("topic")})
	require.ErrorIs(t, err, repository.ErrTransactionRequired)
	_, err = r.UpdateThread(ctx, ch.ID, repository.UpdateThreadArgs{Name: optional.From("other")})
	require.ErrorIs(t, err, repository.ErrTransactionRequired)
	_, err = r.ArchiveChannels(ctx, []uuid.UUID{ch.ID})
	require.ErrorIs(t, err, repository.ErrTransactionRequired)
	args := repository.ChangeChannelSubscriptionArgs{Subscription: map[uuid.UUID]model.ChannelSubscribeLevel{u.GetID(): 2}}
	_, _, err = r.ChangeChannelSubscription(ctx, ch.ID, args)
	require.ErrorIs(t, err, repository.ErrTransactionRequired)
	_, _, _, err = r.ChangeThreadSubscription(ctx, ch.ID, args)
	require.ErrorIs(t, err, repository.ErrTransactionRequired)
	_, err = r.SetThreadSubscription(ctx, u.GetID(), ch.ID, 2)
	require.ErrorIs(t, err, repository.ErrTransactionRequired)
	_, err = r.SetThreadSubscriptionDefault(ctx, u.GetID(), ch.ID, 2)
	require.ErrorIs(t, err, repository.ErrTransactionRequired)
	err = r.RecordChannelEvent(ctx, ch.ID, model.ChannelEventNameChanged, nil, time.Now())
	require.ErrorIs(t, err, repository.ErrTransactionRequired)
	stored, err := r.GetChannel(ctx, ch.ID)
	require.NoError(t, err)
	require.Equal(t, ch.Name, stored.Name)
	require.True(t, stored.IsVisible)
	require.Empty(t, stored.Topic)
	require.Zero(t, count(t, getDB(r).Model(&model.Channel{}).Where("parent_id = ?", ch.ID)))
}
