package handler

import (
	"context"
	"errors"
	"fmt"

	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/repository"
	"github.com/traPtitech/traQ/service/bot/event/payload"
)

func loadThread(ctx Context, ch *model.Channel) (payload.Thread, error) {
	th, err := ctx.R().GetThread(context.Background(), ch.ID)
	if err != nil {
		return payload.Thread{}, fmt.Errorf("failed to GetThread: %w", err)
	}
	th.Channel = ch
	return makeThreadPayload(ctx, th)
}

func makeThreadPayload(ctx Context, th *model.Thread) (payload.Thread, error) {
	creator, err := ctx.R().GetUser(context.Background(), th.Channel.CreatorID, false)
	if err != nil && !errors.Is(err, repository.ErrNotFound) {
		return payload.Thread{}, fmt.Errorf("failed to GetUser: %w", err)
	}
	return payload.MakeThread(th, creator), nil
}
