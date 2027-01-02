package v3

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json/v2"
	"io"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gavv/httpexpect/v2"
	"github.com/gofrs/uuid"
	"github.com/livekit/protocol/auth"
	"github.com/livekit/protocol/livekit"
	"github.com/livekit/protocol/webhook"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"google.golang.org/protobuf/encoding/protojson"

	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/repository"
	"github.com/traPtitech/traQ/router/session"
	"github.com/traPtitech/traQ/service/qall"
	"github.com/traPtitech/traQ/utils/optional"
)

func TestHandlers_GetQallEndpoints(t *testing.T) {
	t.Parallel()

	path := "/api/v3/qall/endpoints"
	env := Setup(t, common1)
	user := env.CreateUser(t, rand)
	client := env.CreateOAuth2Client(t, rand, user.GetID())
	commonSession := env.S(t, user.GetID())

	issueToken := func(t *testing.T, scopes ...model.AccessScope) string {
		t.Helper()
		s := model.AccessScopes{}
		s.Add(scopes...)
		tok, err := env.Repository.IssueToken(context.TODO(), client, user.GetID(), client.RedirectURI, s, 86400, false)
		require.NoError(t, err)
		return tok.AccessToken
	}

	t.Run("not logged in", func(t *testing.T) {
		t.Parallel()
		e := env.R(t)
		e.GET(path).
			Expect().
			Status(http.StatusUnauthorized)
	})

	t.Run("success (session)", func(t *testing.T) {
		t.Parallel()
		e := env.R(t)
		e.GET(path).
			WithCookie(session.CookieName, commonSession).
			Expect().
			Status(http.StatusOK)
	})

	t.Run("forbidden (oauth2 token without qall scope)", func(t *testing.T) {
		t.Parallel()
		e := env.R(t)
		e.GET(path).
			WithHeader("Authorization", "Bearer "+issueToken(t, "read", "write")).
			Expect().
			Status(http.StatusForbidden)
	})

	t.Run("success (oauth2 token with qall scope)", func(t *testing.T) {
		t.Parallel()
		e := env.R(t)
		e.GET(path).
			WithHeader("Authorization", "Bearer "+issueToken(t, "read", "qall")).
			Expect().
			Status(http.StatusOK)
	})
}

func silentWav(t *testing.T, seconds int) []byte {
	t.Helper()
	const sampleRate = 8000
	dataSize := sampleRate * 2 * seconds
	buf := &bytes.Buffer{}
	write := func(v any) {
		require.NoError(t, binary.Write(buf, binary.LittleEndian, v))
	}
	buf.WriteString("RIFF")
	write(uint32(36 + dataSize))
	buf.WriteString("WAVEfmt ")
	write(uint32(16))
	write(uint16(1))
	write(uint16(1))
	write(uint32(sampleRate))
	write(uint32(sampleRate * 2))
	write(uint16(2))
	write(uint16(16))
	buf.WriteString("data")
	write(uint32(dataSize))
	buf.Write(make([]byte, dataSize))
	return buf.Bytes()
}

func TestSoundboardContentType(t *testing.T) {
	t.Parallel()

	ogg := "OggS\x00" + strings.Repeat("\x00", 30)
	for name, tt := range map[string]struct{ header, filename, data, want string }{
		"ogg in the header":       {"application/ogg", "sound.ogg", ogg, "audio/ogg"},
		"ogg with its codecs":     {"application/ogg; codecs=vorbis", "sound.ogg", ogg, "audio/ogg"},
		"ogg in the data":         {"application/octet-stream", "sound", ogg, "audio/ogg"},
		"wav in the header":       {"audio/wave", "sound.wav", "", "audio/wav"},
		"wav in the data":         {"", "sound", "RIFF\x00\x00\x00\x00WAVEfmt ", "audio/wav"},
		"extension":               {"application/octet-stream", "sound.MP3", "", "audio/mpeg"},
		"others stay as they are": {"audio/flac", "sound.flac", "", "audio/flac"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			src := struct {
				*strings.Reader
				io.Closer
			}{Reader: strings.NewReader(tt.data)}
			got, err := soundboardContentType(src, &multipart.FileHeader{
				Filename: tt.filename,
				Header:   textproto.MIMEHeader{"Content-Type": {tt.header}},
			})
			require.NoError(t, err)
			require.Equal(t, tt.want, got)
		})
	}
}

func TestHandlers_CreateSoundboardItem(t *testing.T) {
	t.Parallel()

	path := "/api/v3/qall/soundboard"
	env := Setup(t, common1)
	user := env.CreateUser(t, rand)
	other := env.CreateUser(t, rand)
	s := env.S(t, user.GetID())
	wavHeader := func(e *httpexpect.Request, field string, data []byte) *httpexpect.Request {
		return e.WithMultipart().WithFile(field, "sound.wav", bytes.NewReader(data))
	}

	findItem := func(t *testing.T, soundID string) *httpexpect.Object {
		t.Helper()
		arr := env.R(t).GET(path).
			WithCookie(session.CookieName, s).
			Expect().
			Status(http.StatusOK).
			JSON().
			Array()
		for _, v := range arr.Iter() {
			obj := v.Object()
			if obj.Value("soundId").String().Raw() == soundID {
				return obj
			}
		}
		t.Fatalf("sound %s was not found in the list", soundID)
		return nil
	}

	t.Run("not logged in", func(t *testing.T) {
		t.Parallel()
		env.R(t).POST(path).
			Expect().
			Status(http.StatusUnauthorized)
	})

	t.Run("success with fields in the API definition", func(t *testing.T) {
		t.Parallel()
		req := env.R(t).POST(path).WithCookie(session.CookieName, s)
		soundID := wavHeader(req, "audio", silentWav(t, 1)).
			WithFormField("soundName", "spec").
			Expect().
			Status(http.StatusOK).
			JSON().
			Object().
			Value("soundId").
			String().
			Raw()

		obj := findItem(t, soundID)
		obj.Value("soundName").IsEqual("spec")
		obj.Value("creatorId").IsEqual(user.GetID().String())
		obj.Value("stampId").IsNull()
		obj.Value("id").IsEqual(soundID)
		obj.Value("name").IsEqual("spec")
	})

	t.Run("success with legacy fields", func(t *testing.T) {
		t.Parallel()
		stamp := env.CreateStamp(t, user.GetID(), rand)
		req := env.R(t).POST(path).WithCookie(session.CookieName, s)
		soundID := wavHeader(req, "file", silentWav(t, 1)).
			WithFormField("name", "legacy").
			WithFormField("stampId", stamp.ID.String()).
			WithFormField("creatorId", other.GetID().String()).
			Expect().
			Status(http.StatusOK).
			JSON().
			Object().
			Value("soundId").
			String().
			Raw()

		obj := findItem(t, soundID)
		obj.Value("soundName").IsEqual("legacy")
		obj.Value("stampId").IsEqual(stamp.ID.String())
		obj.Value("creatorId").IsEqual(user.GetID().String())
	})

	t.Run("bad request (no file)", func(t *testing.T) {
		t.Parallel()
		env.R(t).POST(path).
			WithCookie(session.CookieName, s).
			WithMultipart().
			WithFormField("soundName", "nofile").
			Expect().
			Status(http.StatusBadRequest)
	})

	t.Run("bad request (no name)", func(t *testing.T) {
		t.Parallel()
		req := env.R(t).POST(path).WithCookie(session.CookieName, s)
		wavHeader(req, "audio", silentWav(t, 1)).
			Expect().
			Status(http.StatusBadRequest)
	})

	t.Run("bad request (invalid stamp id)", func(t *testing.T) {
		t.Parallel()
		req := env.R(t).POST(path).WithCookie(session.CookieName, s)
		wavHeader(req, "audio", silentWav(t, 1)).
			WithFormField("soundName", "badstamp").
			WithFormField("stampId", "not-a-uuid").
			Expect().
			Status(http.StatusBadRequest)
	})

	t.Run("bad request (too long)", func(t *testing.T) {
		t.Parallel()
		req := env.R(t).POST(path).WithCookie(session.CookieName, s)
		wavHeader(req, "audio", silentWav(t, 31)).
			WithFormField("soundName", "long").
			Expect().
			Status(http.StatusBadRequest)
	})
}

