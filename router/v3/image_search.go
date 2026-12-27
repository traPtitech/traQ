package v3

import (
	"errors"
	"net/http"

	vd "github.com/go-ozzo/ozzo-validation/v4"
	"github.com/gofrs/uuid"
	"github.com/labstack/echo/v5"
	"go.uber.org/zap"

	"github.com/traPtitech/traQ/repository"
	"github.com/traPtitech/traQ/service/search"
	"github.com/traPtitech/traQ/utils/validator"
)

const imageSearchWebhookMaxBodyBytes = 64 << 10

type imageSearchWebhookRequest struct {
	ID     uuid.UUID `json:"id"`
	Status string    `json:"status"`
}

func (r imageSearchWebhookRequest) Validate() error {
	return vd.ValidateStruct(&r,
		vd.Field(&r.ID, validator.NotNilUUID),
		vd.Field(&r.Status, vd.Required, vd.In(string(search.EmbeddingJobCompleted), string(search.EmbeddingJobFailed))),
	)
}

// ImageSearchWebhook POST /search/image-webhook
func (h *Handlers) ImageSearchWebhook(c *echo.Context) error {
	c.Request().Body = http.MaxBytesReader(c.Response(), c.Request().Body, imageSearchWebhookMaxBodyBytes)

	var req imageSearchWebhookRequest
	if err := bindAndValidate(c, &req); err != nil {
		var maxBytesErr *http.MaxBytesError
		if errors.As(err, &maxBytesErr) {
			return echo.NewHTTPError(http.StatusRequestEntityTooLarge, "request body is too large")
		}
		return err
	}

	if err := h.SearchEngine.HandleImageWebhook(c.Request().Context(), req.ID); err != nil {
		// 通知元には常に204を返し、再送ループを避ける
		if errors.Is(err, repository.ErrNotFound) {
			h.L(c).Debug("ignored unknown image search webhook job", zap.Stringer("jobID", req.ID))
		} else {
			h.L(c).Warn("failed to handle image search webhook", zap.Stringer("jobID", req.ID), zap.Error(err))
		}
	}

	return c.NoContent(http.StatusNoContent)
}
