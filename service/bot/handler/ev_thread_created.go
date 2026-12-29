package handler

import (
	"fmt"
	"time"

	"github.com/leandro-lugaresi/hub"

	"github.com/traPtitech/traQ/event"
	botevent "github.com/traPtitech/traQ/service/bot/event"
	"github.com/traPtitech/traQ/service/bot/event/payload"
)

func ThreadCreated(ctx Context, datetime time.Time, _ string, fields hub.Fields) error {
	p := event.MustPayload[event.ThreadCreatedPayload](fields)
	bots, err := ctx.GetBots(botevent.ThreadCreated)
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
		botevent.ThreadCreated,
		payload.MakeThreadCreated(datetime, thread),
		bots,
	); err != nil {
		return fmt.Errorf("failed to multicast: %w", err)
	}
	return nil
}
