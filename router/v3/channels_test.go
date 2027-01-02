package v3

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gavv/httpexpect/v2"
	"github.com/gofrs/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/repository"
	"github.com/traPtitech/traQ/router/session"
	channelsvc "github.com/traPtitech/traQ/service/channel"
	"github.com/traPtitech/traQ/utils/optional"
	"github.com/traPtitech/traQ/utils/random"
	"github.com/traPtitech/traQ/utils/set"
)

func messageStampEquals(t *testing.T, expect model.MessageStamp, actual *httpexpect.Object) {
	t.Helper()
	actual.Value("userId").String().IsEqual(expect.UserID.String())
	actual.Value("stampId").String().IsEqual(expect.StampID.String())
	actual.Value("count").Number().IsEqual(expect.Count)
	actual.Value("createdAt").String().NotEmpty()
	actual.Value("updatedAt").String().NotEmpty()
}

func messageEquals(t *testing.T, expect *model.Message, actual *httpexpect.Object) {
	t.Helper()
	actual.Keys().ContainsOnly("id", "userId", "channelId", "content", "createdAt", "updatedAt", "pinned", "stamps", "threadId")
	actual.Value("id").String().IsEqual(expect.ID.String())
	actual.Value("userId").String().IsEqual(expect.UserID.String())
	actual.Value("channelId").String().IsEqual(expect.ChannelID.String())
	actual.Value("content").String().IsEqual(expect.Text)
	actual.Value("createdAt").String().NotEmpty()
	actual.Value("updatedAt").String().NotEmpty()
	actual.Value("pinned").Boolean().IsEqual(expect.Pin != nil)

	stamps := actual.Value("stamps").Array()
	stamps.Length().IsEqual(len(expect.Stamps))
	for i, ex := range expect.Stamps {
		messageStampEquals(t, ex, stamps.Value(i).Object())
	}
}

func channelEquals(t *testing.T, expect *model.Channel, actual *httpexpect.Object) {
	t.Helper()
	actual.Value("id").String().IsEqual(expect.ID.String())
	if expect.ParentID == uuid.Nil {
		actual.Value("parentId").IsNull()
	} else {
		actual.Value("parentId").String().IsEqual(expect.ParentID.String())
	}
	actual.Value("archived").Boolean().IsEqual(expect.IsArchived())
	actual.Value("force").Boolean().IsEqual(expect.IsForced)
	actual.Value("topic").String().IsEqual(expect.Topic)
	actual.Value("name").String().IsEqual(expect.Name)
	childIDs := make([]interface{}, 0, len(expect.ChildrenID))
	for _, childID := range expect.ChildrenID {
		childIDs = append(childIDs, childID)
	}
	actual.Value("children").Array().ContainsOnly(childIDs...)
}

func channelListElementEquals(t *testing.T, expect []*model.Channel, actual *httpexpect.Array) {
	t.Helper()
	// copy to avoid modifying `expect`
	expectCopy := make([]*model.Channel, len(expect))
	copy(expectCopy, expect)

	channelCount := int(actual.Length().IsEqual(len(expect)).Raw())
	// do not use `expect`, use `expectCopy` instead
	for i := range channelCount {
		channelObj := actual.Value(i).Object()
		channelIDString := channelObj.Value("id").String().Raw()

		j := slices.IndexFunc(expectCopy, func(c *model.Channel) bool {
			return c.ID.String() == channelIDString
		})
		assert.NotEqual(t, -1, j, "channel not found in expect list")
		expectObj := expectCopy[j]
		channelEquals(t, expectObj, channelObj)
		expectCopy = append(expectCopy[:j], expectCopy[j+1:]...) // remove found channel from `expect`
	}
	assert.Empty(t, expectCopy)
}

func TestHandlers_GetChannels(t *testing.T) {
	t.Parallel()
	path := "/api/v3/channels"
	env := Setup(t, s2)
	user1 := env.CreateUser(t, rand)
	user2 := env.CreateUser(t, rand)
	user3 := env.CreateUser(t, rand)
	channel := env.CreateChannel(t, rand)
	subchannel := env.CreateSubchannel(t, channel, rand)
	dm := env.CreateDMChannel(t, user1.GetID(), user2.GetID())
	visibleThread := env.CreateThread(t, user1.GetID(), channel.ID)
	archivedThread := env.CreateThread(t, user1.GetID(), channel.ID)
	require.NoError(t, env.CM.UpdateThread(t.Context(), archivedThread.ChannelID, channelsvc.UpdateThreadArgs{
		UpdaterID:  user1.GetID(),
		Visibility: optional.From(false),
	}))
	etagThread := env.CreateThread(t, user1.GetID(), subchannel.ID)
	env.DeleteMessage(t, visibleThread.MessageID)
	user1Session := env.S(t, user1.GetID())
	user2Session := env.S(t, user2.GetID())
	user3Session := env.S(t, user3.GetID())

	t.Run("success (thread count ETag)", func(t *testing.T) {
		e := env.R(t)
		visible := e.GET(path).
			WithCookie(session.CookieName, user1Session).
			Expect().
			Status(http.StatusOK)
		visibleETag := visible.Header("ETag").NotEmpty().Raw()

		all := e.GET(path).
			WithCookie(session.CookieName, user1Session).
			WithQuery("include-archived-threads", true).
			Expect().
			Status(http.StatusOK)
		allETag := all.Header("ETag").NotEmpty().Raw()

		e.PATCH("/api/v3/threads/{channelId}", etagThread.ChannelID).
			WithCookie(session.CookieName, user1Session).
			WithJSON(&PatchThreadRequest{Archived: optional.From(true)}).
			Expect().
			Status(http.StatusNoContent)
		t.Cleanup(func() {
			require.NoError(t, env.CM.UpdateThread(context.Background(), etagThread.ChannelID, channelsvc.UpdateThreadArgs{
				UpdaterID:  user1.GetID(),
				Visibility: optional.From(true),
			}))
		})

		e.GET(path).
			WithCookie(session.CookieName, user1Session).
			WithQuery("include-archived-threads", true).
			WithHeader("If-None-Match", allETag).
			Expect().
			Status(http.StatusNotModified)

		updated := e.GET(path).
			WithCookie(session.CookieName, user1Session).
			WithHeader("If-None-Match", visibleETag).
			Expect().
			Status(http.StatusOK)
		updatedETag := updated.Header("ETag").NotEmpty().NotEqual(visibleETag).Raw()

		e.GET(path).
			WithCookie(session.CookieName, user1Session).
			WithHeader("If-None-Match", updatedETag).
			Expect().
			Status(http.StatusNotModified)
	})

	t.Run("not logged in", func(t *testing.T) {
		t.Parallel()
		e := env.R(t)
		e.GET(path).
			Expect().
			Status(http.StatusUnauthorized)
	})

	t.Run("success (include-dms=false)", func(t *testing.T) {
		t.Parallel()
		e := env.R(t)
		obj := e.GET(path).
			WithCookie(session.CookieName, user1Session).
			Expect().
			Status(http.StatusOK).
			JSON().
			Object()

		public := obj.Value("public").Array()
		channelListElementEquals(t, []*model.Channel{channel, subchannel}, public)
		for _, item := range public.Iter() {
			item.Object().Value("threadCount").Number().IsEqual(1)
		}
	})

	t.Run("success (include-dm=true, user1)", func(t *testing.T) {
		t.Parallel()
		e := env.R(t)
		obj := e.GET(path).
			WithCookie(session.CookieName, user1Session).
			WithQuery("include-dm", true).
			Expect().
			Status(http.StatusOK).
			JSON().
			Object()

		public := obj.Value("public").Array()
		channelListElementEquals(t, []*model.Channel{channel, subchannel}, public)

		dms := obj.Value("dm").Array()
		dms.Length().IsEqual(1)
		firstDM := dms.Value(0).Object()
		firstDM.Value("id").String().IsEqual(dm.ID.String())
		firstDM.Value("userId").String().IsEqual(user2.GetID().String())
		firstDM.NotContainsKey("threadCount")
	})

	t.Run("success (include-dm=true, user2)", func(t *testing.T) {
		t.Parallel()
		e := env.R(t)
		obj := e.GET(path).
			WithCookie(session.CookieName, user2Session).
			WithQuery("include-dm", true).
			Expect().
			Status(http.StatusOK).
			JSON().
			Object()

		public := obj.Value("public").Array()
		channelListElementEquals(t, []*model.Channel{channel, subchannel}, public)

		dms := obj.Value("dm").Array()
		dms.Length().IsEqual(1)
		firstDM := dms.Value(0).Object()
		firstDM.Value("id").String().IsEqual(dm.ID.String())
		firstDM.Value("userId").String().IsEqual(user1.GetID().String())
	})

	t.Run("success (include-dm=true, user3)", func(t *testing.T) {
		t.Parallel()
		e := env.R(t)
		obj := e.GET(path).
			WithCookie(session.CookieName, user3Session).
			WithQuery("include-dm", true).
			Expect().
			Status(http.StatusOK).
			JSON().
			Object()

		public := obj.Value("public").Array()
		channelListElementEquals(t, []*model.Channel{channel, subchannel}, public)

		dms := obj.Value("dm").Array()
		dms.Length().IsEqual(0)
	})

	t.Run("success (path=*, user1)", func(t *testing.T) {
		t.Parallel()
		e := env.R(t)
		obj := e.GET(path).
			WithCookie(session.CookieName, user1Session).
			WithQuery("path", env.CM.GetChannelPathFromID(context.TODO(), channel.ID)).
			Expect().
			Status(http.StatusOK).
			JSON().
			Object()

		public := obj.Value("public").Array()
		public.Length().IsEqual(1)
		channelEquals(t, channel, public.Value(0).Object())
		public.Value(0).Object().Value("threadCount").Number().IsEqual(1)
	})

	t.Run("success (path=*/*, user1)", func(t *testing.T) {
		t.Parallel()
		e := env.R(t)
		obj := e.GET(path).
			WithCookie(session.CookieName, user1Session).
			WithQuery("path", env.CM.GetChannelPathFromID(context.TODO(), subchannel.ID)).
			Expect().
			Status(http.StatusOK).
			JSON().
			Object()

		public := obj.Value("public").Array()
		public.Length().IsEqual(1)
		channel := public.Value(0).Object()
		channelEquals(t, subchannel, channel)
		channel.NotContainsKey("parentMessageId").NotContainsKey("creatorId")
	})

	for _, tt := range []struct {
		name                   string
		includeArchivedThreads string
		threadCount            int
	}{
		{
			name:                   "success (include-archived-threads=true)",
			includeArchivedThreads: "true",
			threadCount:            2,
		},
		{
			name:                   "success (include-archived-threads=false)",
			includeArchivedThreads: "false",
			threadCount:            1,
		},
		{
			name:                   "success (invalid include-archived-threads)",
			includeArchivedThreads: "invalid",
			threadCount:            1,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e := env.R(t)
			obj := e.GET(path).
				WithCookie(session.CookieName, user1Session).
				WithQuery("include-archived-threads", tt.includeArchivedThreads).
				Expect().
				Status(http.StatusOK).
				JSON().
				Object()

			public := obj.Value("public").Array()
			channelListElementEquals(t, []*model.Channel{channel, subchannel}, public)
			for _, item := range public.Iter() {
				ch := item.Object()
				if ch.Value("id").String().Raw() == channel.ID.String() {
					ch.Value("threadCount").Number().IsEqual(tt.threadCount)
				} else {
					ch.Value("threadCount").Number().IsEqual(1)
				}
			}

			obj = e.GET(path).
				WithCookie(session.CookieName, user1Session).
				WithQuery("path", env.CM.GetChannelPathFromID(context.TODO(), channel.ID)).
				WithQuery("include-archived-threads", tt.includeArchivedThreads).
				Expect().
				Status(http.StatusOK).
				JSON().
				Object()

			public = obj.Value("public").Array()
			public.Length().IsEqual(1)
			public.Value(0).Object().Value("threadCount").Number().IsEqual(tt.threadCount)
		})
	}

	t.Run("invalid path", func(t *testing.T) {
		t.Parallel()
		e := env.R(t)
		_ = e.GET(path).
			WithCookie(session.CookieName, user1Session).
			WithQuery("path", "invalid-channel-path").
			Expect().
			Status(http.StatusNotFound)
	})
}

