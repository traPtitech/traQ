package qall

import (
	"context"
	"encoding/json/v2"
	"errors"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/gofrs/uuid"
	"github.com/leandro-lugaresi/hub"
	"github.com/livekit/protocol/livekit"
	lksdk "github.com/livekit/server-sdk-go/v2"
	"github.com/traPtitech/traQ/event"
	"github.com/traPtitech/traQ/service/channel"
	"github.com/twitchtv/twirp"
)

var jst = time.FixedZone("Asia/Tokyo", 9*60*60)

const removalRetention = 10 * time.Minute

// Repository はRoomStateManagerインターフェースの実装
type Repository struct {
	LiveKitHost    string
	APIKey         string
	APISecret      string
	RoomState      []RoomWithParticipants
	Hub            *hub.Hub
	ChannelManager channel.Manager

	mu      sync.RWMutex
	version uint64

	removedRooms        map[uuid.UUID]time.Time
	removedParticipants map[string]time.Time

	publishMu        sync.Mutex
	publishedVersion uint64

	onInitialized func()
}

// GetState 現在のルーム状態を取得
func (r *Repository) GetState() []RoomWithParticipants {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return cloneRoomStates(r.RoomState)
}

// InitializeRoomState LiveKit APIから現在のルーム状態を取得 (初期化時に利用)
func (r *Repository) InitializeRoomState(ctx context.Context) error {
	startedAt := time.Now()
	rooms, err := r.GetRoomsWithParticipantsByLiveKitServer(ctx)
	if err != nil {
		return err
	}

	r.update(func() bool {
		changed := false
		for _, room := range rooms {
			if r.mergeLoadedRoom(room, startedAt) {
				changed = true
			}
		}
		return changed
	})

	r.mu.RLock()
	onInitialized := r.onInitialized
	r.mu.RUnlock()
	if onInitialized != nil {
		onInitialized()
	}
	return nil
}

// OnRoomStateInitialized InitializeRoomStateが成功したときに呼ぶ関数を登録
func (r *Repository) OnRoomStateInitialized(fn func()) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.onInitialized = fn
}

// AddLoadedRoomState startedAt以降にLiveKitから読み込んだルームを、その間に届いたイベントを上書きせずに追加
func (r *Repository) AddLoadedRoomState(room RoomWithParticipants, startedAt time.Time) {
	if room.Participants == nil {
		room.Participants = []Participant{}
	}
	r.update(func() bool {
		return r.mergeLoadedRoom(room, startedAt)
	})
}

// mergeLoadedRoom はstartedAt以降に取得したルームを、その間に届いたイベントを上書きせずに取り込む
func (r *Repository) mergeLoadedRoom(room RoomWithParticipants, startedAt time.Time) bool {
	if removedAt, ok := r.removedRooms[room.RoomID]; ok && removedAt.After(startedAt) {
		return false
	}
	i := r.indexOfRoomID(room.RoomID)
	if i < 0 {
		participants := make([]Participant, 0, len(room.Participants))
		for _, p := range room.Participants {
			if !r.removedSince(p.Identity, startedAt) {
				participants = append(participants, p)
			}
		}
		room.Participants = participants
		r.RoomState = append(r.RoomState, room)
		return true
	}

	changed := r.RoomState[i].Partial
	if changed {
		r.RoomState[i].Partial = false
		r.RoomState[i].IsWebinar = room.IsWebinar
		r.RoomState[i].Metadata = room.Metadata
		r.RoomState[i].Publishers = room.Publishers
	}
	for _, p := range room.Participants {
		if r.removedSince(p.Identity, startedAt) {
			continue
		}
		if slices.ContainsFunc(r.RoomState[i].Participants, func(q Participant) bool { return q.Identity == p.Identity }) {
			continue
		}
		r.RoomState[i].Participants = append(r.RoomState[i].Participants, p)
		changed = true
	}
	return changed
}

func (r *Repository) removedSince(identity string, since time.Time) bool {
	removedAt, ok := r.removedParticipants[identity]
	return ok && removedAt.After(since)
}

func (r *Repository) recordRemoval(roomID *uuid.UUID, identity string) {
	now := time.Now()
	if r.removedRooms == nil {
		r.removedRooms = map[uuid.UUID]time.Time{}
	}
	if r.removedParticipants == nil {
		r.removedParticipants = map[string]time.Time{}
	}
	if roomID != nil {
		r.removedRooms[*roomID] = now
	}
	if identity != "" {
		r.removedParticipants[identity] = now
	}
	maps.DeleteFunc(r.removedRooms, func(_ uuid.UUID, at time.Time) bool { return now.Sub(at) > removalRetention })
	maps.DeleteFunc(r.removedParticipants, func(_ string, at time.Time) bool { return now.Sub(at) > removalRetention })
}