func TestHandlers_PlaySoundboardItem(t *testing.T) {
	t.Parallel()

	path := "/api/v3/qall/soundboard/play"
	env := Setup(t, common1)
	user := env.CreateUser(t, rand)
	outsider := env.CreateUser(t, rand)
	s := env.S(t, user.GetID())
	outsiderSession := env.S(t, outsider.GetID())

	soundID := uuid.Must(uuid.NewV7())
	require.NoError(t, env.Repository.CreateSoundboardItem(context.TODO(), repository.CreateSoundboardItemArgs{
		SoundID:   soundID,
		SoundName: "play",
		CreatorID: user.GetID(),
	}))

	roomID := env.CreateChannel(t, rand).ID
	env.QallRepo.AddRoomState(qall.RoomWithParticipants{RoomID: roomID, Participants: []qall.Participant{}})
	env.QallRepo.AddParticipantToRoomState(
		&livekit.Room{Name: roomID.String()},
		&livekit.ParticipantInfo{
			Identity:   user.GetID().String() + "_" + uuid.Must(uuid.NewV7()).String(),
			Name:       user.GetID().String(),
			Permission: &livekit.ParticipantPermission{CanPublish: true},
		},
	)

	t.Run("bad request (invalid room id)", func(t *testing.T) {
		t.Parallel()
		env.R(t).POST(path).
			WithCookie(session.CookieName, s).
			WithJSON(map[string]string{"soundId": soundID.String()}).
			Expect().
			Status(http.StatusBadRequest)
	})

	t.Run("forbidden (not a participant)", func(t *testing.T) {
		t.Parallel()
		env.R(t).POST(path).
			WithCookie(session.CookieName, outsiderSession).
			WithJSON(map[string]string{"soundId": soundID.String(), "roomName": roomID.String()}).
			Expect().
			Status(http.StatusForbidden)
	})

	// 参加者だと確かめた後に、音声がないと分かる
	for _, field := range []string{"roomName", "roomId"} {
		t.Run("not found (unknown sound, "+field+")", func(t *testing.T) {
			t.Parallel()
			env.R(t).POST(path).
				WithCookie(session.CookieName, s).
				WithJSON(map[string]string{"soundId": uuid.Must(uuid.NewV7()).String(), field: roomID.String()}).
				Expect().
				Status(http.StatusNotFound).
				JSON().Object().Value("message").IsEqual("sound not found")
		})
	}
}

func TestHandlers_PlaySoundboardItem_KnownOnlyToLiveKit(t *testing.T) {
	t.Parallel()

	env := Setup(t, common1)
	user := env.CreateUser(t, rand)

	for state, want := range map[livekit.ParticipantInfo_State]struct {
		status  int
		message string
	}{
		livekit.ParticipantInfo_JOINED: {http.StatusForbidden, "you are not a participant of the room"},
		// 参加者だと確かめた後に、音声がないと分かる
		livekit.ParticipantInfo_ACTIVE: {http.StatusNotFound, "sound not found"},
	} {
		t.Run(state.String(), func(t *testing.T) {
			t.Parallel()
			roomID := env.CreateChannel(t, rand).ID
			env.LiveKit.addRoom(roomID.String(), "", &livekit.ParticipantInfo{
				Identity: user.GetID().String() + "_" + uuid.Must(uuid.NewV7()).String(),
				Name:     user.GetID().String(),
				State:    state,
			})
			env.R(t).POST("/api/v3/qall/soundboard/play").
				WithCookie(session.CookieName, env.S(t, user.GetID())).
				WithJSON(map[string]string{"soundId": uuid.Must(uuid.NewV7()).String(), "roomId": roomID.String()}).
				Expect().
				Status(want.status).
				JSON().Object().Value("message").IsEqual(want.message)
		})
	}
}

func TestHandlers_PlaySoundboardItem_NotAPublicChannel(t *testing.T) {
	t.Parallel()

	env := Setup(t, common1)
	user := env.CreateUser(t, rand)
	roomID := uuid.Must(uuid.NewV4())
	env.LiveKit.addRoom(roomID.String(), "", &livekit.ParticipantInfo{
		Identity: user.GetID().String() + "_" + uuid.Must(uuid.NewV7()).String(),
		State:    livekit.ParticipantInfo_ACTIVE,
	})

	env.R(t).POST("/api/v3/qall/soundboard/play").
		WithCookie(session.CookieName, env.S(t, user.GetID())).
		WithJSON(map[string]string{"soundId": uuid.Must(uuid.NewV7()).String(), "roomId": roomID.String()}).
		Expect().
		Status(http.StatusNotFound).
		JSON().Object().Value("message").IsEqual("channel not found")
}

func TestHandlers_LiveKitWebhook(t *testing.T) {
	t.Parallel()

	env := Setup(t, common1)
	roomID := env.CreateChannel(t, rand).ID.String()
	env.R(t).GET("/api/v3/qall/token").
		WithCookie(session.CookieName, env.S(t, env.CreateUser(t, rand).GetID())).
		WithQuery("roomId", roomID).
		Expect().
		Status(http.StatusOK)
	room := env.LiveKit.room(roomID)
	before, after := &livekit.ParticipantInfo{Sid: "PA_1", Identity: "a"}, &livekit.ParticipantInfo{Sid: "PA_2", Identity: "a"}

	postWebhook(t, env, &livekit.WebhookEvent{Event: webhook.EventParticipantJoined, Room: room, Participant: before})
	postWebhook(t, env, &livekit.WebhookEvent{Event: webhook.EventParticipantJoined, Room: room, Participant: after})
	postWebhook(t, env, &livekit.WebhookEvent{Event: webhook.EventParticipantLeft, Room: room, Participant: before})
	require.Len(t, env.QallRepo.GetRoomState(roomID).Participants, 1)
	postWebhook(t, env, &livekit.WebhookEvent{Event: webhook.EventParticipantLeft, Room: room, Participant: after})
	require.Empty(t, env.QallRepo.GetRoomState(roomID).Participants)
}

func TestHandlers_LiveKitWebhook_FinishesARoomNobodyJoined(t *testing.T) {
	t.Parallel()

	env := Setup(t, common1)
	roomID := env.CreateChannel(t, rand).ID.String()
	env.R(t).GET("/api/v3/qall/token").
		WithCookie(session.CookieName, env.S(t, env.CreateUser(t, rand).GetID())).
		WithQuery("roomId", roomID).
		Expect().
		Status(http.StatusOK)
	room := env.LiveKit.room(roomID)
	require.NotNil(t, env.QallRepo.GetRoomState(roomID))

	postWebhook(t, env, &livekit.WebhookEvent{Event: webhook.EventRoomFinished, Room: &livekit.Room{Sid: "RM_before", Name: roomID}})
	require.NotNil(t, env.QallRepo.GetRoomState(roomID))
	postWebhook(t, env, &livekit.WebhookEvent{Event: webhook.EventRoomFinished, Room: room})
	require.Nil(t, env.QallRepo.GetRoomState(roomID))
}

