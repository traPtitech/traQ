package v3

import (
	"net/http"

	vd "github.com/go-ozzo/ozzo-validation/v4"
	"github.com/labstack/echo/v5"

	"github.com/traPtitech/traQ/router/extension/herror"
	"github.com/traPtitech/traQ/service/message"
	"github.com/traPtitech/traQ/utils"
)

// GetOnlineUsers GET /activity/onlines
func (h *Handlers) GetOnlineUsers(c *echo.Context) error {
	return c.JSON(http.StatusOK, h.OC.GetOnlineUserIDs())
}

// GetActivityTimelineRequest GET /activity/timeline リクエストボディ
type GetActivityTimelineRequest struct {
	Limit      int  `query:"limit"`
	All        bool `query:"all"`
	PerChannel bool `query:"per_channel"`
}

func (r *GetActivityTimelineRequest) Validate() error {
	if r.Limit == 0 {
		r.Limit = 50
	}
	return vd.ValidateStruct(r,
		vd.Field(&r.Limit, vd.Required, vd.Min(1), vd.Max(50)),
	)
}

// GetActivityTimeline GET /activity/timeline
func (h *Handlers) GetActivityTimeline(c *echo.Context) error {
	ctx := c.Request().Context()
	userID := getRequestUserID(c)

	var req GetActivityTimelineRequest
	if err := bindAndValidate(c, &req); err != nil {
		return err
	}

	messages, err := h.MessageManager.ListActivity(ctx, userID, message.ActivityOptions{
		Limit:      req.Limit,
		All:        req.All,
		PerChannel: req.PerChannel,
	})
	if err != nil {
		return herror.InternalServerError(err)
	}

	return c.JSON(http.StatusOK, utils.Map(messages, formatMessageSummary))
}
