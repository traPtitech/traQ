package qall

import (
	"context"
	"encoding/json/v2"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"github.com/golang/mock/gomock"
	"github.com/leandro-lugaresi/hub"
	"github.com/livekit/protocol/livekit"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/traPtitech/traQ/event"
	"github.com/traPtitech/traQ/service/channel"
	"github.com/traPtitech/traQ/service/channel/mock_channel"
)

type everyChannel struct{ channel.Manager }

func (everyChannel) IsPublicChannel(context.Context, uuid.UUID) bool { return true }

func connected(identity, name string) *livekit.ParticipantInfo {
	return &livekit.ParticipantInfo{Sid: "PA_" + identity, Identity: identity, Name: name, State: livekit.ParticipantInfo_ACTIVE}
}

func newTestRepository() *Repository {
	return NewRoomStateManager("", "", "", nil, everyChannel{}).(*Repository)
}

func TestParseMetadata(t *testing.T) {
	t.Parallel()

	assert.Equal(t, Metadata{}, ParseMetadata(""))
	assert.Equal(t, Metadata{Status: "not json"}, ParseMetadata("not json"))
	assert.Equal(t, Metadata{Status: "hello", IsWebinar: true}, ParseMetadata(`{"status":"hello","isWebinar":true}`))
}

func TestParticipantFromLiveKit(t *testing.T) {
	t.Parallel()

	p := ParticipantFromLiveKit(&livekit.ParticipantInfo{
		Identity:   "user_1",
		Name:       "user",
		JoinedAt:   100,
		Permission: &livekit.ParticipantPermission{CanPublish: true},
	})
	assert.True(t, p.CanPublish)
	require.NotNil(t, p.Attributes)
	assert.Empty(t, *p.Attributes)

	p = ParticipantFromLiveKit(&livekit.ParticipantInfo{Identity: "user_2"})
	assert.False(t, p.CanPublish)
}

func TestRepository_AddParticipantToRoomState_Merge(t *testing.T) {
	t.Parallel()

	roomID := uuid.Must(uuid.NewV4())
	room := &livekit.Room{Name: roomID.String(), Metadata: `{"status":"","isWebinar":true}`}

	t.Run("adds the room when it is unknown", func(t *testing.T) {
		t.Parallel()
		r := newTestRepository()
		r.AddParticipantToRoomState(room, &livekit.ParticipantInfo{Identity: "a", Name: "a"})

		state := r.GetRoomState(roomID.String())
		require.NotNil(t, state)
		assert.True(t, state.IsWebinar)
		assert.Len(t, state.Participants, 1)
	})

	t.Run("does not duplicate the same identity", func(t *testing.T) {
		t.Parallel()
		r := newTestRepository()
		r.AddParticipantToRoomState(room, &livekit.ParticipantInfo{Sid: "PA_1", Identity: "a", Name: "a"})
		r.AddParticipantToRoomState(room, &livekit.ParticipantInfo{
			Sid:        "PA_2",
			Identity:   "a",
			Name:       "a",
			Permission: &livekit.ParticipantPermission{CanPublish: true},
		})

		state := r.GetRoomState(roomID.String())
		require.NotNil(t, state)
		require.Len(t, state.Participants, 1)
		assert.True(t, state.Participants[0].CanPublish)
	})

	t.Run("keeps the permission changed after the join when the event is sent again", func(t *testing.T) {
		t.Parallel()
		r := newTestRepository()
		joined := &livekit.ParticipantInfo{
			Sid:        "PA_1",
			Identity:   "a",
			Permission: &livekit.ParticipantPermission{CanPublish: true},
		}
		r.AddParticipantToRoomState(room, joined)
		r.UpdateParticipantCanPublish(roomID.String(), "a", false)
		r.AddParticipantToRoomState(room, joined)

		state := r.GetRoomState(roomID.String())
		require.NotNil(t, state)
		require.Len(t, state.Participants, 1)
		assert.False(t, state.Participants[0].CanPublish)
	})

	t.Run("ignores the join of the connection before the reconnection", func(t *testing.T) {
		t.Parallel()
		r := newTestRepository()
		r.AddParticipantToRoomState(room, &livekit.ParticipantInfo{Sid: "PA_2", Identity: "a", JoinedAt: 200})
		r.AddParticipantToRoomState(room, &livekit.ParticipantInfo{Sid: "PA_1", Identity: "a", JoinedAt: 100})

		state := r.GetRoomState(roomID.String())
		require.NotNil(t, state)
		require.Len(t, state.Participants, 1)
		assert.Equal(t, "PA_2", state.Participants[0].SID)
	})

	t.Run("ignores rooms that are not channel ids", func(t *testing.T) {
		t.Parallel()
		r := newTestRepository()
		r.AddParticipantToRoomState(&livekit.Room{Name: "not-a-uuid"}, &livekit.ParticipantInfo{Identity: "a"})
		assert.Empty(t, r.GetState())
	})
}

