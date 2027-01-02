package v3

import (
	"context"
	"net/http/httptest"
	"sync"

	"github.com/gofrs/uuid"
	"github.com/livekit/protocol/livekit"
	"github.com/twitchtv/twirp"
	"google.golang.org/protobuf/proto"
)

type fakeLiveKit struct {
	livekit.RoomService

	mu           sync.Mutex
	rooms        map[string]*livekit.Room
	participants map[string][]*livekit.ParticipantInfo
}

func newFakeLiveKit() (*fakeLiveKit, *httptest.Server) {
	f := &fakeLiveKit{
		rooms:        map[string]*livekit.Room{},
		participants: map[string][]*livekit.ParticipantInfo{},
	}
	return f, httptest.NewServer(livekit.NewRoomServiceServer(f))
}

func (f *fakeLiveKit) addRoom(name, metadata string, participants ...*livekit.ParticipantInfo) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.rooms[name] = &livekit.Room{Sid: "RM_" + uuid.Must(uuid.NewV4()).String(), Name: name, Metadata: metadata}
	f.participants[name] = participants
}

func (f *fakeLiveKit) room(name string) *livekit.Room {
	f.mu.Lock()
	defer f.mu.Unlock()
	if r, ok := f.rooms[name]; ok {
		return proto.Clone(r).(*livekit.Room)
	}
	return nil
}

func (f *fakeLiveKit) CreateRoom(_ context.Context, req *livekit.CreateRoomRequest) (*livekit.Room, error) {
	f.addRoom(req.Name, req.Metadata)
	return f.room(req.Name), nil
}

func (f *fakeLiveKit) ListParticipants(_ context.Context, req *livekit.ListParticipantsRequest) (*livekit.ListParticipantsResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.rooms[req.Room]; !ok {
		return nil, twirp.NotFoundError("room not found")
	}
	res := &livekit.ListParticipantsResponse{}
	for _, p := range f.participants[req.Room] {
		res.Participants = append(res.Participants, proto.Clone(p).(*livekit.ParticipantInfo))
	}
	return res, nil
}
