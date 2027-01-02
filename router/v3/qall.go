package v3

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/gofrs/uuid"
	"github.com/labstack/echo/v5"
	"github.com/livekit/protocol/auth"
	"github.com/livekit/protocol/livekit"
	"github.com/livekit/protocol/webhook"
	lksdk "github.com/livekit/server-sdk-go/v2"
	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/repository"
	"github.com/traPtitech/traQ/router/extension/herror"
	"github.com/traPtitech/traQ/service/qall"
	"github.com/twitchtv/twirp"
	"go.uber.org/zap"
)

// GetQallEndpoints GET /qall/endpoints
func (h *Handlers) GetQallEndpoints(c *echo.Context) error {
	return c.JSON(http.StatusOK, map[string]string{
		"endpoint": h.LiveKitHost,
	})
}

type soundboardItemResponse struct {
	SoundID   uuid.UUID  `json:"soundId"`
	SoundName string     `json:"soundName"`
	StampID   *uuid.UUID `json:"stampId"`
	CreatorID uuid.UUID  `json:"creatorId"`

	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
}

func formatSoundboardItem(item *model.SoundboardItem) soundboardItemResponse {
	var stampID *uuid.UUID
	if item.StampID != nil && *item.StampID != uuid.Nil {
		id := *item.StampID
		stampID = &id
	}
	return soundboardItemResponse{
		SoundID:   item.ID,
		SoundName: item.Name,
		StampID:   stampID,
		CreatorID: item.CreatorID,
		ID:        item.ID,
		Name:      item.Name,
	}
}

// GetSoundboardItems GET /qall/soundboard
func (h *Handlers) GetSoundboardItems(c *echo.Context) error {
	items, err := h.Repo.GetAllSoundboardItems(c.Request().Context())
	if err != nil {
		return herror.InternalServerError(err)
	}
	res := make([]soundboardItemResponse, len(items))
	for i, item := range items {
		res[i] = formatSoundboardItem(item)
	}
	return c.JSON(http.StatusOK, res)
}

const soundboardItemNameMaxLength = 32

func firstFormFile(c *echo.Context, names ...string) (multipart.File, *multipart.FileHeader, error) {
	var lastErr error
	for _, name := range names {
		src, header, err := c.Request().FormFile(name)
		if err == nil {
			return src, header, nil
		}
		lastErr = err
	}
	return nil, nil, lastErr
}

func firstFormValue(c *echo.Context, names ...string) string {
	for _, name := range names {
		if v := strings.TrimSpace(c.FormValue(name)); v != "" {
			return v
		}
	}
	return ""
}

var soundboardExtensionTypes = map[string]string{
	".mp3":  "audio/mpeg",
	".wav":  "audio/wav",
	".wave": "audio/wav",
	".ogg":  "audio/ogg",
	".oga":  "audio/ogg",
}

func normalizeSoundboardType(mimeType string) string {
	switch mimeType {
	case "audio/wave":
		return "audio/wav"
	case "application/ogg":
		return "audio/ogg"
	default:
		return mimeType
	}
}

func soundboardContentType(src multipart.File, header *multipart.FileHeader) (string, error) {
	if mimeType, _, err := mime.ParseMediaType(header.Header.Get(echo.HeaderContentType)); err == nil &&
		mimeType != "" && mimeType != echo.MIMEOctetStream {
		return normalizeSoundboardType(mimeType), nil
	}
	if mimeType, ok := soundboardExtensionTypes[strings.ToLower(filepath.Ext(header.Filename))]; ok {
		return mimeType, nil
	}

	head := make([]byte, 512)
	n, err := io.ReadFull(src, head)
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) && !errors.Is(err, io.EOF) {
		return "", err
	}
	if _, err := src.Seek(0, io.SeekStart); err != nil {
		return "", err
	}
	return normalizeSoundboardType(http.DetectContentType(head[:n])), nil
}