func TestRepository_AddRoomState_KeepsParticipants(t *testing.T) {
	t.Parallel()

	r := newTestRepository()
	roomID := uuid.Must(uuid.NewV4())
	r.AddParticipantToRoomState(&livekit.Room{Name: roomID.String()}, &livekit.ParticipantInfo{Identity: "a"})

	r.AddRoomState(RoomWithParticipants{RoomID: roomID})
	state := r.GetState()
	require.Len(t, state, 1)
	assert.Len(t, state[0].Participants, 1)
}

func TestRepository_RemoveParticipantAndRoom(t *testing.T) {
	t.Parallel()

	r := newTestRepository()
	roomID := uuid.Must(uuid.NewV4())
	room := &livekit.Room{Name: roomID.String()}
	r.AddParticipantToRoomState(room, &livekit.ParticipantInfo{Identity: "a"})
	r.AddParticipantToRoomState(room, &livekit.ParticipantInfo{Identity: "b"})

	r.RemoveParticipant(roomID.String(), &livekit.ParticipantInfo{Identity: "a"})
	state := r.GetRoomState(roomID.String())
	require.NotNil(t, state)
	require.Len(t, state.Participants, 1)
	assert.Equal(t, "b", state.Participants[0].Identity)

	r.RemoveRoomState(roomID.String())
	assert.Nil(t, r.GetRoomState(roomID.String()))
}

func TestRepository_RemoveParticipant_KeepsTheNewConnection(t *testing.T) {
	t.Parallel()

	roomID := uuid.Must(uuid.NewV4())
	before := &livekit.ParticipantInfo{Sid: "PA_1", Identity: "a", State: livekit.ParticipantInfo_ACTIVE}
	after := &livekit.ParticipantInfo{Sid: "PA_2", Identity: "a", State: livekit.ParticipantInfo_ACTIVE}
	requireAfter := func(t *testing.T, r *Repository) {
		t.Helper()
		state := r.GetRoomState(roomID.String())
		require.NotNil(t, state)
		require.Len(t, state.Participants, 1)
		assert.Equal(t, after.Sid, state.Participants[0].SID)
	}

	t.Run("events", func(t *testing.T) {
		t.Parallel()
		r := newTestRepository()
		r.AddParticipantToRoomState(&livekit.Room{Name: roomID.String()}, after)
		r.RemoveParticipant(roomID.String(), before)
		requireAfter(t, r)
	})

	t.Run("loading", func(t *testing.T) {
		t.Parallel()
		fake := &fakeRoomService{rooms: map[string][]*livekit.ParticipantInfo{roomID.String(): {after}}}
		server := httptest.NewServer(livekit.NewRoomServiceServer(fake))
		t.Cleanup(server.Close)
		r := NewRoomStateManager(server.URL, "key", "secret-secret-secret-secret-secret", nil, everyChannel{}).(*Repository)
		fake.onListParticipants = func(string) { r.RemoveParticipant(roomID.String(), before) }

		require.NoError(t, r.InitializeRoomState(context.Background()))
		requireAfter(t, r)
	})
}

