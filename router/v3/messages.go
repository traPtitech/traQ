package v3

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"

	vd "github.com/go-ozzo/ozzo-validation/v4"
	"github.com/gofrs/uuid"
	"github.com/labstack/echo/v5"

	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/repository"
	"github.com/traPtitech/traQ/router/consts"
	"github.com/traPtitech/traQ/router/extension/herror"
	"github.com/traPtitech/traQ/service/message"
	"github.com/traPtitech/traQ/service/search"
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
		accessible, err := h.ChannelUsecase.IsChannelAccessibleToUser(ctx, userID, channelID)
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
		ok, err := h.ChannelUsecase.IsChannelAccessibleToUser(ctx, getRequestUserID(c), q.In.V)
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
		TotalHits int64      `json:"totalHits"`
		Hits      []*Message `json:"hits"`
	}
	response := res{
		TotalHits: r.TotalHits(),
		Hits:      formatMessages(r.Hits()),
	}
	return c.JSON(http.StatusOK, response)
}

// QueryMessagesRequest QUERY /messages リクエストボディ
type QueryMessagesRequest struct {
	MessageIDs []uuid.UUID `json:"messageIds"`
}

func (r QueryMessagesRequest) Validate() error {
	return vd.ValidateStruct(&r,
		vd.Field(&r.MessageIDs, vd.Required, vd.Length(1, 200), vd.Each(validator.NotNilUUID)),
	)
}

// QueryMessages QUERY /messages
func (h *Handlers) QueryMessages(c *echo.Context) error {
	var req QueryMessagesRequest
	if err := bindAndValidate(c, &req); err != nil {
		return err
	}

	messages, err := h.MessageUsecase.GetIn(c.Request().Context(), req.MessageIDs, optional.From(getRequestUserID(c)))
	if err != nil {
		return herror.InternalServerError(err)
	}
	return c.JSON(http.StatusOK, formatMessages(messages))
}

// GetMessage GET /messages/:messageID
func (h *Handlers) GetMessage(c *echo.Context) error {
	m, err := h.getAccessibleMessage(c)
	if err != nil {
		return err
	}
	return c.JSON(http.StatusOK, formatMessage(m))
}

// PostMessageRequest POST /channels/:channelID/messages等リクエストボディ
type PostMessageRequest struct {
	Content string `json:"content"`
	Embed   bool   `json:"embed" query:"embed"`
	Nonce   string `json:"nonce"`
}

func (r PostMessageRequest) Validate() error {
	return vd.ValidateStruct(&r,
		vd.Field(&r.Content, vd.Required, vd.RuneLength(1, 10000)),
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

	var req PostMessageRequest
	if err := bindAndValidate(c, &req); err != nil {
		return err
	}

	if req.Nonce != "" {
		if !h.NonceManager.NonceChecker(req.Nonce) {
			return herror.BadRequest("this nonce is duplicated")
		}
	}

	// 他人のテキストは編集できない
	if userID != m.UserID {
		return herror.Forbidden("This is not your message")
	}

	if req.Embed {
		req.Content = h.Replacer.Replace(ctx, req.Content)
	}

	if err := h.MessageUsecase.Edit(ctx, m.ID, req.Content); err != nil {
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

	if muid := m.UserID; muid != userID {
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

	if err := h.MessageUsecase.Delete(ctx, m.ID); err != nil {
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
	if m.Pin == nil {
		return herror.NotFound("this message is not pinned")
	}
	return c.JSON(http.StatusOK, formatMessagePin(m.Pin))
}

// CreatePin POST /messages/:messageID/pin
func (h *Handlers) CreatePin(c *echo.Context) error {
	ctx := c.Request().Context()
	m, err := h.getAccessibleMessage(c)
	if err != nil {
		return err
	}
	p, err := h.MessageUsecase.Pin(ctx, m.ID, getRequestUserID(c))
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
	if err := h.MessageUsecase.Unpin(ctx, m.ID, getRequestUserID(c)); err != nil {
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
	return c.JSON(http.StatusOK, m.Stamps)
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
	if _, err := h.MessageUsecase.AddStamps(ctx, m.ID, stampID, userID, req.Count); err != nil {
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
	if err := h.MessageUsecase.RemoveStamps(ctx, m.ID, stampID, userID, q.UserIDs); err != nil {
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

	clips, err := h.Repo.GetMessageClips(c.Request().Context(), userID, m.ID)
	if err != nil {
		return herror.InternalServerError(err)
	}

	return c.JSON(http.StatusOK, formatMessageClips(clips))
}

// GetMessages GET /channels/:channelID/messages
func (h *Handlers) GetMessages(c *echo.Context) error {
	ctx := c.Request().Context()
	channelID := getParamAsUUID(c, consts.ParamChannelID)

	var req MessagesQuery
	if err := bindAndValidate(c, &req); err != nil {
		return err
	}

	result, err := h.MessageUsecase.ListByChannel(ctx, channelID, req.options())
	if err != nil {
		return herror.InternalServerError(err)
	}
	return writeMessages(c, result)
}

// PostMessage POST /channels/:channelID/messages
func (h *Handlers) PostMessage(c *echo.Context) error {
	ctx := c.Request().Context()
	userID := getRequestUserID(c)
	ch := getParamChannel(c)

	var req PostMessageRequest
	if err := bindAndValidate(c, &req); err != nil {
		return err
	}

	if req.Nonce != "" {
		if !h.NonceManager.NonceChecker(req.Nonce) {
			return herror.BadRequest("this nonce is duplicated")
		}
	}

	if req.Embed {
		req.Content = h.Replacer.Replace(ctx, req.Content)
	}

	m, err := h.MessageUsecase.Create(ctx, ch.ID, userID, req.Content)
	if err != nil {
		switch err {
		case message.ErrChannelArchived:
			return herror.BadRequest("this channel has been archived")
		default:
			return herror.InternalServerError(err)
		}
	}
	return c.JSON(http.StatusCreated, formatMessage(m))
}

// GetDirectMessages GET /users/:userId/messages
func (h *Handlers) GetDirectMessages(c *echo.Context) error {
	ctx := c.Request().Context()
	myID := getRequestUserID(c)
	targetID := getParamAsUUID(c, consts.ParamUserID)

	var req MessagesQuery
	if err := bindAndValidate(c, &req); err != nil {
		return err
	}

	// DMチャンネルを取得
	ch, err := h.ChannelUsecase.GetDMChannel(ctx, myID, targetID)
	if err != nil {
		return herror.InternalServerError(err)
	}

	result, err := h.MessageUsecase.ListByChannel(ctx, ch.ID, req.options())
	if err != nil {
		return herror.InternalServerError(err)
	}
	return writeMessages(c, result)
}

// PostDirectMessage POST /users/:userId/messages
func (h *Handlers) PostDirectMessage(c *echo.Context) error {
	ctx := c.Request().Context()
	myID := getRequestUserID(c)
	targetID := getParamAsUUID(c, consts.ParamUserID)

	var req PostMessageRequest
	if err := bindAndValidate(c, &req); err != nil {
		return err
	}

	if req.Nonce != "" {
		if !h.NonceManager.NonceChecker(req.Nonce) {
			return herror.BadRequest("this nonce is duplicated")
		}
	}

	if req.Embed {
		req.Content = h.Replacer.Replace(ctx, req.Content)
	}

	m, err := h.MessageUsecase.CreateDM(ctx, myID, targetID, req.Content)
	if err != nil {
		return herror.InternalServerError(err)
	}
	return c.JSON(http.StatusCreated, formatMessage(m))
}
