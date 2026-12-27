package v3

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/labstack/echo/v5"
	"github.com/stretchr/testify/assert"
	"go.uber.org/zap"

	"github.com/traPtitech/traQ/repository"
	"github.com/traPtitech/traQ/router/extension"
	"github.com/traPtitech/traQ/service/search"
)

type fakeImageWebhookEngine struct {
	search.Engine
	calledID uuid.UUID
	err      error
}

func (f *fakeImageWebhookEngine) HandleImageWebhook(_ context.Context, jobID uuid.UUID) error {
	f.calledID = jobID
	return f.err
}

func TestHandlers_ImageSearchWebhook(t *testing.T) {
	t.Parallel()

	jobID := uuid.Must(uuid.NewV4())
	oversizedBody := `{"id":"` + jobID.String() + `","status":"completed","pad":"` + strings.Repeat("a", imageSearchWebhookMaxBodyBytes) + `"}`

	tests := []struct {
		name       string
		body       string
		chunked    bool
		engineErr  error
		wantStatus int
		wantCalled bool
	}{
		{"completed", `{"id":"` + jobID.String() + `","status":"completed"}`, false, nil, http.StatusNoContent, true},
		{"failed", `{"id":"` + jobID.String() + `","status":"failed"}`, false, nil, http.StatusNoContent, true},
		{"not found error is ignored", `{"id":"` + jobID.String() + `","status":"completed"}`, false, repository.ErrNotFound, http.StatusNoContent, true},
		{"unexpected engine error is ignored", `{"id":"` + jobID.String() + `","status":"completed"}`, false, errors.New("boom"), http.StatusNoContent, true},
		{"chunked request without Content-Length", `{"id":"` + jobID.String() + `","status":"completed"}`, true, nil, http.StatusNoContent, true},
		{"nil uuid", `{"id":"00000000-0000-0000-0000-000000000000","status":"completed"}`, false, nil, http.StatusBadRequest, false},
		{"missing id", `{"status":"completed"}`, false, nil, http.StatusBadRequest, false},
		{"invalid status pending", `{"id":"` + jobID.String() + `","status":"pending"}`, false, nil, http.StatusBadRequest, false},
		{"empty status", `{"id":"` + jobID.String() + `","status":""}`, false, nil, http.StatusBadRequest, false},
		{"malformed json", `{`, false, nil, http.StatusBadRequest, false},
		{"oversized body", oversizedBody, false, nil, http.StatusRequestEntityTooLarge, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			engine := &fakeImageWebhookEngine{err: tt.engineErr}
			h := &Handlers{SearchEngine: engine, Logger: zap.NewNop()}

			e := echo.New()
			e.JSONSerializer = extension.JSONSerializer{}
			e.HTTPErrorHandler = extension.ErrorHandler(zap.NewNop())

			req := httptest.NewRequest(http.MethodPost, "/api/v3/search/image-webhook", strings.NewReader(tt.body))
			req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationJSON)
			if tt.chunked {
				req.ContentLength = -1
				req.Header.Del(echo.HeaderContentLength)
			}
			rec := httptest.NewRecorder()
			c := e.NewContext(req, rec)

			err := h.ImageSearchWebhook(c)
			if tt.wantStatus == http.StatusNoContent {
				if assert.NoError(t, err) {
					assert.Equal(t, tt.wantStatus, rec.Code)
				}
			} else if assert.Error(t, err) {
				e.HTTPErrorHandler(c, err)
				assert.Equal(t, tt.wantStatus, rec.Code)
			}
			assert.Equal(t, tt.wantCalled, engine.calledID == jobID)
		})
	}
}
