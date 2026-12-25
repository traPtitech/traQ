package search

import (
	"bytes"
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
		URL:         s.URL,
		APIKey:      "test-key",
		TextTimeout: 5 * time.Second,
		JobTimeout:  time.Minute,
	}), s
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

func TestImageSearchClient_EmbedTextValidation(t *testing.T) {
	t.Parallel()

	var called atomic.Bool
	client, _ := newTestClient(t, func(w http.ResponseWriter, _ *http.Request) {
		called.Store(true)
		w.WriteHeader(http.StatusOK)
	})

	_, err := client.EmbedText(context.Background(), "   \t\n  ")
	require.Error(t, err)

	tooLong := strings.Repeat("あ", maxEmbeddingTextLength+1)
	_, err = client.EmbedText(context.Background(), tooLong)
	require.Error(t, err)
	assert.False(t, called.Load())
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

func TestImageSearchClient_EmbedTextFailsFastWhenRetryAfterExceedsDeadline(t *testing.T) {
	t.Parallel()

	var calls int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		atomic.AddInt32(&calls, 1)
		w.Header().Set("Retry-After", "5")
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	t.Cleanup(s.Close)

	client := NewImageSearchClient(ImageSearchConfig{
		URL:         s.URL,
		TextTimeout: 200 * time.Millisecond,
	})

	start := time.Now()
	_, err := client.EmbedText(context.Background(), "cat")
	elapsed := time.Since(start)

	require.ErrorContains(t, err, "busy")
	assert.Equal(t, int32(1), atomic.LoadInt32(&calls))
	assert.Less(t, elapsed, 150*time.Millisecond)
}

func TestImageSearchClient_EmbedTextReturnsErrorOn504(t *testing.T) {
	t.Parallel()

	client, _ := newTestClient(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusGatewayTimeout)
	})

	_, err := client.EmbedText(context.Background(), "cat")
	require.Error(t, err)
}

func TestParseRetryAfter(t *testing.T) {
	t.Parallel()

	assert.Equal(t, 5*time.Second, parseRetryAfter(""))
	assert.Equal(t, 2*time.Second, parseRetryAfter(" 2 "))
	assert.Equal(t, 5*time.Second, parseRetryAfter("-1"))
	assert.Equal(t, 5*time.Second, parseRetryAfter("not-a-date"))

	past := time.Now().Add(-10 * time.Second).UTC().Format(http.TimeFormat)
	assert.Equal(t, time.Duration(0), parseRetryAfter(past))

	future := time.Now().Add(10 * time.Second).UTC().Format(http.TimeFormat)
	d := parseRetryAfter(future)
	assert.Greater(t, d, 5*time.Second)
	assert.LessOrEqual(t, d, 11*time.Second)
}

func TestImageSearchClient_SubmitImageJob(t *testing.T) {
	t.Parallel()

	t.Run("normal upload", func(t *testing.T) {
		t.Parallel()

		jobID := uuid.Must(uuid.NewV4())
		client, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
			assert.Equal(t, "/v1/embeddings/images", r.URL.Path)
			if assert.NoError(t, r.ParseMultipartForm(1<<20)) {
				file, header, err := r.FormFile("images")
				if assert.NoError(t, err, "missing images field") {
					defer file.Close()
					assert.Equal(t, "image.png", header.Filename)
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
	})

	t.Run("empty filename falls back to image", func(t *testing.T) {
		t.Parallel()

		jobID := uuid.Must(uuid.NewV4())
		client, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
			if assert.NoError(t, r.ParseMultipartForm(1<<20)) {
				file, header, err := r.FormFile("images")
				if assert.NoError(t, err) {
					defer file.Close()
					assert.Equal(t, "image", header.Filename)
				}
			}
			w.WriteHeader(http.StatusAccepted)
			_ = json.NewEncoder(w).Encode(map[string]string{"id": jobID.String()})
		})

		got, err := client.SubmitImageJob(context.Background(), "", "image/png", strings.NewReader("img"), "")
		require.NoError(t, err)
		assert.Equal(t, jobID, got)
	})

	t.Run("control characters in filename still send valid header", func(t *testing.T) {
		t.Parallel()

		jobID := uuid.Must(uuid.NewV4())
		client, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
			if assert.NoError(t, r.ParseMultipartForm(1<<20)) {
				file, header, err := r.FormFile("images")
				if assert.NoError(t, err) {
					defer file.Close()
					assert.NotEmpty(t, header.Filename)
				}
			}
			w.WriteHeader(http.StatusAccepted)
			_ = json.NewEncoder(w).Encode(map[string]string{"id": jobID.String()})
		})

		got, err := client.SubmitImageJob(context.Background(), "bad\r\nname.png", "image/png", strings.NewReader("img"), "")
		require.NoError(t, err)
		assert.Equal(t, jobID, got)
	})

	t.Run("rejects oversized stream before sending", func(t *testing.T) {
		t.Parallel()

		var called atomic.Bool
		client, _ := newTestClient(t, func(w http.ResponseWriter, _ *http.Request) {
			called.Store(true)
			w.WriteHeader(http.StatusAccepted)
		})

		oversized := bytes.NewReader(make([]byte, maxEmbeddingImageSize+1))
		_, err := client.SubmitImageJob(context.Background(), "big.png", "image/png", oversized, "")
		require.ErrorContains(t, err, "exceeds limit")
		assert.False(t, called.Load())
	})
}