func TestPostChannelRequest_Validate(t *testing.T) {
	t.Parallel()
	type fields struct {
		Name   string
		Parent optional.Of[uuid.UUID]
	}
	tests := []struct {
		name    string
		fields  fields
		wantErr bool
	}{
		{
			"empty name",
			fields{},
			true,
		},
		{
			"invalid name",
			fields{Name: "チャンネル"},
			true,
		},
		{
			"too long name",
			fields{Name: strings.Repeat("a", 50)},
			true,
		},
		{
			"success",
			fields{Name: "po"},
			false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := PostChannelRequest{
				Name:   tt.fields.Name,
				Parent: tt.fields.Parent,
			}
			if err := r.Validate(); (err != nil) != tt.wantErr {
				t.Errorf("Validate() error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

func TestPostThreadRequest_Validate(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		request PostThreadRequest
		wantErr bool
	}{
		{
			"empty name",
			PostThreadRequest{},
			true,
		},
		{
			"日本語スレッド名の許可",
			PostThreadRequest{Name: "チャンネル", ParentMessageID: uuid.Must(uuid.NewV7())},
			false,
		},
		{
			"success",
			PostThreadRequest{Name: "po", ParentMessageID: uuid.Must(uuid.NewV7())},
			false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := tt.request.Validate(); (err != nil) != tt.wantErr {
				t.Errorf("Validate() error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

func TestThreadNameValidation(t *testing.T) {
	t.Parallel()
	for _, name := range []string{
		"", "改\r行", "改\n行", "末尾\n", "改\r\n行", "改\v行", "改\f行",
		"改\u0085行", "改\u2028行", "改\u2029行", "a/b", "#先頭",
		strings.Repeat("📝", 192),
	} {
		assert.Error(t, (PostThreadRequest{Name: name, ParentMessageID: uuid.Must(uuid.NewV7())}).Validate(), "create %q", name)
		assert.Error(t, (PatchThreadRequest{Name: optional.From(name)}).Validate(), "rename to %q", name)
	}
	for _, name := range []string{" ／＃ 絵文字📝\t`案` $¥ @user ", strings.Repeat("📝", 191)} {
		assert.NoError(t, (PostThreadRequest{Name: name, ParentMessageID: uuid.Must(uuid.NewV7())}).Validate())
		assert.NoError(t, (PatchThreadRequest{Name: optional.From(name)}).Validate())
	}
	assert.NoError(t, (PatchThreadRequest{Archived: optional.From(true)}).Validate())
}

func TestHandlers_CreateChannels(t *testing.T) {
	t.Parallel()
	path := "/api/v3/channels"
	env := Setup(t, common1)
	user := env.CreateUser(t, rand)
	commonSession := env.S(t, user.GetID())

	t.Run("not logged in", func(t *testing.T) {
		t.Parallel()
		e := env.R(t)
		e.POST(path).
			WithJSON(&PostChannelRequest{Name: "po"}).
			Expect().
			Status(http.StatusUnauthorized)
	})

	t.Run("bad request (invalid name)", func(t *testing.T) {
		t.Parallel()
		e := env.R(t)
		e.POST(path).
			WithCookie(session.CookieName, commonSession).
			WithJSON(&PostChannelRequest{Name: "チャンネル"}).
			Expect().
			Status(http.StatusBadRequest)
	})

	t.Run("success", func(t *testing.T) {
		t.Parallel()
		e := env.R(t)
		cname1 := random.AlphaNumeric(20)
		obj := e.POST(path).
			WithCookie(session.CookieName, commonSession).
			WithJSON(&PostChannelRequest{Name: cname1}).
			Expect().
			Status(http.StatusCreated).
			JSON().
			Object()

		obj.Value("id").String().NotEmpty()
		obj.Value("parentId").IsNull()
		obj.Value("archived").Boolean().IsFalse()
		obj.Value("force").Boolean().IsFalse()
		obj.Value("topic").String().IsEmpty()
		obj.Value("name").String().IsEqual(cname1)
		obj.Value("children").Array().Length().IsEqual(0)
		obj.Value("threadCount").Number().IsEqual(0)

		c1, err := uuid.FromString(obj.Value("id").String().Raw())
		require.NoError(t, err)

		cname2 := random.AlphaNumeric(20)
		obj = e.POST(path).
			WithCookie(session.CookieName, commonSession).
			WithJSON(&PostChannelRequest{Name: cname2, Parent: optional.From(c1)}).
			Expect().
			Status(http.StatusCreated).
			JSON().
			Object()

		obj.Value("id").String().NotEmpty()
		obj.Value("parentId").String().IsEqual(c1.String())
		obj.Value("archived").Boolean().IsFalse()
		obj.Value("force").Boolean().IsFalse()
		obj.Value("topic").String().IsEmpty()
		obj.Value("name").String().IsEqual(cname2)
		obj.Value("children").Array().Length().IsEqual(0)
		obj.Value("threadCount").Number().IsEqual(0)
		obj.NotContainsKey("parentMessageId").NotContainsKey("creatorId")

		ch, err := env.CM.GetChannel(context.TODO(), c1)
		require.NoError(t, err)
		if assert.Len(t, ch.ChildrenID, 1) {
			assert.EqualValues(t, ch.ChildrenID[0].String(), obj.Value("id").String().Raw())
		}
	})
}

func TestHandlers_CreateThreads(t *testing.T) {
	t.Parallel()
	const path = "/api/v3/threads"
	env := Setup(t, common1)
	user := env.CreateUser(t, rand)
	commonSession := env.S(t, user.GetID())
	ctx := context.Background()

	t.Run("not logged in", func(t *testing.T) {
		t.Parallel()
		env.R(t).POST(path).
			WithJSON(&PostThreadRequest{Name: "thread", ParentMessageID: uuid.Must(uuid.NewV7())}).
			Expect().
			Status(http.StatusUnauthorized)
	})

	for _, name := range []string{"日本語スレッド", "thread"} {
		t.Run("success/"+name, func(t *testing.T) {
			t.Parallel()
			parent := env.CreateChannel(t, rand)
			parentMessageAuthor := env.CreateUser(t, rand)
			parentMessage := env.CreateMessage(t, parentMessageAuthor.GetID(), parent.ID, "parent")
			env.R(t).GET("/api/v3/messages/{messageId}", parentMessage.ID).
				WithCookie(session.CookieName, commonSession).
				Expect().
				Status(http.StatusOK).
				JSON().Object().Value("threadId").IsNull()

			obj := env.R(t).POST(path).
				WithCookie(session.CookieName, commonSession).
				WithJSON(&PostThreadRequest{Name: name, ParentMessageID: parentMessage.ID}).
				Expect().
				Status(http.StatusCreated).
				JSON().
				Object()

			obj.Value("parentChannelId").String().IsEqual(parent.ID.String())
			obj.Value("creatorId").String().IsEqual(user.GetID().String())
			obj.Value("parentMessageId").String().IsEqual(parentMessage.ID.String())
			obj.Value("archived").Boolean().IsFalse()
			obj.Value("name").String().IsEqual(name)

			id, err := uuid.FromString(obj.Value("id").String().Raw())
			require.NoError(t, err)

			env.R(t).GET("/api/v3/messages/{messageId}", parentMessage.ID).
				WithCookie(session.CookieName, commonSession).
				Expect().
				Status(http.StatusOK).
				JSON().Object().Value("threadId").String().IsEqual(id.String())

			ch, err := env.CM.GetChannel(ctx, id)
			require.NoError(t, err)
			assert.Equal(t, parent.ID, ch.ParentID)
			assert.Equal(t, model.ChannelTypeThread, ch.Type)

			var stored model.Thread
			require.NoError(t, env.DB.First(&stored, "channel_id = ?", id).Error)
			assert.Equal(t, parentMessage.ID, stored.MessageID)

			list := env.R(t).GET("/api/v3/channels/{channelId}/threads", parent.ID).
				WithCookie(session.CookieName, commonSession).
				Expect().
				Status(http.StatusOK).
				JSON().
				Array()
			list.Length().IsEqual(1)
			list.Value(0).Object().Value("id").String().IsEqual(id.String())
			list.Value(0).Object().Value("creatorId").String().IsEqual(user.GetID().String())
			list.Value(0).Object().Value("parentMessageId").String().IsEqual(parentMessage.ID.String())
		})
	}

	t.Run("parent message not found", func(t *testing.T) {
		t.Parallel()
		mid := uuid.Must(uuid.NewV7())

		env.R(t).POST(path).
			WithCookie(session.CookieName, commonSession).
			WithJSON(&PostThreadRequest{Name: "thread", ParentMessageID: mid}).
			Expect().
			Status(http.StatusNotFound)
	})

	t.Run("parent message deleted", func(t *testing.T) {
		t.Parallel()

		parent := env.CreateChannel(t, rand)
		msg := env.CreateMessage(t, user.GetID(), parent.ID, "deleted parent")
		mid := msg.ID
		env.DeleteMessage(t, mid)

		env.R(t).POST(path).
			WithCookie(session.CookieName, commonSession).
			WithJSON(&PostThreadRequest{Name: "thread", ParentMessageID: mid}).
			Expect().
			Status(http.StatusNotFound)
	})

	t.Run("reject thread parent", func(t *testing.T) {
		t.Parallel()
		parent := env.CreateChannel(t, rand)

		rootMessage := env.CreateMessage(t, user.GetID(), parent.ID, "root")

		th, err := env.CM.CreateThreadChannel(ctx, "first-thread", rootMessage.ID, user.GetID())
		require.NoError(t, err)
		parent = th.Channel
		msg := env.CreateMessage(t, user.GetID(), parent.ID, "parent")

		env.R(t).POST(path).
			WithCookie(session.CookieName, commonSession).
			WithJSON(&PostThreadRequest{Name: "nested-thread", ParentMessageID: msg.ID}).
			Expect().
			Status(http.StatusBadRequest)
	})

	t.Run("reject DM parent", func(t *testing.T) {
		t.Parallel()

		other := env.CreateUser(t, rand)
		parent := env.CreateDMChannel(t, user.GetID(), other.GetID())
		msg := env.CreateMessage(t, user.GetID(), parent.ID, "parent")

		env.R(t).POST(path).
			WithCookie(session.CookieName, commonSession).
			WithJSON(&PostThreadRequest{Name: "nested-thread", ParentMessageID: msg.ID}).
			Expect().
			Status(http.StatusBadRequest)
	})

	t.Run("reject archived parent", func(t *testing.T) {
		t.Parallel()
		parent := env.CreateChannel(t, rand)

		msg := env.CreateMessage(t, user.GetID(), parent.ID, "parent")
		require.NoError(t, env.CM.UpdateChannel(ctx, parent.ID, channelsvc.UpdateChannelArgs{Visibility: optional.From(false), UpdaterID: user.GetID()}))

		env.R(t).POST(path).
			WithCookie(session.CookieName, commonSession).
			WithJSON(&PostThreadRequest{Name: "nested-thread", ParentMessageID: msg.ID}).
			Expect().
			Status(http.StatusBadRequest)
	})

	t.Run("conflict/message", func(t *testing.T) {
		t.Parallel()
		parent := env.CreateChannel(t, rand)
		firstMessage := env.CreateMessage(t, user.GetID(), parent.ID, "first")
		name := "first-thread"

		_, err := env.CM.CreateThreadChannel(ctx, name, firstMessage.ID, user.GetID())
		require.NoError(t, err)

		env.R(t).POST(path).
			WithCookie(session.CookieName, commonSession).
			WithJSON(&PostThreadRequest{Name: "different-name", ParentMessageID: firstMessage.ID}).
			Expect().
			Status(http.StatusConflict)
		count, err := env.CountChildren(t.Context(), parent.ID)
		require.NoError(t, err)
		assert.EqualValues(t, 1, count)
	})

	t.Run("conflict/channel name", func(t *testing.T) {
		t.Parallel()
		parent := env.CreateChannel(t, rand)
		nextMessage := env.CreateMessage(t, user.GetID(), parent.ID, "next")
		name := "first-thread"

		_, err := env.CM.CreatePublicChannel(ctx, name, parent.ID, user.GetID())
		require.NoError(t, err)

		for _, duplicate := range []string{name, "First-Thread"} {
			env.R(t).POST(path).
				WithCookie(session.CookieName, commonSession).
				WithJSON(&PostThreadRequest{Name: duplicate, ParentMessageID: nextMessage.ID}).
				Expect().
				Status(http.StatusConflict)
		}
		count, err := env.CountChildren(t.Context(), parent.ID)
		require.NoError(t, err)
		assert.EqualValues(t, 1, count)
	})

	t.Run("conflict/thread name", func(t *testing.T) {
		t.Parallel()
		parent := env.CreateChannel(t, rand)
		firstMessage := env.CreateMessage(t, user.GetID(), parent.ID, "first")
		nextMessage := env.CreateMessage(t, user.GetID(), parent.ID, "next")
		name := "first-thread"

		_, err := env.CM.CreateThreadChannel(ctx, name, firstMessage.ID, user.GetID())
		require.NoError(t, err)

		for _, duplicate := range []string{name, "First-Thread"} {
			env.R(t).POST(path).
				WithCookie(session.CookieName, commonSession).
				WithJSON(&PostThreadRequest{Name: duplicate, ParentMessageID: nextMessage.ID}).
				Expect().
				Status(http.StatusConflict)
		}
		count, err := env.CountChildren(t.Context(), parent.ID)
		require.NoError(t, err)
		assert.EqualValues(t, 1, count)
	})
}

func TestHandlers_GetThreadChannels(t *testing.T) {
	t.Parallel()
	env := Setup(t, common1)
	user := env.CreateUser(t, rand)
	s := env.S(t, user.GetID())
	parent := env.CreateChannel(t, rand)
	other := env.CreateSubchannel(t, parent, rand)
	env.CreateThread(t, user.GetID(), other.ID)

	older := env.CreateThread(t, user.GetID(), parent.ID)
	archived := env.CreateThread(t, user.GetID(), parent.ID)
	newer := env.CreateThread(t, user.GetID(), parent.ID)
	require.NoError(t, env.CM.UpdateThread(t.Context(), archived.ChannelID, channelsvc.UpdateThreadArgs{
		UpdaterID: user.GetID(), Visibility: optional.From(false),
	}))

	get := func(t *testing.T, id uuid.UUID) *httpexpect.Request {
		t.Helper()
		return env.R(t).GET("/api/v3/channels/{channelId}/threads", id).WithCookie(session.CookieName, s)
	}
	for _, tt := range []struct {
		query string
		want  []uuid.UUID
	}{
		{"", []uuid.UUID{newer.ChannelID, older.ChannelID}},
		{"sort=createdAt&archived=false", []uuid.UUID{newer.ChannelID, older.ChannelID}},
		{"sort=-createdAt", []uuid.UUID{older.ChannelID, newer.ChannelID}},
		{"archived=true&limit=100", []uuid.UUID{newer.ChannelID, archived.ChannelID, older.ChannelID}},
		{"limit=1&offset=1", []uuid.UUID{older.ChannelID}},
		{"archived=true&limit=1&offset=1", []uuid.UUID{archived.ChannelID}},
		{"offset=2", nil},
	} {
		t.Run("list?"+tt.query, func(t *testing.T) {
			list := get(t, parent.ID).WithQueryString(tt.query).Expect().Status(http.StatusOK).JSON().Array()
			list.Length().IsEqual(len(tt.want))
			for i, id := range tt.want {
				list.Value(i).Object().Value("id").String().IsEqual(id.String())
			}
		})
	}

	t.Run("pagination with default limit", func(t *testing.T) {
		ch := env.CreateChannel(t, rand)
		ids := make([]string, 21)
		for i := range ids {
			ids[i] = env.CreateThread(t, user.GetID(), ch.ID).ChannelID.String()
		}
		slices.Reverse(ids)

		first := get(t, ch.ID).Expect().Status(http.StatusOK).JSON().Array()
		first.Length().IsEqual(20)
		for i, id := range ids[:20] {
			first.Value(i).Object().Value("id").String().IsEqual(id)
		}
		last := get(t, ch.ID).WithQuery("offset", 20).Expect().Status(http.StatusOK).JSON().Array()
		last.Length().IsEqual(1)
		last.Value(0).Object().Value("id").String().IsEqual(ids[20])
	})

	for _, query := range []string{"limit=0", "limit=101", "offset=-1", "sort=", "sort=1", "sort=updatedAt", "archived=invalid"} {
		t.Run("invalid?"+query, func(t *testing.T) {
			get(t, parent.ID).WithQueryString(query).Expect().Status(http.StatusBadRequest)
		})
	}

	dm := env.CreateDMChannel(t, user.GetID(), env.CreateUser(t, rand).GetID())
	get(t, dm.ID).Expect().Status(http.StatusBadRequest)
	get(t, newer.ChannelID).Expect().Status(http.StatusBadRequest)
	get(t, uuid.Must(uuid.NewV7())).Expect().Status(http.StatusNotFound)
}

func TestHandlers_GetChannel(t *testing.T) {
	t.Parallel()
	path := "/api/v3/channels/{channelId}"
	env := Setup(t, common1)
	user := env.CreateUser(t, rand)
	channel := env.CreateChannel(t, rand)
	commonSession := env.S(t, user.GetID())

	t.Run("not logged in", func(t *testing.T) {
		t.Parallel()
		e := env.R(t)
		e.GET(path, channel.ID).
			Expect().
			Status(http.StatusUnauthorized)
	})

	t.Run("not found", func(t *testing.T) {
		t.Parallel()
		e := env.R(t)
		e.GET(path, uuid.Must(uuid.NewV4()).String()).
			WithCookie(session.CookieName, commonSession).
			Expect().
			Status(http.StatusNotFound)
	})

	t.Run("success", func(t *testing.T) {
		t.Parallel()
		e := env.R(t)
		obj := e.GET(path, channel.ID.String()).
			WithCookie(session.CookieName, commonSession).
			Expect().
			Status(http.StatusOK).
			JSON().
			Object()

		channelEquals(t, channel, obj)
		obj.Value("threadCount").Number().IsEqual(0)
		obj.NotContainsKey("parentMessageId").NotContainsKey("creatorId")
	})

	t.Run("success (pretty)", func(t *testing.T) {
		t.Parallel()
		obj := env.R(t).GET(path, channel.ID.String()).
			WithCookie(session.CookieName, commonSession).
			WithQuery("pretty", true).
			Expect().
			Status(http.StatusOK).
			JSON().
			Object()
		obj.Value("threadCount").Number().IsEqual(0)
		obj.NotContainsKey("parentMessageId").NotContainsKey("creatorId")
	})

	t.Run("success (dm)", func(t *testing.T) {
		t.Parallel()
		other := env.CreateUser(t, rand)
		dm := env.CreateDMChannel(t, user.GetID(), other.GetID())

		for _, tt := range []struct {
			name                   string
			includeArchivedThreads bool
		}{
			{name: "default"},
			{name: "include archived threads", includeArchivedThreads: true},
		} {
			t.Run(tt.name, func(t *testing.T) {
				req := env.R(t).GET(path, dm.ID.String()).WithCookie(session.CookieName, commonSession)
				if tt.includeArchivedThreads {
					req.WithQuery("include-archived-threads", true)
				}
				obj := req.Expect().Status(http.StatusOK).JSON().Object()
				obj.NotContainsKey("parentMessageId").NotContainsKey("creatorId").NotContainsKey("threadCount")
			})
		}
	})

	t.Run("success (thread counts)", func(t *testing.T) {
		t.Parallel()
		parent := env.CreateChannel(t, rand)
		env.CreateThread(t, user.GetID(), parent.ID)
		thread := env.CreateThread(t, user.GetID(), parent.ID)
		require.NoError(t, env.CM.UpdateThread(context.TODO(), thread.ChannelID, channelsvc.UpdateThreadArgs{
			UpdaterID:  user.GetID(),
			Visibility: optional.From(false),
		}))

		for _, tt := range []struct {
			name                   string
			includeArchivedThreads string
			threadCount            int
		}{
			{
				name:                   "include archived threads",
				includeArchivedThreads: "true",
				threadCount:            2,
			},
			{
				name:                   "exclude archived threads",
				includeArchivedThreads: "false",
				threadCount:            1,
			},
			{
				name:                   "invalid include-archived-threads",
				includeArchivedThreads: "invalid",
				threadCount:            1,
			},
		} {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				e := env.R(t)
				obj := e.GET(path, parent.ID.String()).
					WithCookie(session.CookieName, commonSession).
					WithQuery("include-archived-threads", tt.includeArchivedThreads).
					Expect().
					Status(http.StatusOK).
					JSON().
					Object()

				obj.Value("threadCount").Number().IsEqual(tt.threadCount)
			})
		}
	})

	for _, tt := range []struct {
		name         string
		deleteParent bool
		archived     bool
	}{
		{name: "success (thread)"},
		{name: "success (thread with deleted parent message)", deleteParent: true},
		{name: "success (archived thread)", archived: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			parent := env.CreateChannel(t, rand)
			parentMessage := env.CreateMessage(t, user.GetID(), parent.ID, rand)
			creator := env.CreateUser(t, rand)
			thread, err := env.CM.CreateThreadChannel(context.TODO(), random.AlphaNumeric(20), parentMessage.ID, creator.GetID())
			require.NoError(t, err)
			if tt.deleteParent {
				env.DeleteMessage(t, parentMessage.ID)
			}
			threadChannel := *thread.Channel
			if tt.archived {
				require.NoError(t, env.CM.UpdateThread(context.TODO(), thread.ChannelID, channelsvc.UpdateThreadArgs{
					UpdaterID:  user.GetID(),
					Visibility: optional.From(false),
				}))
				threadChannel.IsVisible = false
			}

			e := env.R(t)
			obj := e.GET(path, thread.ChannelID.String()).
				WithCookie(session.CookieName, commonSession).
				WithQuery("include-archived-threads", true).
				Expect().
				Status(http.StatusOK).
				JSON().
				Object()

			channelEquals(t, &threadChannel, obj)
			obj.Value("parentMessageId").String().IsEqual(parentMessage.ID.String())
			obj.Value("creatorId").String().IsEqual(creator.GetID().String())
			obj.NotContainsKey("threadCount")
			e.GET(path, thread.ChannelID.String()).
				Expect().
				Status(http.StatusUnauthorized)
		})
	}
}

func TestPatchChannelRequest_Validate(t *testing.T) {
	t.Parallel()
	type fields struct {
		Name     optional.Of[string]
		Archived optional.Of[bool]
		Force    optional.Of[bool]
		Parent   optional.Of[uuid.UUID]
	}
	tests := []struct {
		name    string
		fields  fields
		wantErr bool
	}{
		{
			"empty",
			fields{},
			false,
		},
		{
			"empty name",
			fields{Name: optional.From("")},
			true,
		},
		{
			"invalid name",
			fields{Name: optional.From("チャンネル")},
			true,
		},
		{
			"too long name",
			fields{Name: optional.From(strings.Repeat("a", 50))},
			true,
		},
		{
			"success",
			fields{
				Name:     optional.From("po"),
				Archived: optional.From(true),
				Force:    optional.From(true),
				Parent:   optional.From(uuid.Must(uuid.NewV4())),
			},
			false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := PatchChannelRequest{
				Name:     tt.fields.Name,
				Archived: tt.fields.Archived,
				Force:    tt.fields.Force,
				Parent:   tt.fields.Parent,
			}
			if err := r.Validate(); (err != nil) != tt.wantErr {
				t.Errorf("Validate() error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

func TestHandlers_EditChannel(t *testing.T) {
	t.Parallel()
	path := "/api/v3/channels/{channelId}"
	env := Setup(t, common1)
	user := env.CreateUser(t, rand)
	admin := env.CreateAdmin(t, rand)
	userSession := env.S(t, user.GetID())
	adminSession := env.S(t, admin.GetID())

	channel := env.CreateChannel(t, rand)
	parent := env.CreateChannel(t, rand)
	unarchived := env.CreateChannel(t, rand)
	dm := env.CreateDMChannel(t, admin.GetID(), user.GetID())
	archived := env.CreateChannel(t, rand)
	require.NoError(t, env.CM.UpdateChannel(context.TODO(), archived.ID, channelsvc.UpdateChannelArgs{Visibility: optional.From(false), UpdaterID: admin.GetID()}))

	t.Run("not logged in", func(t *testing.T) {
		t.Parallel()
		e := env.R(t)
		e.PATCH(path, channel.ID).
			WithJSON(&PatchChannelRequest{Name: optional.From("po")}).
			Expect().
			Status(http.StatusUnauthorized)
	})

	t.Run("forbidden", func(t *testing.T) {
		t.Parallel()
		e := env.R(t)
		e.PATCH(path, channel.ID).
			WithCookie(session.CookieName, userSession).
			WithJSON(&PatchChannelRequest{Name: optional.From("po")}).
			Expect().
			Status(http.StatusForbidden)
	})

	t.Run("bad request (not public)", func(t *testing.T) {
		t.Parallel()
		e := env.R(t)
		newName := random.AlphaNumeric(20)
		e.PATCH(path, dm.ID).
			WithCookie(session.CookieName, adminSession).
			WithJSON(&PatchChannelRequest{Name: optional.From(newName)}).
			Expect().
			Status(http.StatusBadRequest).
			JSON().
			Object().
			Value("message").String().IsEqual("channel must be public")
	})

	t.Run("bad request (invalid name)", func(t *testing.T) {
		t.Parallel()
		e := env.R(t)
		e.PATCH(path, channel.ID).
			WithCookie(session.CookieName, adminSession).
			WithJSON(&PatchChannelRequest{Name: optional.From("チャンネル")}).
			Expect().
			Status(http.StatusBadRequest)
	})

	t.Run("not found", func(t *testing.T) {
		t.Parallel()
		e := env.R(t)
		e.PATCH(path, uuid.Must(uuid.NewV4()).String()).
			WithCookie(session.CookieName, adminSession).
			WithJSON(&PatchChannelRequest{Name: optional.From("チャンネル")}).
			Expect().
			Status(http.StatusNotFound)
	})

	t.Run("success (archive)", func(t *testing.T) {
		t.Parallel()
		ctx := context.Background()
		child := env.CreateSubchannel(t, unarchived, rand)
		directMessage := env.CreateMessage(t, user.GetID(), unarchived.ID, "direct")
		directThread, err := env.CM.CreateThreadChannel(ctx, "direct-thread", directMessage.ID, user.GetID())
		require.NoError(t, err)
		nestedMessage := env.CreateMessage(t, user.GetID(), child.ID, "nested")
		nestedThread, err := env.CM.CreateThreadChannel(ctx, "nested-thread", nestedMessage.ID, user.GetID())
		require.NoError(t, err)

		e := env.R(t)
		e.PATCH(path, unarchived.ID).
			WithCookie(session.CookieName, adminSession).
			WithJSON(&PatchChannelRequest{Archived: optional.From(true)}).
			Expect().
			Status(http.StatusNoContent)

		stored, err := env.Repository.GetChannel(ctx, unarchived.ID)
		require.NoError(t, err)
		assert.Equal(t, admin.GetID(), stored.UpdaterID)
		cached, err := env.CM.GetChannel(ctx, unarchived.ID)
		require.NoError(t, err)
		assert.Equal(t, admin.GetID(), cached.UpdaterID)
		for _, id := range []uuid.UUID{unarchived.ID, child.ID, directThread.ChannelID, nestedThread.ChannelID} {
			ch, err := env.CM.GetChannel(ctx, id)
			require.NoError(t, err)
			assert.True(t, ch.IsArchived(), "channel %s", id)
		}
	})

	t.Run("success (unarchive)", func(t *testing.T) {
		t.Parallel()
		e := env.R(t)
		e.PATCH(path, archived.ID).
			WithCookie(session.CookieName, adminSession).
			WithJSON(&PatchChannelRequest{Archived: optional.From(false)}).
			Expect().
			Status(http.StatusNoContent)

		ch, err := env.CM.GetChannel(context.TODO(), archived.ID)
		require.NoError(t, err)
		assert.False(t, ch.IsArchived())
	})

	t.Run("success", func(t *testing.T) {
		t.Parallel()
		e := env.R(t)
		newName := random.AlphaNumeric(20)
		e.PATCH(path, channel.ID).
			WithCookie(session.CookieName, adminSession).
			WithJSON(&PatchChannelRequest{Name: optional.From(newName), Force: optional.From(true), Parent: optional.From(parent.ID)}).
			Expect().
			Status(http.StatusNoContent)

		ch, err := env.CM.GetChannel(context.TODO(), channel.ID)
		require.NoError(t, err)
		assert.True(t, ch.IsForced)
		assert.EqualValues(t, newName, ch.Name)
		assert.EqualValues(t, parent.ID, ch.ParentID)
	})
}

func TestHandlers_EditThread(t *testing.T) {
	t.Parallel()
	const path = "/api/v3/threads/{channelId}"
	env := Setup(t, common1)
	user := env.CreateUser(t, rand)
	userSession := env.S(t, user.GetID())
	ctx := context.Background()

	t.Run("thread not found", func(t *testing.T) {
		t.Parallel()
		env.R(t).PATCH(path, uuid.Must(uuid.NewV7())).
			WithCookie(session.CookieName, userSession).
			WithJSON(&PatchThreadRequest{Name: optional.From("renamed")}).
			Expect().
			Status(http.StatusNotFound)
	})

	t.Run("rename with archived parent", func(t *testing.T) {
		t.Parallel()
		parent := env.CreateChannel(t, rand)
		parentMessage := env.CreateMessage(t, user.GetID(), parent.ID, "parent")
		thread, err := env.CM.CreateThreadChannel(ctx, "thread", parentMessage.ID, user.GetID())
		require.NoError(t, err)
		require.NoError(t, env.CM.UpdateChannel(ctx, parent.ID, channelsvc.UpdateChannelArgs{Visibility: optional.From(false), UpdaterID: user.GetID()}))

		env.R(t).PATCH(path, thread.ChannelID).
			WithCookie(session.CookieName, userSession).
			WithJSON(&PatchThreadRequest{Name: optional.From("renamed")}).
			Expect().
			Status(http.StatusBadRequest)

		stored, err := env.CM.GetChannel(ctx, thread.ChannelID)
		require.NoError(t, err)
		assert.Equal(t, "thread", stored.Name)
	})

	t.Run("duplicate sibling public channel name", func(t *testing.T) {
		t.Parallel()
		parent := env.CreateChannel(t, rand)
		parentMessage := env.CreateMessage(t, user.GetID(), parent.ID, "parent")
		thread, err := env.CM.CreateThreadChannel(ctx, "thread", parentMessage.ID, user.GetID())
		require.NoError(t, err)
		env.CreateSubchannel(t, parent, "sibling")

		env.R(t).PATCH(path, thread.ChannelID).
			WithCookie(session.CookieName, userSession).
			WithJSON(&PatchThreadRequest{Name: optional.From("sibling")}).
			Expect().
			Status(http.StatusConflict)

		stored, err := env.CM.GetChannel(ctx, thread.ChannelID)
		require.NoError(t, err)
		assert.Equal(t, "thread", stored.Name)
	})

	t.Run("duplicate sibling thread name", func(t *testing.T) {
		t.Parallel()
		parent := env.CreateChannel(t, rand)
		parentMessage := env.CreateMessage(t, user.GetID(), parent.ID, "parent")
		thread, err := env.CM.CreateThreadChannel(ctx, "thread", parentMessage.ID, user.GetID())
		require.NoError(t, err)
		siblingMessage := env.CreateMessage(t, user.GetID(), parent.ID, "sibling")
		_, err = env.CM.CreateThreadChannel(ctx, "sibling", siblingMessage.ID, user.GetID())
		require.NoError(t, err)

		for _, duplicate := range []string{"sibling", "Sibling"} {
			env.R(t).PATCH(path, thread.ChannelID).
				WithCookie(session.CookieName, userSession).
				WithJSON(&PatchThreadRequest{Name: optional.From(duplicate)}).
				Expect().
				Status(http.StatusConflict)
		}

		stored, err := env.CM.GetChannel(ctx, thread.ChannelID)
		require.NoError(t, err)
		assert.Equal(t, "thread", stored.Name)
	})

	t.Run("success rename to same name or change case", func(t *testing.T) {
		t.Parallel()
		parent := env.CreateChannel(t, rand)
		parentMessage := env.CreateMessage(t, user.GetID(), parent.ID, "parent")
		thread, err := env.CM.CreateThreadChannel(ctx, "thread", parentMessage.ID, user.GetID())
		require.NoError(t, err)

		for _, name := range []string{"thread", "Thread"} {
			env.R(t).PATCH(path, thread.ChannelID).
				WithCookie(session.CookieName, userSession).
				WithJSON(&PatchThreadRequest{Name: optional.From(name)}).
				Expect().
				Status(http.StatusNoContent)

			stored, err := env.CM.GetChannel(ctx, thread.ChannelID)
			require.NoError(t, err)
			assert.Equal(t, name, stored.Name)
		}
	})

	t.Run("success rename", func(t *testing.T) {
		t.Parallel()
		parent := env.CreateChannel(t, rand)
		parentMessage := env.CreateMessage(t, user.GetID(), parent.ID, "parent")
		thread, err := env.CM.CreateThreadChannel(ctx, "thread", parentMessage.ID, user.GetID())
		require.NoError(t, err)

		env.R(t).PATCH(path, thread.ChannelID).
			WithCookie(session.CookieName, userSession).
			WithJSON(&PatchThreadRequest{Name: optional.From("renamed")}).
			Expect().
			Status(http.StatusNoContent)

		stored, err := env.CM.GetChannel(ctx, thread.ChannelID)
		require.NoError(t, err)
		assert.Equal(t, "renamed", stored.Name)
	})
}

func TestHandlers_GetChannelStats(t *testing.T) {
	t.Parallel()
	path := "/api/v3/channels/{channelId}/stats"
	env := Setup(t, common1)
	user := env.CreateUser(t, rand)
	channel := env.CreateChannel(t, rand)
	m1 := env.CreateMessage(t, user.GetID(), channel.ID, rand)
	m2 := env.CreateMessage(t, user.GetID(), channel.ID, rand)
	stamp := env.CreateStamp(t, user.GetID(), rand)
	env.AddStampToMessage(t, m1.ID, stamp.ID, user.GetID())
	env.AddStampToMessage(t, m2.ID, stamp.ID, user.GetID())
	env.DeleteMessage(t, m2.ID)
	commonSession := env.S(t, user.GetID())

	t.Run("not logged in", func(t *testing.T) {
		t.Parallel()
		e := env.R(t)
		e.GET(path, channel.ID).
			Expect().
			Status(http.StatusUnauthorized)
	})

	t.Run("not found", func(t *testing.T) {
		t.Parallel()
		e := env.R(t)
		e.GET(path, uuid.Must(uuid.NewV4()).String()).
			WithCookie(session.CookieName, commonSession).
			Expect().
			Status(http.StatusNotFound)
	})

	t.Run("success (exclude-deleted-messages=false)", func(t *testing.T) {
		t.Parallel()
		e := env.R(t)
		obj := e.GET(path, channel.ID).
			WithCookie(session.CookieName, commonSession).
			Expect().
			Status(http.StatusOK).
			JSON().
			Object()

		obj.Value("totalMessageCount").Number().IsEqual(2)

		stamps := obj.Value("stamps").Array()
		stamps.Length().IsEqual(1)
		firstStamp := stamps.Value(0).Object()
		firstStamp.Value("id").String().IsEqual(stamp.ID.String())
		firstStamp.Value("count").Number().IsEqual(2)
		firstStamp.Value("total").Number().IsEqual(2)

		users := obj.Value("users").Array()
		users.Length().IsEqual(1)
		firstUser := users.Value(0).Object()
		firstUser.Value("id").String().IsEqual(user.GetID().String())
		firstUser.Value("messageCount").Number().IsEqual(2)
	})

	t.Run("success (exclude-deleted-messages=true)", func(t *testing.T) {
		t.Parallel()
		e := env.R(t)
		obj := e.GET(path, channel.ID).
			WithCookie(session.CookieName, commonSession).
			WithQuery("exclude-deleted-messages", true).
			Expect().
			Status(http.StatusOK).
			JSON().
			Object()

		obj.Value("totalMessageCount").Number().IsEqual(1)

		stamps := obj.Value("stamps").Array()
		stamps.Length().IsEqual(1)
		firstStamp := stamps.Value(0).Object()
		firstStamp.Value("id").String().IsEqual(stamp.ID.String())
		firstStamp.Value("count").Number().IsEqual(1)
		firstStamp.Value("total").Number().IsEqual(1)

		users := obj.Value("users").Array()
		users.Length().IsEqual(1)
		firstUser := users.Value(0).Object()
		firstUser.Value("id").String().IsEqual(user.GetID().String())
		firstUser.Value("messageCount").Number().IsEqual(1)
	})
}

func TestHandlers_GetChannelTopic(t *testing.T) {
	t.Parallel()
	path := "/api/v3/channels/{channelId}/topic"
	env := Setup(t, common1)
	user := env.CreateUser(t, rand)
	user2 := env.CreateUser(t, rand)
	dm := env.CreateDMChannel(t, user.GetID(), user2.GetID())
	channel := env.CreateChannel(t, rand)
	require.NoError(t, env.CM.UpdateChannel(context.TODO(), channel.ID, channelsvc.UpdateChannelArgs{Topic: optional.From("this is channel topic")}))
	commonSession := env.S(t, user.GetID())

	t.Run("not logged in", func(t *testing.T) {
		t.Parallel()
		e := env.R(t)
		e.GET(path, channel.ID).
			Expect().
			Status(http.StatusUnauthorized)
	})

	t.Run("not found", func(t *testing.T) {
		t.Parallel()
		e := env.R(t)
		e.GET(path, uuid.Must(uuid.NewV4()).String()).
			WithCookie(session.CookieName, commonSession).
			Expect().
			Status(http.StatusNotFound)
	})

	t.Run("not public", func(t *testing.T) {
		t.Parallel()
		e := env.R(t)
		e.GET(path, dm.ID.String()).
			WithCookie(session.CookieName, commonSession).
			Expect().
			Status(http.StatusBadRequest).
			JSON().
			Object().
			Value("message").String().IsEqual("channel must be public")
	})

	t.Run("success", func(t *testing.T) {
		t.Parallel()
		e := env.R(t)
		e.GET(path, channel.ID.String()).
			WithCookie(session.CookieName, commonSession).
			Expect().
			Status(http.StatusOK).
			JSON().
			Object().
			Value("topic").
			IsEqual("this is channel topic")
	})
}

func TestHandlers_EditChannelTopic(t *testing.T) {
	t.Parallel()

	path := "/api/v3/channels/{channelId}/topic"
	env := Setup(t, common1)
	user := env.CreateUser(t, rand)
	user2 := env.CreateUser(t, rand)
	dm := env.CreateDMChannel(t, user.GetID(), user2.GetID())
	channel := env.CreateChannel(t, rand)
	archived := env.CreateChannel(t, rand)
	require.NoError(t, env.CM.UpdateChannel(context.TODO(), archived.ID, channelsvc.UpdateChannelArgs{Visibility: optional.From(false), UpdaterID: user.GetID()}))
	commonSession := env.S(t, user.GetID())

	t.Run("not logged in", func(t *testing.T) {
		t.Parallel()
		e := env.R(t)
		e.PUT(path, channel.ID).
			Expect().
			Status(http.StatusUnauthorized)
	})

	t.Run("not found", func(t *testing.T) {
		t.Parallel()
		e := env.R(t)
		e.PUT(path, uuid.Must(uuid.NewV4()).String()).
			WithCookie(session.CookieName, commonSession).
			WithJSON(&PutChannelTopicRequest{Topic: "test"}).
			Expect().
			Status(http.StatusNotFound)
	})

	t.Run("bad request (not public)", func(t *testing.T) {
		t.Parallel()
		e := env.R(t)
		e.PUT(path, dm.ID.String()).
			WithCookie(session.CookieName, commonSession).
			WithJSON(&PutChannelTopicRequest{Topic: "test"}).
			Expect().
			Status(http.StatusBadRequest).
			JSON().
			Object().
			Value("message").String().IsEqual("channel must be public")
	})

	t.Run("bad request (archived)", func(t *testing.T) {
		t.Parallel()
		e := env.R(t)
		e.PUT(path, archived.ID.String()).
			WithCookie(session.CookieName, commonSession).
			WithJSON(&PutChannelTopicRequest{Topic: "test"}).
			Expect().
			Status(http.StatusBadRequest)
	})

	t.Run("bad request (over 500 letters)", func(t *testing.T) {
		t.Parallel()
		e := env.R(t)
		e.PUT(path, channel.ID.String()).
			WithCookie(session.CookieName, commonSession).
			WithJSON(&PutChannelTopicRequest{Topic: strings.Repeat("a", 501)}).
			Expect().
			Status(http.StatusBadRequest)
	})

	t.Run("success", func(t *testing.T) {
		t.Parallel()
		e := env.R(t)
		e.PUT(path, channel.ID.String()).
			WithCookie(session.CookieName, commonSession).
			WithJSON(&PutChannelTopicRequest{Topic: "test"}).
			Expect().
			Status(http.StatusNoContent)

		ch, err := env.CM.GetChannel(context.TODO(), channel.ID)
		require.NoError(t, err)
		assert.EqualValues(t, "test", ch.Topic)

		e.PUT(path, channel.ID.String()).
			WithCookie(session.CookieName, commonSession).
			WithJSON(&PutChannelTopicRequest{Topic: ""}).
			Expect().
			Status(http.StatusNoContent)

		ch, err = env.CM.GetChannel(context.TODO(), channel.ID)
		require.NoError(t, err)
		assert.EqualValues(t, "", ch.Topic)

		e.PUT(path, channel.ID.String()).
			WithCookie(session.CookieName, commonSession).
			WithJSON(&PutChannelTopicRequest{Topic: strings.Repeat("a", 500)}).
			Expect().
			Status(http.StatusNoContent)

		ch, err = env.CM.GetChannel(context.TODO(), channel.ID)
		require.NoError(t, err)
		assert.EqualValues(t, strings.Repeat("a", 500), ch.Topic)
	})
}

func TestHandlers_GetChannelPins(t *testing.T) {
	t.Parallel()

	path := "/api/v3/channels/{channelId}/pins"
	env := Setup(t, common1)
	user := env.CreateUser(t, rand)
	channel := env.CreateChannel(t, rand)
	m1 := env.CreateMessage(t, user.GetID(), channel.ID, rand)
	env.CreateMessage(t, user.GetID(), channel.ID, rand)
	_, err := env.MM.Pin(context.TODO(), m1.ID, user.GetID())
	require.NoError(t, err)
	m1, err = env.MM.Get(context.TODO(), m1.ID)
	require.NoError(t, err)
	commonSession := env.S(t, user.GetID())

	t.Run("not logged in", func(t *testing.T) {
		t.Parallel()
		e := env.R(t)
		e.GET(path, channel.ID).
			Expect().
			Status(http.StatusUnauthorized)
	})

	t.Run("not found", func(t *testing.T) {
		t.Parallel()
		e := env.R(t)
		e.GET(path, uuid.Must(uuid.NewV4()).String()).
			WithCookie(session.CookieName, commonSession).
			Expect().
			Status(http.StatusNotFound)
	})

	t.Run("success", func(t *testing.T) {
		t.Parallel()
		e := env.R(t)
		obj := e.GET(path, channel.ID.String()).
			WithCookie(session.CookieName, commonSession).
			Expect().
			Status(http.StatusOK).
			JSON().
			Array()

		obj.Length().IsEqual(1)

		first := obj.Value(0).Object()
		first.Value("userId").String().IsEqual(user.GetID().String())
		first.Value("pinnedAt").String().NotEmpty()

		messageEquals(t, m1, first.Value("message").Object())
	})
}

func Test_channelEventsQuery_Validate(t *testing.T) {
	t.Parallel()

	type fields struct {
		Limit     int
		Offset    int
		Since     optional.Of[time.Time]
		Until     optional.Of[time.Time]
		Inclusive bool
		Order     string
	}
	tests := []struct {
		name    string
		fields  fields
		wantErr bool
	}{
		{
			"zero",
			fields{},
			false,
		},
		{
			"negative offset",
			fields{Offset: -1},
			true,
		},
		{
			"too large limit",
			fields{Limit: 1000},
			true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			q := &channelEventsQuery{
				Limit:     tt.fields.Limit,
				Offset:    tt.fields.Offset,
				Since:     tt.fields.Since,
				Until:     tt.fields.Until,
				Inclusive: tt.fields.Inclusive,
				Order:     tt.fields.Order,
			}
			if err := q.Validate(); (err != nil) != tt.wantErr {
				t.Errorf("Validate() error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

func TestHandlers_GetChannelEvents(t *testing.T) {
	t.Parallel()

	path := "/api/v3/channels/{channelId}/events"
	env := Setup(t, common1)
	user := env.CreateUser(t, rand)
	channel := env.CreateChannel(t, rand)
	// TopicChanged
	require.NoError(t, env.CM.UpdateChannel(context.TODO(), channel.ID, channelsvc.UpdateChannelArgs{UpdaterID: user.GetID(), Topic: optional.From("test topic")}))
	commonSession := env.S(t, user.GetID())

	t.Run("not logged in", func(t *testing.T) {
		t.Parallel()
		e := env.R(t)
		e.GET(path, channel.ID).
			Expect().
			Status(http.StatusUnauthorized)
	})

	t.Run("not found", func(t *testing.T) {
		t.Parallel()
		e := env.R(t)
		e.GET(path, uuid.Must(uuid.NewV4()).String()).
			WithCookie(session.CookieName, commonSession).
			Expect().
			Status(http.StatusNotFound)
	})

	t.Run("bad request", func(t *testing.T) {
		t.Parallel()
		e := env.R(t)
		e.GET(path, channel.ID.String()).
			WithCookie(session.CookieName, commonSession).
			WithQuery("limit", -1).
			Expect().
			Status(http.StatusBadRequest)
	})

	t.Run("success", func(t *testing.T) {
		t.Parallel()
		e := env.R(t)
		obj := e.GET(path, channel.ID.String()).
			WithCookie(session.CookieName, commonSession).
			Expect().
			Status(http.StatusOK).
			JSON().
			Array()

		obj.Length().IsEqual(1)

		first := obj.Value(0).Object()
		first.Value("type").String().IsEqual("TopicChanged")
		first.Value("datetime").String().NotEmpty()

		detail := first.Value("detail").Object()
		detail.Value("userId").String().IsEqual(user.GetID().String())
		detail.Value("before").String().IsEqual("")
		detail.Value("after").String().IsEqual("test topic")
	})
}

func TestHandlers_GetChannelSubscribers(t *testing.T) {
	t.Parallel()

	path := "/api/v3/channels/{channelId}/subscribers"
	env := Setup(t, common1)
	user := env.CreateUser(t, rand)
	user2 := env.CreateUser(t, rand)
	channel := env.CreateChannel(t, rand)
	err := env.CM.SetChannelSubscription(t.Context(), user.GetID(), channel.ID, model.ChannelSubscribeLevelMarkAndNotify)
	require.NoError(t, err)
	forced := env.CreateChannel(t, rand)
	require.NoError(t, env.CM.UpdateChannel(context.TODO(), forced.ID, channelsvc.UpdateChannelArgs{ForcedNotification: optional.From(true)}))
	dm := env.CreateDMChannel(t, user.GetID(), user2.GetID())
	commonSession := env.S(t, user.GetID())

	t.Run("not logged in", func(t *testing.T) {
		t.Parallel()
		e := env.R(t)
		e.GET(path, channel.ID).
			Expect().
			Status(http.StatusUnauthorized)
	})

	t.Run("not found", func(t *testing.T) {
		t.Parallel()
		e := env.R(t)
		e.GET(path, uuid.Must(uuid.NewV4()).String()).
			WithCookie(session.CookieName, commonSession).
			Expect().
			Status(http.StatusNotFound)
	})

	t.Run("forbidden (forced)", func(t *testing.T) {
		t.Parallel()
		e := env.R(t)
		e.GET(path, forced.ID.String()).
			WithCookie(session.CookieName, commonSession).
			Expect().
			Status(http.StatusForbidden)
	})

	t.Run("forbidden (dm)", func(t *testing.T) {
		t.Parallel()
		e := env.R(t)
		e.GET(path, dm.ID.String()).
			WithCookie(session.CookieName, commonSession).
			Expect().
			Status(http.StatusForbidden)
	})

	t.Run("success", func(t *testing.T) {
		t.Parallel()
		e := env.R(t)
		obj := e.GET(path, channel.ID.String()).
			WithCookie(session.CookieName, commonSession).
			Expect().
			Status(http.StatusOK).
			JSON().
			Array()

		obj.Length().IsEqual(1)
		obj.Value(0).String().IsEqual(user.GetID().String())
	})

	t.Run("success (thread)", func(t *testing.T) {
		t.Parallel()

		thread := env.CreateThread(t, user.GetID(), channel.ID)
		require.NoError(t, env.CM.SetThreadSubscription(context.TODO(), user.GetID(), thread.ChannelID, -1))

		obj := env.R(t).GET(path, thread.ChannelID).
			WithCookie(session.CookieName, commonSession).
			Expect().
			Status(http.StatusOK).
			JSON().
			Array()

		obj.Length().IsEqual(1)
		obj.Value(0).String().IsEqual(user.GetID().String())
	})
}

func TestHandlers_SetChannelSubscribers(t *testing.T) {
	t.Parallel()

	path := "/api/v3/channels/{channelId}/subscribers"
	env := Setup(t, common1)
	user := env.CreateUser(t, rand)
	user2 := env.CreateUser(t, rand)
	// user: none
	// user2: mark and notify
	channel := env.CreateChannel(t, rand)
	err := env.CM.SetChannelSubscription(t.Context(), user2.GetID(), channel.ID, model.ChannelSubscribeLevelMarkAndNotify)
	require.NoError(t, err)
	forced := env.CreateChannel(t, rand)
	require.NoError(t, env.CM.UpdateChannel(context.TODO(), forced.ID, channelsvc.UpdateChannelArgs{ForcedNotification: optional.From(true)}))
	dm := env.CreateDMChannel(t, user.GetID(), user2.GetID())
	commonSession := env.S(t, user.GetID())

	t.Run("not logged in", func(t *testing.T) {
		t.Parallel()
		e := env.R(t)
		e.PUT(path, channel.ID).
			WithJSON(&PutChannelSubscribersRequest{On: set.UUID{user.GetID(): struct{}{}}}).
			Expect().
			Status(http.StatusUnauthorized)
	})

	t.Run("not found", func(t *testing.T) {
		t.Parallel()
		e := env.R(t)
		e.PUT(path, uuid.Must(uuid.NewV4()).String()).
			WithCookie(session.CookieName, commonSession).
			WithJSON(&PutChannelSubscribersRequest{On: set.UUID{user.GetID(): struct{}{}}}).
			Expect().
			Status(http.StatusNotFound)
	})

	t.Run("forbidden (forced)", func(t *testing.T) {
		t.Parallel()
		e := env.R(t)
		e.PUT(path, forced.ID.String()).
			WithCookie(session.CookieName, commonSession).
			WithJSON(&PutChannelSubscribersRequest{On: set.UUID{user.GetID(): struct{}{}}}).
			Expect().
			Status(http.StatusForbidden)
	})

	t.Run("forbidden (dm)", func(t *testing.T) {
		t.Parallel()
		e := env.R(t)
		e.PUT(path, dm.ID.String()).
			WithCookie(session.CookieName, commonSession).
			WithJSON(&PutChannelSubscribersRequest{On: set.UUID{user.GetID(): struct{}{}}}).
			Expect().
			Status(http.StatusForbidden)
	})

	t.Run("success", func(t *testing.T) {
		t.Parallel()
		e := env.R(t)
		e.PUT(path, channel.ID.String()).
			WithCookie(session.CookieName, commonSession).
			WithJSON(&PutChannelSubscribersRequest{On: set.UUID{user.GetID(): struct{}{}}}).
			Expect().
			Status(http.StatusNoContent)

		subs, err := env.Repository.GetChannelSubscriptions(context.TODO(), repository.ChannelSubscriptionQuery{ChannelID: optional.From(channel.ID)})
		require.NoError(t, err)

		if assert.Len(t, subs, 1) {
			require.EqualValues(t, channel.ID, subs[0].ChannelID)
			assert.EqualValues(t, user.GetID(), subs[0].UserID)
			assert.True(t, subs[0].Mark)
			assert.True(t, subs[0].Notify)
		}
	})

	t.Run("success (thread)", func(t *testing.T) {
		t.Parallel()

		parent := env.CreateChannel(t, rand)
		thread := env.CreateThread(t, user.GetID(), parent.ID)
		require.NoError(t, env.CM.SetThreadSubscription(context.TODO(), user.GetID(), thread.ChannelID, 0))

		// 親のデフォルトから通知されるuser2を外し、userを通知対象にする。
		require.NoError(t, env.CM.SetThreadSubscriptionDefault(context.TODO(), user2.GetID(), parent.ID, 2))

		env.R(t).PUT(path, thread.ChannelID).
			WithCookie(session.CookieName, commonSession).
			WithJSON(&PutChannelSubscribersRequest{On: set.UUID{user.GetID(): struct{}{}, uuid.Must(uuid.NewV4()): struct{}{}}}).
			Expect().Status(http.StatusNoContent)

		obj := env.R(t).GET(path, thread.ChannelID).
			WithCookie(session.CookieName, commonSession).
			Expect().Status(http.StatusOK).JSON().Array()

		obj.Length().IsEqual(1)
		obj.Value(0).String().IsEqual(user.GetID().String())
	})
}

func TestHandlers_EditChannelSubscribers(t *testing.T) {
	t.Parallel()

	path := "/api/v3/channels/{channelId}/subscribers"
	env := Setup(t, common1)
	user := env.CreateUser(t, rand)
	user2 := env.CreateUser(t, rand)
	user3 := env.CreateUser(t, rand)
	user4 := env.CreateUser(t, rand)
	user5 := env.CreateUser(t, rand)
	// user: none
	// user2: mark
	// user3: mark and notify
	// user4: mark and notify
	// user5: mark and notify
	channel := env.CreateChannel(t, rand)
	for id, level := range map[uuid.UUID]model.ChannelSubscribeLevel{
		user2.GetID(): model.ChannelSubscribeLevelMark,
		user3.GetID(): model.ChannelSubscribeLevelMarkAndNotify,
		user4.GetID(): model.ChannelSubscribeLevelMarkAndNotify,
		user5.GetID(): model.ChannelSubscribeLevelMarkAndNotify,
	} {
		require.NoError(t, env.CM.SetChannelSubscription(t.Context(), id, channel.ID, level))
	}
	forced := env.CreateChannel(t, rand)
	require.NoError(t, env.CM.UpdateChannel(context.TODO(), forced.ID, channelsvc.UpdateChannelArgs{ForcedNotification: optional.From(true)}))
	dm := env.CreateDMChannel(t, user.GetID(), user2.GetID())
	commonSession := env.S(t, user.GetID())

	req := &PatchChannelSubscribersRequest{
		On: set.UUID{
			user.GetID():  struct{}{},
			user5.GetID(): struct{}{},
		},
		Off: set.UUID{
			user2.GetID(): struct{}{},
			user3.GetID(): struct{}{},
			user5.GetID(): struct{}{},
		},
	}

	t.Run("not logged in", func(t *testing.T) {
		t.Parallel()
		e := env.R(t)
		e.PATCH(path, channel.ID).
			WithJSON(req).
			Expect().
			Status(http.StatusUnauthorized)
	})

	t.Run("not found", func(t *testing.T) {
		t.Parallel()
		e := env.R(t)
		e.PATCH(path, uuid.Must(uuid.NewV4()).String()).
			WithCookie(session.CookieName, commonSession).
			WithJSON(req).
			Expect().
			Status(http.StatusNotFound)
	})

	t.Run("forbidden (forced)", func(t *testing.T) {
		t.Parallel()
		e := env.R(t)
		e.PATCH(path, forced.ID.String()).
			WithCookie(session.CookieName, commonSession).
			WithJSON(req).
			Expect().
			Status(http.StatusForbidden)
	})

	t.Run("forbidden (dm)", func(t *testing.T) {
		t.Parallel()
		e := env.R(t)
		e.PATCH(path, dm.ID.String()).
			WithCookie(session.CookieName, commonSession).
			WithJSON(req).
			Expect().
			Status(http.StatusForbidden)
	})

	t.Run("success", func(t *testing.T) {
		t.Parallel()
		e := env.R(t)
		e.PATCH(path, channel.ID.String()).
			WithCookie(session.CookieName, commonSession).
			WithJSON(req).
			Expect().
			Status(http.StatusNoContent)

		subs, err := env.Repository.GetChannelSubscriptions(context.TODO(), repository.ChannelSubscriptionQuery{ChannelID: optional.From(channel.ID)})
		require.NoError(t, err)

		if assert.Len(t, subs, 4) {
			require.EqualValues(t, channel.ID, subs[0].ChannelID)
			require.EqualValues(t, channel.ID, subs[1].ChannelID)
			require.EqualValues(t, channel.ID, subs[2].ChannelID)
			require.EqualValues(t, channel.ID, subs[3].ChannelID)

			subsMap := map[uuid.UUID]model.ChannelSubscribeLevel{}
			for _, subscription := range subs {
				if subscription.Mark && subscription.Notify {
					subsMap[subscription.UserID] = model.ChannelSubscribeLevelMarkAndNotify
				} else if subscription.Mark {
					subsMap[subscription.UserID] = model.ChannelSubscribeLevelMark
				} else {
					subsMap[subscription.UserID] = model.ChannelSubscribeLevelNone
				}
			}

			assert.EqualValues(t, model.ChannelSubscribeLevelMarkAndNotify, subsMap[user.GetID()])
			assert.EqualValues(t, model.ChannelSubscribeLevelMark, subsMap[user2.GetID()])
			assert.EqualValues(t, model.ChannelSubscribeLevelMarkAndNotify, subsMap[user4.GetID()])
			assert.EqualValues(t, model.ChannelSubscribeLevelMarkAndNotify, subsMap[user5.GetID()])
		}
	})

	t.Run("success (thread)", func(t *testing.T) {
		t.Parallel()

		parent := env.CreateChannel(t, rand)
		thread := env.CreateThread(t, user.GetID(), parent.ID)
		require.NoError(t, env.CM.SetThreadSubscription(context.TODO(), user.GetID(), thread.ChannelID, 0))

		// 親のデフォルトから通知されるuser2を外し、userを通知対象にする。
		require.NoError(t, env.CM.SetThreadSubscriptionDefault(context.TODO(), user2.GetID(), parent.ID, 2))

		// onとoffの両方に含まれるuser3は継承設定のままにする。
		require.NoError(t, env.CM.SetThreadSubscriptionDefault(context.TODO(), user3.GetID(), parent.ID, 2))

		env.R(t).PATCH(path, thread.ChannelID).
			WithCookie(session.CookieName, commonSession).
			WithJSON(&PatchChannelSubscribersRequest{On: set.UUID{user.GetID(): struct{}{}, user3.GetID(): struct{}{}, uuid.Must(uuid.NewV4()): struct{}{}}, Off: set.UUID{user2.GetID(): struct{}{}, user3.GetID(): struct{}{}}}).
			Expect().Status(http.StatusNoContent)

		obj := env.R(t).GET(path, thread.ChannelID).
			WithCookie(session.CookieName, commonSession).
			Expect().Status(http.StatusOK).JSON().Array()

		obj.Length().IsEqual(2)
		obj.ContainsOnly(user.GetID().String(), user3.GetID().String())

		_, err := env.Repository.GetThreadSubscription(context.TODO(), user3.GetID(), thread.ChannelID)
		assert.ErrorIs(t, err, repository.ErrNotFound)
	})
}

func TestHandlers_GetUserDMChannel(t *testing.T) {
	t.Parallel()

	path := "/api/v3/users/{userId}/dm-channel"
	env := Setup(t, common1)
	user := env.CreateUser(t, rand)
	user2 := env.CreateUser(t, rand)
	user3 := env.CreateUser(t, rand)
	dm := env.CreateDMChannel(t, user.GetID(), user2.GetID())
	commonSession := env.S(t, user.GetID())

	t.Run("not logged in", func(t *testing.T) {
		t.Parallel()
		e := env.R(t)
		e.GET(path, user2.GetID().String()).
			Expect().
			Status(http.StatusUnauthorized)
	})

	t.Run("not found", func(t *testing.T) {
		t.Parallel()
		e := env.R(t)
		e.GET(path, uuid.Must(uuid.NewV4()).String()).
			WithCookie(session.CookieName, commonSession).
			Expect().
			Status(http.StatusNotFound)
	})

	t.Run("success (existing dm)", func(t *testing.T) {
		t.Parallel()
		e := env.R(t)
		obj := e.GET(path, user2.GetID().String()).
			WithCookie(session.CookieName, commonSession).
			Expect().
			Status(http.StatusOK).
			JSON().
			Object()

		obj.Value("id").String().IsEqual(dm.ID.String())
		obj.Value("userId").String().IsEqual(user2.GetID().String())
	})

	t.Run("success (creating dm)", func(t *testing.T) {
		t.Parallel()
		e := env.R(t)
		obj := e.GET(path, user3.GetID().String()).
			WithCookie(session.CookieName, commonSession).
			Expect().
			Status(http.StatusOK).
			JSON().
			Object()

		obj.Value("id").String().NotEmpty().NotEqual(dm.ID.String())
		obj.Value("userId").String().IsEqual(user3.GetID().String())
	})
}