func TestRepository_FinishRoomState(t *testing.T) {
	t.Parallel()

	roomID := uuid.Must(uuid.NewV4())
	before, after := &livekit.Room{Sid: "RM_before", Name: roomID.String()}, &livekit.Room{Sid: "RM_after", Name: roomID.String()}

	t.Run("events", func(t *testing.T) {
		t.Parallel()
		r := newTestRepository()
		r.AddRoomState(RoomStateFromLiveKit(roomID, after))

		r.FinishRoomState(before)
		assert.NotNil(t, r.GetRoomState(roomID.String()), "the end of the room before must not remove the one opened after it")
		r.FinishRoomState(after)
		assert.Nil(t, r.GetRoomState(roomID.String()))

		r.AddRoomState(RoomStateFromLiveKit(roomID, before))
		r.AddParticipantToRoomState(after, &livekit.ParticipantInfo{Identity: "a"})
		r.FinishRoomState(after)
		assert.Nil(t, r.GetRoomState(roomID.String()), "the room someone joined last is the current one")
	})

	for name, tt := range map[string]struct {
		finished string
		rooms    int
	}{
		"loading the room that finished":   {"RM_" + roomID.String(), 0},
		"loading the room opened after it": {"RM_before", 1},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			fake := &fakeRoomService{rooms: map[string][]*livekit.ParticipantInfo{roomID.String(): {connected("a", "a")}}}
			server := httptest.NewServer(livekit.NewRoomServiceServer(fake))
			t.Cleanup(server.Close)
			r := NewRoomStateManager(server.URL, "key", "secret-secret-secret-secret-secret", nil, everyChannel{}).(*Repository)
			fake.onListParticipants = func(string) { r.FinishRoomState(&livekit.Room{Sid: tt.finished, Name: roomID.String()}) }

			require.NoError(t, r.InitializeRoomState(context.Background()))
			assert.Len(t, r.GetState(), tt.rooms)
		})
	}
}

func TestRepository_GetStateReturnsCopy(t *testing.T) {
	t.Parallel()

	r := newTestRepository()
	roomID := uuid.Must(uuid.NewV4())
	r.AddParticipantToRoomState(&livekit.Room{Name: roomID.String()}, &livekit.ParticipantInfo{
		Identity:   "a",
		Attributes: map[string]string{"k": "v"},
	})

	state := r.GetState()
	state[0].Participants[0].Identity = "changed"
	(*state[0].Participants[0].Attributes)["k"] = "changed"

	room := r.GetRoomState(roomID.String())
	require.NotNil(t, room)
	assert.Equal(t, "a", room.Participants[0].Identity)
	assert.Equal(t, "v", (*room.Participants[0].Attributes)["k"])
}

func TestRepository_ConcurrentAccess(t *testing.T) {
	t.Parallel()

	r := newTestRepository()
	roomID := uuid.Must(uuid.NewV4())
	room := &livekit.Room{Name: roomID.String()}

	var wg sync.WaitGroup
	for i := range 50 {
		identity := uuid.Must(uuid.NewV4()).String()
		wg.Go(func() {
			r.AddParticipantToRoomState(room, &livekit.ParticipantInfo{Identity: identity})
			_ = r.GetState()
			r.UpdateParticipantCanPublish(roomID.String(), identity, i%2 == 0)
			_ = r.GetRoomState(roomID.String())
		})
	}
	wg.Wait()

	state := r.GetRoomState(roomID.String())
	require.NotNil(t, state)
	assert.Len(t, state.Participants, 50)
}