// CreateSoundboardItem POST /qall/soundboard
func (h *Handlers) CreateSoundboardItem(c *echo.Context) error {
	src, uploadedFile, err := firstFormFile(c, "audio", "file")
	if err != nil {
		return herror.BadRequest("audio file is required")
	}
	defer src.Close()
	if uploadedFile.Size == 0 {
		return herror.BadRequest("non-empty file is required")
	}

	soundName := firstFormValue(c, "soundName", "name")
	if soundName == "" {
		return herror.BadRequest("soundName is required")
	}
	if utf8.RuneCountInString(soundName) > soundboardItemNameMaxLength {
		return herror.BadRequest(fmt.Sprintf("soundName must be at most %d characters", soundboardItemNameMaxLength))
	}

	var stampID *uuid.UUID
	if raw := firstFormValue(c, "stampId"); raw != "" {
		id, err := uuid.FromString(raw)
		if err != nil {
			return herror.BadRequest("invalid stampId")
		}
		if id != uuid.Nil {
			stampID = &id
		}
	}

	mimeType, err := soundboardContentType(src, uploadedFile)
	if err != nil {
		return herror.InternalServerError(err)
	}

	soundID := uuid.Must(uuid.NewV7())
	creatorID := getRequestUserID(c)
	if err := h.Soundboard.SaveSoundboardItem(c.Request().Context(), soundID, soundName, mimeType, model.FileTypeSoundboardItem, src, stampID, creatorID); err != nil {
		if errors.Is(err, qall.ErrInvalidSoundboardAudio) {
			return herror.BadRequest(err.Error())
		}
		return herror.InternalServerError(err)
	}

	return c.JSON(http.StatusOK, map[string]uuid.UUID{"soundId": soundID})
}

func (h *Handlers) isRoomParticipant(ctx context.Context, roomID uuid.UUID, userID uuid.UUID) (bool, error) {
	// 名前は参加者が自分で変えられるので、Identityで判定する
	identityPrefix := userID.String() + "_"
	if roomState := h.QallRepo.GetRoomState(roomID.String()); roomState != nil {
		for _, participant := range roomState.Participants {
			if strings.HasPrefix(participant.Identity, identityPrefix) {
				return true, nil
			}
		}
	}

	if h.LiveKitHost == "" {
		return false, nil
	}
	participants, err := h.QallRepo.GetParticipantsByLiveKitServer(ctx, roomID.String())
	if err != nil {
		var twErr twirp.Error
		if errors.As(err, &twErr) && twErr.Code() == twirp.NotFound {
			return false, nil
		}
		return false, err
	}
	for _, participant := range participants {
		if strings.HasPrefix(participant.Identity, identityPrefix) {
			return true, nil
		}
	}
	return false, nil
}

