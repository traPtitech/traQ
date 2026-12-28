package handler

import (
	"context"
	"fmt"
	"time"

	"github.com/gofrs/uuid"
	"github.com/leandro-lugaresi/hub"

	"github.com/traPtitech/traQ/event"
	botevent "github.com/traPtitech/traQ/service/bot/event"
	"github.com/traPtitech/traQ/service/bot/event/payload"
	"github.com/traPtitech/traQ/utils/message"
)

func MessageUpdated(ctx Context, datetime time.Time, _ string, fields hub.Fields) error {
	m := event.MustPayload[event.MessageUpdatedPayload](fields).Message
	parsed := message.Parse(m.Text)

	ch, err := ctx.CM().GetChannel(context.Background(), m.ChannelID)
	if err != nil {
		return fmt.Errorf("failed to GetChannel: %w", err)
	}

	user, err := ctx.R().GetUser(context.Background(), m.UserID, false)
	if err != nil {
		return fmt.Errorf("failed to GetUser: %w", err)
	}

	if ch.IsDMChannel() {
		ids, err := ctx.CM().GetDMChannelMembers(context.Background(), ch.ID)
		if err != nil {
			return fmt.Errorf("failed to GetDMChannelMembers: %w", err)
		}

		var id uuid.UUID
		for _, v := range ids {
			if v != m.UserID {
				id = v
				break
			}
		}

		bot, err := ctx.GetBotByBotUserID(id)
		if err != nil {
			return fmt.Errorf("failed to GetBotByBotUserID: %w", err)
		}
		if bot == nil || !bot.SubscribeEvents.Contains(botevent.DirectMessageUpdated) {
			return nil
		}

		if err := ctx.Unicast(
			botevent.DirectMessageUpdated,
			payload.MakeDirectMessageUpdated(datetime, m, user, parsed),
			bot,
		); err != nil {
			return fmt.Errorf("failed to unicast: %w", err)
		}
	} else {
		// 購読BOT
		ev := botevent.MessageUpdated
		if ch.IsThread() {
			ev = botevent.ThreadMessageUpdated
		}
		bots, err := ctx.GetChannelBots(m.ChannelID, ev)
		if err != nil {
			return fmt.Errorf("failed to GetChannelBots: %w", err)
		}

		// ev_message_created.go で定義済み
		bots = filterBotUserIDNotEquals(bots, m.UserID)
		if len(bots) == 0 {
			return nil
		}

		if ev == botevent.ThreadMessageUpdated {
			thread, loadErr := loadThread(ctx, ch)
			if loadErr != nil {
				return loadErr
			}
			err = ctx.Multicast(ev, payload.MakeThreadMessageUpdated(datetime, thread, m, user, parsed), bots)
		} else {
			err = ctx.Multicast(ev, payload.MakeMessageUpdated(datetime, m, user, parsed), bots)
		}
		if err != nil {
			return fmt.Errorf("failed to multicast: %w", err)
		}
	}
	return nil
}