func TestHandlers_PlaySoundboardItem_NameOfAnotherUser(t *testing.T) {
	t.Parallel()

	env := Setup(t, common1)
	user := env.CreateUser(t, rand)
	info := &livekit.ParticipantInfo{
		Identity: uuid.Must(uuid.NewV7()).String() + "_" + uuid.Must(uuid.NewV7()).String(),
		Name:     user.GetID().String(),
		State:    livekit.ParticipantInfo_ACTIVE,
	}

	for name, known := range map[string]bool{"known to traQ": true, "known only to LiveKit": false} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			roomID := env.CreateChannel(t, rand).ID
			env.LiveKit.addRoom(roomID.String(), "", info)
			if known {
				env.QallRepo.AddParticipantToRoomState(&livekit.Room{Name: roomID.String()}, info)
			}
			env.R(t).POST("/api/v3/qall/soundboard/play").
				WithCookie(session.CookieName, env.S(t, user.GetID())).
				WithJSON(map[string]string{"soundId": uuid.Must(uuid.NewV7()).String(), "roomId": roomID.String()}).
				Expect().
				Status(http.StatusForbidden)
		})
	}
}

func TestParseRoomParticipantsUpdate(t *testing.T) {
	t.Parallel()

	users, err := parseRoomParticipantsUpdate([]byte(`[{"users":[{"userId":"a","canPublish":true}]},{"users":[{"userId":"b","canPublish":false}]}]`))
	require.NoError(t, err)
	require.Equal(t, []roomParticipantUpdate{{UserID: "a", CanPublish: new(true)}, {UserID: "b", CanPublish: new(false)}}, users)

	users, err = parseRoomParticipantsUpdate([]byte(`{"users":[{"userId":"a","canPublish":true}]}`))
	require.NoError(t, err)
	require.Equal(t, []roomParticipantUpdate{{UserID: "a", CanPublish: new(true)}}, users)

	_, err = parseRoomParticipantsUpdate([]byte(`"nope"`))
	require.Error(t, err)
}

func TestHandlers_PatchRoomParticipants(t *testing.T) {
	t.Parallel()

	env := Setup(t, common1)
	owner := env.CreateUser(t, rand)
	listener := env.CreateUser(t, rand)
	ownerSession := env.S(t, owner.GetID())
	listenerSession := env.S(t, listener.GetID())

	webinarID := env.CreateChannel(t, rand).ID
	env.LiveKit.addRoom(webinarID.String(), webinarMetadata(t, owner.GetID()), participantInfo(owner.GetID(), true))
	normalID := env.CreateChannel(t, rand).ID
	env.LiveKit.addRoom(normalID.String(), `{"isWebinar":false}`, participantInfo(owner.GetID(), true))

	path := func(roomID uuid.UUID) string { return "/api/v3/qall/rooms/" + roomID.String() + "/participants" }
	body := func(userID uuid.UUID, canPublish bool) any {
		return []map[string]any{{"users": []map[string]any{{"userId": userID.String(), "canPublish": canPublish}}}}
	}

	t.Run("not found", func(t *testing.T) {
		t.Parallel()
		env.R(t).PATCH(path(uuid.Must(uuid.NewV4()))).
			WithCookie(session.CookieName, ownerSession).
			WithJSON(body(listener.GetID(), true)).
			Expect().
			Status(http.StatusNotFound)
	})

	t.Run("bad request (not a webinar)", func(t *testing.T) {
		t.Parallel()
		env.R(t).PATCH(path(normalID)).
			WithCookie(session.CookieName, ownerSession).
			WithJSON(body(listener.GetID(), true)).
			Expect().
			Status(http.StatusBadRequest)
	})

	t.Run("forbidden (listener)", func(t *testing.T) {
		t.Parallel()
		env.R(t).PATCH(path(webinarID)).
			WithCookie(session.CookieName, listenerSession).
			WithJSON(body(listener.GetID(), true)).
			Expect().
			Status(http.StatusForbidden)
	})

	t.Run("bad request (removing the last publisher)", func(t *testing.T) {
		t.Parallel()
		env.R(t).PATCH(path(webinarID)).
			WithCookie(session.CookieName, ownerSession).
			WithJSON(body(owner.GetID(), false)).
			Expect().
			Status(http.StatusBadRequest)
	})

	t.Run("bad request (canPublish is missing)", func(t *testing.T) {
		t.Parallel()
		env.R(t).PATCH(path(webinarID)).
			WithCookie(session.CookieName, ownerSession).
			WithJSON(map[string]any{"users": []map[string]any{{"userId": listener.GetID().String()}}}).
			Expect().
			Status(http.StatusBadRequest)
	})

	t.Run("bad request (granting a user who does not exist)", func(t *testing.T) {
		t.Parallel()
		env.R(t).PATCH(path(webinarID)).
			WithCookie(session.CookieName, ownerSession).
			WithJSON(map[string]any{"users": []map[string]any{
				{"userId": uuid.Must(uuid.NewV4()).String(), "canPublish": true},
				{"userId": owner.GetID().String(), "canPublish": false},
			}}).
			Expect().
			Status(http.StatusBadRequest)
	})

	t.Run("request entity too large", func(t *testing.T) {
		t.Parallel()
		env.R(t).PATCH(path(webinarID)).
			WithCookie(session.CookieName, ownerSession).
			WithHeader("Content-Type", "application/json").
			WithBytes([]byte(`{"users":[],"padding":"` + strings.Repeat("a", roomParticipantsUpdateMaxBytes) + `"}`)).
			Expect().
			Status(http.StatusRequestEntityTooLarge)
	})
}

func TestHandlers_PlaySoundboardItem_Webinar(t *testing.T) {
	t.Parallel()

	path := "/api/v3/qall/soundboard/play"
	env := Setup(t, common1)
	owner := env.CreateUser(t, rand)
	listener := env.CreateUser(t, rand)

	soundID := uuid.Must(uuid.NewV7())
	require.NoError(t, env.Repository.CreateSoundboardItem(context.TODO(), repository.CreateSoundboardItemArgs{
		SoundID:   soundID,
		SoundName: "webinar",
		CreatorID: owner.GetID(),
	}))

	roomID := env.CreateChannel(t, rand).ID
	room := &livekit.Room{Name: roomID.String(), Metadata: `{"isWebinar":true,"publishers":["` + owner.GetID().String() + `"]}`}
	listenerInfo := participantInfo(listener.GetID(), false)
	env.LiveKit.addRoom(room.Name, room.Metadata, listenerInfo)
	env.QallRepo.AddParticipantToRoomState(room, listenerInfo)

	env.R(t).POST(path).
		WithCookie(session.CookieName, env.S(t, listener.GetID())).
		WithJSON(map[string]string{"soundId": soundID.String(), "roomName": roomID.String()}).
		Expect().
		Status(http.StatusForbidden)
}

