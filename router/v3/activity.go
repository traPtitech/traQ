package v3

import (
	"net/http"
	"time"

	vd "github.com/go-ozzo/ozzo-validation/v4"
	"github.com/labstack/echo/v5"

	"github.com/traPtitech/traQ/router/extension/herror"
	"github.com/traPtitech/traQ/service/message"
	"github.com/traPtitech/traQ/utils/optional"
)

const (
	// timelineRange activityは直近7日間のメッセージのみを表示
	timelineRange = 7 * 24 * time.Hour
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

	if !req.PerChannel {
		query := message.TimelineQuery{
			Since:          optional.From(time.Now().Add(-timelineRange)),
			Limit:          req.Limit,
			ExcludeDMs:     true,
			DisablePreload: true,
		}
		if !req.All {
			query.ChannelsSubscribedByUser = userID
		}

		timeline, err := h.MessageManager.GetTimeline(ctx, query)
		if err != nil {
			return herror.InternalServerError(err)
		}
		return c.JSON(http.StatusOK, timeline.Records())
	}

	query := message.ChannelLatestMessagesQuery{
		Limit: req.Limit,
		Since: optional.From(time.Now().Add(-timelineRange)),
	}
	if !req.All {
		query.SubscribedByUser = optional.From(userID)
	}
	messages, err := h.MessageManager.GetChannelLatestMessages(ctx, query)
	if err != nil {
		return herror.InternalServerError(err)
	}

	return c.JSON(http.StatusOK, messages)
}
