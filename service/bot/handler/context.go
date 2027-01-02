//go:generate mockgen -source=$GOFILE -destination=mock_$GOPACKAGE/mock_$GOFILE
package handler

import (
	"context"

	"github.com/gofrs/uuid"
	"go.uber.org/zap"

	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/repository"
	botevent "github.com/traPtitech/traQ/service/bot/event"
	"github.com/traPtitech/traQ/service/channel"
)

type Context interface {
	ChangeState(ctx context.Context, id uuid.UUID, state model.BotState) error
	CM() channel.Resolver
	R() repository.Repository
	L() *zap.Logger
	D() botevent.Dispatcher

	Unicast(ev model.BotEventType, payload interface{}, target *model.Bot) error
	Multicast(ev model.BotEventType, payload interface{}, targets []*model.Bot) error

	GetBot(id uuid.UUID) (*model.Bot, error)
	GetBotByBotUserID(uid uuid.UUID) (*model.Bot, error)
	GetBots(event model.BotEventType) ([]*model.Bot, error)
	GetChannelBots(cid uuid.UUID, event model.BotEventType) ([]*model.Bot, error)
}
