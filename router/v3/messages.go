package v3

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"

	vd "github.com/go-ozzo/ozzo-validation/v4"
	"github.com/gofrs/uuid"
	"github.com/labstack/echo/v5"

	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/repository"
	"github.com/traPtitech/traQ/router/consts"
	"github.com/traPtitech/traQ/router/extension/herror"
	"github.com/traPtitech/traQ/service/message"
	"github.com/traPtitech/traQ/service/search"
	mutil "github.com/traPtitech/traQ/utils/message"
	"github.com/traPtitech/traQ/utils/optional"
	"github.com/traPtitech/traQ/utils/validator"
)

type DeleteStampsQuery struct {
	UserIDs []uuid.UUID `query:"userIds"`
}

func (q DeleteStampsQuery) Validate() error {
	return vd.ValidateStruct(&q,
		vd.Field(&q.UserIDs, vd.Each(validator.NotNilUUID)),
	)
}

// GetMyUnreadChannels GET /users/me/unread
func (h *Handlers) GetMyUnreadChannels(c *echo.Context) error {
	userID := getRequestUserID(c)

	list, err := h.Repo.GetUserUnreadChannels(c.Request().Context(), userID)
	if err != nil {
		return herror.InternalServerError(err)
	}

	return c.JSON(http.StatusOK, list)
}

func parseReadChannelUntil(rawQuery string) (optional.Of[uuid.UUID], error) {
	var until optional.Of[uuid.UUID]

	// 不正なクエリを省略と解釈するとチャンネル全体が既読になってしまう
	params, err := url.ParseQuery(rawQuery)
	if err != nil {
		return until, err
	}

	values, ok := params["until"]
	if !ok {
		return until, nil
	}

	if len(values) != 1 {
		return until, errors.New("invalid until")
	}

	id, err := uuid.FromString(values[0])
	if err != nil || id == uuid.Nil {
		return until, errors.New("invalid until")
	}

	return optional.From(id), nil
}

// ReadChannel DELETE /users/me/unread/:channelID
func (h *Handlers) ReadChannel(c *echo.Context) error {
	ctx := c.Request().Context()
	userID := getRequestUserID(c)
	channelID := getParamAsUUID(c, consts.ParamChannelID)
	if channelID == uuid.Nil {
		return herror.BadRequest("invalid channelId")
	}

	until, err := parseReadChannelUntil(c.QueryString())
	if err != nil {
		return herror.BadRequest(err)
	}

	if until.Valid {
		accessible, err := h.ChannelManager.IsChannelAccessibleToUser(ctx, userID, channelID)
		if err != nil {
			return herror.InternalServerError(err)
		}

		if !accessible {
			return herror.NotFound()
		}
	}

	err = h.Repo.ReadChannel(ctx, repository.ReadChannelQuery{
		UserID:    userID,
		ChannelID: channelID,
		Until:     until,
	})
	if err != nil {
		if errors.Is(err, repository.ErrNotFound) {
			return herror.NotFound()
		}

		return herror.InternalServerError(err)
	}

	return c.NoContent(http.StatusNoContent)
}

// SearchMessages GET /messages
func (h *Handlers) SearchMessages(c *echo.Context) error {
	ctx := c.Request().Context()
	if !h.SearchEngine.Available() {
		return echo.NewHTTPError(http.StatusServiceUnavailable, "search service is currently unavailable")
	}

	var q search.Query
	if err := bindAndValidate(c, &q); err != nil {
		return err
	}

	if q.In.Valid {
		// ユーザーが該当チャンネルへのアクセス権限があるかを確認
		ok, err := h.ChannelManager.IsChannelAccessibleToUser(ctx, getRequestUserID(c), q.In.V)
		if err != nil {
			return herror.InternalServerError(err)
		}
		if !ok {
			return herror.Forbidden("invalid channelId")
		}
	}

	// 仮置き
	r, err := h.SearchEngine.Do(ctx, &q)
	if err != nil {
		return herror.InternalServerError(err)
	}

	type res struct {
		TotalHits int64             `json:"totalHits"`
		Hits      []message.Message `json:"hits"`
	}
	response := res{
		TotalHits: r.TotalHits(),
		Hits:      r.Hits(),
	}
	return c.JSON(http.StatusOK, response)
}

