package handler

import (
	"fmt"
	"time"

	"github.com/leandro-lugaresi/hub"

	"github.com/traPtitech/traQ/event"
	botevent "github.com/traPtitech/traQ/service/bot/event"
	"github.com/traPtitech/traQ/service/bot/event/payload"
)

func ThreadUpdated(ctx Context, datetime time.Time, _ string, fields hub.Fields) error {
	p := event.MustPayload[event.ThreadUpdatedPayload](fields)
	bots, err := ctx.GetBots(botevent.ThreadUpdated)
	if err != nil {
		return fmt.Errorf("failed to GetBots: %w", err)
	}
	if len(bots) == 0 {
		return nil
	}

	thread, err := makeThreadPayload(ctx, p.Thread)
	if err != nil {
		return err
	}
	if err := ctx.Multicast(
		botevent.ThreadUpdated,
		payload.MakeThreadUpdated(datetime, thread),
		bots,
	); err != nil {
		return fmt.Errorf("failed to multicast: %w", err)
	}
	return nil
}
