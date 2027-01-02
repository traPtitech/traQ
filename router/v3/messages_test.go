package v3

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/gavv/httpexpect/v2"
	"github.com/gofrs/uuid"
	"github.com/labstack/echo/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/router/session"
	channelsvc "github.com/traPtitech/traQ/service/channel"
	mutil "github.com/traPtitech/traQ/utils/message"
	"github.com/traPtitech/traQ/utils/optional"
)

func TestHandlers_GetMyUnreadChannels(t *testing.T) {
	t.Parallel()

	path := "/api/v3/users/me/unread"
	env := Setup(t, common1)
	user := env.CreateUser(t, rand)
	ch := env.CreateChannel(t, rand)
	subchannel := env.CreateSubchannel(t, ch, rand)
	otherUser := env.CreateUser(t, rand)
	dm := env.CreateDMChannel(t, user.GetID(), otherUser.GetID())
	m := env.CreateMessage(t, user.GetID(), ch.ID, rand)
	env.MakeMessageUnread(t, user.GetID(), m.ID)
	subchannelMessage := env.CreateMessage(t, otherUser.GetID(), subchannel.ID, rand)
	env.MakeMessageUnread(t, user.GetID(), subchannelMessage.ID)
	dmMessage := env.CreateMessage(t, otherUser.GetID(), dm.ID, rand)
	env.MakeMessageUnread(t, user.GetID(), dmMessage.ID)
	s := env.S(t, user.GetID())

	t.Run("not logged in", func(t *testing.T) {
		t.Parallel()
		e := env.R(t)
		e.GET(path).
			Expect().
			Status(http.StatusUnauthorized)
	})

	t.Run("success", func(t *testing.T) {
		t.Parallel()
		e := env.R(t)
		obj := e.GET(path).
			WithCookie(session.CookieName, s).
			Expect().
			Status(http.StatusOK).
			JSON().
			Array()

		obj.Length().IsEqual(3)
		byID := make(map[string]*httpexpect.Object)
		for _, value := range obj.Iter() {
			unread := value.Object()
			byID[unread.Value("channelId").String().Raw()] = unread
		}

		rootUnread := byID[ch.ID.String()]
		require.NotNil(t, rootUnread)
		rootUnread.Value("name").String().IsEqual(ch.Name)
		rootUnread.Value("parentId").String().IsEqual(uuid.Nil.String())
		rootUnread.Value("count").Number().IsEqual(1)
		rootUnread.Value("noticeable").Boolean().IsFalse()
		rootUnread.Value("since").String().NotEmpty()
		rootUnread.Value("updatedAt").String().NotEmpty()
		rootUnread.Value("oldestMessageId").String().IsEqual(m.ID.String())
		rootUnread.Value("latestMessageId").String().IsEqual(m.ID.String())

		subchannelUnread := byID[subchannel.ID.String()]
		require.NotNil(t, subchannelUnread)
		subchannelUnread.Value("name").String().IsEqual(subchannel.Name)
		subchannelUnread.Value("parentId").String().IsEqual(ch.ID.String())

		dmUnread := byID[dm.ID.String()]
		require.NotNil(t, dmUnread)
		dmDetails := e.GET("/api/v3/channels/{channelId}", dm.ID.String()).
			WithCookie(session.CookieName, s).
			Expect().
			Status(http.StatusOK).
			JSON().
			Object()
		dmUnread.Value("name").String().IsEqual(dmDetails.Value("name").String().Raw())
		dmUnread.Value("parentId").String().IsEqual(dmDetails.Value("parentId").String().Raw())
	})
}

func TestParseReadChannelUntil(t *testing.T) {
	t.Parallel()

	id := uuid.Must(uuid.NewV7())
	for _, raw := range []string{"", "pretty"} {
		until, err := parseReadChannelUntil(raw)
		require.NoError(t, err)
		assert.False(t, until.Valid)
	}

	until, err := parseReadChannelUntil("until=" + id.String())
	require.NoError(t, err)
	require.True(t, until.Valid)
	assert.Equal(t, id, until.V)

	for _, raw := range []string{
		"until",
		"until=",
		"until=null",
		"until=invalid",
		"until=%ZZ",
		"until=" + uuid.Nil.String(),
		"until=" + id.String() + "&until=" + id.String(),
		"until=" + id.String() + "&until=%ZZ",
	} {
		_, err := parseReadChannelUntil(raw)
		assert.Error(t, err, raw)
	}
}

func TestHandlers_ReadChannel(t *testing.T) {
	t.Parallel()

	path := "/api/v3/users/me/unread/{channelId}"
	env := Setup(t, common1)
	user := env.CreateUser(t, rand)
	ch := env.CreateChannel(t, rand)
	m := env.CreateMessage(t, user.GetID(), ch.ID, rand)
	env.MakeMessageUnread(t, user.GetID(), m.ID)
	s := env.S(t, user.GetID())

	t.Run("not logged in", func(t *testing.T) {
		t.Parallel()
		e := env.R(t)
		e.DELETE(path, ch.ID).
			Expect().
			Status(http.StatusUnauthorized)
	})

	t.Run("success", func(t *testing.T) {
		t.Parallel()
		e := env.R(t)
		e.DELETE(path, ch.ID).
			WithCookie(session.CookieName, s).
			Expect().
			Status(http.StatusNoContent)

		chs, err := env.Repository.GetUserUnreadChannels(context.TODO(), user.GetID())
		require.NoError(t, err)
		assert.Len(t, chs, 0)
	})
}

func TestHandlers_ReadChannelUntil(t *testing.T) {
	t.Parallel()
	const path = "/api/v3/users/me/unread/{channelId}"
	env := Setup(t, common1)
	user := env.CreateUser(t, rand)
	other := env.CreateUser(t, rand)
	ch := env.CreateChannel(t, rand)
	first := env.CreateMessage(t, other.GetID(), ch.ID, rand)
	boundary := env.CreateMessage(t, user.GetID(), ch.ID, rand)
	last := env.CreateMessage(t, other.GetID(), ch.ID, rand)
	env.MakeMessageUnread(t, user.GetID(), first.ID)
	env.MakeMessageUnread(t, user.GetID(), last.ID)
	env.DeleteMessage(t, boundary.ID)

	e := env.R(t)
	s := env.S(t, user.GetID())
	for _, value := range []string{"", "invalid", uuid.Nil.String()} {
		e.DELETE(path, ch.ID).WithCookie(session.CookieName, s).
			WithQuery("until", value).Expect().Status(http.StatusBadRequest)
	}

	e.DELETE(path, ch.ID).WithCookie(session.CookieName, s).
		WithQuery("until", first.ID).WithQuery("until", last.ID).
		Expect().Status(http.StatusBadRequest)
	e.DELETE(path, ch.ID).WithCookie(session.CookieName, s).
		WithQuery("until", uuid.Must(uuid.NewV7())).Expect().Status(http.StatusNotFound)

	dm := env.CreateDMChannel(t, other.GetID(), env.CreateUser(t, rand).GetID())
	private := env.CreateMessage(t, other.GetID(), dm.ID, rand)
	e.DELETE(path, dm.ID).WithCookie(session.CookieName, s).
		WithQuery("until", private.ID).Expect().Status(http.StatusNotFound)
	e.DELETE(path, ch.ID).WithCookie(session.CookieName, s).
		WithQuery("until", private.ID).Expect().Status(http.StatusNotFound)

	unreads, err := env.Repository.GetUnreadMessagesByUserID(t.Context(), user.GetID())
	require.NoError(t, err)
	require.Len(t, unreads, 2)

	e.DELETE(path, ch.ID).WithCookie(session.CookieName, s).
		WithQuery("until", boundary.ID).Expect().Status(http.StatusNoContent)

	unreads, err = env.Repository.GetUnreadMessagesByUserID(t.Context(), user.GetID())
	require.NoError(t, err)
	require.Len(t, unreads, 1)
	assert.Equal(t, last.ID, unreads[0].ID)
}

