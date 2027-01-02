// revive:disable-next-line FIXME: https://github.com/traPtitech/traQ/issues/2717
package utils

import (
	"context"
	"errors"

	vd "github.com/go-ozzo/ozzo-validation/v4"
	"github.com/gofrs/uuid"
	"github.com/labstack/echo/v5"

	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/router/consts"
	botevent "github.com/traPtitech/traQ/service/bot/event"
	"github.com/traPtitech/traQ/service/channel"
	userservice "github.com/traPtitech/traQ/service/user"
	"github.com/traPtitech/traQ/utils/optional"
)

type ctxKey int

const (
	usersKey ctxKey = iota
	channelsKey
)

func NewRequestValidateContext(c *echo.Context) context.Context {
	return context.WithValue(context.WithValue(c.Request().Context(), usersKey, c.Get(consts.KeyUserUsecase)), channelsKey, c.Get(consts.KeyChannelUsecase))
}

// IsPublicChannelID 公開チャンネルのUUIDである
var IsPublicChannelID = channelIDRule(func(ctx context.Context, cm channel.Usecase, id uuid.UUID) (bool, error) {
	return cm.IsPublicChannel(ctx, id), nil
})

// IsPublicOrThreadChannelID 公開チャンネルまたはスレッドチャンネルのUUIDである
var IsPublicOrThreadChannelID = channelIDRule(func(ctx context.Context, cm channel.Usecase, id uuid.UUID) (bool, error) {
	if cm.IsPublicChannel(ctx, id) {
		return true, nil
	}
	return cm.IsThreadChannel(ctx, id)
})

func channelIDRule(check func(context.Context, channel.Usecase, uuid.UUID) (bool, error)) vd.Rule {
	return vd.WithContext(func(ctx context.Context, value any) error {
		const errMessage = "invalid channel id"

		cm, ok := ctx.Value(channelsKey).(channel.Usecase)
		if !ok {
			return vd.NewInternalError(errors.New("this context didn't have ChannelUsecase"))
		}

		var id uuid.UUID
		switch v := value.(type) {
		case nil:
			return nil
		case uuid.UUID:
			id = v
		case optional.Of[uuid.UUID]:
			if !v.Valid {
				return nil
			}
			id = v.V
		case string:
			id = uuid.FromStringOrNil(v)
		case []byte:
			id = uuid.FromBytesOrNil(v)
		default:
			return errors.New(errMessage)
		}

		valid, err := check(ctx, cm, id)
		if err != nil {
			if errors.Is(err, channel.ErrChannelNotFound) {
				return errors.New(errMessage)
			}
			return vd.NewInternalError(err)
		}
		if !valid {
			return errors.New(errMessage)
		}
		return nil
	})
}

// IsActiveHumanUserID アカウントが有効な一般ユーザーのUUIDである
var IsActiveHumanUserID = userIDRule((*userservice.Usecase).IsActiveHuman)

// IsUserID ユーザーのUUIDである
var IsUserID = userIDRule((*userservice.Usecase).Exists)

// IsNotWebhookUserID WebhookのユーザーIDではない
var IsNotWebhookUserID = userIDRule(func(users *userservice.Usecase, ctx context.Context, id uuid.UUID) (bool, error) {
	webhook, err := users.IsWebhook(ctx, id)
	return !webhook, err
})

func userIDRule(check func(*userservice.Usecase, context.Context, uuid.UUID) (bool, error)) vd.Rule {
	return vd.WithContext(func(ctx context.Context, value any) error {
		users, ok := ctx.Value(usersKey).(*userservice.Usecase)
		if !ok || users == nil {
			return vd.NewInternalError(errors.New("missing user service"))
		}
		var id uuid.UUID
		switch v := value.(type) {
		case nil:
			return nil
		case uuid.UUID:
			id = v
		case optional.Of[uuid.UUID]:
			if !v.Valid {
				return nil
			}
			id = v.V
		case string:
			id = uuid.FromStringOrNil(v)
		case []byte:
			id = uuid.FromBytesOrNil(v)
		default:
			return errors.New("invalid user id")
		}
		valid, err := check(users, ctx, id)
		if err != nil {
			return vd.NewInternalError(err)
		}
		if !valid {
			return errors.New("invalid user id")
		}
		return nil
	})
}

// IsValidBotEvents 有効なBOTイベントのセットである
var IsValidBotEvents = vd.By(func(value interface{}) error {
	s, ok := value.(model.BotEventTypes)
	if !ok || s == nil {
		return nil
	}
	for v := range s {
		if !botevent.Types.Contains(v) {
			return errors.New("must be valid bot event type")
		}
	}
	return nil
})