// PlaySoundboardItem POST /qall/soundboard/play
func (h *Handlers) PlaySoundboardItem(c *echo.Context) error {
	var req struct {
		SoundID  string `json:"soundId"`
		RoomName string `json:"roomName"`
		RoomID   string `json:"roomId"`
	}
	if err := c.Bind(&req); err != nil {
		return herror.BadRequest(err)
	}

	soundID, err := uuid.FromString(req.SoundID)
	if err != nil {
		return herror.BadRequest("invalid sound ID")
	}

	rawRoomID := req.RoomName
	if rawRoomID == "" {
		rawRoomID = req.RoomID
	}
	roomID, err := uuid.FromString(rawRoomID)
	if err != nil {
		return herror.BadRequest("invalid room ID")
	}

	ctx, cancel := context.WithTimeout(c.Request().Context(), 10*time.Second)
	defer cancel()

	if !h.ChannelManager.IsPublicChannel(ctx, roomID) {
		return herror.NotFound("channel not found")
	}

	userID := getRequestUserID(c)
	isParticipant, err := h.isRoomParticipant(ctx, roomID, userID)
	if err != nil {
		return herror.InternalServerError(err)
	}
	if !isParticipant {
		return herror.Forbidden("you are not a participant of the room")
	}
	unlock, err := qallRoomLocks.lock(ctx, roomID.String())
	if err != nil {
		return herror.InternalServerError(err)
	}
	roomState, err := h.loadRoomState(ctx, roomID)
	canPublish := roomState != nil && roomState.CanPublish(userID)
	unlock()
	if err != nil {
		return herror.InternalServerError(err)
	}
	if roomState == nil {
		return herror.NotFound("room not found")
	}
	if !canPublish {
		return herror.Forbidden("you are not allowed to speak in this webinar")
	}

	audioURL, err := h.Soundboard.GetURL(ctx, soundID)
	if err != nil {
		if errors.Is(err, qall.ErrSoundNotFound) {
			return herror.NotFound("sound not found")
		}
		return herror.InternalServerError(err)
	}

	ingressClient := lksdk.NewIngressClient(h.LiveKitHost, h.LiveKitAPIKey, h.LiveKitAPISecret)

	ingReq := &livekit.CreateIngressRequest{
		InputType:           livekit.IngressInput_URL_INPUT,
		Name:                "soundboard-ingress",
		RoomName:            roomID.String(),
		ParticipantIdentity: "soundboard-" + uuid.Must(uuid.NewV7()).String(),
		ParticipantName:     "Soundboard " + soundID.String(),
		Url:                 audioURL,
	}

	info, err := ingressClient.CreateIngress(ctx, ingReq)
	if err != nil {
		return c.JSON(http.StatusInternalServerError, map[string]string{
			"error": fmt.Sprintf("failed to create ingress: %v", err),
		})
	}

	resp := struct {
		IngressID string  `json:"ingressId"`
		URL       *string `json:"url"`
		StreamKey *string `json:"streamKey"`
	}{
		IngressID: info.IngressId,
		URL:       &info.Url,
		StreamKey: &info.StreamKey,
	}
	return c.JSON(http.StatusOK, resp)
}

// GetRoomState GET /qall/rooms
func (h *Handlers) GetRoomState(c *echo.Context) error {
	// Get room state from QallRepository
	roomState := h.QallRepo.GetState()

	return c.JSON(http.StatusOK, roomState)
}

// GetRoomMetadata GET /qall/rooms/:roomID/metadata
func (h *Handlers) GetRoomMetadata(c *echo.Context, roomID uuid.UUID) error {
	roomState := h.QallRepo.GetRoomState(roomID.String())
	if roomState == nil {
		return herror.NotFound("room not found")
	}
	return c.JSON(http.StatusOK, roomState.Metadata)
}

type keyedMutex struct {
	mu    sync.Mutex
	locks map[string]*keyedMutexEntry
}

type keyedMutexEntry struct {
	sem  chan struct{}
	refs int
}

func (k *keyedMutex) lock(ctx context.Context, key string) (func(), error) {
	k.mu.Lock()
	if k.locks == nil {
		k.locks = map[string]*keyedMutexEntry{}
	}
	e, ok := k.locks[key]
	if !ok {
		e = &keyedMutexEntry{sem: make(chan struct{}, 1)}
		k.locks[key] = e
	}
	e.refs++
	k.mu.Unlock()

	release := func() {
		k.mu.Lock()
		e.refs--
		if e.refs == 0 {
			delete(k.locks, key)
		}
		k.mu.Unlock()
	}
	select {
	case e.sem <- struct{}{}:
		return func() {
			<-e.sem
			release()
		}, nil
	case <-ctx.Done():
		release()
		return nil, ctx.Err()
	}
}

var qallRoomLocks keyedMutex

