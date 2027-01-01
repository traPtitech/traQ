package search

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/repository"
)

func TestImageJobHandler_CompleteImageJob_DocumentMissing(t *testing.T) {
	t.Parallel()

	jobID := uuid.Must(uuid.NewV4())
	messageID := uuid.Must(uuid.NewV4())
	fileID := uuid.Must(uuid.NewV4())
	repo := newSearchTestRepositoryWithJobs(&model.ImageEmbeddingJob{
		JobID:     jobID,
		MessageID: messageID,
		FileID:    fileID,
		Status:    model.ImageEmbeddingJobProcessing,
	})
	client := newSearchTestESClient(t, func(req *http.Request) (*http.Response, error) {
		assert.Equal(t, http.MethodPost, req.Method)
		assert.Equal(t, "/traq_message/_update/"+messageID.String(), req.URL.Path)
		return searchTestResponse(http.StatusNotFound, `{"error":{"type":"document_missing_exception","reason":"[traq_message][id]: document missing"},"status":404}`), nil
	})
	h := &imageJobHandler{client: client, repo: repo, l: zap.NewNop()}

	err := h.completeImageJob(t.Context(), jobID, []float64{0.1, 0.2})
	assert.NoError(t, err)
	assert.Equal(t, model.ImageEmbeddingJobCompleted, repo.jobs[jobID].Status)
}