func TestHandlers_PlaySoundboardItem_RoomFinishedDuringTheCheck(t *testing.T) {
	t.Parallel()

	env := Setup(t, common1)
	owner := env.CreateUser(t, rand)
	soundID := uuid.Must(uuid.NewV7())
	require.NoError(t, env.Repository.CreateSoundboardItem(context.TODO(), repository.CreateSoundboardItemArgs{
		SoundID:   soundID,
		SoundName: "finished",
		CreatorID: owner.GetID(),
	}))

	for name, knownFromWebhook := range map[string]bool{"unknown room": false, "room known only from a webhook": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			roomID := env.CreateChannel(t, rand).ID
			metadata := webinarMetadata(t, owner.GetID())
			ownerInfo := participantInfo(owner.GetID(), true)
			env.LiveKit.addRoom(roomID.String(), metadata, ownerInfo)
			if knownFromWebhook {
				postParticipantJoined(t, env, roomID, metadata, ownerInfo)
			}
			env.LiveKit.finishRoomOnList(roomID.String(), func() {})

			env.R(t).POST("/api/v3/qall/soundboard/play").
				WithCookie(session.CookieName, env.S(t, owner.GetID())).
				WithJSON(map[string]string{"soundId": soundID.String(), "roomName": roomID.String()}).
				Expect().
				Status(http.StatusNotFound)
			assert.Nil(t, env.QallRepo.GetRoomState(roomID.String()))
		})
	}
}

func TestHandlers_LoadRoomState_JoinReceivedDuringTheLookup(t *testing.T) {
	t.Parallel()

	env := Setup(t, common1)

	t.Run("the room was opened again", func(t *testing.T) {
		t.Parallel()
		roomID := env.CreateChannel(t, rand).ID
		owner := uuid.Must(uuid.NewV7())
		joined, other := participantInfo(owner, true), participantInfo(uuid.Must(uuid.NewV7()), false)
		env.LiveKit.finishRoomOnList(roomID.String(), func() {
			env.LiveKit.addRoom(roomID.String(), webinarMetadata(t, owner), joined, other)
			env.QallRepo.AddParticipantToRoomState(&livekit.Room{Name: roomID.String()}, joined)
		})

		state, err := newQallHandlers(context.Background(), env).loadRoomState(context.Background(), roomID)
		require.NoError(t, err)
		require.NotNil(t, state)
		assert.False(t, state.Partial)
		assert.True(t, state.IsWebinar)
		assert.Equal(t, []uuid.UUID{owner}, state.Publishers)
		assert.Len(t, state.Participants, 2)
	})

	t.Run("the room is still missing", func(t *testing.T) {
		t.Parallel()
		roomID := env.CreateChannel(t, rand).ID
		owner := uuid.Must(uuid.NewV7())
		env.LiveKit.finishRoomOnList(roomID.String(), func() {
			env.QallRepo.AddParticipantToRoomState(&livekit.Room{Name: roomID.String(), Metadata: webinarMetadata(t, owner)}, participantInfo(owner, true))
		})

		state, err := newQallHandlers(context.Background(), env).loadRoomState(context.Background(), roomID)
		require.NoError(t, err)
		assert.Nil(t, state)
		assert.Nil(t, env.QallRepo.GetRoomState(roomID.String()))
	})
}

func TestHandlers_LoadRoomState_IgnoresRoomsThatAreNotPublicChannels(t *testing.T) {
	t.Parallel()

	env := Setup(t, common1)
	roomID, owner := uuid.Must(uuid.NewV4()), uuid.Must(uuid.NewV7())
	env.LiveKit.addRoom(roomID.String(), webinarMetadata(t, owner), participantInfo(owner, true))

	state, err := newQallHandlers(context.Background(), env).loadRoomState(context.Background(), roomID)
	require.NoError(t, err)
	assert.Nil(t, state)
	assert.Nil(t, env.QallRepo.GetRoomState(roomID.String()))
}

func TestHandlers_LeavesWebinarsWithoutASavedListUnchanged(t *testing.T) {
	t.Parallel()

	env := Setup(t, common1)
	owner := env.CreateUser(t, rand)

	t.Run("join webhook", func(t *testing.T) {
		t.Parallel()
		speaking, silent := participantInfo(owner.GetID(), true), participantInfo(owner.GetID(), false)
		roomID := env.CreateChannel(t, rand).ID
		env.LiveKit.addRoom(roomID.String(), webinarMetadata(t), speaking, silent)
		postParticipantJoined(t, env, roomID, webinarMetadata(t), speaking)
		postParticipantJoined(t, env, roomID, webinarMetadata(t), silent)
		assert.Empty(t, env.LiveKit.updatesFor(roomID.String()))
	})

	t.Run("loading the room", func(t *testing.T) {
		t.Parallel()
		speaking, silent := participantInfo(owner.GetID(), true), participantInfo(owner.GetID(), false)
		roomID := env.CreateChannel(t, rand).ID
		env.LiveKit.addRoom(roomID.String(), webinarMetadata(t), speaking, silent)
		state, err := newQallHandlers(context.Background(), env).loadRoomState(context.Background(), roomID)
		require.NoError(t, err)
		assert.True(t, state.CanPublish(owner.GetID()))
		assert.Empty(t, env.LiveKit.updatesFor(roomID.String()))
	})
}

func tokenCanPublish(t *testing.T, token string) bool {
	t.Helper()
	v, err := auth.ParseAPIToken(token)
	require.NoError(t, err)
	_, grants, err := v.Verify("secret-secret-secret-secret-secret")
	require.NoError(t, err)
	require.NotNil(t, grants.Video)
	return grants.Video.GetCanPublish()
}

func webinarMetadata(t *testing.T, publishers ...uuid.UUID) string {
	t.Helper()
	b, err := json.Marshal(qall.Metadata{IsWebinar: true, Publishers: publishers})
	require.NoError(t, err)
	return string(b)
}

func participantInfo(userID uuid.UUID, canPublish bool) *livekit.ParticipantInfo {
	return &livekit.ParticipantInfo{
		Sid:        "PA_" + uuid.Must(uuid.NewV4()).String(),
		Identity:   userID.String() + "_" + uuid.Must(uuid.NewV7()).String(),
		Name:       userID.String(),
		State:      livekit.ParticipantInfo_ACTIVE,
		Permission: &livekit.ParticipantPermission{CanSubscribe: true, CanPublish: canPublish, CanPublishData: true},
	}
}

func TestHandlers_GetLiveKitToken_NormalizesTheRoomName(t *testing.T) {
	t.Parallel()

	env := Setup(t, common1)
	user := env.CreateUser(t, rand)
	ch := env.CreateChannel(t, rand)

	token := env.R(t).GET("/api/v3/qall/token").
		WithCookie(session.CookieName, env.S(t, user.GetID())).
		WithQuery("roomId", strings.ToUpper(ch.ID.String())).
		Expect().
		Status(http.StatusOK).
		JSON().Object().Value("token").String().Raw()

	v, err := auth.ParseAPIToken(token)
	require.NoError(t, err)
	_, grants, err := v.Verify("secret-secret-secret-secret-secret")
	require.NoError(t, err)
	require.Equal(t, ch.ID.String(), grants.Video.Room)
	require.NotNil(t, env.LiveKit.room(ch.ID.String()))
	require.Nil(t, env.LiveKit.room(strings.ToUpper(ch.ID.String())))
	require.NotNil(t, env.QallRepo.GetRoomState(ch.ID.String()))
}