// loadRoomState はルームの状態を返す。参加者がそろっていない可能性があるか、誰もいないときは、LiveKitに確かめる
func (h *Handlers) loadRoomState(ctx context.Context, roomID uuid.UUID) (*qall.RoomWithParticipants, error) {
	if !h.ChannelManager.IsPublicChannel(ctx, roomID) {
		return nil, nil
	}
	cached := h.QallRepo.GetRoomState(roomID.String())
	if cached != nil && !cached.Partial && !cached.IsVacant(time.Now()) {
		return cached, nil
	}
	if h.LiveKitHost == "" {
		return cached, nil
	}

	for range 3 {
		startedAt := time.Now()
		room, connecting, err := h.fetchRoomState(ctx, roomID)
		if err != nil {
			return nil, err
		}
		if room == nil {
			if h.QallRepo.RemoveMissingRoomState(roomID.String(), startedAt) {
				return nil, nil
			}
			// 問い合わせ中に参加者が入ったので、読み込み直す
			continue
		}
		h.QallRepo.AddLoadedRoomState(*room, startedAt)
		for _, p := range room.Participants {
			h.enforceSpeakingPermission(ctx, roomID.String(), p.Identity)
		}
		state := h.QallRepo.GetRoomState(roomID.String())
		if state != nil {
			state.Connecting = connecting
		}
		return state, nil
	}
	return nil, errors.New("failed to load the room state")
}

// fetchRoomState はLiveKitからルームと、接続の途中のユーザーがいるかどうかを読み込む。ルームがなければnilを返す
func (h *Handlers) fetchRoomState(ctx context.Context, roomID uuid.UUID) (*qall.RoomWithParticipants, bool, error) {
	client := lksdk.NewRoomServiceClient(h.LiveKitHost, h.LiveKitAPIKey, h.LiveKitAPISecret)
	rooms, err := client.ListRooms(ctx, &livekit.ListRoomsRequest{Names: []string{roomID.String()}})
	if err != nil {
		return nil, false, err
	}
	if len(rooms.Rooms) == 0 {
		return nil, false, nil
	}
	participants, err := client.ListParticipants(ctx, &livekit.ListParticipantsRequest{Room: roomID.String()})
	if err != nil {
		var twErr twirp.Error
		if errors.As(err, &twErr) && twErr.Code() == twirp.NotFound {
			return nil, false, nil
		}
		return nil, false, err
	}
	room := qall.RoomStateFromLiveKit(roomID, rooms.Rooms[0])
	connecting := false
	for _, p := range participants.Participants {
		if qall.HasJoined(p) {
			room.Participants = append(room.Participants, qall.ParticipantFromLiveKit(p))
		} else if _, isUser := qall.UserIDFromIdentity(p.Identity); isUser && p.State != livekit.ParticipantInfo_DISCONNECTED {
			connecting = true
		}
	}
	return &room, connecting, nil
}

func fullParticipantPermission(canPublish bool) *livekit.ParticipantPermission {
	return &livekit.ParticipantPermission{
		CanSubscribe:      true,
		CanPublish:        canPublish,
		CanPublishData:    true,
		CanUpdateMetadata: true,
	}
}

func (h *Handlers) updateLiveKitRoomMetadata(ctx context.Context, roomID uuid.UUID, metadata qall.Metadata) error {
	raw, err := json.Marshal(metadata)
	if err != nil {
		return err
	}
	_, err = lksdk.NewRoomServiceClient(h.LiveKitHost, h.LiveKitAPIKey, h.LiveKitAPISecret).
		UpdateRoomMetadata(ctx, &livekit.UpdateRoomMetadataRequest{
			Room:     roomID.String(),
			Metadata: string(raw),
		})
	return err
}

// PatchRoomMetadata PATCH /qall/rooms/:roomID/metadata
func (h *Handlers) PatchRoomMetadata(c *echo.Context) error {
	var req struct {
		Metadata string `json:"metadata"`
	}
	if err := c.Bind(&req); err != nil {
		return herror.BadRequest(err)
	}

	roomID, err := uuid.FromString(c.Param("roomID"))
	if err != nil {
		return herror.BadRequest("invalid room ID")
	}

	unlock, err := qallRoomLocks.lock(c.Request().Context(), roomID.String())
	if err != nil {
		return herror.InternalServerError(err)
	}
	defer unlock()

	targetRoom, err := h.loadRoomState(c.Request().Context(), roomID)
	if err != nil {
		return herror.InternalServerError(err)
	}
	if targetRoom == nil {
		return herror.NotFound("room not found")
	}

	// Verify user is a participant
	userID := getRequestUserID(c)
	if !slices.ContainsFunc(targetRoom.Participants, func(p qall.Participant) bool { return p.IsUser(userID) }) {
		return herror.Forbidden("you are not a participant of the room")
	}
	if !targetRoom.CanPublish(userID) {
		return herror.Forbidden("only speakers can change the status of a webinar")
	}

	metadata := targetRoom.RoomMetadata()
	metadata.Status = req.Metadata
	if err := h.updateLiveKitRoomMetadata(c.Request().Context(), roomID, metadata); err != nil {
		return herror.InternalServerError(err)
	}

	h.QallRepo.UpdateRoomMetadata(roomID.String(), metadata)
	return c.NoContent(http.StatusOK)
}