// GetMessage GET /messages/:messageID
func (h *Handlers) GetMessage(c *echo.Context) error {
	m, err := h.getAccessibleMessage(c)
	if err != nil {
		return err
	}
	return c.JSON(http.StatusOK, m)
}

type EditMessageRequest struct {
	Content string `json:"content"`
	Embed   bool   `json:"embed" query:"embed"`
}

func (r EditMessageRequest) Validate() error {
	return vd.ValidateStruct(&r,
		vd.Field(&r.Content, vd.Required, vd.RuneLength(1, 10000)),
	)
}

var messageNoncePattern = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,32}$`)

// PostMessageRequest POST /channels/:channelID/messages等リクエストボディ
type PostMessageRequest struct {
	EditMessageRequest
	Nonce *string `json:"nonce,omitempty"`
}

func (r PostMessageRequest) Validate() error {
	return vd.ValidateStruct(&r,
		vd.Field(&r.EditMessageRequest),
		vd.Field(&r.Nonce, vd.NilOrNotEmpty, vd.Match(messageNoncePattern)),
	)
}

// EditMessage PUT /messages/:messageID
func (h *Handlers) EditMessage(c *echo.Context) error {
	ctx := c.Request().Context()
	userID := getRequestUserID(c)
	m, err := h.getAccessibleMessage(c)
	if err != nil {
		return err
	}

	var req EditMessageRequest
	if err := bindAndValidate(c, &req); err != nil {
		return err
	}

	// 他人のテキストは編集できない
	if userID != m.GetUserID() {
		return herror.Forbidden("This is not your message")
	}

	if req.Embed {
		req.Content = h.Replacer.Replace(req.Content)
	}

	if err := h.MessageManager.Edit(ctx, m.GetID(), req.Content); err != nil {
		switch err {
		case message.ErrChannelArchived:
			return herror.BadRequest("the channel of this message has been archived")
		default:
			return herror.InternalServerError(err)
		}
	}
	return c.NoContent(http.StatusNoContent)
}

// DeleteMessage DELETE /messages/:messageID
func (h *Handlers) DeleteMessage(c *echo.Context) error {
	ctx := c.Request().Context()
	userID := getRequestUserID(c)
	m, err := h.getAccessibleMessage(c)
	if err != nil {
		return err
	}

	if muid := m.GetUserID(); muid != userID {
		mUser, err := h.Repo.GetUser(ctx, muid, false)
		if err != nil {
			return herror.InternalServerError(err)
		}

		switch mUser.GetUserType() {
		case model.UserTypeHuman:
			return herror.Forbidden("you are not allowed to delete this message")
		case model.UserTypeBot:
			// BOTのメッセージの削除権限の確認
			wh, err := h.Repo.GetBotByBotUserID(ctx, mUser.GetID())
			if err != nil {
				switch err {
				case repository.ErrNotFound: // deleted bot
					return herror.Forbidden("you are not allowed to delete this message")
				default:
					return herror.InternalServerError(err)
				}
			}

			if wh.CreatorID != userID {
				return herror.Forbidden("you are not allowed to delete this message")
			}
		case model.UserTypeWebhook:
			// Webhookのメッセージの削除権限の確認
			wh, err := h.Repo.GetWebhookByBotUserID(ctx, mUser.GetID())
			if err != nil {
				switch err {
				case repository.ErrNotFound: // deleted webhook
					return herror.Forbidden("you are not allowed to delete this message")
				default:
					return herror.InternalServerError(err)
				}
			}

			if wh.GetCreatorID() != userID {
				return herror.Forbidden("you are not allowed to delete this message")
			}
		}
	}

	if err := h.MessageManager.Delete(ctx, m.GetID()); err != nil {
		switch err {
		case message.ErrChannelArchived:
			return herror.BadRequest("the channel of this message has been archived")
		default:
			return herror.InternalServerError(err)
		}
	}
	return c.NoContent(http.StatusNoContent)
}

// GetPin GET /messages/:messageID/pin
func (h *Handlers) GetPin(c *echo.Context) error {
	m, err := h.getAccessibleMessage(c)
	if err != nil {
		return err
	}
	if m.GetPin() == nil {
		return herror.NotFound("this message is not pinned")
	}
	return c.JSON(http.StatusOK, formatMessagePin(m.GetPin()))
}

// CreatePin POST /messages/:messageID/pin
func (h *Handlers) CreatePin(c *echo.Context) error {
	ctx := c.Request().Context()
	m, err := h.getAccessibleMessage(c)
	if err != nil {
		return err
	}
	p, err := h.MessageManager.Pin(ctx, m.GetID(), getRequestUserID(c))
	if err != nil {
		switch err {
		case message.ErrAlreadyExists:
			return herror.BadRequest("this message has already been pinned")
		case message.ErrChannelArchived:
			return herror.BadRequest("the channel of this message has been archived")
		case message.ErrPinLimitExceeded:
			return herror.BadRequest(fmt.Sprintf("cannot pin more than %d messages", message.PinLimit))
		default:
			return herror.InternalServerError(err)
		}
	}
	return c.JSON(http.StatusCreated, formatMessagePin(p))
}

// RemovePin DELETE /messages/:messageID/pin
func (h *Handlers) RemovePin(c *echo.Context) error {
	ctx := c.Request().Context()
	m, err := h.getAccessibleMessage(c)
	if err != nil {
		return err
	}
	if err := h.MessageManager.Unpin(ctx, m.GetID(), getRequestUserID(c)); err != nil {
		switch err {
		case message.ErrNotFound:
			return herror.NotFound("pin was not found")
		case message.ErrChannelArchived:
			return herror.BadRequest("the channel of this message has been archived")
		default:
			return herror.InternalServerError(err)
		}
	}
	return c.NoContent(http.StatusNoContent)
}

// GetMessageStamps GET /messages/:messageID/stamps
func (h *Handlers) GetMessageStamps(c *echo.Context) error {
	m, err := h.getAccessibleMessage(c)
	if err != nil {
		return err
	}
	return c.JSON(http.StatusOK, m.GetStamps())
}

// PostMessageStampRequest POST /messages/:messageID/stamps/:stampID リクエストボディ
type PostMessageStampRequest struct {
	Count int `json:"count"`
}

func (r *PostMessageStampRequest) Validate() error {
	if r.Count == 0 {
		r.Count = 1
	}
	return vd.ValidateStruct(r,
		vd.Field(&r.Count, vd.Required, vd.Min(1), vd.Max(100)),
	)
}

// AddMessageStamp POST /messages/:messageID/stamps/:stampID
func (h *Handlers) AddMessageStamp(c *echo.Context) error {
	ctx := c.Request().Context()
	m, err := h.getAccessibleMessage(c)
	if err != nil {
		return err
	}

	var req PostMessageStampRequest
	if err := bindAndValidate(c, &req); err != nil {
		return err
	}

	userID := getRequestUserID(c)
	stampID := getParamAsUUID(c, consts.ParamStampID)

	// スタンプをメッセージに押す
	if _, err := h.MessageManager.AddStamps(ctx, m.GetID(), stampID, userID, req.Count); err != nil {
		switch err {
		case message.ErrChannelArchived:
			return herror.BadRequest("the channel of this message has been archived")
		default:
			return herror.InternalServerError(err)
		}
	}

	return c.NoContent(http.StatusNoContent)
}

// RemoveMessageStamp DELETE /messages/:messageID/stamps/:stampID
func (h *Handlers) RemoveMessageStamp(c *echo.Context) error {
	ctx := c.Request().Context()
	m, err := h.getAccessibleMessage(c)
	if err != nil {
		return err
	}

	var q DeleteStampsQuery
	if err := bindAndValidate(c, &q); err != nil {
		return herror.BadRequest(err)
	}

	userID := getRequestUserID(c)
	stampID := getParamAsUUID(c, consts.ParamStampID)

	// スタンプをメッセージから削除
	if err := h.MessageManager.RemoveStamps(ctx, m.GetID(), stampID, userID, q.UserIDs); err != nil {
		switch err {
		case message.ErrChannelArchived:
			return herror.BadRequest("the channel of this message has been archived")
		case message.ErrForbiddenRemoveStamp:
			return herror.Forbidden("you are not allowed to remove this stamp")
		default:
			return herror.InternalServerError(err)
		}
	}

	return c.NoContent(http.StatusNoContent)
}

// GetMessageClips GET /messages/:messageID/clips
func (h *Handlers) GetMessageClips(c *echo.Context) error {
	m, err := h.getAccessibleMessage(c)
	if err != nil {
		return err
	}
	userID := getRequestUserID(c)

	clips, err := h.Repo.GetMessageClips(c.Request().Context(), userID, m.GetID())
	if err != nil {
		return herror.InternalServerError(err)
	}

	return c.JSON(http.StatusOK, formatMessageClips(clips))
}

// GetMessages GET /channels/:channelID/messages
func (h *Handlers) GetMessages(c *echo.Context) error {
	channelID := getParamAsUUID(c, consts.ParamChannelID)

	var req MessagesQuery
	if err := req.bind(c); err != nil {
		return err
	}

	return serveMessages(c, h.MessageManager, req.convertC(channelID))
}

// PostMessage POST /channels/:channelID/messages
func (h *Handlers) PostMessage(c *echo.Context) error {
	ctx := c.Request().Context()
	userID := getRequestUserID(c)
	ch := getParamChannel(c)

	return h.postMessage(c, userID, func(content string) (message.Message, error) {
		return h.MessageManager.Create(ctx, ch.ID, userID, content)
	})
}

// GetDirectMessages GET /users/:userId/messages
func (h *Handlers) GetDirectMessages(c *echo.Context) error {
	ctx := c.Request().Context()
	myID := getRequestUserID(c)
	targetID := getParamAsUUID(c, consts.ParamUserID)

	var req MessagesQuery
	if err := req.bind(c); err != nil {
		return err
	}

	// DMチャンネルを取得
	ch, err := h.ChannelManager.GetDMChannel(ctx, myID, targetID)
	if err != nil {
		return herror.InternalServerError(err)
	}

	return serveMessages(c, h.MessageManager, req.convertC(ch.ID))
}

// PostDirectMessage POST /users/:userId/messages
func (h *Handlers) PostDirectMessage(c *echo.Context) error {
	ctx := c.Request().Context()
	myID := getRequestUserID(c)
	targetID := getParamAsUUID(c, consts.ParamUserID)

	return h.postMessage(c, myID, func(content string) (message.Message, error) {
		return h.MessageManager.CreateDM(ctx, myID, targetID, content)
	})
}

func (h *Handlers) postMessage(c *echo.Context, userID uuid.UUID, create func(string) (message.Message, error)) error {
	var req PostMessageRequest
	if err := bindAndValidate(c, &req); err != nil {
		return err
	}

	var nonce string
	if req.Nonce != nil {
		nonce = *req.Nonce
	}
	var m message.Message
	err := h.NonceManager.Do(userID, nonce, func() error {
		if req.Embed {
			req.Content = h.Replacer.Replace(req.Content)
		}
		var err error
		m, err = create(req.Content)
		return err
	})
	switch err {
	case nil:
		return c.JSON(http.StatusCreated, message.NewResponse(m, nonce))
	case mutil.ErrDuplicateNonce:
		return herror.BadRequest(err.Error())
	case mutil.ErrNonceCapacity:
		return herror.HTTPError(http.StatusServiceUnavailable, err.Error())
	case message.ErrChannelArchived:
		return herror.BadRequest("this channel has been archived")
	default:
		return herror.InternalServerError(err)
	}
}
