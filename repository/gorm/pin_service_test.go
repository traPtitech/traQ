package gorm

import (
	"context"
	"errors"
	"testing"

	"github.com/leandro-lugaresi/hub"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/traPtitech/traQ/event"
	"github.com/traPtitech/traQ/repository"
	"github.com/traPtitech/traQ/service/channel"
	"github.com/traPtitech/traQ/service/message"
)

// Pin と Unpin を別々に呼んでも、外側の TX で行った変更を参照できることを確認する。
func TestPinServiceWithinTransaction(t *testing.T) {
	r, _, _, user, ch := setupWithUserAndChannel(t, common2, false)
	msg := mustMakeMessage(t, r, user.GetID(), ch.ID)
	tx := NewTransactionManager(getDB(r))
	h := hub.New()
	defer h.Close()
	sub := h.Subscribe(8, event.MessagePinned, event.MessageUnpinned)
	cache := message.NewCache(r)
	cm, err := channel.InitChannelManager(r, zap.NewNop(), tx, h, cache)
	require.NoError(t, err)
	mm, err := message.NewMessageManager(r, cm, zap.NewNop(), tx, h, cache)
	require.NoError(t, err)

	ctx := t.Context()
	// キャッシュに未ピン状態が残ったままでも、TX 内では最新の状態を使う。
	_, err = mm.Get(ctx, msg.ID)
	require.NoError(t, err)
	rollback := errors.New("rollback outer transaction")
	err = tx.WithinTransaction(ctx, func(inner context.Context) error {
		_, err := mm.Pin(inner, msg.ID, user.GetID())
		require.NoError(t, err)
		inside, err := mm.Get(inner, msg.ID)
		require.NoError(t, err)
		require.NotNil(t, inside.GetPin())
		outside, err := mm.Get(ctx, msg.ID)
		require.NoError(t, err)
		require.Nil(t, outside.GetPin())
		require.Empty(t, sub.Receiver)
		return rollback
	})
	require.ErrorIs(t, err, rollback)
	require.NoError(t, mm.Wait(ctx))
	require.Empty(t, sub.Receiver)
	history, _, err := r.GetChannelEvents(ctx, repository.ChannelEventsQuery{Channel: ch.ID})
	require.NoError(t, err)
	require.Empty(t, history)

	err = tx.WithinTransaction(ctx, func(inner context.Context) error {
		_, err := mm.Pin(inner, msg.ID, user.GetID())
		require.NoError(t, err)
		require.NoError(t, mm.Unpin(inner, msg.ID, user.GetID()))
		require.Empty(t, sub.Receiver)
		return nil
	})
	require.NoError(t, err)
	require.NoError(t, mm.Wait(ctx))
	require.Len(t, sub.Receiver, 2)
	require.Equal(t, event.MessagePinned, (<-sub.Receiver).Name)
	require.Equal(t, event.MessageUnpinned, (<-sub.Receiver).Name)
	pins, err := r.GetPinnedMessageByChannelID(ctx, ch.ID)
	require.NoError(t, err)
	require.Empty(t, pins)
}