// AddParticipantToRoomState ルーム状態に参加者を追加
func (r *Repository) AddParticipantToRoomState(room *livekit.Room, participant *livekit.ParticipantInfo) {
	if room == nil || participant == nil {
		return
	}
	p := ParticipantFromLiveKit(participant)

	// チャンネルの更新を待つことがあるので、ロックの外で確かめる
	roomID, ok := r.channelOfRoom(room.Name)
	if !ok {
		return
	}

	r.update(func() bool {
		i := r.indexOfRoom(room.Name)
		if i < 0 {
			state := RoomStateFromLiveKit(roomID, room)
			state.Partial = true
			r.RoomState = append(r.RoomState, state)
			i = len(r.RoomState) - 1
		}

		r.RoomState[i].SID = room.Sid
		r.RoomState[i].LastJoinedAt = time.Now()

		participants := r.RoomState[i].Participants
		j := slices.IndexFunc(participants, func(q Participant) bool { return q.Identity == p.Identity })
		if j < 0 {
			r.RoomState[i].Participants = append(participants, p)
			return true
		}
		// 同じ接続のイベントの再送で、その後に変わった発言権限などを参加したときの値に戻さない
		if participants[j].SID == p.SID {
			return false
		}
		participants[j] = p
		return true
	})
}

// UpdateParticipantCanPublish 参加者の発言権限を更新
func (r *Repository) UpdateParticipantCanPublish(roomID string, participantID string, canPublish bool) {
	r.update(func() bool {
		i := r.indexOfRoom(roomID)
		if i < 0 {
			return false
		}
		for j, participant := range r.RoomState[i].Participants {
			if participant.Identity == participantID {
				r.RoomState[i].Participants[j].CanPublish = canPublish
				return true
			}
		}
		return false
	})
}

// UpdateParticipant 参加者情報を更新
func (r *Repository) UpdateParticipant(roomID string, participant *livekit.ParticipantInfo) {
	if participant == nil {
		return
	}
	r.update(func() bool {
		i := r.indexOfRoom(roomID)
		if i < 0 {
			return false
		}
		for j, p := range r.RoomState[i].Participants {
			if p.Identity == participant.Identity {
				r.RoomState[i].Participants[j] = ParticipantFromLiveKit(participant)
				return true
			}
		}
		return false
	})
}

// RemoveParticipant ルームから参加者を削除
func (r *Repository) RemoveParticipant(roomID string, participantID string) {
	r.update(func() bool {
		r.recordRemoval(nil, participantID)
		i := r.indexOfRoom(roomID)
		if i < 0 {
			return false
		}
		for j, participant := range r.RoomState[i].Participants {
			if participant.Identity == participantID {
				r.RoomState[i].Participants = slices.Delete(r.RoomState[i].Participants, j, j+1)
				if _, isUser := UserIDFromIdentity(participantID); isUser && !r.RoomState[i].hasUsers() {
					r.RoomState[i].ReservedUntil = time.Time{}
				}
				return true
			}
		}
		return false
	})
}

// GetRoomsWithParticipantsByLiveKitServerAndSave LiveKitサーバーからルーム状態を取得して保存
func (r *Repository) GetRoomsWithParticipantsByLiveKitServerAndSave(ctx context.Context) error {
	roomWithParticipants, err := r.GetRoomsWithParticipantsByLiveKitServer(ctx)
	if err != nil {
		return err
	}

	r.update(func() bool {
		r.RoomState = roomWithParticipants
		return true
	})
	return nil
}

// AddRoomState ルーム状態を追加
func (r *Repository) AddRoomState(room RoomWithParticipants) {
	r.update(func() bool {
		if r.indexOfRoom(room.RoomID.String()) >= 0 {
			return false
		}
		if room.Participants == nil {
			room.Participants = []Participant{}
		}
		r.RoomState = append(r.RoomState, room)
		return true
	})
}

// UpdateRoomMetadata ルームのメタデータを更新
func (r *Repository) UpdateRoomMetadata(roomID string, metadata Metadata) {
	r.update(func() bool {
		i := r.indexOfRoom(roomID)
		if i < 0 {
			return false
		}
		status := metadata.Status
		r.RoomState[i].Metadata = &status
		r.RoomState[i].Publishers = slices.Clone(metadata.Publishers)
		return true
	})
}

