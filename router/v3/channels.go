package v3

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	vd "github.com/go-ozzo/ozzo-validation/v4"
	"github.com/gofrs/uuid"
	"github.com/labstack/echo/v5"

	"github.com/traPtitech/traQ/repository"
	"github.com/traPtitech/traQ/router/consts"
	"github.com/traPtitech/traQ/router/extension"
	"github.com/traPtitech/traQ/router/extension/herror"
	"github.com/traPtitech/traQ/service/channel"
	"github.com/traPtitech/traQ/service/viewer"
	"github.com/traPtitech/traQ/utils/optional"
	"github.com/traPtitech/traQ/utils/set"
	"github.com/traPtitech/traQ/utils/validator"
)

// GetChannels GET /channels
func (h *Handlers) GetChannels(c *echo.Context) error {
	ctx := c.Request().Context()
	if isTrue(c.QueryParam("include-dm")) && len(c.QueryParam("path")) > 0 {
		return herror.BadRequest("include-dm and path cannot be specified at the same time")
	}

	var res map[string]any

	if channelPath := c.QueryParam("path"); channelPath != "" {
		targetChannel, err := h.ChannelManager.GetChannelFromPath(ctx, channelPath)
		if err != nil {
			if errors.Is(err, channel.ErrInvalidChannelPath) {
				return herror.HTTPError(http.StatusNotFound, err)
			}
			return herror.InternalServerError(err)
		}
		res = map[string]any{
			"public": []*Channel{
				formatChannel(targetChannel, h.ChannelManager.PublicChannelTree(ctx).GetChildrenIDs(targetChannel.ID)),
			},
		}
		return extension.ServeJSONWithETag(c, res)
	}

	res = map[string]any{
		"public": h.ChannelManager.PublicChannelTree(ctx),
	}
	if isTrue(c.QueryParam("include-dm")) {
		mapping, err := h.ChannelManager.GetDMChannelMapping(ctx, getRequestUserID(c))
		if err != nil {
			return herror.InternalServerError(err)
		}
		res["dm"] = formatDMChannels(mapping)
	}
	return extension.ServeJSONWithETag(c, res)
}

// PostChannelRequest POST /channels リクエストボディ
type PostChannelRequest struct {
	Name   string                 `json:"name"`
	Parent optional.Of[uuid.UUID] `json:"parent"`
}

func (r PostChannelRequest) Validate() error {
	return vd.ValidateStruct(&r,
		vd.Field(&r.Name, validator.ChannelNameRuleRequired...),
	)
}

// PostThreadRequest POST /threads リクエストボディ
type PostThreadRequest struct {
	Name            string    `json:"name"`
	ParentMessageID uuid.UUID `json:"parentMessageId"`
}

func (r PostThreadRequest) Validate() error {
	return vd.ValidateStruct(&r,
		vd.Field(&r.Name, validator.ThreadNameRuleRequired...),
		vd.Field(&r.ParentMessageID, validator.NotNilUUID),
	)
}

// CreateChannels POST /channels
func (h *Handlers) CreateChannels(c *echo.Context) error {
	ctx := c.Request().Context()
	userID := getRequestUserID(c)

	var req PostChannelRequest
	if err := bindAndValidate(c, &req); err != nil {
		return err
	}

	ch, err := h.ChannelManager.CreatePublicChannel(ctx, req.Name, req.Parent.V, userID)
	if err != nil {
		switch err {
		case channel.ErrChannelArchived:
			return herror.BadRequest("parent channel has been archived")
		case channel.ErrInvalidChannelName:
			return herror.BadRequest("invalid channel name")
		case channel.ErrInvalidParentChannel:
			return herror.BadRequest("invalid parent channel")
		case channel.ErrTooDeepChannel:
			return herror.BadRequest("channel depth limit exceeded")
		case channel.ErrChannelNameConflicts:
			return herror.Conflict("channel name conflicts")
		default:
			return herror.InternalServerError(err)
		}
	}

	return c.JSON(http.StatusCreated, formatChannel(ch, make([]uuid.UUID, 0)))
}

