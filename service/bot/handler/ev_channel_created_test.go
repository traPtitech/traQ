package handler

import (
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"github.com/golang/mock/gomock"
	"github.com/leandro-lugaresi/hub"
	"github.com/stretchr/testify/assert"

	"github.com/traPtitech/traQ/event"
	"github.com/traPtitech/traQ/model"
	botevent "github.com/traPtitech/traQ/service/bot/event"
	"github.com/traPtitech/traQ/service/bot/event/payload"
	"github.com/traPtitech/traQ/service/channel/mock_channel"
)

func TestChannelCreated(t *testing.T) {
	t.Parallel()

	b := &model.Bot{
		ID:              uuid.NewV3(uuid.Nil, "b"),
		BotUserID:       uuid.NewV3(uuid.Nil, "bu"),
		SubscribeEvents: model.BotEventTypesFromArray([]string{botevent.ChannelCreated.String()}),
		State:           model.BotActive,
	}
	u := &model.User{
		ID:   uuid.NewV3(uuid.Nil, "u"),
		Name: "testman",
	}
	ch := &model.Channel{
		ID:        uuid.NewV3(uuid.Nil, "c"),
		Name:      "test",
		Type:      model.ChannelTypePublic,
		CreatorID: u.ID,
	}

	t.Run("success", func(t *testing.T) {
		t.Parallel()
		ctrl := gomock.NewController(t)
		handlerCtx, cm, repo := setup(t, ctrl)
		tree := mock_channel.NewMockTree(ctrl)
		cm.EXPECT().PublicChannelTree(gomock.Any()).Return(tree).AnyTimes()
		tree.EXPECT().GetChannelPath(ch.ID).Return(ch.Name).AnyTimes()

		registerBot(t, handlerCtx, b)
		registerUser(repo, u)

		et := time.Now()

		expectMulticast(handlerCtx, botevent.ChannelCreated, payload.MakeChannelCreated(et, ch, ch.Name, u), []*model.Bot{b})
		assert.NoError(t, ChannelCreated(handlerCtx, et, event.ChannelCreated, hub.Fields{
			"channel_id": ch.ID,
			"channel":    ch,
			"private":    ch.IsDMChannel(),
		}))
	})

	t.Run("success (private channel)", func(t *testing.T) {
		t.Parallel()
		ctrl := gomock.NewController(t)
		handlerCtx, _, _ := setup(t, ctrl)

		pc := &model.Channel{
			ID:        uuid.NewV3(uuid.Nil, "pc"),
			Name:      "private channel",
			Type:      model.ChannelTypeDM,
			CreatorID: u.ID,
		}
		assert.NoError(t, ChannelCreated(handlerCtx, time.Now(), event.ChannelCreated, hub.Fields{
			"channel_id": pc.ID,
			"channel":    pc,
			"private":    pc.IsDMChannel(),
		}))
	})

}