func TestRoomWithParticipants_CanPublish(t *testing.T) {
	t.Parallel()

	owner := uuid.Must(uuid.NewV4())
	listener := uuid.Must(uuid.NewV4())

	t.Run("everyone can publish outside webinars", func(t *testing.T) {
		t.Parallel()
		room := RoomWithParticipants{IsWebinar: false}
		assert.True(t, room.CanPublish(listener))
	})

	t.Run("only publishers can publish in webinars", func(t *testing.T) {
		t.Parallel()
		room := RoomWithParticipants{IsWebinar: true, Publishers: []uuid.UUID{owner}}
		assert.True(t, room.CanPublish(owner))
		assert.False(t, room.CanPublish(listener))
	})

	t.Run("publishers keep the permission after leaving", func(t *testing.T) {
		t.Parallel()
		room := RoomWithParticipants{IsWebinar: true, Publishers: []uuid.UUID{owner}, Participants: []Participant{}}
		assert.True(t, room.CanPublish(owner))
	})

	t.Run("older webinars fall back to the participants", func(t *testing.T) {
		t.Parallel()
		room := RoomWithParticipants{
			IsWebinar: true,
			Participants: []Participant{
				{Identity: owner.String() + "_" + uuid.Must(uuid.NewV7()).String(), Name: "renamed", CanPublish: true},
				{Identity: listener.String() + "_" + uuid.Must(uuid.NewV7()).String(), Name: owner.String(), CanPublish: false},
				{Identity: "soundboard-" + uuid.Must(uuid.NewV7()).String(), CanPublish: true},
			},
		}
		assert.True(t, room.CanPublish(owner))
		assert.False(t, room.CanPublish(listener))
	})
}

func TestUserIDFromIdentity(t *testing.T) {
	t.Parallel()

	userID := uuid.Must(uuid.NewV4())
	id, ok := UserIDFromIdentity(userID.String() + "_" + uuid.Must(uuid.NewV7()).String())
	assert.True(t, ok)
	assert.Equal(t, userID, id)

	_, ok = UserIDFromIdentity(userID.String())
	assert.False(t, ok)
	_, ok = UserIDFromIdentity("soundboard-" + userID.String())
	assert.False(t, ok)
}

func TestRepository_AddLoadedRoomStateSkipsRoomsFinishedDuringTheLoad(t *testing.T) {
	t.Parallel()

	r := &Repository{}
	roomID := uuid.Must(uuid.NewV4())
	startedAt := time.Now()
	r.RemoveRoomState(roomID.String())
	r.AddLoadedRoomState(RoomWithParticipants{RoomID: roomID}, startedAt)
	assert.Nil(t, r.GetRoomState(roomID.String()))

	other := uuid.Must(uuid.NewV4())
	r.AddLoadedRoomState(RoomWithParticipants{RoomID: other}, time.Now())
	room := r.GetRoomState(other.String())
	require.NotNil(t, room)
	assert.NotNil(t, room.Participants)
}

func TestRoomStateFromLiveKit(t *testing.T) {
	t.Parallel()

	roomID := uuid.Must(uuid.NewV4())
	owner := uuid.Must(uuid.NewV4())
	room := RoomStateFromLiveKit(roomID, &livekit.Room{Metadata: `{"status":"hi","isWebinar":true,"publishers":["` + owner.String() + `"]}`})

	assert.Equal(t, roomID, room.RoomID)
	assert.True(t, room.IsWebinar)
	require.NotNil(t, room.Metadata)
	assert.Equal(t, "hi", *room.Metadata)
	assert.Equal(t, []uuid.UUID{owner}, room.Publishers)
	assert.Equal(t, Metadata{Status: "hi", IsWebinar: true, Publishers: []uuid.UUID{owner}}, room.RoomMetadata())
}

func TestRepository_UpdateRoomMetadataKeepsPublishers(t *testing.T) {
	t.Parallel()

	r := newTestRepository()
	roomID := uuid.Must(uuid.NewV4())
	owner := uuid.Must(uuid.NewV4())
	r.AddRoomState(RoomStateFromLiveKit(roomID, &livekit.Room{Metadata: `{"isWebinar":true,"publishers":["` + owner.String() + `"]}`}))

	other := uuid.Must(uuid.NewV4())
	r.UpdateRoomMetadata(roomID.String(), Metadata{Status: "s", IsWebinar: true, Publishers: []uuid.UUID{owner, other}})

	room := r.GetRoomState(roomID.String())
	require.NotNil(t, room)
	assert.Equal(t, []uuid.UUID{owner, other}, room.Publishers)
	assert.Equal(t, "s", *room.Metadata)
}