// CreateThreads POST /threads
func (h *Handlers) CreateThreads(c *echo.Context) error {
	ctx := c.Request().Context()
	userID := getRequestUserID(c)

	var req PostThreadRequest
	if err := bindAndValidate(c, &req); err != nil {
		return err
	}

	th, err := h.ChannelManager.CreateThreadChannel(ctx, req.Name, req.ParentMessageID, userID)
	if err != nil {
		switch err {
		case channel.ErrChannelArchived:
			return herror.BadRequest("parent channel has been archived")
		case channel.ErrInvalidChannelName:
			return herror.BadRequest("invalid channel name")
		case channel.ErrInvalidParentChannel:
			return herror.BadRequest("invalid parent channel")
		case channel.ErrChannelThreadParent:
			return herror.BadRequest("parent channel is a thread channel")
		case channel.ErrTooDeepChannel:
			return herror.BadRequest("channel depth limit exceeded")
		case channel.ErrChannelNameConflicts:
			return herror.Conflict("channel name conflicts")
		case channel.ErrParentMessageNotFound:
			return herror.NotFound("parent message is not found")
		case channel.ErrThreadConflicts:
			return herror.Conflict("thread already exists for this message or channel name conflicts")
		case channel.ErrChannelNotFound:
			return herror.NotFound("parent channel not found")
		default:
			return herror.InternalServerError(err)
		}
	}

	// TODO(refactor): スレッド作成と親メッセージのキャッシュ破棄をservice層にまとめる
	h.MessageManager.InvalidateCache(req.ParentMessageID)

	return c.JSON(http.StatusCreated, formatThreadChannel(th))
}

// PatchThreadChannel Patch /threads/{channelId}
type PatchThreadRequest struct {
	Name     optional.Of[string] `json:"name"`
	Archived optional.Of[bool]   `json:"archived"`
}

func (r PatchThreadRequest) Validate() error {
	return vd.ValidateStruct(&r,
		vd.Field(&r.Name, vd.When(r.Name.Valid, validator.ThreadNameRuleRequired...)),
	)
}

func (h *Handlers) EditThread(c *echo.Context) error {
	ctx := c.Request().Context()
	userID := getRequestUserID(c)
	channelID := getParamAsUUID(c, consts.ParamChannelID)

	var req PatchThreadRequest
	if err := bindAndValidate(c, &req); err != nil {
		return err
	}
	visibility := optional.Of[bool]{
		V:     !req.Archived.V,
		Valid: req.Archived.Valid,
	}
	args := repository.UpdateThreadArgs{
		UpdaterID:  userID,
		Name:       req.Name,
		Visibility: visibility,
	}
	if err := h.ChannelManager.UpdateThread(ctx, channelID, args); err != nil {
		switch err {
		case channel.ErrInvalidParentChannel:
			return herror.BadRequest("invalid parent channel")
		case channel.ErrInvalidChannelName:
			return herror.BadRequest("invalid channel name")
		case channel.ErrChannelNameConflicts:
			return herror.Conflict("channel name conflicts")
		case channel.ErrInvalidChannelType:
			return herror.Conflict("invalid channel type")
		default:
			return herror.InternalServerError(err)
		}
	}
	return c.NoContent(http.StatusNoContent)
}

// GetChannel GET /channels/:channelID
func (h *Handlers) GetChannel(c *echo.Context) error {
	ctx := c.Request().Context()
	ch := getParamChannel(c)
	res := formatChannel(ch, h.ChannelManager.PublicChannelTree(ctx).GetChildrenIDs(ch.ID))
	if ch.IsThread() {
		thread, err := h.Repo.GetThread(ctx, ch.ID)
		if err != nil {
			return herror.InternalServerError(err)
		}
		res.ParentMessageID = optional.From(thread.MessageID)
	}
	return c.JSON(http.StatusOK, res)
}

// PatchChannelRequest PATCH /channels/:channelID リクエストボディ
type PatchChannelRequest struct {
	Name     optional.Of[string]    `json:"name"`
	Archived optional.Of[bool]      `json:"archived"`
	Force    optional.Of[bool]      `json:"force"`
	Parent   optional.Of[uuid.UUID] `json:"parent"`
}

func (r PatchChannelRequest) Validate() error {
	return vd.ValidateStruct(&r,
		vd.Field(&r.Name, append(validator.ChannelNameRule, validator.RequiredIfValid)...),
	)
}