type roomParticipantUpdate struct {
	UserID     string `json:"userId"`
	CanPublish *bool  `json:"canPublish"`
}

type roomParticipantsUpdateRequest struct {
	Users []roomParticipantUpdate `json:"users"`
}

func parseRoomParticipantsUpdate(body []byte) ([]roomParticipantUpdate, error) {
	var list []roomParticipantsUpdateRequest
	if err := json.Unmarshal(body, &list, json.MatchCaseInsensitiveNames(true)); err == nil {
		var users []roomParticipantUpdate
		for _, req := range list {
			users = append(users, req.Users...)
		}
		return users, nil
	}
	var req roomParticipantsUpdateRequest
	if err := json.Unmarshal(body, &req, json.MatchCaseInsensitiveNames(true)); err != nil {
		return nil, err
	}
	return req.Users, nil
}

type roomParticipantResult struct {
	ParticipantID string `json:"participantId"`
	Status        string `json:"status"`
	ErrorMessage  string `json:"errorMessage,omitempty"`
}

const roomParticipantsUpdateMaxBytes = 64 << 10

func (h *Handlers) hasActiveUser(ctx context.Context, userIDs ...uuid.UUID) (bool, error) {
	for _, userID := range userIDs {
		user, err := h.Repo.GetUser(ctx, userID, false)
		if errors.Is(err, repository.ErrNotFound) {
			continue
		}
		if err != nil {
			return false, err
		}
		if user.IsActive() {
			return true, nil
		}
	}
	return false, nil
}