// RemoveRoomState ルーム状態を削除
func (r *Repository) RemoveRoomState(roomID string) {
	r.update(func() bool {
		return r.removeRoom(roomID)
	})
}

// FinishRoomState 終了したルームの状態を削除。同じIDで作り直したルームは残す
func (r *Repository) FinishRoomState(room *livekit.Room) {
	r.update(func() bool {
		if i := r.indexOfRoom(room.GetName()); i >= 0 && r.RoomState[i].SID != room.GetSid() {
			return false
		}
		return r.removeRoom(room.GetName())
	})
}

func (r *Repository) removeRoom(roomID string) bool {
	if id, ok := parseRoomName(roomID); ok {
		r.recordRemoval(&id, "")
	}
	i := r.indexOfRoom(roomID)
	if i < 0 {
		return false
	}
	r.RoomState = slices.Delete(r.RoomState, i, i+1)
	return true
}

// RemoveMissingRoomState startedAt以降の問い合わせでLiveKitになかったルームを削除。その間に参加者が入っていれば、削除せずにfalseを返す
func (r *Repository) RemoveMissingRoomState(roomID string, startedAt time.Time) bool {
	joined := false
	r.update(func() bool {
		i := r.indexOfRoom(roomID)
		if i >= 0 && r.RoomState[i].LastJoinedAt.After(startedAt) {
			joined = true
			return false
		}
		return r.removeRoom(roomID)
	})
	return !joined
}

// NewLiveKitRoomServiceClient LiveKitルームサービスクライアントを作成
func (r *Repository) NewLiveKitRoomServiceClient() *lksdk.RoomServiceClient {
	return lksdk.NewRoomServiceClient(r.LiveKitHost, r.APIKey, r.APISecret)
}

// GetRoomsByLiveKitServer LiveKitサーバーからルーム一覧を取得
func (r *Repository) GetRoomsByLiveKitServer(ctx context.Context) (*livekit.ListRoomsResponse, error) {
	rsClient := r.NewLiveKitRoomServiceClient()
	return rsClient.ListRooms(ctx, &livekit.ListRoomsRequest{})
}

// GetParticipantsByLiveKitServer LiveKitサーバーから、ルームに参加している人の一覧を取得
func (r *Repository) GetParticipantsByLiveKitServer(ctx context.Context, roomID string) ([]*livekit.ParticipantInfo, error) {
	rsClient := r.NewLiveKitRoomServiceClient()
	res, err := rsClient.ListParticipants(ctx, &livekit.ListParticipantsRequest{
		Room: roomID,
	})
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(res.Participants, func(p *livekit.ParticipantInfo) bool { return !HasJoined(p) }), nil
}

// HasJoined は参加者がルームにつながっているかどうかを返す。
// participant_joinedもACTIVEになったときに届き、その前に接続に失敗した人のparticipant_leftは届かない
func HasJoined(p *livekit.ParticipantInfo) bool {
	return p.GetState() == livekit.ParticipantInfo_ACTIVE
}

// GetRoomsWithParticipantsByLiveKitServer LiveKitサーバーからルーム状態と参加者一覧を取得
func (r *Repository) GetRoomsWithParticipantsByLiveKitServer(ctx context.Context) ([]RoomWithParticipants, error) {
	roomResp, err := r.GetRoomsByLiveKitServer(ctx)
	if err != nil {
		return nil, err
	}

	roomWithParticipants := make([]RoomWithParticipants, 0, len(roomResp.Rooms))
	for _, rm := range roomResp.Rooms {
		roomID, ok := r.channelOfRoom(rm.Name)
		if !ok {
			continue
		}

		joined, err := r.GetParticipantsByLiveKitServer(ctx, rm.Name)
		if err != nil {
			var twErr twirp.Error
			if errors.As(err, &twErr) && twErr.Code() == twirp.NotFound {
				continue
			}
			return nil, err
		}

		participants := make([]Participant, 0, len(joined))
		for _, p := range joined {
			participants = append(participants, ParticipantFromLiveKit(p))
		}

		room := RoomStateFromLiveKit(roomID, rm)
		room.Participants = participants
		roomWithParticipants = append(roomWithParticipants, room)
	}

	return roomWithParticipants, nil
}

// GetRoomState ルーム状態を取得
func (r *Repository) GetRoomState(roomID string) *RoomWithParticipants {
	r.mu.RLock()
	defer r.mu.RUnlock()

	i := r.indexOfRoom(roomID)
	if i < 0 {
		return nil
	}
	room := cloneRoomState(r.RoomState[i])
	return &room
}