func TestImageSearchClient_GetJob(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name       string
		payload    map[string]any
		wantStatus ImageJobStatus
		wantVecLen int
		wantErr    bool
	}{
		{
			name: "completed",
			payload: map[string]any{
				"status": "completed",
				"result": map[string]any{"vector": testVector()},
			},
			wantStatus: ImageJobCompleted,
			wantVecLen: EmbeddingDimension,
		},
		{
			name:       "pending",
			payload:    map[string]any{"status": "pending"},
			wantStatus: ImageJobPending,
		},
		{
			name:       "processing",
			payload:    map[string]any{"status": "processing"},
			wantStatus: ImageJobProcessing,
		},
		{
			name:       "failed",
			payload:    map[string]any{"status": "failed"},
			wantStatus: ImageJobFailed,
		},
		{
			name: "completed without valid vector",
			payload: map[string]any{
				"status": "completed",
				"result": map[string]any{"vector": []float64{0.1}},
			},
			wantErr: true,
		},
		{
			name:    "unknown status",
			payload: map[string]any{"status": "weird"},
			wantErr: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			jobID := uuid.Must(uuid.NewV4())
			client, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
				assert.Equal(t, "/v1/embeddings/jobs/"+jobID.String(), r.URL.Path)
				tc.payload["id"] = jobID.String()
				_ = json.NewEncoder(w).Encode(tc.payload)
			})

			status, vector, err := client.GetJob(context.Background(), jobID)
			if tc.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.wantStatus, status)
			assert.Len(t, vector, tc.wantVecLen)
		})
	}
	t.Run("404 returns errImageJobNotFound", func(t *testing.T) {
		t.Parallel()

		jobID := uuid.Must(uuid.NewV4())
		client, _ := newTestClient(t, func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"message":"job not found"}`))
		})

		_, _, err := client.GetJob(context.Background(), jobID)
		require.ErrorIs(t, err, errImageJobNotFound)
	})
}

func TestImageSearchClient_Available(t *testing.T) {
	t.Parallel()

	assert.False(t, NewImageSearchClient(ImageSearchConfig{}).Available(), "client without URL must be unavailable")
	assert.False(t, NewImageSearchClient(ImageSearchConfig{URL: "   "}).Available(), "client with whitespace-only URL must be unavailable")
	assert.True(t, NewImageSearchClient(ImageSearchConfig{URL: "http://localhost"}).Available(), "client with URL must be available")
}

func TestNullImageSearchClient(t *testing.T) {
	t.Parallel()

	c := NewImageSearchClient(ImageSearchConfig{})
	assert.False(t, c.Available())

	_, err := c.EmbedText(context.Background(), "cat")
	assert.ErrorIs(t, err, ErrImageSearchUnavailable)

	_, err = c.SubmitImageJob(context.Background(), "a.png", "image/png", strings.NewReader("x"), "")
	assert.ErrorIs(t, err, ErrImageSearchUnavailable)

	_, _, err = c.GetJob(context.Background(), uuid.Must(uuid.NewV4()))
	assert.ErrorIs(t, err, ErrImageSearchUnavailable)
}