// EditChannel PATCH /channels/:channelID
func (h *Handlers) EditChannel(c *echo.Context) error {
	ctx := c.Request().Context()
	channelID := getParamAsUUID(c, consts.ParamChannelID)

	var req PatchChannelRequest
	if err := bindAndValidate(c, &req); err != nil {
		return err
	}

	if req.Archived.Valid {
		if req.Archived.V {
			if err := h.ChannelManager.ArchiveChannel(ctx, channelID, getRequestUserID(c)); err != nil {
				switch err {
				case channel.ErrInvalidChannel:
					return herror.BadRequest("invalid channel id")
				default:
					return herror.InternalServerError(err)
				}
			}
		} else {
			if err := h.ChannelManager.UnarchiveChannel(ctx, channelID, getRequestUserID(c)); err != nil {
				switch err {
				case channel.ErrInvalidParentChannel:
					return herror.BadRequest("the parent channel has been archived")
				default:
					return herror.InternalServerError(err)
				}
			}
		}
	}

	args := repository.UpdateChannelArgs{
		UpdaterID:          getRequestUserID(c),
		Name:               req.Name,
		ForcedNotification: req.Force,
		Parent:             req.Parent,
	}
	if err := h.ChannelManager.UpdateChannel(ctx, channelID, args); err != nil {
		switch err {
		case channel.ErrInvalidChannelName:
			return herror.BadRequest("invalid channel name")
		case channel.ErrInvalidParentChannel:
			return herror.BadRequest("invalid parent channel")
		case channel.ErrTooDeepChannel:
			return herror.BadRequest("channel depth limit exceeded")
		case channel.ErrChannelNameConflicts:
			return herror.Conflict("channel name conflicts")
		default:
			return herror.InternalServerError(err)
		}
	}
	return c.NoContent(http.StatusNoContent)
}

// GetChannelViewers GET /channels/:channelID/viewers
func (h *Handlers) GetChannelViewers(c *echo.Context) error {
	channelID := getParamAsUUID(c, consts.ParamChannelID)
	cv := h.VM.GetChannelViewers(channelID)
	return c.JSON(http.StatusOK, viewer.ConvertToArray(cv))
}

// GetChannelStats GET /channels/:channelID/stats
func (h *Handlers) GetChannelStats(c *echo.Context) error {
	channelID := getParamAsUUID(c, consts.ParamChannelID)
	excludeDeletedMessages := isTrue(c.QueryParam("exclude-deleted-messages"))
	stats, err := h.Repo.GetChannelStats(c.Request().Context(), channelID, excludeDeletedMessages)
	if err != nil {
		return herror.InternalServerError(err)
	}
	return c.JSON(http.StatusOK, stats)
}

// GetChannelTopic GET /channels/:channelID/topic
func (h *Handlers) GetChannelTopic(c *echo.Context) error {
	return c.JSON(http.StatusOK, map[string]any{"topic": getParamChannel(c).Topic})
}

// PutChannelTopicRequest PUT /channels/:channelID/topic リクエストボディ
type PutChannelTopicRequest struct {
	Topic string `json:"topic"`
}

func (r PutChannelTopicRequest) Validate() error {
	return vd.ValidateStruct(&r,
		vd.Field(&r.Topic, vd.RuneLength(0, 500)),
	)
}

// EditChannelTopic PUT /channels/:channelID/topic
func (h *Handlers) EditChannelTopic(c *echo.Context) error {
	ctx := c.Request().Context()
	ch := getParamChannel(c)

	var req PutChannelTopicRequest
	if err := bindAndValidate(c, &req); err != nil {
		return err
	}

	if err := h.ChannelManager.UpdateChannel(ctx, ch.ID, repository.UpdateChannelArgs{
		UpdaterID: getRequestUserID(c),
		Topic:     optional.From(req.Topic),
	}); err != nil {
		switch err {
		case channel.ErrChannelArchived:
			return herror.BadRequest("channel has been archived")
		default:
			return herror.InternalServerError(err)
		}
	}

	return c.NoContent(http.StatusNoContent)
}

// GetChannelPins GET /channels/:channelID/pins
func (h *Handlers) GetChannelPins(c *echo.Context) error {
	channelID := getParamAsUUID(c, consts.ParamChannelID)

	pins, err := h.Repo.GetPinnedMessageByChannelID(c.Request().Context(), channelID)
	if err != nil {
		return herror.InternalServerError(err)
	}

	return extension.ServeJSONWithETag(c, formatPins(pins))
}

