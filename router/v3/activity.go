package v3

import (
	"net/http"
	"time"

	vd "github.com/go-ozzo/ozzo-validation/v4"
	"github.com/gofrs/uuid"
	"github.com/labstack/echo/v5"

	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/repository"
	"github.com/traPtitech/traQ/router/extension/herror"
	"github.com/traPtitech/traQ/service/message"
	"github.com/traPtitech/traQ/utils"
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
		return c.JSON(http.StatusOK, utils.Map(timeline.Records(), formatActivityMessage))
	}

	query := repository.ChannelLatestMessagesQuery{
		Limit: req.Limit,
		Since: optional.From(time.Now().Add(-timelineRange)),
	}
	if !req.All {
		query.SubscribedByUser = optional.From(userID)
	}
	messages, err := h.Repo.GetChannelLatestMessages(ctx, query)
	if err != nil {
		return herror.InternalServerError(err)
	}

	return c.JSON(http.StatusOK, utils.Map(messages, formatActivityMessage))
}

type activityMessage struct {
	ID        uuid.UUID `json:"id"`
	UserID    uuid.UUID `json:"userId"`
	ChannelID uuid.UUID `json:"channelId"`
	Content   string    `json:"content"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

func formatActivityMessage(m *model.Message) activityMessage {
	return activityMessage{
		ID:        m.ID,
		UserID:    m.UserID,
		ChannelID: m.ChannelID,
		Content:   m.Text,
		CreatedAt: m.CreatedAt,
		UpdatedAt: m.UpdatedAt,
	}
}