func TestHandlers_QueryMessages(t *testing.T) {
	t.Parallel()

	const path = "/api/v3/messages"
	env := Setup(t, common1)
	user := env.CreateUser(t, rand)
	other := env.CreateUser(t, rand)
	third := env.CreateUser(t, rand)
	s := env.S(t, user.GetID())
	ch := env.CreateChannel(t, rand)
	dm := env.CreateDMChannel(t, user.GetID(), other.GetID())
	otherDM := env.CreateDMChannel(t, other.GetID(), third.GetID())
	public := env.CreateMessage(t, other.GetID(), ch.ID, rand)
	private := env.CreateMessage(t, other.GetID(), dm.ID, rand)
	hidden := env.CreateMessage(t, other.GetID(), otherDM.ID, rand)
	deleted := env.CreateMessage(t, other.GetID(), ch.ID, rand)
	env.DeleteMessage(t, deleted.ID)
	missing := uuid.Must(uuid.NewV4())

	t.Run("not logged in", func(t *testing.T) {
		env.R(t).Request(echo.QUERY, path).
			WithJSON(QueryMessagesRequest{MessageIDs: []uuid.UUID{public.ID}}).
			Expect().
			Status(http.StatusUnauthorized)
	})

	t.Run("forbidden without read scope", func(t *testing.T) {
		client := env.CreateOAuth2Client(t, rand, user.GetID())
		token := env.issueTokenWithScopes(t, client, user.GetID(), model.AccessScopes{"write": {}})
		env.R(t).Request(echo.QUERY, path).
			WithHeader("Authorization", "Bearer "+token.AccessToken).
			WithJSON(QueryMessagesRequest{MessageIDs: []uuid.UUID{public.ID}}).
			Expect().
			Status(http.StatusForbidden)
	})

	t.Run("only accessible messages in request order", func(t *testing.T) {
		messages := env.R(t).Request(echo.QUERY, path).
			WithCookie(session.CookieName, s).
			WithJSON(map[string]any{"messageIds": []uuid.UUID{
				public.ID, hidden.ID, missing, private.ID, deleted.ID, public.ID,
			}}).
			Expect().
			Status(http.StatusOK).
			JSON().Array()

		messages.Length().IsEqual(2)
		messageEquals(t, public, messages.Value(0).Object())
		messageEquals(t, private, messages.Value(1).Object())
	})

	t.Run("no accessible messages", func(t *testing.T) {
		env.R(t).Request(echo.QUERY, path).
			WithCookie(session.CookieName, s).
			WithJSON(QueryMessagesRequest{MessageIDs: []uuid.UUID{hidden.ID, missing, deleted.ID}}).
			Expect().
			Status(http.StatusOK).
			JSON().Array().IsEmpty()
	})

	ids := make([]uuid.UUID, 201)
	for i := range ids {
		ids[i] = public.ID
	}
	t.Run("maximum number of IDs", func(t *testing.T) {
		env.R(t).Request(echo.QUERY, path).
			WithCookie(session.CookieName, s).
			WithJSON(QueryMessagesRequest{MessageIDs: ids[:200]}).
			Expect().
			Status(http.StatusOK).
			JSON().Array().Length().IsEqual(1)
	})

	for _, tc := range []struct {
		name string
		body any
	}{
		{"missing IDs", map[string]any{}},
		{"empty IDs", QueryMessagesRequest{MessageIDs: []uuid.UUID{}}},
		{"invalid UUID", map[string]any{"messageIds": []string{"invalid"}}},
		{"nil UUID", QueryMessagesRequest{MessageIDs: []uuid.UUID{public.ID, uuid.Nil}}},
		{"too many IDs", QueryMessagesRequest{MessageIDs: ids}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env.R(t).Request(echo.QUERY, path).
				WithCookie(session.CookieName, s).
				WithJSON(tc.body).
				Expect().
				Status(http.StatusBadRequest)
		})
	}
}

func TestHandlers_GetMessage(t *testing.T) {
	t.Parallel()

	path := "/api/v3/messages/{messageId}"
	env := Setup(t, common1)
	user := env.CreateUser(t, rand)
	user2 := env.CreateUser(t, rand)
	user3 := env.CreateUser(t, rand)
	ch := env.CreateChannel(t, rand)
	dm := env.CreateDMChannel(t, user2.GetID(), user3.GetID())
	m := env.CreateMessage(t, user.GetID(), ch.ID, rand)
	dmm := env.CreateMessage(t, user2.GetID(), dm.ID, rand)
	s := env.S(t, user.GetID())

	t.Run("not logged in", func(t *testing.T) {
		t.Parallel()
		e := env.R(t)
		e.GET(path, m.ID).
			Expect().
			Status(http.StatusUnauthorized)
	})

	t.Run("not found (dm)", func(t *testing.T) {
		t.Parallel()
		e := env.R(t)
		e.GET(path, dmm.ID).
			WithCookie(session.CookieName, s).
			Expect().
			Status(http.StatusNotFound)
	})

	t.Run("not found", func(t *testing.T) {
		t.Parallel()
		e := env.R(t)
		e.GET(path, uuid.Must(uuid.NewV4())).
			WithCookie(session.CookieName, s).
			Expect().
			Status(http.StatusNotFound)
	})

	t.Run("success", func(t *testing.T) {
		t.Parallel()
		e := env.R(t)
		obj := e.GET(path, m.ID).
			WithCookie(session.CookieName, s).
			Expect().
			Status(http.StatusOK).
			JSON().
			Object()

		messageEquals(t, m, obj)
	})
}

