package qall

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/gofrs/uuid"
	"github.com/livekit/protocol/livekit"
)

// Metadataに収容されるJSONの構造体
type Metadata struct {
	// ルームのメタデータ
	Status string `json:"status"`

	// webinarかどうか
	IsWebinar bool `json:"isWebinar"`

	Publishers []uuid.UUID `json:"publishers,omitempty"`
}

func (m Metadata) IsPublisher(userID uuid.UUID) bool {
	return slices.Contains(m.Publishers, userID)
}

// Participant ルーム内の参加者一覧
type Participant struct {
	// Attributes ユーザーに関連付けられたカスタム属性
	Attributes *map[string]string `json:"attributes,omitempty"`

	// CanPublish 発言権限
	CanPublish bool `json:"canPublish"`

	// Identity ユーザーID_RandomUUID
	Identity string `json:"identity"`

	// JoinedAt 参加した時刻
	JoinedAt time.Time `json:"joinedAt"`

	// Name 表示名
	Name string `json:"name"`

	// SID LiveKitへの接続ごとに変わるID
	SID string `json:"-"`
}

// UserIDFromIdentity はtraQが発行したidentity(ユーザーID_RandomUUID)からユーザーIDを取り出す
func UserIDFromIdentity(identity string) (uuid.UUID, bool) {
	prefix, _, ok := strings.Cut(identity, "_")
	if !ok {
		return uuid.Nil, false
	}
	id, err := uuid.FromString(prefix)
	if err != nil {
		return uuid.Nil, false
	}
	return id, true
}

// IsUser はこの参加者が指定したユーザーのセッションかどうかを返す
func (p Participant) IsUser(userID uuid.UUID) bool {
	id, ok := UserIDFromIdentity(p.Identity)
	return ok && id == userID
}

func (r RoomWithParticipants) RoomMetadata() Metadata {
	status := ""
	if r.Metadata != nil {
		status = *r.Metadata
	}
	return Metadata{
		Status:     status,
		IsWebinar:  r.IsWebinar,
		Publishers: slices.Clone(r.Publishers),
	}
}

func (r RoomWithParticipants) CanPublish(userID uuid.UUID) bool {
	if !r.IsWebinar {
		return true
	}
	if len(r.Publishers) > 0 {
		return slices.Contains(r.Publishers, userID)
	}
	return slices.ContainsFunc(r.Participants, func(p Participant) bool {
		return p.IsUser(userID) && p.CanPublish
	})
}

// joinGracePeriod はルームを開いてから、最初の参加者の接続を待つ時間
const joinGracePeriod = 30 * time.Second

// IsVacant は参加者も、接続を待っている人もいないかどうかを返す。前の通話が終わっても、LiveKitはしばらくルームを残す
func (r RoomWithParticipants) IsVacant(now time.Time) bool {
	return !r.hasUsers() && !r.Connecting && !now.Before(r.ReservedUntil)
}

func (r RoomWithParticipants) hasUsers() bool {
	return slices.ContainsFunc(r.Participants, func(p Participant) bool {
		_, ok := UserIDFromIdentity(p.Identity)
		return ok
	})
}

// RoomWithParticipants defines model for RoomWithParticipants.
type RoomWithParticipants struct {
	// IsWebinar ウェビナールームかどうか
	IsWebinar bool `json:"isWebinar"`

	// Metadata ルームに関連付けられたカスタム属性
	Metadata     *string       `json:"metadata,omitempty"`
	Participants []Participant `json:"participants"`

	Publishers []uuid.UUID `json:"-"`

	// Partial Webhookだけで作られ、参加者がそろっていない可能性があるかどうか
	Partial bool `json:"-"`

	// LastJoinedAt 参加のWebhookを最後に受け取った時刻
	LastJoinedAt time.Time `json:"-"`

	// ReservedUntil ルームを開いた人の接続を待つ期限
	ReservedUntil time.Time `json:"-"`

	// Connecting 接続の途中のユーザーがいるかどうか。LiveKitに問い合わせた直後にだけ分かるので、保存しない
	Connecting bool `json:"-"`

	// RoomID ルームのID
	RoomID uuid.UUID `json:"roomId"`

	// SID LiveKitがルームを作るたびに振るID
	SID string `json:"-"`
}

// RoomStateManager はQallルーム状態を管理するインターフェース
type RoomStateManager interface {
	// InitializeRoomState LiveKit APIから現在のルーム状態を取得 (初期化時に利用)
	InitializeRoomState(ctx context.Context) error

	// OnRoomStateInitialized InitializeRoomStateが成功したときに呼ぶ関数を登録
	OnRoomStateInitialized(fn func())

	// AddParticipantToRoomState ルーム状態に参加者を追加
	AddParticipantToRoomState(room *livekit.Room, participant *livekit.ParticipantInfo)

	// UpdateParticipantCanPublish 参加者の発言権限を更新
	UpdateParticipantCanPublish(roomID string, participantID string, canPublish bool)

	// UpdateParticipant 参加者情報を更新
	UpdateParticipant(roomID string, participant *livekit.ParticipantInfo)

	// RemoveParticipant ルームから参加者を削除
	RemoveParticipant(roomID string, participant *livekit.ParticipantInfo)

	// GetRoomsWithParticipantsByLiveKitServerAndSave LiveKitサーバーからルーム状態を取得して保存
	GetRoomsWithParticipantsByLiveKitServerAndSave(ctx context.Context) error

	// AddRoomState ルーム状態を追加
	AddRoomState(room RoomWithParticipants)

	// AddLoadedRoomState startedAt以降にLiveKitから読み込んだルームを、その間に届いたイベントを上書きせずに追加
	AddLoadedRoomState(room RoomWithParticipants, startedAt time.Time)

	// UpdateRoomMetadata ルームのメタデータを更新
	UpdateRoomMetadata(roomID string, metadata Metadata)

	// RemoveRoomState ルーム状態を削除
	RemoveRoomState(roomID string)

	// FinishRoomState 終了したルームの状態を削除。同じIDで作り直したルームは残す
	FinishRoomState(room *livekit.Room)

	// RemoveMissingRoomState startedAt以降の問い合わせでLiveKitになかったルームを削除。その間に参加者が入っていれば、削除せずにfalseを返す
	RemoveMissingRoomState(roomID string, startedAt time.Time) bool

	// GetRoomsByLiveKitServer LiveKitサーバーからルーム一覧を取得
	GetRoomsByLiveKitServer(ctx context.Context) (*livekit.ListRoomsResponse, error)

	// GetParticipantsByLiveKitServer LiveKitサーバーから、ルームに参加している人の一覧を取得
	GetParticipantsByLiveKitServer(ctx context.Context, roomID string) ([]*livekit.ParticipantInfo, error)

	// GetRoomsWithParticipantsByLiveKitServer LiveKitサーバーからルーム状態と参加者一覧を取得
	GetRoomsWithParticipantsByLiveKitServer(ctx context.Context) ([]RoomWithParticipants, error)

	// GetState 現在のルーム状態を取得
	GetState() []RoomWithParticipants

	// GetRoomState 指定したルームの状態を取得
	GetRoomState(roomID string) *RoomWithParticipants
}
