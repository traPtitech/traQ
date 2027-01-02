package v3

import (
	"context"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	vd "github.com/go-ozzo/ozzo-validation/v4"
	"github.com/gofrs/uuid"
	"github.com/labstack/echo/v5"

	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/router/consts"
	"github.com/traPtitech/traQ/router/extension/herror"
	"github.com/traPtitech/traQ/router/utils"
	"github.com/traPtitech/traQ/service/channel"
	"github.com/traPtitech/traQ/service/file"
	"github.com/traPtitech/traQ/service/message"
	"github.com/traPtitech/traQ/service/rbac/permission"
	"github.com/traPtitech/traQ/service/webhook"
	hmacutil "github.com/traPtitech/traQ/utils/hmac"
	"github.com/traPtitech/traQ/utils/optional"
	"github.com/traPtitech/traQ/utils/validator"
)

// GetWebhooks GET /webhooks
func (h *Handlers) GetWebhooks(c *echo.Context) error {
	user := getRequestUser(c)

	var (
		list []model.Webhook
		err  error
	)
	if isTrue(c.QueryParam("all")) && h.RBAC.IsGranted(user.GetRole(), permission.AccessOthersWebhook) {
		list, err = h.WebhookUsecase.List(c.Request().Context())
	} else {
		list, err = h.WebhookUsecase.ListByCreator(c.Request().Context(), user.GetID())
	}
	if err != nil {
		return herror.InternalServerError(err)
	}

	return c.JSON(http.StatusOK, formatWebhooks(list))
}

// GetWebhookIcon GET /webhooks/:webhookID/icon
func (h *Handlers) GetWebhookIcon(c *echo.Context) error {
	w := getParamWebhook(c)

	// ユーザー取得
	user, err := h.Users.Get(c.Request().Context(), w.GetBotUserID())
	if err != nil {
		return herror.InternalServerError(err)
	}

	return utils.ServeUserIcon(c, h.FileUsecase, user)
}

// ChangeWebhookIcon PUT /webhooks/:webhookID/icon
func (h *Handlers) ChangeWebhookIcon(c *echo.Context) error {
	return utils.ChangeUserIcon(h.Imaging, c, h.Users, h.FileUsecase, getParamWebhook(c).GetBotUserID())
}

// PostWebhooksRequest POST /webhooks リクエストボディ
type PostWebhooksRequest struct {
	Name        string    `json:"name"`
	Description string    `json:"description"`
	ChannelID   uuid.UUID `json:"channelId"`
	Secret      string    `json:"secret"`
}

func (r PostWebhooksRequest) ValidateWithContext(ctx context.Context) error {
	return vd.ValidateStructWithContext(ctx, &r,
		vd.Field(&r.Name, vd.Required, vd.RuneLength(1, 32)),
		vd.Field(&r.Description, vd.Required, vd.RuneLength(1, 1000)),
		vd.Field(&r.ChannelID, vd.Required, validator.NotNilUUID, utils.IsPublicOrThreadChannelID),
		vd.Field(&r.Secret, vd.RuneLength(0, 50)),
	)
}

// CreateWebhook POST /webhooks
func (h *Handlers) CreateWebhook(c *echo.Context) error {
	userID := getRequestUserID(c)

	var req PostWebhooksRequest
	if err := bindAndValidate(c, &req); err != nil {
		return err
	}

	iconFileID, err := file.GenerateIconFile(c.Request().Context(), h.FileUsecase, req.Name)
	if err != nil {
		return herror.InternalServerError(err)
	}

	w, err := h.WebhookUsecase.Create(c.Request().Context(), webhook.CreateArgs{
		Name:        req.Name,
		Description: req.Description,
		ChannelID:   req.ChannelID,
		IconFileID:  iconFileID,
		CreatorID:   userID,
		Secret:      req.Secret,
	})
	if err != nil {
		switch err.(type) {
		case *webhook.InvalidArgumentError:
			return herror.BadRequest(err)
		default:
			return herror.InternalServerError(err)
		}
	}

	return c.JSON(http.StatusCreated, formatWebhook(w))
}

// GetWebhook GET /webhooks/:webhookID
func (h *Handlers) GetWebhook(c *echo.Context) error {
	w := getParamWebhook(c)
	return c.JSON(http.StatusOK, formatWebhook(w))
}

// PatchWebhookRequest PATCH /webhooks/:webhookID リクエストボディ
type PatchWebhookRequest struct {
	Name        optional.Of[string]    `json:"name"`
	Description optional.Of[string]    `json:"description"`
	ChannelID   optional.Of[uuid.UUID] `json:"channelId"`
	Secret      optional.Of[string]    `json:"secret"`
	OwnerID     optional.Of[uuid.UUID] `json:"ownerId"`
}

func (r PatchWebhookRequest) ValidateWithContext(ctx context.Context) error {
	return vd.ValidateStructWithContext(ctx, &r,
		vd.Field(&r.Name, validator.RequiredIfValid, vd.RuneLength(1, 32)),
		vd.Field(&r.Description, validator.RequiredIfValid, vd.RuneLength(1, 1000)),
		vd.Field(&r.ChannelID, validator.NotNilUUID, utils.IsPublicOrThreadChannelID),
		vd.Field(&r.Secret, vd.RuneLength(0, 50)),
		vd.Field(&r.OwnerID, validator.NotNilUUID, utils.IsActiveHumanUserID),
	)
}

