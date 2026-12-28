package handler

import (
	"context"
	"fmt"
	"time"

	"github.com/leandro-lugaresi/hub"

	"github.com/traPtitech/traQ/event"
	"github.com/traPtitech/traQ/model"
	botevent "github.com/traPtitech/traQ/service/bot/event"
	"github.com/traPtitech/traQ/service/bot/event/payload"
	"github.com/traPtitech/traQ/utils/jsonutil"
)

func BotPingRequest(ctx Context, datetime time.Time, _ string, fields hub.Fields) error {
	bot := event.MustPayload[event.BotPingRequestPayload](fields).Bot

	buf, err := jsonutil.Marshal(payload.MakePing(datetime))
	if err != nil {
		return err
	}

	state := model.BotPaused
	if ctx.D().Send(bot, botevent.Ping, buf) {
		state = model.BotActive
	}
	if err := ctx.ChangeState(context.Background(), bot.ID, state); err != nil {
		return fmt.Errorf("failed to ChangeBotState: %w", err)
	}
	return nil
}
