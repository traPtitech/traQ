package search

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

func testVector() []float64 {
	v := make([]float64, EmbeddingDimension)
	for i := range v {
		v[i] = float64(i) / float64(EmbeddingDimension)
	}
	return v
}

func newTestClient(t *testing.T, handler http.HandlerFunc) (ImageSearchClient, *httptest.Server) {
	t.Helper()
	s := httptest.NewServer(handler)
	t.Cleanup(s.Close)
	return NewImageSearchClient(ImageSearchConfig{
		URL:             s.URL,
		APIKey:          "test-key",
		TextTimeout:     5 * time.Second,
		JobPollInterval: 10 * time.Millisecond,
		JobTimeout:      time.Minute,
	}, zap.NewNop()), s
}

func TestImageSearchClient_EmbedText(t *testing.T) {
	t.Parallel()

	client, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/v1/embeddings/text", r.URL.Path)
		assert.Equal(t, "Bearer test-key", r.Header.Get("Authorization"))
		var req struct {
			Text string `json:"text"`
		}
		if assert.NoError(t, json.NewDecoder(r.Body).Decode(&req)) {
			assert.Equal(t, "猫", req.Text)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"vector": testVector()})
	})

	vector, err := client.EmbedText(context.Background(), "  猫  ")
	require.NoError(t, err)
	assert.Len(t, vector, EmbeddingDimension)
}

func TestImageSearchClient_EmbedTextRetriesOn503(t *testing.T) {
	t.Parallel()

	var calls int32
	client, _ := newTestClient(t, func(w http.ResponseWriter, _ *http.Request) {
		if atomic.AddInt32(&calls, 1) == 1 {
			w.Header().Set("Retry-After", "0")
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"vector": testVector()})
	})

	_, err := client.EmbedText(context.Background(), "cat")
	require.NoError(t, err)
	assert.Equal(t, int32(2), atomic.LoadInt32(&calls))
}

func TestImageSearchClient_EmbedTextReturnsErrorOn504(t *testing.T) {
	t.Parallel()

	client, _ := newTestClient(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusGatewayTimeout)
	})

	_, err := client.EmbedText(context.Background(), "cat")
	require.Error(t, err)
}

func TestImageSearchClient_SubmitImageJob(t *testing.T) {
	t.Parallel()

	jobID := uuid.Must(uuid.NewV4())
	client, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/v1/embeddings/images", r.URL.Path)
		if assert.NoError(t, r.ParseMultipartForm(1<<20)) {
			file, _, err := r.FormFile("images")
			if assert.NoError(t, err, "missing images field") {
				defer file.Close()
				body, _ := io.ReadAll(file)
				assert.Equal(t, "image-bytes", string(body))
			}
			assert.Equal(t, "https://example.com/webhook", r.FormValue("webhook_url"))
		}
		w.WriteHeader(http.StatusAccepted)
		_ = json.NewEncoder(w).Encode(map[string]string{"id": jobID.String()})
	})

	got, err := client.SubmitImageJob(context.Background(), "image.png", "image/png", strings.NewReader("image-bytes"), "https://example.com/webhook")
	require.NoError(t, err)
	assert.Equal(t, jobID, got)
}

func TestImageSearchClient_GetJob(t *testing.T) {
	t.Parallel()

	jobID := uuid.Must(uuid.NewV4())
	client, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/v1/embeddings/jobs/"+jobID.String(), r.URL.Path)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id":     jobID.String(),
			"status": "completed",
			"result": map[string]any{"vector": testVector()},
		})
	})

	status, vector, err := client.GetJob(context.Background(), jobID)
	require.NoError(t, err)
	assert.Equal(t, ImageJobCompleted, status)
	assert.Len(t, vector, EmbeddingDimension)
}

func TestImageSearchClient_Available(t *testing.T) {
	t.Parallel()

	assert.False(t, NewImageSearchClient(ImageSearchConfig{}, zap.NewNop()).Available(), "client without URL must be unavailable")
	assert.True(t, NewImageSearchClient(ImageSearchConfig{URL: "http://localhost"}, zap.NewNop()).Available(), "client with URL must be available")
}