type channelEventsQuery struct {
	Limit     int                    `query:"limit"`
	Offset    int                    `query:"offset"`
	Since     optional.Of[time.Time] `query:"since"`
	Until     optional.Of[time.Time] `query:"until"`
	Inclusive bool                   `query:"inclusive"`
	Order     string                 `query:"order"`
}

func (q *channelEventsQuery) Validate() error {
	if q.Limit == 0 {
		q.Limit = 20
	}
	return vd.ValidateStruct(q,
		vd.Field(&q.Limit, vd.Min(1), vd.Max(200)),
		vd.Field(&q.Offset, vd.Min(0)),
	)
}

func (q *channelEventsQuery) convert(cid uuid.UUID) repository.ChannelEventsQuery {
	return repository.ChannelEventsQuery{
		Since:     q.Since,
		Until:     q.Until,
		Inclusive: q.Inclusive,
		Limit:     q.Limit,
		Offset:    q.Offset,
		Asc:       strings.ToLower(q.Order) == "asc",
		Channel:   cid,
	}
}

// GetChannelEvents GET /channels/:channelID/events
func (h *Handlers) GetChannelEvents(c *echo.Context) error {
	channelID := getParamAsUUID(c, consts.ParamChannelID)

	var req channelEventsQuery
	if err := bindAndValidate(c, &req); err != nil {
		return err
	}

	events, more, err := h.Repo.GetChannelEvents(c.Request().Context(), req.convert(channelID))
	if err != nil {
		return herror.InternalServerError(err)
	}
	c.Response().Header().Set(consts.HeaderMore, strconv.FormatBool(more))
	return c.JSON(http.StatusOK, events)
}

// GetChannelSubscribers GET /channels/:channelID/subscribers
func (h *Handlers) GetChannelSubscribers(c *echo.Context) error {
	ch := getParamChannel(c)

	subscribers, err := h.ChannelManager.GetChannelSubscribers(c.Request().Context(), ch.ID)
	if err != nil {
		switch {
		case errors.Is(err, channel.ErrChannelNotFound):
			return herror.NotFound()
		case errors.Is(err, channel.ErrInvalidChannel), errors.Is(err, channel.ErrForcedNotification):
			return herror.Forbidden()
		default:
			return herror.InternalServerError(err)
		}
	}
	return c.JSON(http.StatusOK, subscribers)
}

// PutChannelSubscribersRequest PUT /channels/:channelID/subscribers リクエストボディ
type PutChannelSubscribersRequest struct {
	On set.UUID `json:"on"`
}

// SetChannelSubscribers PUT /channels/:channelID/subscribers
func (h *Handlers) SetChannelSubscribers(c *echo.Context) error {
	ctx := c.Request().Context()
	ch := getParamChannel(c)

	var req PutChannelSubscribersRequest
	if err := bindAndValidate(c, &req); err != nil {
		return err
	}

	if err := h.ChannelManager.SetChannelSubscribers(ctx, ch.ID, req.On.Array(), getRequestUserID(c)); err != nil {
		switch {
		case errors.Is(err, channel.ErrChannelNotFound):
			return herror.NotFound()
		case errors.Is(err, channel.ErrInvalidChannel):
			return herror.Forbidden("the channel's subscriptions is not configurable")
		case errors.Is(err, channel.ErrForcedNotification):
			return herror.Forbidden("the channel's subscriptions is not configurable")
		default:
			return herror.InternalServerError(err)
		}
	}
	return c.NoContent(http.StatusNoContent)
}

// PatchChannelSubscribersRequest PATCH /channels/:channelID/subscribers リクエストボディ
type PatchChannelSubscribersRequest struct {
	On  set.UUID `json:"on"`
	Off set.UUID `json:"off"`
}

// EditChannelSubscribers PATCH /channels/:channelID/subscribers
func (h *Handlers) EditChannelSubscribers(c *echo.Context) error {
	ctx := c.Request().Context()
	ch := getParamChannel(c)

	var req PatchChannelSubscribersRequest
	if err := bindAndValidate(c, &req); err != nil {
		return err
	}

	if err := h.ChannelManager.EditChannelSubscribers(ctx, ch.ID, req.On.Array(), req.Off.Array(), getRequestUserID(c)); err != nil {
		switch {
		case errors.Is(err, channel.ErrChannelNotFound):
			return herror.NotFound()
		case errors.Is(err, channel.ErrInvalidChannel):
			return herror.Forbidden("the channel's subscriptions is not configurable")
		case errors.Is(err, channel.ErrForcedNotification):
			return herror.Forbidden("the channel's subscriptions is not configurable")
		default:
			return herror.InternalServerError(err)
		}
	}
	return c.NoContent(http.StatusNoContent)
}