// parseRoomName はtraQが作ったルームの名前をルームIDに変換する。
// LiveKitは名前の表記が違えば別のルームとして扱うので、同じUUIDでも表記が違うルームは対象にしない
func parseRoomName(name string) (uuid.UUID, bool) {
	id, err := uuid.FromString(name)
	return id, err == nil && id.String() == name
}

// channelOfRoom はルームの名前が、このtraQのパブリックチャンネルのものであればそのIDを返す。
// LiveKitには、ほかの環境のtraQが作ったルームもあることがある
func (r *Repository) channelOfRoom(name string) (uuid.UUID, bool) {
	id, ok := parseRoomName(name)
	return id, ok && r.ChannelManager.IsPublicChannel(context.Background(), id)
}

func (r *Repository) indexOfRoom(roomID string) int {
	id, ok := parseRoomName(roomID)
	if !ok {
		return -1
	}
	return r.indexOfRoomID(id)
}

func (r *Repository) indexOfRoomID(roomID uuid.UUID) int {
	return slices.IndexFunc(r.RoomState, func(room RoomWithParticipants) bool {
		return room.RoomID == roomID
	})
}

func (r *Repository) update(fn func() bool) {
	r.mu.Lock()
	if !fn() {
		r.mu.Unlock()
		return
	}
	r.version++
	version := r.version
	snapshot := cloneRoomStates(r.RoomState)
	r.mu.Unlock()

	r.publishMu.Lock()
	defer r.publishMu.Unlock()
	if version <= r.publishedVersion {
		return
	}
	r.publishedVersion = version
	if r.Hub != nil {
		r.Hub.Publish(hub.Message{
			Name: event.QallRoomStateChanged,
			Fields: hub.Fields{
				"roomStates": snapshot,
			},
		})
	}
}

// ParticipantFromLiveKit LiveKitの参加者情報をParticipantに変換
func ParticipantFromLiveKit(p *livekit.ParticipantInfo) Participant {
	attributes := maps.Clone(p.Attributes)
	if attributes == nil {
		attributes = map[string]string{}
	}
	return Participant{
		Identity:   p.Identity,
		JoinedAt:   time.Unix(p.JoinedAt, 0).In(jst),
		Name:       p.Name,
		Attributes: &attributes,
		CanPublish: p.GetPermission().GetCanPublish(),
		SID:        p.Sid,
	}
}

func RoomStateFromLiveKit(roomID uuid.UUID, room *livekit.Room) RoomWithParticipants {
	metadata := ParseMetadata(room.Metadata)
	return RoomWithParticipants{
		IsWebinar:     metadata.IsWebinar,
		Metadata:      &metadata.Status,
		RoomID:        roomID,
		Participants:  []Participant{},
		Publishers:    metadata.Publishers,
		ReservedUntil: time.Unix(room.CreationTime, 0).Add(joinGracePeriod),
		SID:           room.Sid,
	}
}

func ParseMetadata(raw string) Metadata {
	if raw == "" {
		return Metadata{}
	}
	var metadata Metadata
	if err := json.Unmarshal([]byte(raw), &metadata); err != nil {
		return Metadata{Status: raw}
	}
	return metadata
}

func cloneRoomStates(rooms []RoomWithParticipants) []RoomWithParticipants {
	res := make([]RoomWithParticipants, len(rooms))
	for i, room := range rooms {
		res[i] = cloneRoomState(room)
	}
	return res
}

func cloneRoomState(room RoomWithParticipants) RoomWithParticipants {
	if room.Metadata != nil {
		metadata := *room.Metadata
		room.Metadata = &metadata
	}
	participants := make([]Participant, len(room.Participants))
	for i, p := range room.Participants {
		if p.Attributes != nil {
			attributes := maps.Clone(*p.Attributes)
			p.Attributes = &attributes
		}
		participants[i] = p
	}
	room.Participants = participants
	room.Publishers = slices.Clone(room.Publishers)
	return room
}

// NewRoomStateManager は新しいRoomStateManagerを作成する
func NewRoomStateManager(liveKitHost, apiKey, apiSecret string, hub *hub.Hub, cm channel.Manager) RoomStateManager {
	return &Repository{
		LiveKitHost:    liveKitHost,
		APIKey:         apiKey,
		APISecret:      apiSecret,
		RoomState:      make([]RoomWithParticipants, 0),
		Hub:            hub,
		ChannelManager: cm,
	}
}
