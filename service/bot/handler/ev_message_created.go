package handler

import (
	"context"
	"fmt"
	"time"

	"github.com/gofrs/uuid"
	"github.com/leandro-lugaresi/hub"
	"go.uber.org/zap"

	"github.com/traPtitech/traQ/event"
	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/repository"
	botevent "github.com/traPtitech/traQ/service/bot/event"
	"github.com/traPtitech/traQ/service/bot/event/payload"
	"github.com/traPtitech/traQ/utils/optional"
	"github.com/traPtitech/traQ/utils/set"
)

func MessageCreated(ctx Context, datetime time.Time, _ string, fields hub.Fields) error {
	p := event.MustPayload[event.MessageCreatedPayload](fields)
	m := p.Message
	parsed := p.ParseResult

	var ch *model.Channel
	if p.Thread != nil {
		ch = p.Thread.Channel
	} else {
		var err error
		ch, err = ctx.CM().GetChannel(context.Background(), m.ChannelID)
		if err != nil {
			return fmt.Errorf("failed to GetChannel: %w", err)
		}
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
		if bot == nil || !bot.SubscribeEvents.Contains(botevent.DirectMessageCreated) {
			return nil
		}

		if err := ctx.Unicast(
			botevent.DirectMessageCreated,
			payload.MakeDirectMessageCreated(datetime, m, user, parsed),
			bot,
		); err != nil {
			return fmt.Errorf("failed to unicast: %w", err)
		}
	} else {
		// 購読BOT
		ev := botevent.MessageCreated
		if p.Thread != nil {
			ev = botevent.ThreadMessageCreated
		}
		bots, err := ctx.GetChannelBots(m.ChannelID, ev)
		if err != nil {
			return fmt.Errorf("failed to GetChannelBots: %w", err)
		}

		// メンションBOT
		mentions := set.UUIDSetFromArray(parsed.Mentions)
		for gid := range set.UUIDSetFromArray(parsed.GroupMentions) {
			members, err := ctx.R().GetUserIDs(context.Background(), repository.UsersQuery{IsBot: optional.From(true)}.GMemberOf(gid))
			if err != nil {
				ctx.L().Error("failed to GetUserIDs", zap.Error(err), zap.Stringer("groupId", gid))
				continue
			}
			mentions.Add(members...)
		}
		for uid := range mentions {
			b, err := ctx.GetBotByBotUserID(uid)
			if err != nil {
				ctx.L().Error("failed to GetBotByBotUserID", zap.Error(err))
				continue
			}
			if b == nil {
				continue
			}
			if b.SubscribeEvents.Contains(botevent.MentionMessageCreated) {
				bots = append(bots, b)
			}
		}

		bots = filterBotUserIDNotEquals(bots, m.UserID)
		if len(bots) == 0 {
			return nil
		}

		if p.Thread != nil {
			thread, loadErr := makeThreadPayload(ctx, p.Thread)
			if loadErr != nil {
				return loadErr
			}
			err = ctx.Multicast(ev, payload.MakeThreadMessageCreated(datetime, thread, m, user, parsed), bots)
		} else {
			err = ctx.Multicast(ev, payload.MakeMessageCreated(datetime, m, user, parsed), bots)
		}
		if err != nil {
			return fmt.Errorf("failed to multicast: %w", err)
		}
	}
	return nil
}

func filterBotUserIDNotEquals(bots []*model.Bot, id uuid.UUID) []*model.Bot {
	result := make([]*model.Bot, 0, len(bots))
	for _, bot := range bots {
		if bot.BotUserID != id {
			result = append(result, bot)
		}
	}
	return result
}