func TestHandlers_GetLiveKitToken_Webinar(t *testing.T) {
	t.Parallel()

	env := Setup(t, common1)
	owner := env.CreateUser(t, rand)
	listener := env.CreateUser(t, rand)
	path := "/api/v3/qall/token"

	getToken := func(t *testing.T, userID uuid.UUID, roomID uuid.UUID, isWebinar bool) string {
		t.Helper()
		return env.R(t).GET(path).
			WithCookie(session.CookieName, env.S(t, userID)).
			WithQuery("roomId", roomID.String()).
			WithQuery("isWebinar", isWebinar).
			Expect().
			Status(http.StatusOK).
			JSON().Object().Value("token").String().Raw()
	}

	t.Run("only the starter can speak in a new webinar", func(t *testing.T) {
		t.Parallel()
		ch := env.CreateChannel(t, rand)
		assert.True(t, tokenCanPublish(t, getToken(t, owner.GetID(), ch.ID, true)))
		assert.False(t, tokenCanPublish(t, getToken(t, listener.GetID(), ch.ID, true)))

		metadata := qall.ParseMetadata(env.LiveKit.room(ch.ID.String()).Metadata)
		assert.True(t, metadata.IsWebinar)
		assert.Equal(t, []uuid.UUID{owner.GetID()}, metadata.Publishers)
	})

	t.Run("a webinar traQ does not know about is not overwritten", func(t *testing.T) {
		t.Parallel()
		ch := env.CreateChannel(t, rand)
		env.LiveKit.addRoom(ch.ID.String(), webinarMetadata(t, owner.GetID()), participantInfo(owner.GetID(), true))

		assert.False(t, tokenCanPublish(t, getToken(t, listener.GetID(), ch.ID, false)))
		assert.True(t, tokenCanPublish(t, getToken(t, owner.GetID(), ch.ID, false)))

		metadata := qall.ParseMetadata(env.LiveKit.room(ch.ID.String()).Metadata)
		assert.True(t, metadata.IsWebinar)
		assert.Equal(t, []uuid.UUID{owner.GetID()}, metadata.Publishers)
		require.NotNil(t, env.QallRepo.GetRoomState(ch.ID.String()))
		assert.Len(t, env.QallRepo.GetRoomState(ch.ID.String()).Participants, 1)
	})
}

func TestHandlers_GetLiveKitToken_ForgetsAFinishedWebinar(t *testing.T) {
	t.Parallel()

	env := Setup(t, common1)
	owner := env.CreateUser(t, rand)
	user := env.CreateUser(t, rand)
	ch := env.CreateChannel(t, rand)
	metadata := webinarMetadata(t, owner.GetID())
	env.QallRepo.AddParticipantToRoomState(&livekit.Room{Name: ch.ID.String(), Metadata: metadata}, participantInfo(owner.GetID(), true))

	token := env.R(t).GET("/api/v3/qall/token").
		WithCookie(session.CookieName, env.S(t, user.GetID())).
		WithQuery("roomId", ch.ID.String()).
		WithQuery("isWebinar", false).
		Expect().
		Status(http.StatusOK).
		JSON().Object().Value("token").String().Raw()
	assert.True(t, tokenCanPublish(t, token))
	assert.False(t, env.QallRepo.GetRoomState(ch.ID.String()).IsWebinar)
}

func TestHandlers_GetLiveKitToken_AfterACallEnded(t *testing.T) {
	t.Parallel()

	env := Setup(t, common1)
	owner := env.CreateUser(t, rand)
	user := env.CreateUser(t, rand)

	// join はトークンを受け取り、話せるかどうかを返す
	join := func(t *testing.T, userID uuid.UUID, roomID uuid.UUID, isWebinar bool) bool {
		t.Helper()
		return tokenCanPublish(t, env.R(t).GET("/api/v3/qall/token").
			WithCookie(session.CookieName, env.S(t, userID)).
			WithQuery("roomId", roomID.String()).
			WithQuery("isWebinar", isWebinar).
			Expect().
			Status(http.StatusOK).
			JSON().Object().Value("token").String().Raw())
	}
	setParticipants := func(roomID uuid.UUID, participants ...*livekit.ParticipantInfo) {
		env.LiveKit.mu.Lock()
		defer env.LiveKit.mu.Unlock()
		env.LiveKit.participants[roomID.String()] = participants
	}
	// call はownerが1人で通話して抜けた後の、LiveKitに残っているルームを返す
	call := func(t *testing.T, roomID uuid.UUID, isWebinar bool) *livekit.Room {
		t.Helper()
		require.True(t, join(t, owner.GetID(), roomID, isWebinar))
		room, info := env.LiveKit.room(roomID.String()), participantInfo(owner.GetID(), true)
		setParticipants(roomID, info)
		postWebhook(t, env, &livekit.WebhookEvent{Event: webhook.EventParticipantJoined, Room: room, Participant: info})
		setParticipants(roomID)
		postWebhook(t, env, &livekit.WebhookEvent{Event: webhook.EventParticipantLeft, Room: room, Participant: info})
		return room
	}

	t.Run("a normal call after a webinar", func(t *testing.T) {
		t.Parallel()
		ch := env.CreateChannel(t, rand)
		before := call(t, ch.ID, true)

		assert.True(t, join(t, user.GetID(), ch.ID, false))
		after := env.LiveKit.room(ch.ID.String())
		assert.NotEqual(t, before.Sid, after.Sid)
		assert.False(t, qall.ParseMetadata(after.Metadata).IsWebinar)

		// 前のルームの終了が後から届いても、新しいルームは残る
		postWebhook(t, env, &livekit.WebhookEvent{Event: webhook.EventRoomFinished, Room: before})
		state := env.QallRepo.GetRoomState(ch.ID.String())
		require.NotNil(t, state)
		assert.False(t, state.IsWebinar)
	})

	t.Run("a webinar after a normal call", func(t *testing.T) {
		t.Parallel()
		ch := env.CreateChannel(t, rand)
		call(t, ch.ID, false)

		assert.True(t, join(t, user.GetID(), ch.ID, true))
		opened := env.LiveKit.room(ch.ID.String())
		assert.False(t, join(t, owner.GetID(), ch.ID, true), "the one who started the new webinar is about to join")
		assert.Equal(t, opened.Sid, env.LiveKit.room(ch.ID.String()).Sid)
		assert.Equal(t, []uuid.UUID{user.GetID()}, qall.ParseMetadata(opened.Metadata).Publishers)
	})

	t.Run("a webinar nobody joined", func(t *testing.T) {
		t.Parallel()
		ch := env.CreateChannel(t, rand)
		room := openedRoom(ch.ID, webinarMetadata(t, owner.GetID()))
		room.CreationTime -= 60
		env.LiveKit.mu.Lock()
		env.LiveKit.rooms[room.Name] = room
		env.LiveKit.mu.Unlock()
		env.QallRepo.AddRoomState(qall.RoomStateFromLiveKit(ch.ID, room))

		assert.True(t, join(t, user.GetID(), ch.ID, false))
		assert.False(t, env.QallRepo.GetRoomState(ch.ID.String()).IsWebinar)
	})

	t.Run("a webinar someone joined without traQ knowing", func(t *testing.T) {
		t.Parallel()
		ch := env.CreateChannel(t, rand)
		before := call(t, ch.ID, true)
		setParticipants(ch.ID, participantInfo(owner.GetID(), true))

		assert.False(t, join(t, user.GetID(), ch.ID, false))
		assert.Equal(t, before.Sid, env.LiveKit.room(ch.ID.String()).Sid)
		assert.Len(t, env.QallRepo.GetRoomState(ch.ID.String()).Participants, 1)
	})

	t.Run("a webinar someone is connecting to", func(t *testing.T) {
		t.Parallel()
		ch := env.CreateChannel(t, rand)
		before := call(t, ch.ID, true)
		connecting := participantInfo(owner.GetID(), true)
		connecting.State = livekit.ParticipantInfo_JOINED
		setParticipants(ch.ID, connecting)

		assert.False(t, join(t, user.GetID(), ch.ID, false))
		assert.Equal(t, before.Sid, env.LiveKit.room(ch.ID.String()).Sid)
		assert.Empty(t, env.QallRepo.GetRoomState(ch.ID.String()).Participants)

		// 接続に失敗した人や効果音だけなら、新しい通話を始められる
		connecting.State = livekit.ParticipantInfo_DISCONNECTED
		setParticipants(ch.ID, connecting, &livekit.ParticipantInfo{
			Identity: "soundboard-" + uuid.Must(uuid.NewV7()).String(),
			State:    livekit.ParticipantInfo_JOINED,
		})
		assert.True(t, join(t, user.GetID(), ch.ID, false))
		assert.NotEqual(t, before.Sid, env.LiveKit.room(ch.ID.String()).Sid)
	})

	t.Run("a listener of the webinar joins the normal call after it", func(t *testing.T) {
		t.Parallel()
		ch := env.CreateChannel(t, rand)
		call(t, ch.ID, true)
		require.True(t, join(t, user.GetID(), ch.ID, false))

		listener := participantInfo(user.GetID(), false)
		setParticipants(ch.ID, listener)
		postWebhook(t, env, &livekit.WebhookEvent{Event: webhook.EventParticipantJoined, Room: env.LiveKit.room(ch.ID.String()), Participant: listener})
		assert.True(t, env.LiveKit.canPublish(ch.ID.String(), listener.Identity))
	})
}