// PatchRoomParticipants PATCH /qall/rooms/:roomID/participants
func (h *Handlers) PatchRoomParticipants(c *echo.Context) error {
	body, err := io.ReadAll(http.MaxBytesReader(c.Response(), c.Request().Body, roomParticipantsUpdateMaxBytes))
	if err != nil {
		if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
			return herror.HTTPError(http.StatusRequestEntityTooLarge, "request body is too large")
		}
		return herror.BadRequest(err)
	}
	updates, err := parseRoomParticipantsUpdate(body)
	if err != nil {
		return herror.BadRequest("invalid request body")
	}
	if len(updates) == 0 {
		return herror.BadRequest("users are required")
	}
	if slices.ContainsFunc(updates, func(u roomParticipantUpdate) bool { return u.CanPublish == nil }) {
		return herror.BadRequest("canPublish is required")
	}

	roomID, err := uuid.FromString(c.Param("roomID"))
	if err != nil {
		return herror.BadRequest("invalid room ID")
	}

	ctx := c.Request().Context()
	unlock, err := qallRoomLocks.lock(ctx, roomID.String())
	if err != nil {
		return herror.InternalServerError(err)
	}
	defer unlock()

	roomState, err := h.loadRoomState(ctx, roomID)
	if err != nil {
		return herror.InternalServerError(err)
	}
	if roomState == nil {
		return herror.NotFound("room not found")
	}
	if !roomState.IsWebinar {
		return herror.BadRequest("speaking permissions can only be changed in a webinar")
	}

	userID := getRequestUserID(c)
	if !roomState.CanPublish(userID) {
		return herror.Forbidden("you are not allowed to update participants")
	}

	publishers := slices.Clone(roomState.Publishers)
	if len(publishers) == 0 {
		for _, p := range roomState.Participants {
			if id, ok := qall.UserIDFromIdentity(p.Identity); ok && p.CanPublish && !slices.Contains(publishers, id) {
				publishers = append(publishers, id)
			}
		}
	}
	targets := make([]uuid.UUID, 0, len(updates))
	for _, u := range updates {
		target, err := uuid.FromString(u.UserID)
		if err != nil {
			return herror.BadRequest("invalid user ID")
		}
		targets = append(targets, target)
		if *u.CanPublish {
			if !slices.Contains(publishers, target) {
				active, err := h.hasActiveUser(ctx, target)
				if err != nil {
					return herror.InternalServerError(err)
				}
				if !active {
					return herror.BadRequest("user not found")
				}
				publishers = append(publishers, target)
			}
		} else {
			publishers = slices.DeleteFunc(publishers, func(id uuid.UUID) bool { return id == target })
		}
	}
	active, err := h.hasActiveUser(ctx, publishers...)
	if err != nil {
		return herror.InternalServerError(err)
	}
	if !active {
		return herror.BadRequest("at least one active user must keep the speaking permission")
	}

	metadata := roomState.RoomMetadata()
	metadata.Publishers = publishers
	if err := h.updateLiveKitRoomMetadata(ctx, roomID, metadata); err != nil {
		return herror.InternalServerError(err)
	}
	h.QallRepo.UpdateRoomMetadata(roomID.String(), metadata)

	livekitClient := lksdk.NewRoomServiceClient(h.LiveKitHost, h.LiveKitAPIKey, h.LiveKitAPISecret)
	results := make([]roomParticipantResult, 0, len(targets))
	for i, target := range targets {
		if first := slices.Index(targets, target); first < i {
			results = append(results, results[first])
			continue
		}
		canPublish := metadata.IsPublisher(target)
		result := roomParticipantResult{ParticipantID: target.String(), Status: "success"}
		for _, p := range roomState.Participants {
			if !p.IsUser(target) {
				continue
			}
			_, err := livekitClient.UpdateParticipant(ctx, &livekit.UpdateParticipantRequest{
				Room:       roomID.String(),
				Identity:   p.Identity,
				Permission: fullParticipantPermission(canPublish),
			})
			if err != nil {
				result.Status = "error"
				result.ErrorMessage = err.Error()
				go h.retrySpeakingPermission(h.Lifetime, roomID.String(), p.Identity, speakingPermissionRetryDelays)
				continue
			}
			h.QallRepo.UpdateParticipantCanPublish(roomID.String(), p.Identity, canPublish)
		}
		results = append(results, result)
	}

	return c.JSON(http.StatusOK, map[string]any{"results": results})
}

// openRoom は新しい通話のルームを開く。前の通話のルームがLiveKitに残っていれば、設定を引き継がないよう作り直す
func (h *Handlers) openRoom(ctx context.Context, roomID uuid.UUID, metadata qall.Metadata, remains bool) (*qall.RoomWithParticipants, error) {
	raw, err := json.Marshal(metadata)
	if err != nil {
		return nil, err
	}
	client := lksdk.NewRoomServiceClient(h.LiveKitHost, h.LiveKitAPIKey, h.LiveKitAPISecret)
	if remains {
		_, err := client.DeleteRoom(ctx, &livekit.DeleteRoomRequest{Room: roomID.String()})
		var twErr twirp.Error
		if err != nil && (!errors.As(err, &twErr) || twErr.Code() != twirp.NotFound) {
			return nil, err
		}
		h.QallRepo.RemoveRoomState(roomID.String())
	}
	created, err := client.CreateRoom(ctx, &livekit.CreateRoomRequest{
		Name:     roomID.String(),
		Metadata: string(raw),
	})
	if err != nil {
		return nil, err
	}
	room := qall.RoomStateFromLiveKit(roomID, created)
	h.QallRepo.AddRoomState(room)
	return &room, nil
}

