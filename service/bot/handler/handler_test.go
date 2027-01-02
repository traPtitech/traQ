package handler

import (
	"testing"

	"github.com/gofrs/uuid"
	"github.com/golang/mock/gomock"
	"go.uber.org/zap"

	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/repository/mock_repository"
	"github.com/traPtitech/traQ/service/bot/handler/mock_handler"
	"github.com/traPtitech/traQ/service/channel/mock_channel"
	"github.com/traPtitech/traQ/testutils"
	"github.com/traPtitech/traQ/utils/random"
)

type Repo struct {
	*mock_repository.MockTagRepository
	*mock_repository.MockUserRepository
	*mock_repository.MockBotRepository
	testutils.EmptyTestRepository
}

func setup(_ *testing.T, ctrl *gomock.Controller) (*mock_handler.MockContext, *mock_channel.MockResolver, *Repo) {
	handlerCtx := mock_handler.NewMockContext(ctrl)
	cm := mock_channel.NewMockResolver(ctrl)

	repo := &Repo{
		MockTagRepository:  mock_repository.NewMockTagRepository(ctrl),
		MockUserRepository: mock_repository.NewMockUserRepository(ctrl),
		MockBotRepository:  mock_repository.NewMockBotRepository(ctrl),
	}

	handlerCtx.EXPECT().
		CM().
		Return(cm).
		AnyTimes()
	handlerCtx.EXPECT().
		L().
		Return(zap.NewNop()).
		AnyTimes()
	handlerCtx.EXPECT().
		R().
		Return(repo).
		AnyTimes()
	return handlerCtx, cm, repo
}

func registerBot(_ *testing.T, handlerCtx *mock_handler.MockContext, b *model.Bot) {
	handlerCtx.EXPECT().
		GetBot(b.ID).
		Return(b, nil).
		AnyTimes()
	handlerCtx.EXPECT().
		GetBotByBotUserID(b.BotUserID).
		Return(b, nil).
		AnyTimes()
	for event := range b.SubscribeEvents {
		handlerCtx.EXPECT().
			GetBots(event).
			Return([]*model.Bot{b}, nil).
			AnyTimes()
	}
}

func registerUser(repo *Repo, u *model.User) {
	repo.MockUserRepository.EXPECT().
		GetUser(gomock.Any(), u.ID, gomock.Any()).
		Return(u, nil).
		AnyTimes()
}

func registerChannel(cm *mock_channel.MockResolver, ch *model.Channel) {
	cm.EXPECT().
		GetChannel(gomock.Any(), ch.ID).
		Return(ch, nil).
		AnyTimes()
}

func registerTag(repo *Repo, t *model.Tag) {
	repo.MockTagRepository.EXPECT().
		GetTagByID(gomock.Any(), t.ID).
		Return(t, nil).
		AnyTimes()
}

func expectMulticast(handlerCtx *mock_handler.MockContext, ev model.BotEventType, payload interface{}, targets []*model.Bot) {
	handlerCtx.EXPECT().
		Multicast(ev, payload, targets).
		Times(1)
}

func expectUnicast(handlerCtx *mock_handler.MockContext, ev model.BotEventType, payload interface{}, target *model.Bot) {
	handlerCtx.EXPECT().
		Unicast(ev, payload, target).
		Times(1)
}

func createDMChannel(handlerCtx *mock_handler.MockContext, cm *mock_channel.MockResolver, repo *Repo, bot *model.Bot) (dmc *model.Channel, u *model.User) {
	dmc = &model.Channel{
		ID:        uuid.NewV3(uuid.Nil, "dm"),
		Name:      "dm_" + random.AlphaNumeric(17),
		IsVisible: true,
		Type:      model.ChannelTypeDM,
		ParentID:  uuid.FromStringOrNil("aaaaaaaa-aaaa-4aaa-aaaa-aaaaaaaaaaaa"),
	}
	u = &model.User{
		ID:     uuid.NewV3(uuid.Nil, "dmu"),
		Name:   "dm_member",
		Status: model.UserAccountStatusActive,
	}

	cm.EXPECT().
		GetChannel(gomock.Any(), dmc.ID).
		Return(dmc, nil).
		AnyTimes()
	cm.EXPECT().
		GetDMChannelMembers(gomock.Any(), dmc.ID).
		Return([]uuid.UUID{bot.BotUserID, u.GetID()}, nil).
		AnyTimes()
	handlerCtx.EXPECT().
		GetBotByBotUserID(u.ID).
		Return(nil, nil).
		AnyTimes()
	registerUser(repo, u)
	return dmc, u
}
