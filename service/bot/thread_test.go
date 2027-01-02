package bot

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"github.com/golang/mock/gomock"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/traPtitech/traQ/event"
	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/repository"
	"github.com/traPtitech/traQ/repository/mock_repository"
	botevent "github.com/traPtitech/traQ/service/bot/event"
	"github.com/traPtitech/traQ/service/bot/event/mock_event"
	"github.com/traPtitech/traQ/service/bot/event/payload"
	"github.com/traPtitech/traQ/service/channel/mock_channel"
	"github.com/traPtitech/traQ/testutils"
	"github.com/traPtitech/traQ/utils/message"
)

func TestThreadEvents(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	creator := &model.User{ID: uuid.NewV3(uuid.Nil, "creator"), Name: "creator"}
	author := &model.User{ID: uuid.NewV3(uuid.Nil, "author"), Name: "author"}
	bot := &model.Bot{
		ID: uuid.NewV3(uuid.Nil, "bot"), BotUserID: uuid.NewV3(uuid.Nil, "bot-user"),
		SubscribeEvents: model.BotEventTypes{botevent.MentionMessageCreated: {}},
	}
	ch := &model.Channel{
		ID: uuid.NewV3(uuid.Nil, "thread"), ParentID: uuid.NewV3(uuid.Nil, "parent"),
		Type: model.ChannelTypeThread, Name: "thread", CreatorID: creator.ID,
		CreatedAt: now.Add(-time.Hour), UpdatedAt: now, IsVisible: true,
	}
	archived := *ch
	archived.Name = "renamed"
	archived.IsVisible = false
	th := &model.Thread{ChannelID: ch.ID, MessageID: uuid.NewV3(uuid.Nil, "root"), Channel: ch}
	m := &model.Message{ID: uuid.NewV3(uuid.Nil, "reply"), ChannelID: ch.ID, UserID: author.ID, Text: "hello"}
	post := event.MessageCreatedPayload{MessageID: m.ID, Message: m, Thread: th, ParseResult: message.Parse(m.Text)}
	mention := post
	mention.ParseResult = &message.ParseResult{PlainText: m.Text, Mentions: []uuid.UUID{bot.BotUserID}}

	create := event.ThreadCreatedPayload{ChannelID: ch.ID, Thread: th}
	update := event.ThreadUpdatedPayload{ChannelID: ch.ID, Thread: &model.Thread{
		ChannelID: ch.ID, MessageID: th.MessageID, Channel: &archived,
	}}
	join := event.BotJoinedPayload{ChannelID: ch.ID, BotID: bot.ID}
	leave := event.BotLeftPayload{ChannelID: ch.ID, BotID: bot.ID}
	edit := event.MessageUpdatedPayload{MessageID: m.ID, Message: m, OldMessage: m}
	del := event.MessageDeletedPayload{MessageID: m.ID, Message: m}
	active := repository.BotsQuery{}.Active()
	members := active.CMemberOf(ch.ID)
	for _, tc := range []struct {
		name      string
		input     event.Payload
		want      model.BotEventType
		query     repository.BotsQuery
		noMembers bool
	}{
		{"create", create, botevent.ThreadCreated, active.Subscribe(botevent.ThreadCreated), false},
		{"update", update, botevent.ThreadUpdated, active.Subscribe(botevent.ThreadUpdated), false},
		{"join", join, botevent.ThreadJoined, active.BotID(bot.ID), false},
		{"leave", leave, botevent.ThreadLeft, active.BotID(bot.ID), false},
		{"post", post, botevent.ThreadMessageCreated, members.Subscribe(botevent.ThreadMessageCreated), false},
		{"mention only", mention, botevent.ThreadMessageCreated, members.Subscribe(botevent.ThreadMessageCreated), true},
		{"mention and membership", mention, botevent.ThreadMessageCreated, members.Subscribe(botevent.ThreadMessageCreated), false},
		{"edit", edit, botevent.ThreadMessageUpdated, members.Subscribe(botevent.ThreadMessageUpdated), false},
		{"delete", del, botevent.ThreadMessageDeleted, members.Subscribe(botevent.ThreadMessageDeleted), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			require.Contains(t, botevent.Types, tc.want)
			ctrl := gomock.NewController(t)
			bots := mock_repository.NewMockBotRepository(ctrl)
			users := mock_repository.NewMockUserRepository(ctrl)
			channels := mock_repository.NewMockChannelRepository(ctrl)
			cm := mock_channel.NewMockResolver(ctrl)
			d := mock_event.NewMockDispatcher(ctrl)
			s := &serviceImpl{
				Usecase: &Usecase{repo: &testutils.EmptyTestRepository{BotRepository: bots, UserRepository: users, ChannelRepository: channels}},
				cm:      cm, dispatcher: d,
			}
			targets := []*model.Bot{bot}
			if tc.noMembers {
				targets = nil
			}
			bots.EXPECT().GetBots(gomock.Any(), tc.query).Return(targets, nil)
			if input, ok := tc.input.(event.MessageCreatedPayload); ok && len(input.ParseResult.Mentions) > 0 {
				bots.EXPECT().GetBots(gomock.Any(), active.BotUserID(bot.BotUserID)).Return([]*model.Bot{bot}, nil)
			}
			if tc.want == botevent.ThreadMessageCreated || tc.want == botevent.ThreadMessageUpdated {
				users.EXPECT().GetUser(gomock.Any(), author.ID, false).Return(author, nil)
			}
			switch tc.want {
			case botevent.ThreadJoined, botevent.ThreadLeft, botevent.ThreadMessageUpdated, botevent.ThreadMessageDeleted:
				cm.EXPECT().GetChannel(gomock.Any(), ch.ID).Return(ch, nil)
				channels.EXPECT().GetThread(gomock.Any(), ch.ID).Return(&model.Thread{ChannelID: ch.ID, MessageID: th.MessageID}, nil)
			}
			users.EXPECT().GetUser(gomock.Any(), creator.ID, false).Return(creator, nil)

			var body []byte
			d.EXPECT().Send(bot, tc.want, gomock.Any()).DoAndReturn(func(_ *model.Bot, _ model.BotEventType, data []byte) bool {
				body = data
				return true
			}).Times(1)
			topic := tc.input.TopicName()
			require.Contains(t, eventHandlerSet, topic)
			require.NoError(t, eventHandlerSet[topic](s, now, topic, event.FieldsOf(tc.input)))

			var got map[string]any
			require.NoError(t, json.Unmarshal(body, &got))
			assert.Equal(t, now.Format(time.RFC3339), got["eventTime"])
			expected := ch
			if tc.want == botevent.ThreadUpdated {
				expected = &archived
			}
			assert.Equal(t, map[string]any{
				"id": ch.ID.String(), "name": expected.Name, "archived": !expected.IsVisible,
				"parentChannelId": ch.ParentID.String(), "parentMessageId": th.MessageID.String(),
				"createdAt": ch.CreatedAt.Format(time.RFC3339), "updatedAt": ch.UpdatedAt.Format(time.RFC3339),
				"creator": map[string]any{"id": creator.ID.String(), "name": "creator", "displayName": "creator", "iconId": uuid.Nil.String(), "bot": false},
			}, got["thread"])
			assert.NotContains(t, got, "channel")
			switch tc.want {
			case botevent.ThreadMessageCreated, botevent.ThreadMessageUpdated:
				msg, ok := got["message"].(map[string]any)
				require.True(t, ok)
				assert.Equal(t, ch.ID.String(), msg["channelId"])
				assert.Contains(t, msg, "threadId")
				assert.Nil(t, msg["threadId"])
				assert.Equal(t, m.Text, msg["plainText"])
				user, ok := msg["user"].(map[string]any)
				require.True(t, ok)
				assert.Equal(t, author.ID.String(), user["id"])
			case botevent.ThreadMessageDeleted:
				assert.Equal(t, map[string]any{"id": m.ID.String(), "channelId": ch.ID.String()}, got["message"])
			default:
				assert.NotContains(t, got, "message")
			}
		})
	}
}

func TestThreadParentMessagePayload(t *testing.T) {
	t.Parallel()
	parent := &model.Message{
		ID:        uuid.NewV3(uuid.Nil, "root"),
		ChannelID: uuid.NewV3(uuid.Nil, "public"),
		Thread:    &model.Thread{ChannelID: uuid.NewV3(uuid.Nil, "thread")},
	}
	body := payload.MakeMessageUpdated(time.Now(), parent, nil, message.Parse(parent.Text))
	data, err := json.Marshal(body)
	require.NoError(t, err)
	var got map[string]any
	require.NoError(t, json.Unmarshal(data, &got))
	assert.NotContains(t, got, "thread")
	msg, ok := got["message"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, parent.ChannelID.String(), msg["channelId"])
	assert.Equal(t, parent.Thread.ChannelID.String(), msg["threadId"])
}