// EditWebhook PATCH /webhooks/:webhookID
func (h *Handlers) EditWebhook(c *echo.Context) error {
	w := getParamWebhook(c)

	var req PatchWebhookRequest
	if err := bindAndValidate(c, &req); err != nil {
		return err
	}

	args := webhook.UpdateArgs{
		Name:        req.Name,
		Description: req.Description,
		ChannelID:   req.ChannelID,
		Secret:      req.Secret,
		CreatorID:   req.OwnerID,
	}
	if err := h.WebhookUsecase.Update(c.Request().Context(), w.GetID(), args); err != nil {
		switch err.(type) {
		case *webhook.InvalidArgumentError:
			return herror.BadRequest(err)
		default:
			return herror.InternalServerError(err)
		}
	}
	return c.NoContent(http.StatusNoContent)
}

// PostWebhook POST /webhooks/:webhookID
func (h *Handlers) PostWebhook(c *echo.Context) error {
	ctx := c.Request().Context()
	w := getParamWebhook(c)
	channelID := w.GetChannelID()

	// text/plainのみ受け付ける
	switch strings.ToLower(c.Request().Header.Get(echo.HeaderContentType)) {
	case echo.MIMETextPlain, strings.ToLower(echo.MIMETextPlainCharsetUTF8):
		break
	default:
		return echo.NewHTTPError(http.StatusUnsupportedMediaType, http.StatusText(http.StatusUnsupportedMediaType))
	}

	body, err := io.ReadAll(c.Request().Body)
	if err != nil {
		return herror.InternalServerError(err)
	}
	if len(body) == 0 {
		return herror.BadRequest("empty body")
	}

	// Webhookシークレット確認
	if len(w.GetSecret()) > 0 {
		sig, _ := hex.DecodeString(c.Request().Header.Get(consts.HeaderSignature))
		if len(sig) == 0 {
			return herror.BadRequest("missing X-TRAQ-Signature header")
		}
		if subtle.ConstantTimeCompare(hmacutil.SHA1(body, w.GetSecret()), sig) != 1 {
			return herror.BadRequest("X-TRAQ-Signature is wrong")
		}
	}

	// 投稿先チャンネル変更
	if cid := c.Request().Header.Get(consts.HeaderChannelID); len(cid) > 0 {
		id, err := uuid.FromString(cid)
		if err != nil {
			return herror.BadRequest(fmt.Sprintf("invalid %s header", consts.HeaderChannelID))
		}
		channelID = id
	}

	// 投稿先チャンネルの存在確認
	ch, err := h.ChannelUsecase.GetChannel(ctx, channelID)
	if err != nil {
		switch {
		case errors.Is(err, channel.ErrChannelNotFound):
			return herror.NotFound("channel not found")
		default:
			return herror.InternalServerError(err)
		}
	}
	if ch.IsDMChannel() {
		return herror.NotFound("channel not found")
	}

	// 埋め込み変換
	if isTrue(c.QueryParam("embed")) {
		body = []byte(h.Replacer.Replace(ctx, string(body)))
	}

	// メッセージ投稿
	if _, err := h.MessageUsecase.Create(ctx, channelID, w.GetBotUserID(), string(body)); err != nil {
		switch {
		case errors.Is(err, message.ErrChannelArchived):
			return herror.BadRequest("the channel has been archived")
		default:
			return herror.InternalServerError(err)
		}
	}

	return c.NoContent(http.StatusNoContent)
}

// DeleteWebhook DELETE /webhooks/:webhookID
func (h *Handlers) DeleteWebhook(c *echo.Context) error {
	w := getParamWebhook(c)

	if err := h.WebhookUsecase.Delete(c.Request().Context(), w.GetID()); err != nil {
		return herror.InternalServerError(err)
	}

	return c.NoContent(http.StatusNoContent)
}

// GetWebhookMessages GET /webhooks/:webhookID/messages
func (h *Handlers) GetWebhookMessages(c *echo.Context) error {
	w := getParamWebhook(c)

	var req MessagesQuery
	if err := bindAndValidate(c, &req); err != nil {
		return err
	}

	result, err := h.MessageUsecase.ListByWebhook(c.Request().Context(), w, req.options())
	if err != nil {
		return herror.InternalServerError(err)
	}
	return writeMessages(c, result)
}

// DeleteWebhookMessage DELETE /webhooks/:webhookID/messages/:messageID
func (h *Handlers) DeleteWebhookMessage(c *echo.Context) error {
	w := getParamWebhook(c)
	m, err := h.getAccessibleMessage(c)
	if err != nil {
		return err
	}
	if w.GetBotUserID() != m.UserID {
		return herror.Forbidden("you are not allowed to delete this message")
	}

	if err := h.MessageUsecase.Delete(c.Request().Context(), m.ID); err != nil {
		switch {
		case errors.Is(err, message.ErrChannelArchived):
			return herror.BadRequest("the channel of this message has been archived")
		default:
			return herror.InternalServerError(err)
		}
	}

	return c.NoContent(http.StatusNoContent)
}