func TestHandlers_PatchRoomParticipants_Success(t *testing.T) {
	t.Parallel()

	env := Setup(t, common1)
	owner := env.CreateUser(t, rand)
	listener := env.CreateUser(t, rand)
	roomID := env.CreateChannel(t, rand).ID
	listenerInfo := participantInfo(listener.GetID(), false)
	listenerInfo.Name = "renamed"
	env.LiveKit.addRoom(roomID.String(), webinarMetadata(t, owner.GetID()), participantInfo(owner.GetID(), true), listenerInfo)
	path := "/api/v3/qall/rooms/" + roomID.String() + "/participants"

	obj := env.R(t).PATCH(path).
		WithCookie(session.CookieName, env.S(t, owner.GetID())).
		WithBytes([]byte(`{"users":[{"UserID":"`+listener.GetID().String()+`","CanPublish":true}]}`)).
		WithHeader("Content-Type", "application/json").
		Expect().
		Status(http.StatusOK).
		JSON().Object()
	obj.Value("results").Array().Value(0).Object().Value("status").IsEqual("success")

	updates := env.LiveKit.updatesFor(roomID.String())
	require.Len(t, updates, 1)
	assert.Equal(t, listenerInfo.Identity, updates[0].Identity)
	assert.True(t, updates[0].Permission.CanPublish)
	assert.True(t, updates[0].Permission.CanSubscribe)
	assert.True(t, updates[0].Permission.CanPublishData)

	metadata := qall.ParseMetadata(env.LiveKit.room(roomID.String()).Metadata)
	assert.ElementsMatch(t, []uuid.UUID{owner.GetID(), listener.GetID()}, metadata.Publishers)
	assert.True(t, metadata.IsWebinar)
}

func patchParticipants(t *testing.T, env *Env, userID uuid.UUID, roomID uuid.UUID, updates ...roomParticipantUpdate) *httpexpect.Response {
	t.Helper()
	return env.R(t).PATCH("/api/v3/qall/rooms/"+roomID.String()+"/participants").
		WithCookie(session.CookieName, env.S(t, userID)).
		WithJSON(map[string]any{"users": updates}).
		Expect()
}

func TestHandlers_PatchRoomParticipants_RetriesFailedUpdates(t *testing.T) {
	t.Parallel()

	env := Setup(t, common1)
	owner := env.CreateUser(t, rand)
	next := env.CreateUser(t, rand)
	roomID := env.CreateChannel(t, rand).ID
	ownerInfo := participantInfo(owner.GetID(), true)
	env.LiveKit.addRoom(roomID.String(), webinarMetadata(t, owner.GetID(), next.GetID()), ownerInfo, participantInfo(next.GetID(), true))
	env.LiveKit.failUpdates(roomID.String(), 1)

	patchParticipants(t, env, owner.GetID(), roomID, roomParticipantUpdate{UserID: owner.GetID().String(), CanPublish: new(false)}).
		Status(http.StatusOK).
		JSON().Object().Value("results").Array().Value(0).Object().Value("status").IsEqual("error")
	require.True(t, env.LiveKit.canPublish(roomID.String(), ownerInfo.Identity))

	require.Eventually(t, func() bool { return !env.LiveKit.canPublish(roomID.String(), ownerInfo.Identity) }, 10*time.Second, 50*time.Millisecond,
		"the failed revocation must be retried")
}

func TestHandlers_PatchRoomParticipants_LoadsRoomsKnownOnlyFromWebhooks(t *testing.T) {
	t.Parallel()

	env := Setup(t, common1)
	owner := env.CreateUser(t, rand)
	speaker := env.CreateUser(t, rand)
	roomID := env.CreateChannel(t, rand).ID
	metadata := webinarMetadata(t, owner.GetID(), speaker.GetID())
	ownerInfo := participantInfo(owner.GetID(), true)
	speakerInfo := participantInfo(speaker.GetID(), true)
	env.LiveKit.addRoom(roomID.String(), metadata, speakerInfo, ownerInfo)
	postParticipantJoined(t, env, roomID, metadata, ownerInfo)
	require.Len(t, env.QallRepo.GetRoomState(roomID.String()).Participants, 1)

	patchParticipants(t, env, owner.GetID(), roomID, roomParticipantUpdate{UserID: speaker.GetID().String(), CanPublish: new(false)}).
		Status(http.StatusOK)

	assert.False(t, env.LiveKit.canPublish(roomID.String(), speakerInfo.Identity))
	assert.True(t, env.LiveKit.canPublish(roomID.String(), ownerInfo.Identity))
	assert.Len(t, env.QallRepo.GetRoomState(roomID.String()).Participants, 2)
}

