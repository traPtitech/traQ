package v3

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"io"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"strings"
	"testing"

	"github.com/gavv/httpexpect/v2"
	"github.com/gofrs/uuid"
	"github.com/livekit/protocol/auth"
	"github.com/livekit/protocol/livekit"
	"github.com/livekit/protocol/webhook"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/encoding/protojson"

	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/repository"
	"github.com/traPtitech/traQ/router/session"
	"github.com/traPtitech/traQ/service/qall"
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
