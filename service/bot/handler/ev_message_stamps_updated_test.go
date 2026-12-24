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
	"github.com/traPtitech/traQ/service/bot/handler/mock_handler"
)

func TestMessageStampsUpdated(t *testing.T) {
	t.Parallel()

	b := &model.Bot{
		ID:              uuid.NewV3(uuid.Nil, "b"),
		BotUserID:       uuid.NewV3(uuid.Nil, "bu"),
		SubscribeEvents: model.BotEventTypesFromArray([]string{botevent.BotMessageStampsUpdated.String()}),
		State:           model.BotActive,
	}

	t.Run("success", func(t *testing.T) {
		t.Parallel()
		ctrl := gomock.NewController(t)
		handlerCtx := mock_handler.NewMockContext(ctrl)

		registerBot(t, handlerCtx, b)

		m := &model.Message{
			ID:     uuid.NewV3(uuid.Nil, "m"),
			UserID: uuid.NewV3(uuid.Nil, "bu"),
			Stamps: []model.MessageStamp{},
		}
		et := time.Now()

		expectUnicast(handlerCtx, botevent.BotMessageStampsUpdated, payload.MakeBotMessageStampsUpdated(et, m.ID, m.Stamps), b)
		assert.NoError(t, MessageStampsUpdated(handlerCtx, et, event.MessageStampsUpdated, hub.Fields{
			"message":    m,
			"message_id": m.ID,
		}))
	})

	t.Run("not subscribe BotMessageStampsUpdated", func(t *testing.T) {
		t.Parallel()
		ctrl := gomock.NewController(t)
		handlerCtx := mock_handler.NewMockContext(ctrl)

		b := &model.Bot{
			ID:              uuid.NewV3(uuid.Nil, "b"),
			BotUserID:       uuid.NewV3(uuid.Nil, "bu"),
			SubscribeEvents: model.BotEventTypesFromArray([]string{botevent.MessageCreated.String()}),
			State:           model.BotActive,
		}
		registerBot(t, handlerCtx, b)

		m := &model.Message{
			ID:     uuid.NewV3(uuid.Nil, "m"),
			UserID: b.BotUserID,
			Stamps: []model.MessageStamp{},
		}
		et := time.Now()

		assert.NoError(t, MessageStampsUpdated(handlerCtx, et, event.MessageStampsUpdated, hub.Fields{
			"message":    m,
			"message_id": m.ID,
		}))
	})
}