func TestHandlers_PatchRoomParticipants_KeepsAnActivePublisher(t *testing.T) {
	t.Parallel()

	env := Setup(t, common1)
	owner := env.CreateUser(t, rand)
	suspended := env.CreateUser(t, rand)
	offline := env.CreateUser(t, rand)
	require.NoError(t, env.Repository.UpdateUser(context.TODO(), suspended.GetID(), repository.UpdateUserArgs{
		UserState: optional.From(model.UserAccountStatusSuspended),
	}))

	patch := func(t *testing.T, publishers ...uuid.UUID) (*httpexpect.Response, uuid.UUID) {
		t.Helper()
		roomID := env.CreateChannel(t, rand).ID
		env.LiveKit.addRoom(roomID.String(), webinarMetadata(t, publishers...), participantInfo(owner.GetID(), true))
		return patchParticipants(t, env, owner.GetID(), roomID, roomParticipantUpdate{UserID: owner.GetID().String(), CanPublish: new(false)}), roomID
	}

	t.Run("bad request (only a suspended user is left)", func(t *testing.T) {
		t.Parallel()
		res, roomID := patch(t, owner.GetID(), suspended.GetID())
		res.Status(http.StatusBadRequest)
		assert.Equal(t, []uuid.UUID{owner.GetID(), suspended.GetID()}, qall.ParseMetadata(env.LiveKit.room(roomID.String()).Metadata).Publishers)
	})

	t.Run("an active user who is offline counts", func(t *testing.T) {
		t.Parallel()
		res, roomID := patch(t, owner.GetID(), suspended.GetID(), offline.GetID())
		res.Status(http.StatusOK)
		assert.Equal(t, []uuid.UUID{suspended.GetID(), offline.GetID()}, qall.ParseMetadata(env.LiveKit.room(roomID.String()).Metadata).Publishers)
	})
}

func TestHandlers_PatchRoomParticipants_AppliesTheFinalValueOnce(t *testing.T) {
	t.Parallel()

	env := Setup(t, common1)
	owner := env.CreateUser(t, rand)
	listener := env.CreateUser(t, rand)
	roomID := env.CreateChannel(t, rand).ID
	listenerInfo := participantInfo(listener.GetID(), false)
	env.LiveKit.addRoom(roomID.String(), webinarMetadata(t, owner.GetID()), participantInfo(owner.GetID(), true), listenerInfo)

	id := listener.GetID().String()
	results := patchParticipants(t, env, owner.GetID(), roomID,
		roomParticipantUpdate{UserID: id, CanPublish: new(true)},
		roomParticipantUpdate{UserID: id, CanPublish: new(false)},
		roomParticipantUpdate{UserID: strings.ToUpper(id), CanPublish: new(true)},
	).Status(http.StatusOK).JSON().Object().Value("results").Array()
	results.Length().IsEqual(3)
	for _, result := range results.Iter() {
		result.Object().Value("participantId").IsEqual(id)
		result.Object().Value("status").IsEqual("success")
	}

	updates := env.LiveKit.updatesFor(roomID.String())
	require.Len(t, updates, 1)
	assert.True(t, updates[0].Permission.CanPublish)
}

func TestHandlers_EnforcesSpeakingPermissionsOfRoomsLoadedAtStartup(t *testing.T) {
	t.Parallel()

	env := Setup(t, s3)
	owner := uuid.Must(uuid.NewV7())
	removedInfo := participantInfo(uuid.Must(uuid.NewV7()), true)
	ownerInfo := participantInfo(owner, true)
	roomID := env.CreateChannel(t, rand).ID
	env.LiveKit.addRoom(roomID.String(), webinarMetadata(t, owner), ownerInfo, removedInfo)
	legacyID := env.CreateChannel(t, rand).ID
	legacyInfo := participantInfo(owner, true)
	env.LiveKit.addRoom(legacyID.String(), webinarMetadata(t), legacyInfo, participantInfo(owner, false))

	require.NoError(t, env.QallRepo.InitializeRoomState(context.Background()))

	require.Eventually(t, func() bool { return !env.LiveKit.canPublish(roomID.String(), removedInfo.Identity) }, 10*time.Second, 20*time.Millisecond,
		"a session that is not in the saved list must lose the speaking permission")
	assert.True(t, env.LiveKit.canPublish(roomID.String(), ownerInfo.Identity))
	time.Sleep(200 * time.Millisecond)
	assert.Empty(t, env.LiveKit.updatesFor(legacyID.String()), "a webinar without a saved list must not be changed")
}

func TestHandlers_RetrySpeakingPermission_ContinuesUntilItSucceeds(t *testing.T) {
	t.Parallel()

	env := Setup(t, common1)
	roomID := env.CreateChannel(t, rand).ID
	metadata := webinarMetadata(t, uuid.Must(uuid.NewV7()))
	removedInfo := participantInfo(uuid.Must(uuid.NewV7()), true)
	env.LiveKit.addRoom(roomID.String(), metadata, removedInfo)
	env.QallRepo.AddParticipantToRoomState(&livekit.Room{Name: roomID.String(), Metadata: metadata}, removedInfo)
	env.LiveKit.failUpdates(roomID.String(), 5)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	newQallHandlers(ctx, env).retrySpeakingPermission(ctx, roomID.String(), removedInfo.Identity, []time.Duration{time.Millisecond, 2 * time.Millisecond})

	assert.Len(t, env.LiveKit.updatesFor(roomID.String()), 6)
	assert.False(t, env.LiveKit.canPublish(roomID.String(), removedInfo.Identity))
}

func TestHandlers_RetrySpeakingPermission_DoesNotTrustTheKnownPermission(t *testing.T) {
	t.Parallel()

	env := Setup(t, common1)
	roomID := env.CreateChannel(t, rand).ID
	metadata := webinarMetadata(t, uuid.Must(uuid.NewV7()))
	removedInfo := participantInfo(uuid.Must(uuid.NewV7()), true)
	env.LiveKit.addRoom(roomID.String(), metadata, removedInfo)
	env.QallRepo.AddParticipantToRoomState(&livekit.Room{Name: roomID.String(), Metadata: metadata}, removedInfo)
	env.QallRepo.UpdateParticipantCanPublish(roomID.String(), removedInfo.Identity, false)

	ctx := context.Background()
	newQallHandlers(ctx, env).retrySpeakingPermission(ctx, roomID.String(), removedInfo.Identity, []time.Duration{time.Millisecond})
	assert.False(t, env.LiveKit.canPublish(roomID.String(), removedInfo.Identity))
}

func newQallHandlers(lifetime context.Context, env *Env) *Handlers {
	return &Handlers{
		ChannelManager: env.CM,
		QallRepo:       env.QallRepo,
		Logger:         zap.NewNop(),
		Lifetime:       lifetime,
		Config: Config{
			LiveKitHost:      env.liveKitServer.URL,
			LiveKitAPIKey:    "key",
			LiveKitAPISecret: "secret-secret-secret-secret-secret",
		},
	}
}

func TestHandlers_RetrySpeakingPermission_StopsWithTheServer(t *testing.T) {
	t.Parallel()

	env := Setup(t, common1)
	owner := env.CreateUser(t, rand)
	removed := env.CreateUser(t, rand)
	roomID := env.CreateChannel(t, rand).ID
	metadata := webinarMetadata(t, owner.GetID())
	removedInfo := participantInfo(removed.GetID(), true)
	env.LiveKit.addRoom(roomID.String(), metadata, removedInfo)
	env.QallRepo.AddParticipantToRoomState(&livekit.Room{Name: roomID.String(), Metadata: metadata}, removedInfo)
	env.LiveKit.failUpdates(roomID.String(), 1)

	lifetime, stop := context.WithCancel(context.Background())
	newQallHandlers(lifetime, env).enforceSpeakingPermission(context.Background(), roomID.String(), removedInfo.Identity)
	stop()

	time.Sleep(speakingPermissionRetryDelays[0] + 500*time.Millisecond)
	assert.Len(t, env.LiveKit.updatesFor(roomID.String()), 1)
}