func TestPostMessageRequest_Validate(t *testing.T) {
	t.Parallel()

	type fields struct {
		Content string
		Embed   bool
	}
	tests := []struct {
		name    string
		fields  fields
		wantErr bool
	}{
		{
			"empty content",
			fields{Content: ""},
			true,
		},
		{
			"too long content",
			fields{Content: strings.Repeat("a", 12000)},
			true,
		},
		{
			"success",
			fields{Content: "Hello, traP"},
			false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := PostMessageRequest{
				Content: tt.fields.Content,
				Embed:   tt.fields.Embed,
			}
			if err := r.Validate(); (err != nil) != tt.wantErr {
				t.Errorf("Validate() error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

func TestHandlers_EditMessage(t *testing.T) {
	t.Parallel()

	path := "/api/v3/messages/{messageId}"
	env := Setup(t, common1)

	user := env.CreateUser(t, rand)
	user2 := env.CreateUser(t, rand)
	user3 := env.CreateUser(t, rand)

	pub := env.CreateChannel(t, rand)

	bot := env.CreateBot(t, rand, user.GetID())
	bot2 := env.CreateBot(t, rand, user2.GetID())
	bot3 := env.CreateBot(t, rand, user.GetID())
	w := env.CreateWebhook(t, rand, user.GetID(), pub.ID)
	w2 := env.CreateWebhook(t, rand, user2.GetID(), pub.ID)
	w3 := env.CreateWebhook(t, rand, user.GetID(), pub.ID)

	dm := env.CreateDMChannel(t, user.GetID(), user2.GetID())
	dm2 := env.CreateDMChannel(t, user2.GetID(), user3.GetID())
	dm3 := env.CreateDMChannel(t, user2.GetID(), bot.BotUserID)
	archived := env.CreateChannel(t, rand)

	m := env.CreateMessage(t, user.GetID(), pub.ID, rand)
	archivedM := env.CreateMessage(t, user.GetID(), archived.ID, rand)
	require.NoError(t, env.CM.UpdateChannel(context.TODO(), archived.ID, channelsvc.UpdateChannelArgs{Visibility: optional.From(false), UpdaterID: user.GetID()}))

	bot3M := env.CreateMessage(t, bot3.BotUserID, pub.ID, rand)
	w3M := env.CreateMessage(t, w3.GetBotUserID(), pub.ID, rand)
	require.NoError(t, env.BotUsecase.Delete(context.TODO(), bot3.ID))
	require.NoError(t, env.WebhookUsecase.Delete(context.TODO(), w3.GetID()))

	s := env.S(t, user.GetID())

	t.Run("not logged in", func(t *testing.T) {
		t.Parallel()
		e := env.R(t)
		e.PUT(path, m.ID).
			WithJSON(&PostMessageRequest{Content: "po"}).
			Expect().
			Status(http.StatusUnauthorized)
	})

	t.Run("bad request", func(t *testing.T) {
		t.Parallel()
		e := env.R(t)
		e.PUT(path, m.ID).
			WithCookie(session.CookieName, s).
			WithJSON(&PostMessageRequest{Content: ""}).
			Expect().
			Status(http.StatusBadRequest)
	})

	t.Run("not found", func(t *testing.T) {
		t.Parallel()
		e := env.R(t)
		e.PUT(path, uuid.Must(uuid.NewV4())).
			WithCookie(session.CookieName, s).
			WithJSON(&PostMessageRequest{Content: "po"}).
			Expect().
			Status(http.StatusNotFound)
	})

	tests := []struct {
		name   string
		m      *model.Message
		expect int
	}{
		{
			"self message (public)",
			m,
			http.StatusNoContent,
		},
		{
			"archived message",
			archivedM,
			http.StatusBadRequest,
		},
		{
			"other's message (public)",
			env.CreateMessage(t, user3.GetID(), pub.ID, rand),
			http.StatusForbidden,
		},
		{
			"self message (dm)",
			env.CreateMessage(t, user.GetID(), dm.ID, rand),
			http.StatusNoContent,
		},
		{
			"other's message (dm)",
			env.CreateMessage(t, user2.GetID(), dm.ID, rand),
			http.StatusForbidden,
		},
		{
			"other's dm",
			env.CreateMessage(t, user2.GetID(), dm2.ID, rand),
			http.StatusNotFound,
		},
		{
			"my bot message (public)",
			env.CreateMessage(t, bot.BotUserID, pub.ID, rand),
			http.StatusForbidden,
		},
		{
			"other's bot message (public)",
			env.CreateMessage(t, bot2.BotUserID, pub.ID, rand),
			http.StatusForbidden,
		},
		{
			"my bot message (dm)",
			env.CreateMessage(t, bot.BotUserID, dm3.ID, rand),
			http.StatusNotFound,
		},
		{
			"my deleted bot message (public)",
			bot3M,
			http.StatusForbidden,
		},
		{
			"my webhook message (public)",
			env.CreateMessage(t, w.GetBotUserID(), pub.ID, rand),
			http.StatusForbidden,
		},
		{
			"other's webhook message (public)",
			env.CreateMessage(t, w2.GetBotUserID(), pub.ID, rand),
			http.StatusForbidden,
		},
		{
			"my deleted webhook message (public)",
			w3M,
			http.StatusForbidden,
		},
	}

	for _, tt := range tests {
		tt := tt
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e := env.R(t)
			e.PUT(path, tt.m.ID).
				WithCookie(session.CookieName, s).
				WithJSON(&PostMessageRequest{Content: "po", Embed: true}).
				Expect().
				Status(tt.expect)
		})
	}
}

func TestHandlers_DeleteMessage(t *testing.T) {
	t.Parallel()

	path := "/api/v3/messages/{messageId}"
	env := Setup(t, common1)

	user := env.CreateUser(t, rand)
	user2 := env.CreateUser(t, rand)
	user3 := env.CreateUser(t, rand)

	pub := env.CreateChannel(t, rand)

	bot := env.CreateBot(t, rand, user.GetID())
	bot2 := env.CreateBot(t, rand, user2.GetID())
	bot3 := env.CreateBot(t, rand, user.GetID())
	w := env.CreateWebhook(t, rand, user.GetID(), pub.ID)
	w2 := env.CreateWebhook(t, rand, user2.GetID(), pub.ID)
	w3 := env.CreateWebhook(t, rand, user.GetID(), pub.ID)

	dm := env.CreateDMChannel(t, user.GetID(), user2.GetID())
	dm2 := env.CreateDMChannel(t, user2.GetID(), user3.GetID())
	dm3 := env.CreateDMChannel(t, user2.GetID(), bot.BotUserID)
	archived := env.CreateChannel(t, rand)

	m := env.CreateMessage(t, user.GetID(), pub.ID, rand)
	archivedM := env.CreateMessage(t, user.GetID(), archived.ID, rand)
	require.NoError(t, env.CM.UpdateChannel(context.TODO(), archived.ID, channelsvc.UpdateChannelArgs{Visibility: optional.From(false), UpdaterID: user.GetID()}))

	bot3M := env.CreateMessage(t, bot3.BotUserID, pub.ID, rand)
	w3M := env.CreateMessage(t, w3.GetBotUserID(), pub.ID, rand)
	require.NoError(t, env.BotUsecase.Delete(context.TODO(), bot3.ID))
	require.NoError(t, env.WebhookUsecase.Delete(context.TODO(), w3.GetID()))

	s := env.S(t, user.GetID())

	t.Run("not logged in", func(t *testing.T) {
		t.Parallel()
		e := env.R(t)
		e.DELETE(path, m.ID).
			Expect().
			Status(http.StatusUnauthorized)
	})

	t.Run("not found", func(t *testing.T) {
		t.Parallel()
		e := env.R(t)
		e.DELETE(path, uuid.Must(uuid.NewV4())).
			WithCookie(session.CookieName, s).
			Expect().
			Status(http.StatusNotFound)
	})

	tests := []struct {
		name   string
		m      *model.Message
		expect int
	}{
		{
			"self message (public)",
			m,
			http.StatusNoContent,
		},
		{
			"archived message",
			archivedM,
			http.StatusBadRequest,
		},
		{
			"other's message (public)",
			env.CreateMessage(t, user3.GetID(), pub.ID, rand),
			http.StatusForbidden,
		},
		{
			"self message (dm)",
			env.CreateMessage(t, user.GetID(), dm.ID, rand),
			http.StatusNoContent,
		},
		{
			"other's message (dm)",
			env.CreateMessage(t, user2.GetID(), dm.ID, rand),
			http.StatusForbidden,
		},
		{
			"other's dm",
			env.CreateMessage(t, user2.GetID(), dm2.ID, rand),
			http.StatusNotFound,
		},
		{
			"my bot message (public)",
			env.CreateMessage(t, bot.BotUserID, pub.ID, rand),
			http.StatusNoContent,
		},
		{
			"other's bot message (public)",
			env.CreateMessage(t, bot2.BotUserID, pub.ID, rand),
			http.StatusForbidden,
		},
		{
			"my bot message (dm)",
			env.CreateMessage(t, bot.BotUserID, dm3.ID, rand),
			http.StatusNotFound,
		},
		{
			"my deleted bot message (public)",
			bot3M,
			http.StatusForbidden,
		},
		{
			"my webhook message (public)",
			env.CreateMessage(t, w.GetBotUserID(), pub.ID, rand),
			http.StatusNoContent,
		},
		{
			"other's webhook message (public)",
			env.CreateMessage(t, w2.GetBotUserID(), pub.ID, rand),
			http.StatusForbidden,
		},
		{
			"my deleted webhook message (public)",
			w3M,
			http.StatusForbidden,
		},
	}

	for _, tt := range tests {
		tt := tt
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e := env.R(t)
			e.DELETE(path, tt.m.ID).
				WithCookie(session.CookieName, s).
				Expect().
				Status(tt.expect)
		})
	}
}

func TestHandlers_GetPin(t *testing.T) {
	t.Parallel()

	path := "/api/v3/messages/{messageId}/pin"
	env := Setup(t, common1)
	user := env.CreateUser(t, rand)
	ch := env.CreateChannel(t, rand)
	m := env.CreateMessage(t, user.GetID(), ch.ID, rand)
	m2 := env.CreateMessage(t, user.GetID(), ch.ID, rand)
	_, err := env.MM.Pin(context.TODO(), m.ID, user.GetID())
	require.NoError(t, err)
	s := env.S(t, user.GetID())

	t.Run("not logged in", func(t *testing.T) {
		t.Parallel()
		e := env.R(t)
		e.GET(path, m.ID).
			Expect().
			Status(http.StatusUnauthorized)
	})

	t.Run("not found", func(t *testing.T) {
		t.Parallel()
		e := env.R(t)
		e.GET(path, uuid.Must(uuid.NewV4())).
			WithCookie(session.CookieName, s).
			Expect().
			Status(http.StatusNotFound)
	})

	t.Run("ping not found", func(t *testing.T) {
		t.Parallel()
		e := env.R(t)
		e.GET(path, m2.ID).
			WithCookie(session.CookieName, s).
			Expect().
			Status(http.StatusNotFound)
	})

	t.Run("success", func(t *testing.T) {
		t.Parallel()
		e := env.R(t)
		obj := e.GET(path, m.ID).
			WithCookie(session.CookieName, s).
			Expect().
			Status(http.StatusOK).
			JSON().
			Object()

		obj.Value("userId").String().IsEqual(user.GetID().String())
		obj.Value("pinnedAt").String().NotEmpty()
	})
}

func TestHandlers_CreatePin(t *testing.T) {
	t.Parallel()

	path := "/api/v3/messages/{messageId}/pin"
	env := Setup(t, common1)
	user := env.CreateUser(t, rand)
	ch := env.CreateChannel(t, rand)
	archived := env.CreateChannel(t, rand)
	m := env.CreateMessage(t, user.GetID(), ch.ID, rand)
	m2 := env.CreateMessage(t, user.GetID(), ch.ID, rand)
	archivedM := env.CreateMessage(t, user.GetID(), archived.ID, rand)
	require.NoError(t, env.CM.UpdateChannel(context.TODO(), archived.ID, channelsvc.UpdateChannelArgs{Visibility: optional.From(false), UpdaterID: user.GetID()}))
	_, err := env.MM.Pin(context.TODO(), m2.ID, user.GetID())
	require.NoError(t, err)
	s := env.S(t, user.GetID())

	t.Run("not logged in", func(t *testing.T) {
		t.Parallel()
		e := env.R(t)
		e.POST(path, m.ID).
			Expect().
			Status(http.StatusUnauthorized)
	})

	t.Run("not found", func(t *testing.T) {
		t.Parallel()
		e := env.R(t)
		e.POST(path, uuid.Must(uuid.NewV4())).
			WithCookie(session.CookieName, s).
			Expect().
			Status(http.StatusNotFound)
	})

	t.Run("already pinned", func(t *testing.T) {
		t.Parallel()
		e := env.R(t)
		e.POST(path, m2.ID).
			WithCookie(session.CookieName, s).
			Expect().
			Status(http.StatusBadRequest)
	})

	t.Run("archived", func(t *testing.T) {
		t.Parallel()
		e := env.R(t)
		e.POST(path, archivedM.ID).
			WithCookie(session.CookieName, s).
			Expect().
			Status(http.StatusBadRequest)
	})

	t.Run("success", func(t *testing.T) {
		t.Parallel()
		e := env.R(t)
		obj := e.POST(path, m.ID).
			WithCookie(session.CookieName, s).
			Expect().
			Status(http.StatusCreated).
			JSON().
			Object()

		obj.Value("userId").String().IsEqual(user.GetID().String())
		obj.Value("pinnedAt").String().NotEmpty()
	})
}

func TestHandlers_RemovePin(t *testing.T) {
	t.Parallel()

	path := "/api/v3/messages/{messageId}/pin"
	env := Setup(t, common1)
	user := env.CreateUser(t, rand)
	ch := env.CreateChannel(t, rand)
	archived := env.CreateChannel(t, rand)
	m := env.CreateMessage(t, user.GetID(), ch.ID, rand)
	m2 := env.CreateMessage(t, user.GetID(), ch.ID, rand)
	_, err := env.MM.Pin(context.TODO(), m.ID, user.GetID())
	require.NoError(t, err)
	unpinned := env.CreateMessage(t, user.GetID(), archived.ID, rand)
	archivedM := env.CreateMessage(t, user.GetID(), archived.ID, rand)
	_, err = env.MM.Pin(context.TODO(), archivedM.ID, user.GetID())
	require.NoError(t, err)
	require.NoError(t, env.CM.UpdateChannel(context.TODO(), archived.ID, channelsvc.UpdateChannelArgs{Visibility: optional.From(false), UpdaterID: user.GetID()}))
	s := env.S(t, user.GetID())

	t.Run("not logged in", func(t *testing.T) {
		t.Parallel()
		e := env.R(t)
		e.DELETE(path, m.ID).
			Expect().
			Status(http.StatusUnauthorized)
	})

	t.Run("not found", func(t *testing.T) {
		t.Parallel()
		e := env.R(t)
		e.DELETE(path, uuid.Must(uuid.NewV4())).
			WithCookie(session.CookieName, s).
			Expect().
			Status(http.StatusNotFound)
	})

	t.Run("pin not found", func(t *testing.T) {
		t.Parallel()
		e := env.R(t)
		e.DELETE(path, m2.ID).
			WithCookie(session.CookieName, s).
			Expect().
			Status(http.StatusNotFound)
	})

	t.Run("pin state takes precedence over archive", func(t *testing.T) {
		t.Parallel()
		e := env.R(t)
		e.DELETE(path, unpinned.ID).WithCookie(session.CookieName, s).
			Expect().Status(http.StatusNotFound).JSON().Object().Value("message").String().IsEqual("pin was not found")
		e.POST(path, archivedM.ID).WithCookie(session.CookieName, s).
			Expect().Status(http.StatusBadRequest).JSON().Object().Value("message").String().IsEqual("this message has already been pinned")
	})

	t.Run("archived", func(t *testing.T) {
		t.Parallel()
		e := env.R(t)
		e.DELETE(path, archivedM.ID).
			WithCookie(session.CookieName, s).
			Expect().
			Status(http.StatusBadRequest)
	})

	t.Run("success", func(t *testing.T) {
		t.Parallel()
		e := env.R(t)
		e.DELETE(path, m.ID).
			WithCookie(session.CookieName, s).
			Expect().
			Status(http.StatusNoContent)

		m, err := env.MM.Get(context.TODO(), m.ID)
		require.NoError(t, err)
		assert.Nil(t, m.Pin)
	})
}

func TestHandlers_GetMessageStamps(t *testing.T) {
	t.Parallel()

	path := "/api/v3/messages/{messageId}/stamps"
	env := Setup(t, common1)
	user := env.CreateUser(t, rand)
	ch := env.CreateChannel(t, rand)
	m := env.CreateMessage(t, user.GetID(), ch.ID, rand)
	stamp := env.CreateStamp(t, user.GetID(), rand)
	env.AddStampToMessage(t, m.ID, stamp.ID, user.GetID())
	s := env.S(t, user.GetID())

	var err error
	m, err = env.MM.Get(context.TODO(), m.ID)
	require.NoError(t, err)
	require.Len(t, m.Stamps, 1)

	t.Run("not logged in", func(t *testing.T) {
		t.Parallel()
		e := env.R(t)
		e.GET(path, m.ID).
			Expect().
			Status(http.StatusUnauthorized)
	})

	t.Run("not found", func(t *testing.T) {
		t.Parallel()
		e := env.R(t)
		e.GET(path, uuid.Must(uuid.NewV4())).
			WithCookie(session.CookieName, s).
			Expect().
			Status(http.StatusNotFound)
	})

	t.Run("success", func(t *testing.T) {
		t.Parallel()
		e := env.R(t)
		obj := e.GET(path, m.ID).
			WithCookie(session.CookieName, s).
			Expect().
			Status(http.StatusOK).
			JSON().
			Array()

		obj.Length().IsEqual(1)

		first := obj.Value(0).Object()
		messageStampEquals(t, m.Stamps[0], first)
	})
}

func TestPostMessageStampRequest_Validate(t *testing.T) {
	t.Parallel()

	type fields struct {
		Count int
	}
	tests := []struct {
		name    string
		fields  fields
		wantErr bool
	}{
		{
			"zero count",
			fields{Count: 0},
			false,
		},
		{
			"negative count",
			fields{Count: -1},
			true,
		},
		{
			"too large count",
			fields{Count: 150},
			true,
		},
		{
			"success",
			fields{Count: 5},
			false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := &PostMessageStampRequest{
				Count: tt.fields.Count,
			}
			if err := r.Validate(); (err != nil) != tt.wantErr {
				t.Errorf("Validate() error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

func TestHandlers_AddMessageStamp(t *testing.T) {
	t.Parallel()

	path := "/api/v3/messages/{messageId}/stamps/{stampId}"
	env := Setup(t, common1)
	user := env.CreateUser(t, rand)
	ch := env.CreateChannel(t, rand)
	archived := env.CreateChannel(t, rand)
	m := env.CreateMessage(t, user.GetID(), ch.ID, rand)
	archivedM := env.CreateMessage(t, user.GetID(), archived.ID, rand)
	require.NoError(t, env.CM.UpdateChannel(context.TODO(), archived.ID, channelsvc.UpdateChannelArgs{Visibility: optional.From(false), UpdaterID: user.GetID()}))
	stamp := env.CreateStamp(t, user.GetID(), rand)
	s := env.S(t, user.GetID())

	t.Run("not logged in", func(t *testing.T) {
		t.Parallel()
		e := env.R(t)
		e.POST(path, m.ID, stamp.ID).
			WithJSON(map[string]interface{}{}).
			Expect().
			Status(http.StatusUnauthorized)
	})

	t.Run("message not found", func(t *testing.T) {
		t.Parallel()
		e := env.R(t)
		e.POST(path, uuid.Must(uuid.NewV4()), stamp.ID).
			WithCookie(session.CookieName, s).
			WithJSON(map[string]interface{}{}).
			Expect().
			Status(http.StatusNotFound)
	})

	t.Run("stamp not found", func(t *testing.T) {
		t.Parallel()
		e := env.R(t)
		e.POST(path, m.ID, uuid.Must(uuid.NewV4())).
			WithCookie(session.CookieName, s).
			WithJSON(map[string]interface{}{}).
			Expect().
			Status(http.StatusNotFound)
	})

	t.Run("bad request", func(t *testing.T) {
		t.Parallel()
		e := env.R(t)
		e.POST(path, m.ID, stamp.ID).
			WithCookie(session.CookieName, s).
			WithJSON(&PostMessageStampRequest{Count: 1000}).
			Expect().
			Status(http.StatusBadRequest)
	})

	t.Run("archived", func(t *testing.T) {
		t.Parallel()
		e := env.R(t)
		e.POST(path, archivedM.ID, stamp.ID).
			WithCookie(session.CookieName, s).
			WithJSON(map[string]interface{}{}).
			Expect().
			Status(http.StatusBadRequest)
	})

	t.Run("success", func(t *testing.T) {
		t.Parallel()
		e := env.R(t)
		e.POST(path, m.ID, stamp.ID).
			WithCookie(session.CookieName, s).
			WithJSON(map[string]interface{}{}).
			Expect().
			Status(http.StatusNoContent)

		m, err := env.MM.Get(context.TODO(), m.ID)
		require.NoError(t, err)

		if assert.Len(t, m.Stamps, 1) {
			s := m.Stamps[0]
			assert.EqualValues(t, 1, s.Count)
			assert.EqualValues(t, stamp.ID, s.StampID)
			assert.EqualValues(t, m.ID, s.MessageID)
			assert.EqualValues(t, user.GetID(), s.UserID)
		}
	})
}

func TestHandlers_RemoveMessageStamp(t *testing.T) {
	t.Parallel()

	path := "/api/v3/messages/{messageId}/stamps/{stampId}"
	env := Setup(t, common1)
	user := env.CreateUser(t, rand)
	user2 := env.CreateUser(t, rand)
	user3 := env.CreateUser(t, rand)
	botCreator := env.CreateUser(t, rand)
	bot := env.CreateBot(t, rand, botCreator.GetID())
	ch := env.CreateChannel(t, rand)
	archived := env.CreateChannel(t, rand)
	m := env.CreateMessage(t, user.GetID(), ch.ID, rand)
	humanExplicitM := env.CreateMessage(t, user.GetID(), ch.ID, rand)
	botM := env.CreateMessage(t, bot.BotUserID, ch.ID, rand)
	otherUsersM := env.CreateMessage(t, user.GetID(), ch.ID, rand)
	archivedM := env.CreateMessage(t, user.GetID(), archived.ID, rand)
	stamp := env.CreateStamp(t, user.GetID(), rand)
	env.AddStampToMessage(t, m.ID, stamp.ID, user.GetID())
	env.AddStampToMessage(t, humanExplicitM.ID, stamp.ID, user.GetID())
	env.AddStampToMessage(t, humanExplicitM.ID, stamp.ID, user2.GetID())
	env.AddStampToMessage(t, botM.ID, stamp.ID, user.GetID())
	env.AddStampToMessage(t, botM.ID, stamp.ID, user2.GetID())
	env.AddStampToMessage(t, botM.ID, stamp.ID, user3.GetID())
	env.AddStampToMessage(t, otherUsersM.ID, stamp.ID, user2.GetID())
	env.AddStampToMessage(t, archivedM.ID, stamp.ID, user.GetID())
	require.NoError(t, env.CM.UpdateChannel(context.TODO(), archived.ID, channelsvc.UpdateChannelArgs{Visibility: optional.From(false), UpdaterID: user.GetID()}))
	s := env.S(t, user.GetID())
	botSession := env.S(t, bot.BotUserID)

	t.Run("not logged in", func(t *testing.T) {
		e := env.R(t)
		e.DELETE(path, m.ID, stamp.ID).
			Expect().
			Status(http.StatusUnauthorized)
	})

	t.Run("message not found", func(t *testing.T) {
		e := env.R(t)
		e.DELETE(path, uuid.Must(uuid.NewV4()), stamp.ID).
			WithCookie(session.CookieName, s).
			Expect().
			Status(http.StatusNotFound)
	})

	t.Run("stamp not found", func(t *testing.T) {
		e := env.R(t)
		e.DELETE(path, m.ID, uuid.Must(uuid.NewV4())).
			WithCookie(session.CookieName, s).
			Expect().
			Status(http.StatusNotFound)
	})

	t.Run("archived", func(t *testing.T) {
		e := env.R(t)
		e.DELETE(path, archivedM.ID, stamp.ID).
			WithCookie(session.CookieName, s).
			Expect().
			Status(http.StatusBadRequest)
	})

	t.Run("omitted userIds keeps the existing requester-only behavior", func(t *testing.T) {
		e := env.R(t)
		e.DELETE(path, m.ID, stamp.ID).
			WithCookie(session.CookieName, s).
			Expect().
			Status(http.StatusNoContent)

		m, err := env.MM.Get(context.TODO(), m.ID)
		require.NoError(t, err)

		assert.Len(t, m.Stamps, 0)
	})

	for _, tc := range []struct {
		name        string
		requesterID uuid.UUID
		ownerID     uuid.UUID
		session     string
	}{
		{name: "human on own message", requesterID: user.GetID(), ownerID: user.GetID(), session: s},
		{name: "human on another user's message", requesterID: user.GetID(), ownerID: user2.GetID(), session: s},
		{name: "bot on own message", requesterID: bot.BotUserID, ownerID: bot.BotUserID, session: botSession},
		{name: "bot on another user's message", requesterID: bot.BotUserID, ownerID: user.GetID(), session: botSession},
	} {
		for _, duplicate := range []bool{false, true} {
			name := tc.name
			if duplicate {
				name += " with duplicate IDs"
			}
			t.Run("explicit requester ID for "+name, func(t *testing.T) {
				msg := env.CreateMessage(t, tc.ownerID, ch.ID, rand)
				env.AddStampToMessage(t, msg.ID, stamp.ID, tc.requesterID)
				env.AddStampToMessage(t, msg.ID, stamp.ID, user3.GetID())

				r := env.R(t).DELETE(path, msg.ID, stamp.ID).
					WithQuery("userIds", tc.requesterID).
					WithCookie(session.CookieName, tc.session)
				if duplicate {
					r.WithQuery("userIds", tc.requesterID)
				}
				r.Expect().Status(http.StatusNoContent)

				msg, err := env.MM.Get(context.TODO(), msg.ID)
				require.NoError(t, err)
				if assert.Len(t, msg.Stamps, 1) {
					assert.Equal(t, user3.GetID(), msg.Stamps[0].UserID)
				}
			})
		}
	}

	t.Run("other userIds are forbidden for a human", func(t *testing.T) {
		e := env.R(t)
		e.DELETE(path, humanExplicitM.ID, stamp.ID).
			WithQuery("userIds", user2.GetID()).
			WithCookie(session.CookieName, s).
			Expect().
			Status(http.StatusForbidden)

		m, err := env.MM.Get(context.TODO(), humanExplicitM.ID)
		require.NoError(t, err)
		assert.Len(t, m.Stamps, 2)
	})

	t.Run("mixed requester and other userIds are forbidden for a human", func(t *testing.T) {
		e := env.R(t)
		e.DELETE(path, humanExplicitM.ID, stamp.ID).
			WithQuery("userIds", user.GetID()).
			WithQuery("userIds", user2.GetID()).
			WithCookie(session.CookieName, s).
			Expect().
			Status(http.StatusForbidden)

		m, err := env.MM.Get(context.TODO(), humanExplicitM.ID)
		require.NoError(t, err)
		assert.Len(t, m.Stamps, 2)
	})

	t.Run("a bot cannot target users on another user's message", func(t *testing.T) {
		e := env.R(t)
		e.DELETE(path, otherUsersM.ID, stamp.ID).
			WithQuery("userIds", user2.GetID()).
			WithCookie(session.CookieName, botSession).
			Expect().
			Status(http.StatusForbidden)

		m, err := env.MM.Get(context.TODO(), otherUsersM.ID)
		require.NoError(t, err)
		assert.Len(t, m.Stamps, 1)
	})

	t.Run("a bot removes only explicitly targeted users from its own message", func(t *testing.T) {
		e := env.R(t)
		e.DELETE(path, botM.ID, stamp.ID).
			WithQuery("userIds", user.GetID()).
			WithQuery("userIds", user2.GetID()).
			WithCookie(session.CookieName, botSession).
			Expect().
			Status(http.StatusNoContent)

		m, err := env.MM.Get(context.TODO(), botM.ID)
		require.NoError(t, err)
		if assert.Len(t, m.Stamps, 1) {
			assert.Equal(t, user3.GetID(), m.Stamps[0].UserID)
		}
	})

	t.Run("invalid userIds is rejected", func(t *testing.T) {
		e := env.R(t)
		e.DELETE(path, botM.ID, stamp.ID).
			WithQuery("userIds", "invalid").
			WithCookie(session.CookieName, botSession).
			Expect().
			Status(http.StatusBadRequest)
	})

	t.Run("nil userIds is rejected", func(t *testing.T) {
		e := env.R(t)
		e.DELETE(path, botM.ID, stamp.ID).
			WithQuery("userIds", uuid.Nil).
			WithCookie(session.CookieName, botSession).
			Expect().
			Status(http.StatusBadRequest)
	})
}

func TestHandlers_GetMessageClips(t *testing.T) {
	t.Parallel()

	path := "/api/v3/messages/{messageId}/clips"
	env := Setup(t, common1)
	user := env.CreateUser(t, rand)
	ch := env.CreateChannel(t, rand)
	m := env.CreateMessage(t, user.GetID(), ch.ID, rand)
	cf := env.CreateClipFolder(t, rand, rand, user.GetID())
	_, err := env.ClipUsecase.AddMessage(context.TODO(), cf.ID, m.ID)
	require.NoError(t, err)
	s := env.S(t, user.GetID())

	t.Run("not logged in", func(t *testing.T) {
		t.Parallel()
		e := env.R(t)
		e.GET(path, m.ID).
			Expect().
			Status(http.StatusUnauthorized)
	})

	t.Run("not found", func(t *testing.T) {
		t.Parallel()
		e := env.R(t)
		e.GET(path, uuid.Must(uuid.NewV4())).
			WithCookie(session.CookieName, s).
			Expect().
			Status(http.StatusNotFound)
	})

	t.Run("success", func(t *testing.T) {
		t.Parallel()
		e := env.R(t)
		obj := e.GET(path, m.ID).
			WithCookie(session.CookieName, s).
			Expect().
			Status(http.StatusOK).
			JSON().
			Array()

		obj.Length().IsEqual(1)

		first := obj.Value(0).Object()
		first.Value("folderId").String().IsEqual(cf.ID.String())
		first.Value("clippedAt").String().NotEmpty()
	})
}

func TestHandlers_GetMessages(t *testing.T) {
	t.Parallel()

	path := "/api/v3/channels/{channelId}/messages"
	env := Setup(t, common1)
	user := env.CreateUser(t, rand)
	ch := env.CreateChannel(t, rand)
	m := env.CreateMessage(t, user.GetID(), ch.ID, rand)
	m2 := env.CreateMessage(t, user.GetID(), ch.ID, rand)
	stamp := env.CreateStamp(t, user.GetID(), rand)
	ms, err := env.MM.AddStamps(t.Context(), m2.ID, stamp.ID, user.GetID(), 2)
	require.NoError(t, err)
	pin, err := env.MM.Pin(t.Context(), m2.ID, user.GetID())
	require.NoError(t, err)
	m2.Stamps = []model.MessageStamp{*ms}
	m2.Pin = pin
	thread, err := env.CM.CreateThreadChannel(t.Context(), "discussion", m2.ID, user.GetID())
	require.NoError(t, err)
	s := env.S(t, user.GetID())

	t.Run("not logged in", func(t *testing.T) {
		t.Parallel()
		e := env.R(t)
		e.GET(path, ch.ID).
			Expect().
			Status(http.StatusUnauthorized)
	})

	t.Run("not found", func(t *testing.T) {
		t.Parallel()
		e := env.R(t)
		e.GET(path, uuid.Must(uuid.NewV4())).
			WithCookie(session.CookieName, s).
			Expect().
			Status(http.StatusNotFound)
	})

	t.Run("bad request", func(t *testing.T) {
		t.Parallel()
		e := env.R(t)
		e.GET(path, ch.ID).
			WithCookie(session.CookieName, s).
			WithQuery("limit", -1).
			Expect().
			Status(http.StatusBadRequest)
	})

	t.Run("first page with pin, stamps and thread", func(t *testing.T) {
		t.Parallel()
		res := env.R(t).GET(path, ch.ID).
			WithCookie(session.CookieName, s).
			WithQuery("limit", 1).
			Expect().
			Status(http.StatusOK)
		res.Header("X-TRAQ-More").IsEqual("true")
		page := res.JSON().Array()
		page.Length().IsEqual(1)
		first := page.Value(0).Object()
		messageEquals(t, m2, first)
		first.Value("threadId").String().IsEqual(thread.ChannelID.String())
	})

	t.Run("last page", func(t *testing.T) {
		t.Parallel()
		res := env.R(t).GET(path, ch.ID).
			WithCookie(session.CookieName, s).
			WithQuery("limit", 1).
			WithQuery("offset", 1).
			Expect().
			Status(http.StatusOK)
		res.Header("X-TRAQ-More").IsEqual("false")
		page := res.JSON().Array()
		page.Length().IsEqual(1)
		messageEquals(t, m, page.Value(0).Object())
	})

	t.Run("success", func(t *testing.T) {
		t.Parallel()
		e := env.R(t)
		obj := e.GET(path, ch.ID).
			WithCookie(session.CookieName, s).
			Expect().
			Status(http.StatusOK).
			JSON().
			Array()

		obj.Length().IsEqual(2)

		messageEquals(t, m2, obj.Value(0).Object())
		messageEquals(t, m, obj.Value(1).Object())
	})
}

func TestHandlers_PostMessage(t *testing.T) {
	t.Parallel()

	path := "/api/v3/channels/{channelId}/messages"
	env := Setup(t, common1)
	user := env.CreateUser(t, rand)
	ch := env.CreateChannel(t, rand)
	archived := env.CreateChannel(t, rand)
	require.NoError(t, env.CM.UpdateChannel(context.TODO(), archived.ID, channelsvc.UpdateChannelArgs{Visibility: optional.From(false), UpdaterID: user.GetID()}))
	s := env.S(t, user.GetID())

	req := &PostMessageRequest{
		Content: "Hello, traP",
		Embed:   true,
	}

	t.Run("not logged in", func(t *testing.T) {
		t.Parallel()
		e := env.R(t)
		e.POST(path, ch.ID).
			WithJSON(req).
			Expect().
			Status(http.StatusUnauthorized)
	})

	t.Run("not found", func(t *testing.T) {
		t.Parallel()
		e := env.R(t)
		e.POST(path, uuid.Must(uuid.NewV4())).
			WithCookie(session.CookieName, s).
			WithJSON(req).
			Expect().
			Status(http.StatusNotFound)
	})

	t.Run("archived", func(t *testing.T) {
		t.Parallel()
		e := env.R(t)
		e.POST(path, archived.ID).
			WithCookie(session.CookieName, s).
			WithJSON(req).
			Expect().
			Status(http.StatusBadRequest)
	})

	t.Run("bad request", func(t *testing.T) {
		t.Parallel()
		e := env.R(t)
		e.POST(path, ch.ID).
			WithCookie(session.CookieName, s).
			WithJSON(&PostMessageRequest{Content: ""}).
			Expect().
			Status(http.StatusBadRequest)
	})

	t.Run("success", func(t *testing.T) {
		t.Parallel()
		e := env.R(t)
		obj := e.POST(path, ch.ID).
			WithCookie(session.CookieName, s).
			WithJSON(req).
			Expect().
			Status(http.StatusCreated).
			JSON().
			Object()

		obj.Value("id").String().NotEmpty()
		obj.Value("userId").String().IsEqual(user.GetID().String())
		obj.Value("channelId").String().IsEqual(ch.ID.String())
		obj.Value("content").String().IsEqual("Hello, traP")
		obj.Value("createdAt").String().NotEmpty()
		obj.Value("updatedAt").String().NotEmpty()
		obj.Value("pinned").Boolean().IsFalse()
		obj.Value("stamps").Array().Length().IsEqual(0)

		id, err := uuid.FromString(obj.Value("id").String().Raw())
		if assert.NoError(t, err) {
			m, err := env.MM.Get(context.TODO(), id)
			require.NoError(t, err)
			messageEquals(t, m, obj)
		}
	})
}

func TestHandlers_PostMessage_EmbedThread(t *testing.T) {
	t.Parallel()
	env := Setup(t, common1)
	user := env.CreateUser(t, rand)
	parent := env.CreateChannel(t, rand)
	msg := env.CreateMessage(t, user.GetID(), parent.ID, "parent")
	s := env.S(t, user.GetID())
	e := env.R(t)

	e.POST("/api/v3/threads").
		WithCookie(session.CookieName, s).
		WithJSON(&PostThreadRequest{Name: "計画/速報", ParentMessageID: msg.ID}).
		Expect().Status(http.StatusBadRequest)

	name := "計画 ／＃速報\t`案` $x$ @user \"\\📝\x00"
	thread := e.POST("/api/v3/threads").
		WithCookie(session.CookieName, s).
		WithJSON(&PostThreadRequest{Name: name, ParentMessageID: msg.ID}).
		Expect().Status(http.StatusCreated).JSON().Object()
	id := thread.Value("id").String().Raw()
	thread.Value("name").String().IsEqual(name)
	e.PATCH("/api/v3/threads/{threadId}", id).
		WithCookie(session.CookieName, s).
		WithJSON(&PatchThreadRequest{Name: optional.From("計画#速報")}).
		Expect().Status(http.StatusBadRequest)

	link := "#" + parent.Name + "/" + name
	content := e.POST("/api/v3/channels/{channelId}/messages", parent.ID).
		WithCookie(session.CookieName, s).
		WithJSON(&PostMessageRequest{Content: link + " の続き", Embed: true}).
		Expect().Status(http.StatusCreated).JSON().Object().Value("content").String().Raw()
	embeds, _ := mutil.ExtractEmbedding(content)
	require.Len(t, embeds, 1)
	assert.Equal(t, mutil.EmbeddedInfo{Type: "channel", ID: id, Raw: link}, *embeds[0])
	assert.Equal(t, link+" の続き", mutil.Parse(content).PlainText)
}

func TestHandlers_GetDirectMessages(t *testing.T) {
	t.Parallel()

	path := "/api/v3/users/{userId}/messages"
	env := Setup(t, common1)
	user := env.CreateUser(t, rand)
	user2 := env.CreateUser(t, rand)
	user3 := env.CreateUser(t, rand)
	dm := env.CreateDMChannel(t, user.GetID(), user2.GetID())
	m := env.CreateMessage(t, user.GetID(), dm.ID, rand)
	s := env.S(t, user.GetID())

	t.Run("not logged in", func(t *testing.T) {
		t.Parallel()
		e := env.R(t)
		e.GET(path, user2.GetID()).
			Expect().
			Status(http.StatusUnauthorized)
	})

	t.Run("not found", func(t *testing.T) {
		t.Parallel()
		e := env.R(t)
		e.GET(path, uuid.Must(uuid.NewV4())).
			WithCookie(session.CookieName, s).
			Expect().
			Status(http.StatusNotFound)
	})

	t.Run("bad request", func(t *testing.T) {
		t.Parallel()
		e := env.R(t)
		e.GET(path, user2.GetID()).
			WithCookie(session.CookieName, s).
			WithQuery("limit", -1).
			Expect().
			Status(http.StatusBadRequest)
	})

	t.Run("success (existing dm)", func(t *testing.T) {
		t.Parallel()
		e := env.R(t)
		res := e.GET(path, user2.GetID()).
			WithCookie(session.CookieName, s).
			Expect().
			Status(http.StatusOK)

		res.Header("X-TRAQ-More").IsEqual("false")
		obj := res.JSON().Array()
		obj.Length().IsEqual(1)
		messageEquals(t, m, obj.Value(0).Object())
	})

	t.Run("success (creating dm)", func(t *testing.T) {
		t.Parallel()
		e := env.R(t)
		obj := e.GET(path, user3.GetID()).
			WithCookie(session.CookieName, s).
			Expect().
			Status(http.StatusOK).
			JSON().
			Array()

		obj.Length().IsEqual(0)
	})
}

func TestHandlers_PostDirectMessage(t *testing.T) {
	t.Parallel()

	path := "/api/v3/users/{userId}/messages"
	env := Setup(t, common1)
	user := env.CreateUser(t, rand)
	user2 := env.CreateUser(t, rand)
	user3 := env.CreateUser(t, rand)
	dm := env.CreateDMChannel(t, user.GetID(), user2.GetID())
	s := env.S(t, user.GetID())

	req := &PostMessageRequest{
		Content: "Hello, traP",
		Embed:   true,
	}

	t.Run("not logged in", func(t *testing.T) {
		t.Parallel()
		e := env.R(t)
		e.POST(path, user2.GetID()).
			WithJSON(req).
			Expect().
			Status(http.StatusUnauthorized)
	})

	t.Run("not found", func(t *testing.T) {
		t.Parallel()
		e := env.R(t)
		e.POST(path, uuid.Must(uuid.NewV4())).
			WithCookie(session.CookieName, s).
			WithJSON(req).
			Expect().
			Status(http.StatusNotFound)
	})

	t.Run("bad request", func(t *testing.T) {
		t.Parallel()
		e := env.R(t)
		e.POST(path, user2.GetID()).
			WithCookie(session.CookieName, s).
			WithJSON(&PostMessageRequest{Content: ""}).
			Expect().
			Status(http.StatusBadRequest)
	})

	t.Run("success (existing dm)", func(t *testing.T) {
		t.Parallel()
		e := env.R(t)
		obj := e.POST(path, user2.GetID()).
			WithCookie(session.CookieName, s).
			WithJSON(req).
			Expect().
			Status(http.StatusCreated).
			JSON().
			Object()

		obj.Value("id").String().NotEmpty()
		obj.Value("userId").String().IsEqual(user.GetID().String())
		obj.Value("channelId").String().IsEqual(dm.ID.String())
		obj.Value("content").String().IsEqual("Hello, traP")
		obj.Value("createdAt").String().NotEmpty()
		obj.Value("updatedAt").String().NotEmpty()
		obj.Value("pinned").Boolean().IsFalse()
		obj.Value("stamps").Array().Length().IsEqual(0)

		id, err := uuid.FromString(obj.Value("id").String().Raw())
		if assert.NoError(t, err) {
			m, err := env.MM.Get(context.TODO(), id)
			require.NoError(t, err)
			messageEquals(t, m, obj)
		}
	})

	t.Run("success (creating dm)", func(t *testing.T) {
		t.Parallel()
		e := env.R(t)
		obj := e.POST(path, user3.GetID()).
			WithCookie(session.CookieName, s).
			WithJSON(req).
			Expect().
			Status(http.StatusCreated).
			JSON().
			Object()

		obj.Value("id").String().NotEmpty()
		obj.Value("userId").String().IsEqual(user.GetID().String())
		obj.Value("channelId").String().NotEmpty()
		obj.Value("content").String().IsEqual("Hello, traP")
		obj.Value("createdAt").String().NotEmpty()
		obj.Value("updatedAt").String().NotEmpty()
		obj.Value("pinned").Boolean().IsFalse()
		obj.Value("stamps").Array().Length().IsEqual(0)

		id, err := uuid.FromString(obj.Value("id").String().Raw())
		if assert.NoError(t, err) {
			m, err := env.MM.Get(context.TODO(), id)
			require.NoError(t, err)
			messageEquals(t, m, obj)
		}
	})
}
