package v3

import (
	"context"
	"net/http/httptest"
	"sync"
	"time"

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
	updates      []*livekit.UpdateParticipantRequest

	beforeUpdateRoomMetadata map[string]func()
	failingUpdates           map[string]int
	roomsFinishedOnList      map[string]func()
}

func openedRoom(roomID uuid.UUID, metadata string) *livekit.Room {
	return &livekit.Room{
		Sid:          "RM_" + uuid.Must(uuid.NewV4()).String(),
		Name:         roomID.String(),
		Metadata:     metadata,
		CreationTime: time.Now().Unix(),
	}
}

func newFakeLiveKit() (*fakeLiveKit, *httptest.Server) {
	f := &fakeLiveKit{
		rooms:        map[string]*livekit.Room{},
		participants: map[string][]*livekit.ParticipantInfo{},

		failingUpdates:      map[string]int{},
		roomsFinishedOnList: map[string]func(){},
	}
	return f, httptest.NewServer(livekit.NewRoomServiceServer(f))
}

func (f *fakeLiveKit) addRoom(name, metadata string, participants ...*livekit.ParticipantInfo) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.rooms[name] = &livekit.Room{Sid: "RM_" + uuid.Must(uuid.NewV4()).String(), Name: name, Metadata: metadata}
	f.participants[name] = participants
}

func (f *fakeLiveKit) onUpdateRoomMetadata(room string, hook func()) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.beforeUpdateRoomMetadata == nil {
		f.beforeUpdateRoomMetadata = map[string]func(){}
	}
	f.beforeUpdateRoomMetadata[room] = hook
}

func (f *fakeLiveKit) failUpdates(room string, count int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.failingUpdates[room] = count
}

// finishRoomOnList は次にルーム一覧を取得したときにルームが終了しているようにし、応答を返す直前にthenを呼ぶ
func (f *fakeLiveKit) finishRoomOnList(room string, then func()) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.roomsFinishedOnList[room] = then
}

func (f *fakeLiveKit) canPublish(room, identity string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, p := range f.participants[room] {
		if p.Identity == identity {
			return p.Permission.GetCanPublish()
		}
	}
	return false
}

func (f *fakeLiveKit) room(name string) *livekit.Room {
	f.mu.Lock()
	defer f.mu.Unlock()
	if r, ok := f.rooms[name]; ok {
		return proto.Clone(r).(*livekit.Room)
	}
	return nil
}

func (f *fakeLiveKit) updatesFor(room string) []*livekit.UpdateParticipantRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	var res []*livekit.UpdateParticipantRequest
	for _, u := range f.updates {
		if u.Room == room {
			res = append(res, u)
		}
	}
	return res
}

func (f *fakeLiveKit) CreateRoom(_ context.Context, req *livekit.CreateRoomRequest) (*livekit.Room, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if r, ok := f.rooms[req.Name]; ok {
		if req.Metadata != "" {
			r.Metadata = req.Metadata
		}
		return proto.Clone(r).(*livekit.Room), nil
	}
	r := openedRoom(uuid.FromStringOrNil(req.Name), req.Metadata)
	f.rooms[req.Name] = r
	return proto.Clone(r).(*livekit.Room), nil
}

func (f *fakeLiveKit) DeleteRoom(_ context.Context, req *livekit.DeleteRoomRequest) (*livekit.DeleteRoomResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.rooms[req.Room]; !ok {
		return nil, twirp.NotFoundError("room not found")
	}
	delete(f.rooms, req.Room)
	delete(f.participants, req.Room)
	return &livekit.DeleteRoomResponse{}, nil
}

func (f *fakeLiveKit) ListRooms(_ context.Context, req *livekit.ListRoomsRequest) (*livekit.ListRoomsResponse, error) {
	f.mu.Lock()
	for _, name := range req.Names {
		if then, ok := f.roomsFinishedOnList[name]; ok {
			delete(f.roomsFinishedOnList, name)
			delete(f.rooms, name)
			delete(f.participants, name)
			defer then()
		}
	}
	defer f.mu.Unlock()
	res := &livekit.ListRoomsResponse{}
	for name, r := range f.rooms {
		if len(req.Names) == 0 || containsString(req.Names, name) {
			res.Rooms = append(res.Rooms, proto.Clone(r).(*livekit.Room))
		}
	}
	return res, nil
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

func (f *fakeLiveKit) UpdateRoomMetadata(_ context.Context, req *livekit.UpdateRoomMetadataRequest) (*livekit.Room, error) {
	f.mu.Lock()
	hook := f.beforeUpdateRoomMetadata[req.Room]
	f.mu.Unlock()
	if hook != nil {
		hook()
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	r, ok := f.rooms[req.Room]
	if !ok {
		return nil, twirp.NotFoundError("room not found")
	}
	r.Metadata = req.Metadata
	return proto.Clone(r).(*livekit.Room), nil
}

func (f *fakeLiveKit) UpdateParticipant(_ context.Context, req *livekit.UpdateParticipantRequest) (*livekit.ParticipantInfo, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.updates = append(f.updates, proto.Clone(req).(*livekit.UpdateParticipantRequest))
	if f.failingUpdates[req.Room] > 0 {
		f.failingUpdates[req.Room]--
		return nil, twirp.InternalError("failed to update the participant")
	}
	for _, p := range f.participants[req.Room] {
		if p.Identity == req.Identity {
			p.Permission = req.Permission
			return proto.Clone(p).(*livekit.ParticipantInfo), nil
		}
	}
	return nil, twirp.NotFoundError("participant not found")
}

func containsString(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}