// GetLiveKitToken GET /qall/token
func (h *Handlers) GetLiveKitToken(c *echo.Context) error {
	ctx := c.Request().Context()
	// 1) roomクエリパラメータ取得 (必須)
	room := c.QueryParam("roomId")
	if room == "" {
		return herror.BadRequest("room query parameter is required")
	}

	roomID, err := uuid.FromString(room)
	if err != nil {
		return herror.BadRequest("invalid room Id")
	}

	if !h.ChannelManager.PublicChannelTree(ctx).IsChannelPresent(roomID) {
		return herror.NotFound("channel not found")
	}

	isWebinar := c.QueryParam("isWebinar") == "true"
	userID := getRequestUserID(c)

	unlock, err := qallRoomLocks.lock(ctx, roomID.String())
	if err != nil {
		return herror.InternalServerError(err)
	}
	defer unlock()

	// 読み込んだ後に接続を待つ期限が来ても、接続中の人を確かめずに空室とみなさない
	now := time.Now()
	roomState, err := h.loadRoomState(ctx, roomID)
	if err != nil {
		return herror.InternalServerError(err)
	}
	if roomState == nil || roomState.IsVacant(now) {
		metadata := qall.Metadata{IsWebinar: isWebinar}
		if isWebinar {
			metadata.Publishers = []uuid.UUID{userID}
		}
		roomState, err = h.openRoom(ctx, roomID, metadata, roomState != nil)
		if err != nil {
			return herror.InternalServerError(err)
		}
	}

	at := auth.NewAccessToken(h.LiveKitAPIKey, h.LiveKitAPISecret)
	grant := &auth.VideoGrant{
		RoomJoin:             true,
		Room:                 roomID.String(),
		CanPublish:           new(roomState.CanPublish(userID)),
		CanPublishData:       new(true),
		CanUpdateOwnMetadata: new(true),
	}
	randomUUID, err := uuid.NewV7()
	if err != nil {
		return herror.InternalServerError(err)
	}
	userIdentity := fmt.Sprintf("%s_%s", userID, randomUUID.String())
	at.SetVideoGrant(grant).
		SetIdentity(userIdentity).
		SetName(userID.String()).
		SetValidFor(24 * time.Hour)

	livekitToken, err := at.ToJWT()
	if err != nil {
		return herror.InternalServerError(err)
	}

	return c.JSON(http.StatusOK, map[string]string{"token": livekitToken})
}

var speakingPermissionRetryDelays = []time.Duration{time.Second, 5 * time.Second, 30 * time.Second}

// enforceSpeakingPermission はルームのロックを持った状態で呼ぶ
func (h *Handlers) enforceSpeakingPermission(ctx context.Context, roomName string, identity string) {
	err := h.correctSpeakingPermission(ctx, roomName, identity, false)
	if err == nil {
		return
	}
	h.Logger.Error("failed to correct the speaking permission", zap.String("room", roomName), zap.String("participant", identity), zap.Error(err))
	go h.retrySpeakingPermission(h.Lifetime, roomName, identity, speakingPermissionRetryDelays)
}

// enforceSpeakingPermissions は起動時に読み込んだすべてのルームの発言権限を、保存されている一覧に合わせる
func (h *Handlers) enforceSpeakingPermissions(ctx context.Context) {
	for _, room := range h.QallRepo.GetState() {
		if ctx.Err() != nil {
			return
		}
		if room.IsWebinar {
			h.enforceRoomSpeakingPermissions(ctx, room.RoomID.String())
		}
	}
}