// GetUserDMChannel GET /users/:userID/dm-channel
func (h *Handlers) GetUserDMChannel(c *echo.Context) error {
	ctx := c.Request().Context()
	userID := getParamAsUUID(c, consts.ParamUserID)
	myID := getRequestUserID(c)

	// DMチャンネルを取得
	ch, err := h.ChannelManager.GetDMChannel(ctx, myID, userID)
	if err != nil {
		return herror.InternalServerError(err)
	}

	return c.JSON(http.StatusOK, &DMChannel{ID: ch.ID, UserID: userID})
}

// GetChannelPath GET /channels/:channelID/path
func (h *Handlers) GetChannelPath(c *echo.Context) error {
	ctx := c.Request().Context()
	channelID := getParamAsUUID(c, consts.ParamChannelID)

	channelPath := h.ChannelManager.GetChannelPathFromID(ctx, channelID)

	return c.JSON(http.StatusOK, map[string]any{"path": channelPath})
}

type getThreadChannelQuery struct {
	Archived bool   `query:"archived"`
	Limit    int    `query:"limit"`
	Offset   int    `query:"offset"`
	Sort     string `query:"sort"`
}

func (q *getThreadChannelQuery) Validate() error {
	if q.Limit == 0 {
		q.Limit = 20
	}
	if q.Sort == "" {
		q.Sort = string(repository.ThreadChannelSortCreatedAtDesc)
	}
	return vd.ValidateStruct(q,
		vd.Field(&q.Limit, vd.Min(1), vd.Max(100)),
		vd.Field(&q.Offset, vd.Min(0)),
	)
}

func (q *getThreadChannelQuery) convert(cid uuid.UUID) (repository.GetThreadChannelQuery, error) {
	var sort repository.ThreadChannelSort

	switch q.Sort {
	case string(repository.ThreadChannelSortCreatedAtAsc):
		sort = repository.ThreadChannelSortCreatedAtAsc
	case string(repository.ThreadChannelSortCreatedAtDesc):
		sort = repository.ThreadChannelSortCreatedAtDesc
	default:
		return repository.GetThreadChannelQuery{}, fmt.Errorf("invalid sort parameter")
	}

	return repository.GetThreadChannelQuery{
		Archived:  q.Archived,
		Limit:     q.Limit,
		Offset:    q.Offset,
		Sort:      sort,
		ChannelID: cid,
	}, nil
}

// GetGrandchildThreads GET /channels/:channelID/grandchild-threads
func (h *Handlers) GetGrandchildThreads(c *echo.Context) error {
	parentID := uuid.Nil
	if ch := getParamChannel(c); ch != nil {
		if !ch.IsPublic() {
			return herror.BadRequest("channel must be public")
		}
		parentID = ch.ID
	}

	var query struct {
		Archived bool `query:"archived"`
	}
	if err := bindAndValidate(c, &query); err != nil {
		return err
	}

	stats, err := h.Repo.GetGrandchildThreads(c.Request().Context(), parentID, getRequestUserID(c), query.Archived)
	if err != nil {
		return herror.InternalServerError(err)
	}

	return c.JSON(http.StatusOK, stats)
}

func (h *Handlers) GetThreadChannels(c *echo.Context) error {
	ctx := c.Request().Context()
	channelID := getParamAsUUID(c, consts.ParamChannelID)
	var req getThreadChannelQuery
	if !h.ChannelManager.IsPublicChannel(ctx, channelID) {
		return herror.BadRequest("channel must be public")
	}
	if err := bindAndValidate(c, &req); err != nil {
		return err
	}
	reqConverted, err := req.convert(channelID)
	if err != nil {
		return herror.BadRequest(err.Error())
	}

	channelThreads, err := h.ChannelManager.GetThreadChannels(ctx, reqConverted)
	if err != nil {
		return herror.InternalServerError(err)
	}

	return c.JSON(http.StatusOK, formatThreadChannels(channelThreads))
}