func TestRepository_PublishesOutsideTheLock(t *testing.T) {
	t.Parallel()

	h := hub.New()
	sub := h.Subscribe(0, event.QallRoomStateChanged)
	r := NewRoomStateManager("", "", "", h, everyChannel{}).(*Repository)

	added := make(chan struct{})
	go func() {
		r.AddRoomState(RoomWithParticipants{RoomID: uuid.Must(uuid.NewV4())})
		close(added)
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	read := make(chan struct{})
	go func() {
		for len(r.GetState()) == 0 {
			if ctx.Err() != nil {
				return
			}
			time.Sleep(time.Millisecond)
		}
		close(read)
	}()
	select {
	case <-read:
	case <-time.After(time.Second):
		t.Fatal("reading the state was blocked by a slow subscriber")
	}
	select {
	case <-added:
		t.Fatal("the subscriber has not received the change yet")
	default:
	}

	select {
	case msg := <-sub.Receiver:
		assert.Len(t, msg.Fields["roomStates"], 1)
	case <-ctx.Done():
		t.Fatal("the change was not published")
	}
	select {
	case <-added:
	case <-ctx.Done():
		t.Fatal("adding the room did not finish")
	}
}

func TestRepository_PublishesInTheOrderOfTheChanges(t *testing.T) {
	t.Parallel()

	const rooms = 200
	h := hub.New()
	sub := h.Subscribe(rooms, event.QallRoomStateChanged)
	r := NewRoomStateManager("", "", "", h, everyChannel{}).(*Repository)

	var wg sync.WaitGroup
	for range rooms {
		wg.Go(func() { r.AddRoomState(RoomWithParticipants{RoomID: uuid.Must(uuid.NewV4())}) })
	}
	wg.Wait()
	h.Close()

	published := 0
	for msg := range sub.Receiver {
		count := len(msg.Fields["roomStates"].([]RoomWithParticipants))
		assert.Greater(t, count, published)
		published = count
	}
	assert.Equal(t, rooms, published)
}

func TestRepository_InitializeRoomStateMergesKnownRooms(t *testing.T) {
	t.Parallel()

	known := uuid.Must(uuid.NewV4())
	unknown := uuid.Must(uuid.NewV4())
	fake := &fakeRoomService{rooms: map[string][]*livekit.ParticipantInfo{
		known.String():   {connected("connected", "connected"), connected("current", "old")},
		unknown.String(): {connected("new", "new")},
	}}
	server := httptest.NewServer(livekit.NewRoomServiceServer(fake))
	t.Cleanup(server.Close)

	r := NewRoomStateManager(server.URL, "key", "secret-secret-secret-secret-secret", nil, everyChannel{}).(*Repository)
	r.AddParticipantToRoomState(&livekit.Room{Name: known.String()}, &livekit.ParticipantInfo{Identity: "current", Name: "current"})

	require.NoError(t, r.InitializeRoomState(context.Background()))

	knownRoom := r.GetRoomState(known.String())
	require.NotNil(t, knownRoom)
	require.Len(t, knownRoom.Participants, 2)
	assert.Equal(t, "current", knownRoom.Participants[0].Identity)
	assert.Equal(t, "current", knownRoom.Participants[0].Name)
	assert.Equal(t, "connected", knownRoom.Participants[1].Identity)

	unknownRoom := r.GetRoomState(unknown.String())
	require.NotNil(t, unknownRoom)
	require.Len(t, unknownRoom.Participants, 1)
	assert.Equal(t, "new", unknownRoom.Participants[0].Identity)
}

type fakeRoomService struct {
	livekit.RoomService
	rooms              map[string][]*livekit.ParticipantInfo
	onListParticipants func(room string)
}

func (f *fakeRoomService) ListRooms(context.Context, *livekit.ListRoomsRequest) (*livekit.ListRoomsResponse, error) {
	res := &livekit.ListRoomsResponse{}
	for name := range f.rooms {
		res.Rooms = append(res.Rooms, &livekit.Room{Sid: "RM_" + name, Name: name})
	}
	return res, nil
}

func (f *fakeRoomService) ListParticipants(_ context.Context, req *livekit.ListParticipantsRequest) (*livekit.ListParticipantsResponse, error) {
	if f.onListParticipants != nil {
		f.onListParticipants(req.Room)
	}
	return &livekit.ListParticipantsResponse{Participants: f.rooms[req.Room]}, nil
}

func TestRepository_AddLoadedRoomStateCompletesRoomsKnownOnlyFromWebhooks(t *testing.T) {
	t.Parallel()

	roomID := uuid.Must(uuid.NewV4())
	publisher := uuid.Must(uuid.NewV4())
	r := NewRoomStateManager("", "", "", nil, everyChannel{}).(*Repository)
	r.AddParticipantToRoomState(&livekit.Room{Name: roomID.String(), Metadata: `{"status":"old","isWebinar":true}`}, &livekit.ParticipantInfo{Identity: "joined"})
	require.True(t, r.GetRoomState(roomID.String()).Partial)

	load := func(status string) {
		metadata := Metadata{Status: status, IsWebinar: true, Publishers: []uuid.UUID{publisher}}
		raw, err := json.Marshal(metadata)
		require.NoError(t, err)
		room := RoomStateFromLiveKit(roomID, &livekit.Room{Metadata: string(raw)})
		room.Participants = []Participant{{Identity: "joined"}, {Identity: "connected"}}
		r.AddLoadedRoomState(room, time.Now())
	}

	load("current")
	room := r.GetRoomState(roomID.String())
	assert.False(t, room.Partial)
	assert.Equal(t, "current", *room.Metadata)
	assert.Equal(t, []uuid.UUID{publisher}, room.Publishers)
	assert.Len(t, room.Participants, 2)

	load("stale")
	assert.Equal(t, "current", *r.GetRoomState(roomID.String()).Metadata, "a complete room must keep its own metadata")
}

func TestRepository_RemoveMissingRoomState(t *testing.T) {
	t.Parallel()

	roomID := uuid.Must(uuid.NewV4())
	join := func(r *Repository) {
		r.AddParticipantToRoomState(&livekit.Room{Name: roomID.String()}, &livekit.ParticipantInfo{Identity: "joined"})
	}

	t.Run("a load started before the lookup does not restore the room", func(t *testing.T) {
		t.Parallel()
		r := newTestRepository()
		loadStartedAt := time.Now()
		assert.True(t, r.RemoveMissingRoomState(roomID.String(), time.Now()))
		r.AddLoadedRoomState(RoomWithParticipants{RoomID: roomID}, loadStartedAt)
		assert.Nil(t, r.GetRoomState(roomID.String()))
	})

	t.Run("a room joined before the lookup is removed", func(t *testing.T) {
		t.Parallel()
		r := newTestRepository()
		join(r)
		assert.True(t, r.RemoveMissingRoomState(roomID.String(), time.Now()))
		assert.Nil(t, r.GetRoomState(roomID.String()))
	})

	t.Run("a room joined during the lookup is kept", func(t *testing.T) {
		t.Parallel()
		r := newTestRepository()
		startedAt := time.Now()
		join(r)
		assert.False(t, r.RemoveMissingRoomState(roomID.String(), startedAt))
		assert.NotNil(t, r.GetRoomState(roomID.String()))
	})
}

func TestRepository_InitializeRoomStateSkipsRemovalsDuringTheLoad(t *testing.T) {
	t.Parallel()

	ended := uuid.Must(uuid.NewV4())
	active := uuid.Must(uuid.NewV4())
	joined := uuid.Must(uuid.NewV4())
	fake := &fakeRoomService{rooms: map[string][]*livekit.ParticipantInfo{
		ended.String():  {connected("a", "a")},
		active.String(): {connected("left", "left"), connected("stays", "stays")},
		joined.String(): {connected("left2", "left2")},
	}}
	server := httptest.NewServer(livekit.NewRoomServiceServer(fake))
	t.Cleanup(server.Close)

	r := NewRoomStateManager(server.URL, "key", "secret-secret-secret-secret-secret", nil, everyChannel{}).(*Repository)
	fake.onListParticipants = func(string) {
		r.RemoveRoomState(ended.String())
		r.RemoveParticipant(active.String(), connected("left", "left"))
		r.AddParticipantToRoomState(&livekit.Room{Name: joined.String()}, connected("new", "new"))
		r.RemoveParticipant(joined.String(), connected("left2", "left2"))
	}

	require.NoError(t, r.InitializeRoomState(context.Background()))

	assert.Nil(t, r.GetRoomState(ended.String()))
	activeRoom := r.GetRoomState(active.String())
	require.NotNil(t, activeRoom)
	require.Len(t, activeRoom.Participants, 1)
	assert.Equal(t, "stays", activeRoom.Participants[0].Identity)
	joinedRoom := r.GetRoomState(joined.String())
	require.NotNil(t, joinedRoom)
	require.Len(t, joinedRoom.Participants, 1)
	assert.Equal(t, "new", joinedRoom.Participants[0].Identity)
}

func TestRepository_LoadsOnlyConnectedParticipants(t *testing.T) {
	t.Parallel()

	roomID := uuid.Must(uuid.NewV4())
	fake := &fakeRoomService{rooms: map[string][]*livekit.ParticipantInfo{
		roomID.String(): {
			{Identity: "joining", State: livekit.ParticipantInfo_JOINING},
			{Identity: "joined", State: livekit.ParticipantInfo_JOINED},
			connected("active", "active"),
			{Identity: "disconnected", State: livekit.ParticipantInfo_DISCONNECTED},
		},
	}}
	server := httptest.NewServer(livekit.NewRoomServiceServer(fake))
	t.Cleanup(server.Close)
	r := NewRoomStateManager(server.URL, "key", "secret-secret-secret-secret-secret", nil, everyChannel{}).(*Repository)

	require.NoError(t, r.InitializeRoomState(context.Background()))

	state := r.GetRoomState(roomID.String())
	require.NotNil(t, state)
	require.Len(t, state.Participants, 1)
	assert.Equal(t, "active", state.Participants[0].Identity)
}

func TestRepository_IgnoresRoomsWithAnotherSpellingOfTheID(t *testing.T) {
	t.Parallel()

	roomID := uuid.Must(uuid.FromString("0190a1b2-c3d4-7e5f-8a9b-0c1d2e3f4a5b"))
	onlyInUpper := uuid.Must(uuid.FromString("0190a1b2-c3d4-7e5f-8a9b-0c1d2e3f4a5c"))
	upper := strings.ToUpper(roomID.String())
	room := &livekit.Room{Name: roomID.String()}
	identities := func(r *Repository) []string {
		state := r.GetRoomState(roomID.String())
		if state == nil {
			return nil
		}
		res := []string{}
		for _, p := range state.Participants {
			res = append(res, p.Identity)
		}
		return res
	}

	t.Run("events", func(t *testing.T) {
		t.Parallel()
		r := newTestRepository()
		r.AddParticipantToRoomState(&livekit.Room{Name: upper}, &livekit.ParticipantInfo{Identity: "a"})
		assert.Empty(t, r.GetState())

		r.AddParticipantToRoomState(room, &livekit.ParticipantInfo{Identity: "a"})
		r.AddParticipantToRoomState(&livekit.Room{Name: upper}, &livekit.ParticipantInfo{Identity: "b"})
		r.RemoveParticipant(upper, &livekit.ParticipantInfo{Identity: "a"})
		r.RemoveRoomState(upper)
		assert.Equal(t, []string{"a"}, identities(r))
	})

	t.Run("loading", func(t *testing.T) {
		t.Parallel()
		fake := &fakeRoomService{rooms: map[string][]*livekit.ParticipantInfo{
			roomID.String():                       {connected("a", "a")},
			upper:                                 {connected("b", "b")},
			strings.ToUpper(onlyInUpper.String()): {connected("c", "c")},
		}}
		server := httptest.NewServer(livekit.NewRoomServiceServer(fake))
		t.Cleanup(server.Close)
		r := NewRoomStateManager(server.URL, "key", "secret-secret-secret-secret-secret", nil, everyChannel{}).(*Repository)
		fake.onListParticipants = func(string) { r.RemoveRoomState(upper) }

		require.NoError(t, r.InitializeRoomState(context.Background()))

		assert.Len(t, r.GetState(), 1)
		assert.Equal(t, []string{"a"}, identities(r))
	})
}

func TestRoomWithParticipants_IsVacant(t *testing.T) {
	t.Parallel()

	now := time.Now()
	roomID := uuid.Must(uuid.NewV4())
	alice, bob := uuid.Must(uuid.NewV4()).String()+"_a", uuid.Must(uuid.NewV4()).String()+"_b"
	open := func(age time.Duration) (*Repository, *livekit.Room) {
		r := newTestRepository()
		room := &livekit.Room{Sid: "RM_a", Name: roomID.String(), CreationTime: now.Add(-age).Unix()}
		r.AddRoomState(RoomStateFromLiveKit(roomID, room))
		return r, room
	}
	isVacant := func(r *Repository) bool { return r.GetRoomState(roomID.String()).IsVacant(now) }

	t.Run("waits for the one who opened the room", func(t *testing.T) {
		t.Parallel()
		r, _ := open(5 * time.Second)
		assert.False(t, isVacant(r))
	})

	t.Run("does not wait for long", func(t *testing.T) {
		t.Parallel()
		r, room := open(time.Minute)
		assert.True(t, isVacant(r))
		r.AddParticipantToRoomState(room, &livekit.ParticipantInfo{Identity: alice})
		assert.False(t, isVacant(r))
	})

	t.Run("becomes vacant when the last user leaves", func(t *testing.T) {
		t.Parallel()
		r, room := open(5 * time.Second)
		for _, identity := range []string{alice, bob, "soundboard-a"} {
			r.AddParticipantToRoomState(room, &livekit.ParticipantInfo{Identity: identity})
		}
		r.RemoveParticipant(room.Name, &livekit.ParticipantInfo{Identity: alice})
		assert.False(t, isVacant(r))
		r.RemoveParticipant(room.Name, &livekit.ParticipantInfo{Identity: bob})
		assert.True(t, isVacant(r))
	})

	t.Run("keeps waiting when a sound ends", func(t *testing.T) {
		t.Parallel()
		r, room := open(5 * time.Second)
		r.AddParticipantToRoomState(room, &livekit.ParticipantInfo{Identity: "soundboard-a"})
		r.RemoveParticipant(room.Name, &livekit.ParticipantInfo{Identity: "soundboard-a"})
		assert.False(t, isVacant(r))
	})
}

func TestRepository_IgnoresRoomsThatAreNotPublicChannels(t *testing.T) {
	t.Parallel()

	own := uuid.Must(uuid.NewV4())
	other := uuid.Must(uuid.NewV4())
	fake := &fakeRoomService{rooms: map[string][]*livekit.ParticipantInfo{
		own.String():   {connected("a", "a")},
		other.String(): {connected("b", "b")},
	}}
	server := httptest.NewServer(livekit.NewRoomServiceServer(fake))
	t.Cleanup(server.Close)
	cm := mock_channel.NewMockManager(gomock.NewController(t))
	cm.EXPECT().IsPublicChannel(gomock.Any(), own).Return(true).AnyTimes()
	cm.EXPECT().IsPublicChannel(gomock.Any(), other).Return(false).AnyTimes()
	rooms := func(r RoomStateManager) []uuid.UUID {
		ids := []uuid.UUID{}
		for _, room := range r.GetState() {
			ids = append(ids, room.RoomID)
		}
		return ids
	}

	t.Run("loading", func(t *testing.T) {
		t.Parallel()
		r := NewRoomStateManager(server.URL, "key", "secret-secret-secret-secret-secret", nil, cm)
		require.NoError(t, r.InitializeRoomState(context.Background()))
		assert.Equal(t, []uuid.UUID{own}, rooms(r))
	})

	t.Run("events", func(t *testing.T) {
		t.Parallel()
		r := NewRoomStateManager("", "", "", nil, cm)
		r.AddParticipantToRoomState(&livekit.Room{Name: other.String()}, connected("b", "b"))
		r.AddParticipantToRoomState(&livekit.Room{Name: own.String()}, connected("a", "a"))
		assert.Equal(t, []uuid.UUID{own}, rooms(r))
	})
}