func (h *Handlers) enforceRoomSpeakingPermissions(ctx context.Context, roomName string) {
	unlock, err := qallRoomLocks.lock(ctx, roomName)
	if err != nil {
		return
	}
	defer unlock()
	room := h.QallRepo.GetRoomState(roomName)
	if room == nil {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	for _, p := range room.Participants {
		h.enforceSpeakingPermission(ctx, roomName, p.Identity)
	}
}

// retrySpeakingPermission は成功するか、参加者が退出するか、サーバーが停止するまで再試行する
func (h *Handlers) retrySpeakingPermission(ctx context.Context, roomName string, identity string, delays []time.Duration) {
	for i := 0; ; i++ {
		delay := delays[min(i, len(delays)-1)]
		select {
		case <-ctx.Done():
			return
		case <-time.After(delay):
		}
		ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		err := func() error {
			unlock, err := qallRoomLocks.lock(ctx, roomName)
			if err != nil {
				return err
			}
			defer unlock()
			return h.correctSpeakingPermission(ctx, roomName, identity, true)
		}()
		cancel()
		if err == nil {
			return
		}
		h.Logger.Error("failed to correct the speaking permission", zap.String("room", roomName), zap.String("participant", identity), zap.Error(err))
	}
}

// correctSpeakingPermission は発言権限を保存済みの一覧に合わせる。
// 更新に失敗したあとは手元の権限が正しいとは限らないので、forceで必ず送る
func (h *Handlers) correctSpeakingPermission(ctx context.Context, roomName string, identity string, force bool) error {
	userID, ok := qall.UserIDFromIdentity(identity)
	if !ok {
		return nil
	}
	roomState := h.QallRepo.GetRoomState(roomName)
	if roomState == nil || roomState.IsWebinar && len(roomState.Publishers) == 0 {
		return nil
	}
	i := slices.IndexFunc(roomState.Participants, func(p qall.Participant) bool { return p.Identity == identity })
	if i < 0 {
		return nil
	}
	canPublish := roomState.CanPublish(userID)
	if !force && roomState.Participants[i].CanPublish == canPublish {
		return nil
	}

	_, err := lksdk.NewRoomServiceClient(h.LiveKitHost, h.LiveKitAPIKey, h.LiveKitAPISecret).
		UpdateParticipant(ctx, &livekit.UpdateParticipantRequest{
			Room:       roomName,
			Identity:   identity,
			Permission: fullParticipantPermission(canPublish),
		})
	if err != nil {
		var twErr twirp.Error
		if errors.As(err, &twErr) && twErr.Code() == twirp.NotFound {
			return nil
		}
		return err
	}
	h.QallRepo.UpdateParticipantCanPublish(roomName, identity, canPublish)
	return nil
}

// LiveKitWebhook POST /qall/webhook
func (h *Handlers) LiveKitWebhook(c *echo.Context) error {
	// Authプロバイダーを初期化
	authProvider := auth.NewSimpleKeyProvider(h.LiveKitAPIKey, h.LiveKitAPISecret)

	// Webhookイベントを受け取る
	event, err := webhook.ReceiveWebhookEvent(c.Request(), authProvider)
	if err != nil {
		h.Logger.Error("failed to validate webhook", zap.Error(err))
		return herror.BadRequest("Failed to validate webhook")
	}

	// ルーム状態を更新
	switch event.Event {
	case webhook.EventRoomFinished:
		h.Logger.Info("Room finished", zap.String("room", event.Room.Name))
		// ルーム状態を削除
		h.QallRepo.FinishRoomState(event.Room)

	case webhook.EventParticipantJoined:
		h.Logger.Info("Participant joined",
			zap.String("room", event.Room.Name),
			zap.String("participant", event.Participant.Identity),
			zap.String("name", event.Participant.Name))
		// 参加者を追加
		h.QallRepo.AddParticipantToRoomState(event.Room, event.Participant)
		unlock, err := qallRoomLocks.lock(c.Request().Context(), event.Room.GetName())
		if err != nil {
			return herror.InternalServerError(err)
		}
		h.enforceSpeakingPermission(c.Request().Context(), event.Room.GetName(), event.Participant.GetIdentity())
		unlock()

	case webhook.EventParticipantLeft:
		h.Logger.Info("Participant left",
			zap.String("room", event.Room.Name),
			zap.String("participant", event.Participant.Identity),
			zap.String("name", event.Participant.Name))
		// 参加者を削除
		h.QallRepo.RemoveParticipant(event.Room.Name, event.Participant)

	default:
		h.Logger.Info("Unhandled webhook event", zap.String("event", string(event.Event)))
	}

	return c.NoContent(http.StatusOK)
}