func TestImageJobHandler_CompleteImageJob_ESUpdateError(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name       string
		statusCode int
		body       string
	}{
		{"index not found", http.StatusNotFound, `{"error":{"type":"index_not_found_exception"},"status":404}`},
		{"server error", http.StatusInternalServerError, `{"error":{"type":"internal_server_error"},"status":500}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			jobID := uuid.Must(uuid.NewV4())
			repo := newSearchTestRepositoryWithJobs(&model.ImageEmbeddingJob{
				JobID:     jobID,
				MessageID: uuid.Must(uuid.NewV4()),
				FileID:    uuid.Must(uuid.NewV4()),
				Status:    model.ImageEmbeddingJobProcessing,
			})
			client := newSearchTestESClient(t, func(*http.Request) (*http.Response, error) {
				return searchTestResponse(tc.statusCode, tc.body), nil
			})
			h := &imageJobHandler{client: client, repo: repo, l: zap.NewNop()}

			err := h.completeImageJob(t.Context(), jobID, []float64{0.1, 0.2})
			assert.Error(t, err)
			assert.Equal(t, model.ImageEmbeddingJobProcessing, repo.jobs[jobID].Status)
		})
	}
}

func TestImageJobHandler_CompleteImageJob_AlreadyFinished(t *testing.T) {
	t.Parallel()

	for _, status := range []model.ImageEmbeddingJobStatus{model.ImageEmbeddingJobCompleted, model.ImageEmbeddingJobFailed} {
		t.Run(string(status), func(t *testing.T) {
			t.Parallel()

			jobID := uuid.Must(uuid.NewV4())
			repo := newSearchTestRepositoryWithJobs(&model.ImageEmbeddingJob{
				JobID:  jobID,
				Status: status,
			})
			var esCalled atomic.Bool
			client := newSearchTestESClient(t, func(*http.Request) (*http.Response, error) {
				esCalled.Store(true)
				return searchTestResponse(http.StatusOK, `{}`), nil
			})
			h := &imageJobHandler{client: client, repo: repo, l: zap.NewNop()}

			assert.NoError(t, h.completeImageJob(t.Context(), jobID, []float64{0.1}))
			assert.False(t, esCalled.Load())
			assert.Equal(t, status, repo.jobs[jobID].Status)
		})
	}
}

func TestImageJobHandler_ApplyImageVector_RetryOnConflict(t *testing.T) {
	t.Parallel()

	jobID := uuid.Must(uuid.NewV4())
	messageID := uuid.Must(uuid.NewV4())
	fileID := uuid.Must(uuid.NewV4())
	job := &model.ImageEmbeddingJob{
		JobID:     jobID,
		MessageID: messageID,
		FileID:    fileID,
		Status:    model.ImageEmbeddingJobProcessing,
	}

	var gotQuery string
	var gotBody map[string]any
	client := newSearchTestESClient(t, func(req *http.Request) (*http.Response, error) {
		assert.Equal(t, "/traq_message/_update/"+messageID.String(), req.URL.Path)
		gotQuery = req.URL.RawQuery
		require.NoError(t, json.NewDecoder(req.Body).Decode(&gotBody))
		return searchTestResponse(http.StatusOK, `{"result":"updated"}`), nil
	})
	h := &imageJobHandler{client: client, l: zap.NewNop()}

	if assert.NoError(t, h.applyImageVector(t.Context(), job, []float64{0.1, 0.2})) {
		assert.Equal(t, "retry_on_conflict=3", gotQuery)

		script := gotBody["script"].(map[string]any)
		assert.Equal(t, "painless", script["lang"])
		params := script["params"].(map[string]any)
		entry := params["entry"].(map[string]any)
		assert.Equal(t, jobID.String(), entry["jobId"])
		assert.Equal(t, fileID.String(), entry["fileId"])
		assert.Equal(t, []any{0.1, 0.2}, entry["vector"])
	}
}

func TestImageJobHandler_ReconcileImageJobs(t *testing.T) {
	t.Parallel()

	t.Run("fails after timeout", func(t *testing.T) {
		t.Parallel()

		for _, tc := range []struct {
			name      string
			createdAt time.Time
			want      model.ImageEmbeddingJobStatus
		}{
			{"timed out job is marked failed", time.Now().Add(-7 * time.Hour), model.ImageEmbeddingJobFailed},
			{"recent job stays pending", time.Now(), model.ImageEmbeddingJobPending},
		} {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()

				jobID := uuid.Must(uuid.NewV4())
				repo := newSearchTestRepositoryWithJobs(&model.ImageEmbeddingJob{
					JobID:     jobID,
					MessageID: uuid.Must(uuid.NewV4()),
					FileID:    uuid.Must(uuid.NewV4()),
					Status:    model.ImageEmbeddingJobPending,
					CreatedAt: tc.createdAt,
				})
				client := newSearchTestESClient(t, func(*http.Request) (*http.Response, error) {
					return searchTestResponse(http.StatusInternalServerError, `{"error":{"type":"internal_server_error"},"status":500}`), nil
				})
				h := &imageJobHandler{
					client: client,
					repo:   repo,
					l:      zap.NewNop(),
					embeddingClient: &searchTestEmbeddingClient{
						available: true,
						status:    EmbeddingJobCompleted,
						vector:    []float64{0.1, 0.2},
					},
					imageConfig: ImageSearchConfig{JobTimeout: 6 * time.Hour},
				}

				assert.NoError(t, h.reconcileImageJobs(t.Context()))
				assert.Equal(t, tc.want, repo.jobs[jobID].Status)
			})
		}
	})

	t.Run("cancelled context does not mark stale job failed", func(t *testing.T) {
		t.Parallel()

		jobID := uuid.Must(uuid.NewV4())
		repo := newSearchTestRepositoryWithJobs(&model.ImageEmbeddingJob{
			JobID:     jobID,
			MessageID: uuid.Must(uuid.NewV4()),
			FileID:    uuid.Must(uuid.NewV4()),
			Status:    model.ImageEmbeddingJobPending,
			CreatedAt: time.Now().Add(-7 * time.Hour),
		})
		ctx, cancel := context.WithCancel(t.Context())
		h := &imageJobHandler{
			repo: repo,
			l:    zap.NewNop(),
			embeddingClient: &searchTestEmbeddingClient{
				available: true,
				getJobFn: func(context.Context, uuid.UUID) (EmbeddingJobStatus, []float64, error) {
					cancel()
					return "", nil, context.Canceled
				},
			},
			imageConfig: ImageSearchConfig{JobTimeout: 6 * time.Hour},
		}

		err := h.reconcileImageJobs(ctx)
		assert.ErrorIs(t, err, context.Canceled)
		assert.Equal(t, model.ImageEmbeddingJobPending, repo.jobs[jobID].Status)
	})

	t.Run("marks 404 job failed immediately", func(t *testing.T) {
		t.Parallel()

		jobID := uuid.Must(uuid.NewV4())
		repo := newSearchTestRepositoryWithJobs(&model.ImageEmbeddingJob{
			JobID:     jobID,
			MessageID: uuid.Must(uuid.NewV4()),
			FileID:    uuid.Must(uuid.NewV4()),
			Status:    model.ImageEmbeddingJobPending,
			CreatedAt: time.Now(),
		})
		h := &imageJobHandler{
			repo: repo,
			l:    zap.NewNop(),
			embeddingClient: &searchTestEmbeddingClient{
				available: true,
				getJobFn: func(context.Context, uuid.UUID) (EmbeddingJobStatus, []float64, error) {
					return "", nil, fmt.Errorf("%w: missing", errEmbeddingJobNotFound)
				},
			},
			imageConfig: ImageSearchConfig{JobTimeout: 6 * time.Hour},
		}

		assert.NoError(t, h.reconcileImageJobs(t.Context()))
		assert.Equal(t, model.ImageEmbeddingJobFailed, repo.jobs[jobID].Status)
	})

	t.Run("stops calling GetJob after consecutive transient errors while still expiring stale jobs", func(t *testing.T) {
		t.Parallel()

		jobs := make([]*model.ImageEmbeddingJob, 0, maxReconcileConsecutiveErrors+2)
		for range maxReconcileConsecutiveErrors + 2 {
			jobs = append(jobs, &model.ImageEmbeddingJob{
				JobID:     uuid.Must(uuid.NewV4()),
				MessageID: uuid.Must(uuid.NewV4()),
				FileID:    uuid.Must(uuid.NewV4()),
				Status:    model.ImageEmbeddingJobPending,
				CreatedAt: time.Now().Add(-7 * time.Hour),
			})
		}
		repo := newSearchTestRepositoryWithJobs(jobs...)
		var getJobCalls atomic.Int32
		h := &imageJobHandler{
			repo: repo,
			l:    zap.NewNop(),
			embeddingClient: &searchTestEmbeddingClient{
				available: true,
				getJobFn: func(context.Context, uuid.UUID) (EmbeddingJobStatus, []float64, error) {
					getJobCalls.Add(1)
					return "", nil, errors.New("connection refused")
				},
			},
			imageConfig: ImageSearchConfig{JobTimeout: 6 * time.Hour},
		}

		assert.NoError(t, h.reconcileImageJobs(t.Context()))
		assert.Equal(t, int32(maxReconcileConsecutiveErrors), getJobCalls.Load())
		for _, job := range jobs {
			assert.Equal(t, model.ImageEmbeddingJobFailed, repo.jobs[job.JobID].Status)
		}
	})
}

func TestImageJobHandler_CleanupImageJobs(t *testing.T) {
	t.Parallel()

	repo := &searchTestRepository{}
	h := &imageJobHandler{repo: repo, l: zap.NewNop()}
	var lastCleanup time.Time

	h.cleanupImageJobs(t.Context(), &lastCleanup)
	assert.False(t, lastCleanup.IsZero())
	if assert.Len(t, repo.deletedBeforeCalls, 1) {
		assert.WithinDuration(t, time.Now().Add(-imageJobRetention), repo.deletedBeforeCalls[0], 5*time.Second)
	}

	// 24時間以内はスキップされる
	h.cleanupImageJobs(t.Context(), &lastCleanup)
	assert.Len(t, repo.deletedBeforeCalls, 1)
}

func TestESEngine_HandleImageWebhook(t *testing.T) {
	t.Parallel()

	t.Run("completed updates ES and marks job completed", func(t *testing.T) {
		t.Parallel()

		jobID := uuid.Must(uuid.NewV4())
		msgID := uuid.Must(uuid.NewV4())
		fileID := uuid.Must(uuid.NewV4())
		repo := newSearchTestRepositoryWithJobs(&model.ImageEmbeddingJob{
			JobID:     jobID,
			MessageID: msgID,
			FileID:    fileID,
			Status:    model.ImageEmbeddingJobPending,
		})
		client := newSearchTestESClient(t, func(req *http.Request) (*http.Response, error) {
			assert.Equal(t, "/traq_message/_update/"+msgID.String(), req.URL.Path)
			return searchTestResponse(http.StatusOK, `{"result":"updated"}`), nil
		})
		engine := &esEngine{
			images: &imageJobHandler{
				client: client,
				repo:   repo,
				embeddingClient: &searchTestEmbeddingClient{
					available: true,
					status:    EmbeddingJobCompleted,
					vector:    []float64{0.1, 0.2},
				},
				l: zap.NewNop(),
			},
		}

		assert.NoError(t, engine.HandleImageWebhook(t.Context(), jobID))
		assert.Equal(t, model.ImageEmbeddingJobCompleted, repo.jobs[jobID].Status)
	})

	t.Run("failed marks job failed", func(t *testing.T) {
		t.Parallel()

		jobID := uuid.Must(uuid.NewV4())
		repo := newSearchTestRepositoryWithJobs(&model.ImageEmbeddingJob{
			JobID:  jobID,
			Status: model.ImageEmbeddingJobProcessing,
		})
		engine := &esEngine{
			images: &imageJobHandler{
				repo: repo,
				embeddingClient: &searchTestEmbeddingClient{
					available: true,
					status:    EmbeddingJobFailed,
				},
				l: zap.NewNop(),
			},
		}

		assert.NoError(t, engine.HandleImageWebhook(t.Context(), jobID))
		assert.Equal(t, model.ImageEmbeddingJobFailed, repo.jobs[jobID].Status)
	})

	t.Run("processing updates job to processing", func(t *testing.T) {
		t.Parallel()

		jobID := uuid.Must(uuid.NewV4())
		repo := newSearchTestRepositoryWithJobs(&model.ImageEmbeddingJob{
			JobID:  jobID,
			Status: model.ImageEmbeddingJobPending,
		})
		engine := &esEngine{
			images: &imageJobHandler{
				repo: repo,
				embeddingClient: &searchTestEmbeddingClient{
					available: true,
					status:    EmbeddingJobProcessing,
				},
				l: zap.NewNop(),
			},
		}

		assert.NoError(t, engine.HandleImageWebhook(t.Context(), jobID))
		assert.Equal(t, model.ImageEmbeddingJobProcessing, repo.jobs[jobID].Status)
	})

	t.Run("already finished skips GetJob", func(t *testing.T) {
		t.Parallel()

		jobID := uuid.Must(uuid.NewV4())
		repo := newSearchTestRepositoryWithJobs(&model.ImageEmbeddingJob{
			JobID:  jobID,
			Status: model.ImageEmbeddingJobCompleted,
		})
		var getJobCalled atomic.Bool
		engine := &esEngine{
			images: &imageJobHandler{
				repo: repo,
				embeddingClient: &searchTestEmbeddingClient{
					available: true,
					getJobFn: func(context.Context, uuid.UUID) (EmbeddingJobStatus, []float64, error) {
						getJobCalled.Store(true)
						return "", nil, nil
					},
				},
				l: zap.NewNop(),
			},
		}

		assert.NoError(t, engine.HandleImageWebhook(t.Context(), jobID))
		assert.False(t, getJobCalled.Load())
	})

	t.Run("unavailable returns ErrImageSearchUnavailable", func(t *testing.T) {
		t.Parallel()

		jobID := uuid.Must(uuid.NewV4())
		repo := newSearchTestRepositoryWithJobs(&model.ImageEmbeddingJob{
			JobID:  jobID,
			Status: model.ImageEmbeddingJobPending,
		})
		engine := &esEngine{
			images: &imageJobHandler{
				repo:            repo,
				embeddingClient: &searchTestEmbeddingClient{available: false},
				l:               zap.NewNop(),
			},
		}

		err := engine.HandleImageWebhook(t.Context(), jobID)
		assert.ErrorIs(t, err, ErrImageSearchUnavailable)
	})

	t.Run("unknown job returns ErrNotFound", func(t *testing.T) {
		t.Parallel()

		engine := &esEngine{
			images: &imageJobHandler{
				repo:            newSearchTestRepositoryWithJobs(),
				embeddingClient: &searchTestEmbeddingClient{available: true},
				l:               zap.NewNop(),
			},
		}

		err := engine.HandleImageWebhook(t.Context(), uuid.Must(uuid.NewV4()))
		assert.ErrorIs(t, err, repository.ErrNotFound)
	})
}