func TestHandlers_PatchRoomMetadata_Webinar(t *testing.T) {
	t.Parallel()

	env := Setup(t, common1)
	owner := env.CreateUser(t, rand)
	listener := env.CreateUser(t, rand)
	roomID := env.CreateChannel(t, rand).ID
	env.LiveKit.addRoom(roomID.String(), webinarMetadata(t, owner.GetID()), participantInfo(owner.GetID(), true), participantInfo(listener.GetID(), false))
	path := "/api/v3/qall/rooms/" + roomID.String() + "/metadata"

	env.R(t).PATCH(path).
		WithCookie(session.CookieName, env.S(t, listener.GetID())).
		WithJSON(map[string]string{"metadata": "hi"}).
		Expect().
		Status(http.StatusForbidden)

	env.R(t).PATCH(path).
		WithCookie(session.CookieName, env.S(t, owner.GetID())).
		WithJSON(map[string]string{"metadata": "hi"}).
		Expect().
		Status(http.StatusOK)

	metadata := qall.ParseMetadata(env.LiveKit.room(roomID.String()).Metadata)
	assert.Equal(t, "hi", metadata.Status)
	assert.True(t, metadata.IsWebinar)
	assert.Equal(t, []uuid.UUID{owner.GetID()}, metadata.Publishers)
}

func TestHandlers_LiveKitWebhook_EnforcesSpeakingPermission(t *testing.T) {
	t.Parallel()

	env := Setup(t, common1)
	owner := env.CreateUser(t, rand)
	removed := env.CreateUser(t, rand)
	roomID := env.CreateChannel(t, rand).ID
	metadata := webinarMetadata(t, owner.GetID())
	stale := participantInfo(removed.GetID(), true)
	env.LiveKit.addRoom(roomID.String(), metadata, participantInfo(owner.GetID(), true), stale)
	env.QallRepo.AddRoomState(qall.RoomStateFromLiveKit(roomID, openedRoom(roomID, metadata)))

	body, err := protojson.Marshal(&livekit.WebhookEvent{
		Event:       webhook.EventParticipantJoined,
		Room:        &livekit.Room{Name: roomID.String(), Metadata: metadata},
		Participant: stale,
	})
	require.NoError(t, err)
	sum := sha256.Sum256(body)
	token, err := auth.NewAccessToken("key", "secret-secret-secret-secret-secret").
		SetSha256(base64.StdEncoding.EncodeToString(sum[:])).
		ToJWT()
	require.NoError(t, err)

	env.R(t).POST("/api/v3/qall/webhook").
		WithHeader("Authorization", token).
		WithHeader("Content-Type", "application/webhook+json").
		WithBytes(body).
		Expect().
		Status(http.StatusOK)

	updates := env.LiveKit.updatesFor(roomID.String())
	require.Len(t, updates, 1)
	assert.Equal(t, stale.Identity, updates[0].Identity)
	assert.False(t, updates[0].Permission.CanPublish)
	assert.True(t, updates[0].Permission.CanSubscribe)

	room := env.QallRepo.GetRoomState(roomID.String())
	require.NotNil(t, room)
	for _, p := range room.Participants {
		if p.Identity == stale.Identity {
			assert.False(t, p.CanPublish)
		}
	}
}

func postParticipantJoined(t *testing.T, env *Env, roomID uuid.UUID, metadata string, participant *livekit.ParticipantInfo) {
	t.Helper()
	postWebhook(t, env, &livekit.WebhookEvent{
		Event:       webhook.EventParticipantJoined,
		Room:        &livekit.Room{Name: roomID.String(), Metadata: metadata},
		Participant: participant,
	})
}

func postWebhook(t *testing.T, env *Env, event *livekit.WebhookEvent) {
	t.Helper()
	body, err := protojson.Marshal(event)
	require.NoError(t, err)
	sum := sha256.Sum256(body)
	token, err := auth.NewAccessToken("key", "secret-secret-secret-secret-secret").
		SetSha256(base64.StdEncoding.EncodeToString(sum[:])).
		ToJWT()
	require.NoError(t, err)

	env.R(t).POST("/api/v3/qall/webhook").
		WithHeader("Authorization", token).
		WithHeader("Content-Type", "application/webhook+json").
		WithBytes(body).
		Expect().
		Status(http.StatusOK)
}

func TestHandlers_LiveKitWebhook_RejoinWhileBeingRemoved(t *testing.T) {
	t.Parallel()

	env := Setup(t, common1)
	owner := env.CreateUser(t, rand)
	speaker := env.CreateUser(t, rand)
	roomID := env.CreateChannel(t, rand).ID
	metadata := webinarMetadata(t, owner.GetID(), speaker.GetID())
	env.LiveKit.addRoom(roomID.String(), metadata, participantInfo(owner.GetID(), true), participantInfo(speaker.GetID(), true))

	entered := make(chan struct{})
	release := make(chan struct{})
	releaseOnce := sync.OnceFunc(func() { close(release) })
	t.Cleanup(releaseOnce)
	env.LiveKit.onUpdateRoomMetadata(roomID.String(), func() {
		close(entered)
		<-release
	})

	var wg sync.WaitGroup
	wg.Go(func() {
		env.R(t).PATCH("/api/v3/qall/rooms/"+roomID.String()+"/participants").
			WithCookie(session.CookieName, env.S(t, owner.GetID())).
			WithJSON(map[string]any{"users": []map[string]any{{"userId": speaker.GetID().String(), "canPublish": false}}}).
			Expect().
			Status(http.StatusOK)
	})
	select {
	case <-entered:
	case <-time.After(10 * time.Second):
		t.Fatal("the PATCH did not reach UpdateRoomMetadata")
	}

	rejoined := participantInfo(speaker.GetID(), true)
	env.LiveKit.mu.Lock()
	env.LiveKit.participants[roomID.String()] = append(env.LiveKit.participants[roomID.String()], rejoined)
	env.LiveKit.mu.Unlock()
	wg.Go(func() {
		postParticipantJoined(t, env, roomID, metadata, rejoined)
	})
	require.Eventually(t, func() bool { return qallRoomLocks.waiters(roomID.String()) == 2 }, 10*time.Second, 10*time.Millisecond,
		"the webhook must wait for the room lock held by the PATCH")
	releaseOnce()
	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("the requests did not finish")
	}

	var corrected bool
	for _, u := range env.LiveKit.updatesFor(roomID.String()) {
		if u.Identity == rejoined.Identity {
			corrected = !u.Permission.CanPublish
		}
	}
	assert.True(t, corrected, "the connection made with an old token must lose the speaking permission")
}

func (k *keyedMutex) waiters(key string) int {
	k.mu.Lock()
	defer k.mu.Unlock()
	if e, ok := k.locks[key]; ok {
		return e.refs
	}
	return 0
}

func TestKeyedMutex_CanceledWaiterLeaves(t *testing.T) {
	t.Parallel()

	var k keyedMutex
	unlock, err := k.lock(context.Background(), "room")
	require.NoError(t, err)

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	_, err = k.lock(ctx, "room")
	require.ErrorIs(t, err, context.DeadlineExceeded)
	assert.Equal(t, 1, k.waiters("room"))

	unlock()
	assert.Equal(t, 0, k.waiters("room"))

	unlock, err = k.lock(context.Background(), "room")
	require.NoError(t, err)
	unlock()
}
