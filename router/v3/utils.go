package v3

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	vd "github.com/go-ozzo/ozzo-validation/v4"
	"github.com/gofrs/uuid"
	"github.com/labstack/echo/v5"

	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/router/consts"
	"github.com/traPtitech/traQ/router/extension"
	"github.com/traPtitech/traQ/router/extension/herror"
	"github.com/traPtitech/traQ/service/message"
	"github.com/traPtitech/traQ/utils/optional"
)

// NotImplemented 未実装API. 501 NotImplementedを返す
func NotImplemented(_ *echo.Context) error {
	return echo.NewHTTPError(http.StatusNotImplemented, http.StatusText(http.StatusNotImplemented))
}

// bindAndValidate 構造体iにFormDataまたはJsonをデシリアライズします
func bindAndValidate(c *echo.Context, i interface{}) error {
	return extension.BindAndValidate(c, i)
}

// isTrue 文字列sが"1", "t", "T", "true", "TRUE", "True"の場合にtrueを返す
func isTrue(s string) (b bool) {
	b, _ = strconv.ParseBool(s)
	return
}

// getRequestUser リクエストしてきたユーザーの情報を取得
func getRequestUser(c *echo.Context) model.UserInfo {
	return c.Get(consts.KeyUser).(model.UserInfo)
}

// getRequestUserID リクエストしてきたユーザーUUIDを取得
func getRequestUserID(c *echo.Context) uuid.UUID {
	return getRequestUser(c).GetID()
}

// getParamUser URLの:userIDに対応するユーザー構造体を取得
func getParamUser(c *echo.Context) model.UserInfo {
	return c.Get(consts.KeyParamUser).(model.UserInfo)
}

// getParamWebhook URLの:webhookIDに対応するWebhookを取得
func getParamWebhook(c *echo.Context) model.Webhook {
	return c.Get(consts.KeyParamWebhook).(model.Webhook)
}

// getParamBot URLの:botIDに対応するBotを取得
func getParamBot(c *echo.Context) *model.Bot {
	return c.Get(consts.KeyParamBot).(*model.Bot)
}

// getParamClient URLの:clientIDに対応するOAuth2Clientを取得
func getParamClient(c *echo.Context) *model.OAuth2Client {
	return c.Get(consts.KeyParamClient).(*model.OAuth2Client)
}

// getParamFile URLの:fileIDに対応するFileを取得
func getParamFile(c *echo.Context) model.File {
	return c.Get(consts.KeyParamFile).(model.File)
}

// getParamStamp URLの:stampIDに対応するStampを取得
func getParamStamp(c *echo.Context) *model.Stamp {
	return c.Get(consts.KeyParamStamp).(*model.Stamp)
}

// getParamStampPalette URLの:paletteIDに対応するStampPaletteを取得
func getParamStampPalette(c *echo.Context) *model.StampPalette {
	return c.Get(consts.KeyParamStampPalette).(*model.StampPalette)
}

// getParamChannel URLの:channelIDに対応するChannelを取得
func getParamChannel(c *echo.Context) *model.Channel {
	return c.Get(consts.KeyParamChannel).(*model.Channel)
}

// getAccessibleMessage URLの:messageIDに対応するMessageを取得し、リクエストユーザーがアクセス可能かを確認する
//
// メッセージが存在しない場合と、メッセージのチャンネルにアクセスできない場合はどちらも404を返す。
// :messageIDを扱うハンドラは、IDしか使わない場合でもアクセス権確認のために必ずこれを呼ぶこと。
func (h *Handlers) getAccessibleMessage(c *echo.Context) (message.Message, error) {
	ctx := c.Request().Context()

	id, err := uuid.FromString(c.Param(consts.ParamMessageID))
	if err != nil || id == uuid.Nil {
		return nil, herror.NotFound()
	}

	m, err := h.MessageManager.Get(ctx, id)
	if err != nil {
		if errors.Is(err, message.ErrNotFound) {
			return nil, herror.NotFound()
		}
		return nil, herror.InternalServerError(err)
	}

	ok, err := h.ChannelManager.IsChannelAccessibleToUser(ctx, getRequestUserID(c), m.GetChannelID())
	if err != nil {
		return nil, herror.InternalServerError(err)
	}
	if !ok {
		return nil, herror.NotFound()
	}

	return m, nil
}

// getParamGroup URLの:groupIDに対応するUserGroupを取得
func getParamGroup(c *echo.Context) *model.UserGroup {
	return c.Get(consts.KeyParamGroup).(*model.UserGroup)
}

// getParamAsUUID URLのnameパラメータの文字列をuuid.UUIDとして取得
func getParamAsUUID(c *echo.Context, name string) uuid.UUID {
	return extension.GetRequestParamAsUUID(c, name)
}

// getParamClipFolder URLの:folderIDに対応するClipFolderを取得
func getParamClipFolder(c *echo.Context) *model.ClipFolder {
	return c.Get(consts.KeyParamClipFolder).(*model.ClipFolder)
}

type MessagesQuery struct {
	Limit              int                    `query:"limit"`
	Offset             int                    `query:"offset"`
	Since              optional.Of[time.Time] `query:"since"`
	Until              optional.Of[time.Time] `query:"until"`
	Inclusive          bool                   `query:"inclusive"`
	Order              string                 `query:"order"`
	IncludeAttachments bool                   `query:"include-attachments"`
	IncludeQuotes      bool                   `query:"include-quotes"`
}

func (q *MessagesQuery) bind(c *echo.Context) error {
	return bindAndValidate(c, q)
}

func (q *MessagesQuery) Validate() error {
	if q.Limit == 0 {
		q.Limit = 20
	}
	return vd.ValidateStruct(q,
		vd.Field(&q.Limit, vd.Min(1), vd.Max(200)),
		vd.Field(&q.Offset, vd.Min(0)),
	)
}

func (q *MessagesQuery) convert() message.TimelineQuery {
	return message.TimelineQuery{
		Since:              q.Since,
		Until:              q.Until,
		Inclusive:          q.Inclusive,
		Limit:              q.Limit,
		Offset:             q.Offset,
		Asc:                strings.ToLower(q.Order) == "asc",
		IncludeAttachments: q.IncludeAttachments,
		IncludeQuotes:      q.IncludeQuotes,
	}
}

func (q *MessagesQuery) convertC(cid uuid.UUID) message.TimelineQuery {
	r := q.convert()
	r.Channel = cid
	return r
}

func (q *MessagesQuery) convertU(uid uuid.UUID) message.TimelineQuery {
	r := q.convert()
	r.User = uid
	return r
}

func serveMessages(c *echo.Context, mm message.Manager, query message.TimelineQuery) error {
	ctx := c.Request().Context()
	userID := getRequestUserID(c)
	timeline, err := mm.GetTimeline(ctx, query, userID)
	if err != nil {
		return herror.InternalServerError(err)
	}
	c.Response().Header().Set(consts.HeaderMore, strconv.FormatBool(timeline.HasMore()))
	return c.JSON(http.StatusOK, timeline.Records())
}
