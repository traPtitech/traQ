package v3

import (
	"fmt"
	"net/http"

	vd "github.com/go-ozzo/ozzo-validation/v4"
	"github.com/gofrs/uuid"
	"github.com/labstack/echo/v5"

	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/router/consts"
	"github.com/traPtitech/traQ/router/extension/herror"
	"github.com/traPtitech/traQ/service/tag"
)

// GetUserTags GET /users/:userID/tags
func (h *Handlers) GetUserTags(c *echo.Context) error {
	return h.serveUserTags(c, getParamAsUUID(c, consts.ParamUserID))
}

// GetMyUserTags GET /users/me/tags
func (h *Handlers) GetMyUserTags(c *echo.Context) error {
	return h.serveUserTags(c, getRequestUserID(c))
}

// serveUserTags 指定したユーザーのタグ一覧をレスポンスとして返す
func (h *Handlers) serveUserTags(c *echo.Context, userID uuid.UUID) error {
	tags, err := h.Tags.ListByUser(c.Request().Context(), userID)
	if err != nil {
		return herror.InternalServerError(err)
	}
	return c.JSON(http.StatusOK, formatUserTags(tags))
}

// PostUserTagRequest POST /users/:userID/tags リクエストボディ
type PostUserTagRequest struct {
	Tag string `json:"tag"`
}

func (r PostUserTagRequest) Validate() error {
	return vd.ValidateStruct(&r,
		vd.Field(&r.Tag, vd.Required, vd.RuneLength(1, 30)),
	)
}

// AddUserTag POST /users/:userID/tags
func (h *Handlers) AddUserTag(c *echo.Context) error {
	if getParamUser(c).GetUserType() == model.UserTypeWebhook {
		return herror.Forbidden("tags cannot be added to webhook user")
	}
	return h.addUserTags(c, getParamAsUUID(c, consts.ParamUserID))
}

// AddMyUserTag POST /users/me/tags
func (h *Handlers) AddMyUserTag(c *echo.Context) error {
	return h.addUserTags(c, getRequestUserID(c))
}

// addUserTags 指定したユーザーにタグを追加するハンドラ
func (h *Handlers) addUserTags(c *echo.Context, userID uuid.UUID) error {
	var req PostUserTagRequest
	if err := bindAndValidate(c, &req); err != nil {
		return err
	}

	ut, err := h.Tags.Add(c.Request().Context(), userID, req.Tag)
	if err == tag.ErrAlreadyExists {
		return c.NoContent(http.StatusConflict)
	}
	if err != nil {
		return herror.InternalServerError(err)
	}

	return c.JSON(http.StatusCreated, formatUserTag(ut))
}

// PatchUserTagRequest PATCH /users/:userID/tags/:tagID リクエストボディ
type PatchUserTagRequest struct {
	IsLocked bool `json:"isLocked"`
}

// EditUserTag PATCH /users/:userID/tags/:tagID
func (h *Handlers) EditUserTag(c *echo.Context) error {
	me := getRequestUserID(c)
	userID := getParamAsUUID(c, consts.ParamUserID)

	// 他人のロックは変更不可
	if me != userID {
		return herror.Forbidden(fmt.Sprintf("you are not user (%s)", userID))
	}

	var req PatchUserTagRequest
	if err := bindAndValidate(c, &req); err != nil {
		return err
	}

	tagID := getParamAsUUID(c, consts.ParamTagID)

	// 更新
	if err := h.Tags.ChangeLock(c.Request().Context(), userID, tagID, req.IsLocked); err != nil {
		switch err {
		case tag.ErrNotFound:
			return herror.NotFound()
		default:
			return herror.InternalServerError(err)
		}
	}

	return c.NoContent(http.StatusNoContent)
}

// EditMyUserTag PATCH /users/me/tags/:tagID
func (h *Handlers) EditMyUserTag(c *echo.Context) error {
	var req PatchUserTagRequest
	if err := bindAndValidate(c, &req); err != nil {
		return err
	}

	userID := getRequestUserID(c)
	tagID := getParamAsUUID(c, consts.ParamTagID)

	// 更新
	if err := h.Tags.ChangeLock(c.Request().Context(), userID, tagID, req.IsLocked); err != nil {
		switch err {
		case tag.ErrNotFound:
			return herror.NotFound()
		default:
			return herror.InternalServerError(err)
		}
	}

	return c.NoContent(http.StatusNoContent)
}

// RemoveUserTag DELETE /users/:userID/tags/:tagID
func (h *Handlers) RemoveUserTag(c *echo.Context) error {
	return h.removeUserTag(c, getParamAsUUID(c, consts.ParamUserID))
}

// RemoveMyUserTag DELETE /users/me/tags/:tagID
func (h *Handlers) RemoveMyUserTag(c *echo.Context) error {
	return h.removeUserTag(c, getRequestUserID(c))
}

// removeUserTag 指定したユーザーからタグを削除するハンドラ
func (h *Handlers) removeUserTag(c *echo.Context, userID uuid.UUID) error {
	tagID := getParamAsUUID(c, consts.ParamTagID)

	if err := h.Tags.Remove(c.Request().Context(), userID, tagID); err != nil {
		if err == tag.ErrLocked {
			return herror.Forbidden("this tag is locked")
		}
		return herror.InternalServerError(err)
	}

	return c.NoContent(http.StatusNoContent)
}

// GetTag GET /tags/:tagID
func (h *Handlers) GetTag(c *echo.Context) error {
	tagID := getParamAsUUID(c, consts.ParamTagID)

	t, users, err := h.Tags.GetWithUsers(c.Request().Context(), tagID)
	if err != nil {
		switch err {
		case tag.ErrNotFound:
			return herror.NotFound()
		default:
			return herror.InternalServerError(err)
		}
	}

	return c.JSON(http.StatusOK, map[string]any{
		"id":    t.ID,
		"tag":   t.Name,
		"users": users,
	})
}
