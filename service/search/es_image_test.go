package search

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/repository"
	"github.com/traPtitech/traQ/utils/storage"
)

func formatTestFileAttachment(fileID uuid.UUID) string {
	return fmt.Sprintf(`!{"type":"file","raw":"","id":"%s"}`, fileID)
}

func setupProcessImagesTestEnv(t *testing.T, esHitsJSON string, fileIDs []uuid.UUID, existingJobs ...*model.ImageEmbeddingJob) (*ImageIndexer, *searchTestRepository, *[]string) {
	t.Helper()

	repo := newSearchTestRepositoryWithJobs(existingJobs...)
	repo.files = make(map[uuid.UUID]*model.FileMeta, len(fileIDs))
	fs := storage.NewInMemoryFileStorage()
	for _, id := range fileIDs {
		name := id.String() + ".png"
		repo.files[id] = &model.FileMeta{
			ID:   id,
			Name: name,
			Mime: "image/png",
			Size: 3,
			Type: model.FileTypeUserFile,
		}
		require.NoError(t, fs.SaveByKey(bytes.NewReader([]byte("img")), id.String(), name, "image/png", model.FileTypeUserFile))
	}

	if esHitsJSON == "" {
		esHitsJSON = `{"hits":{"hits":[]}}`
	}
	client := newSearchTestESClient(t, func(req *http.Request) (*http.Response, error) {
		assert.Equal(t, "/traq_message/_search", req.URL.Path)
		return searchTestResponse(http.StatusOK, esHitsJSON), nil
	})

	var mu sync.Mutex
	var submittedFiles []string
	embeddingClient := &searchTestEmbeddingClient{
		available: true,
		submitImageFn: func(_ context.Context, filename, _ string, _ io.Reader, _ string) (uuid.UUID, error) {
			mu.Lock()
			submittedFiles = append(submittedFiles, filename)
			mu.Unlock()
			return uuid.Must(uuid.NewV4()), nil
		},
	}

	indexer := &ImageIndexer{
		images: &imageJobHandler{
			client:          client,
			repo:            repo,
			fs:              fs,
			embeddingClient: embeddingClient,
			l:               zap.NewNop(),
		},
	}
	return indexer, repo, &submittedFiles
}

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

func TestImageIndexer_ProcessImagesForMessages_Unavailable(t *testing.T) {
	t.Parallel()

	msg := &model.Message{ID: uuid.Must(uuid.NewV4())}

	idxUnavailable := &ImageIndexer{
		images: &imageJobHandler{
			fs:              storage.NewInMemoryFileStorage(),
			embeddingClient: &searchTestEmbeddingClient{available: false},
		},
	}
	res, err := idxUnavailable.ProcessImagesForMessages(t.Context(), []*model.Message{msg}, ProcessImagesOptions{})
	assert.Zero(t, res)
	assert.ErrorIs(t, err, ErrImageSearchUnavailable)

	idxNilFS := &ImageIndexer{
		images: &imageJobHandler{
			embeddingClient: &searchTestEmbeddingClient{available: true},
		},
	}
	res, err = idxNilFS.ProcessImagesForMessages(t.Context(), []*model.Message{msg}, ProcessImagesOptions{})
	assert.Zero(t, res)
	assert.ErrorIs(t, err, ErrImageSearchUnavailable)
}

func TestImageIndexer_ProcessImagesForMessages_Limit(t *testing.T) {
	t.Parallel()

	f1 := uuid.Must(uuid.NewV4())
	f2 := uuid.Must(uuid.NewV4())
	f3 := uuid.Must(uuid.NewV4())
	f4 := uuid.Must(uuid.NewV4())
	msg1 := &model.Message{
		ID:   uuid.Must(uuid.NewV4()),
		Text: formatTestFileAttachment(f1) + " " + formatTestFileAttachment(f2) + " " + formatTestFileAttachment(f1),
	}
	msg2 := &model.Message{
		ID:   uuid.Must(uuid.NewV4()),
		Text: formatTestFileAttachment(f3) + " " + formatTestFileAttachment(f4),
	}

	indexer, _, submittedFiles := setupProcessImagesTestEnv(t, "", []uuid.UUID{f1, f2, f3, f4})

	// 1回目: Limit=1 で msg1 の途中(f1のみ)で停止するため ProcessedMessages=0
	res, err := indexer.ProcessImagesForMessages(t.Context(), []*model.Message{msg1, msg2}, ProcessImagesOptions{
		Limit: 1,
	})
	if assert.NoError(t, err) {
		assert.Equal(t, ProcessImagesResult{ProcessedMessages: 0, SubmittedJobs: 1}, res)
	}
	assert.Equal(t, []string{f1.String() + ".png"}, *submittedFiles)

	// 2回目: 既に登録済みのf1と重複記載のf1はスキップされ、Limit=2 で f2, f3 が投入される (msg1のみ完了)
	*submittedFiles = nil
	res, err = indexer.ProcessImagesForMessages(t.Context(), []*model.Message{msg1, msg2}, ProcessImagesOptions{
		Limit: 2,
	})
	if assert.NoError(t, err) {
		assert.Equal(t, ProcessImagesResult{ProcessedMessages: 1, SubmittedJobs: 2}, res)
	}
	assert.Equal(t, []string{f2.String() + ".png", f3.String() + ".png"}, *submittedFiles)
}

func TestImageIndexer_ProcessImagesForMessages_MaxPending(t *testing.T) {
	t.Parallel()

	t.Run("waits until unfinished jobs drop below maxPending", func(t *testing.T) {
		t.Parallel()

		existingJobID := uuid.Must(uuid.NewV4())
		existingJob := &model.ImageEmbeddingJob{
			JobID:     existingJobID,
			MessageID: uuid.Must(uuid.NewV4()),
			FileID:    uuid.Must(uuid.NewV4()),
			Status:    model.ImageEmbeddingJobPending,
		}
		f1 := uuid.Must(uuid.NewV4())
		f2 := uuid.Must(uuid.NewV4())
		msg := &model.Message{
			ID:   uuid.Must(uuid.NewV4()),
			Text: formatTestFileAttachment(f1) + " " + formatTestFileAttachment(f2),
		}

		indexer, repo, _ := setupProcessImagesTestEnv(t, "", []uuid.UUID{f1, f2}, existingJob)
		firstSubmitted := make(chan struct{})
		secondSubmitted := make(chan struct{})
		var mu sync.Mutex
		count := 0
		indexer.images.embeddingClient.(*searchTestEmbeddingClient).submitImageFn = func(_ context.Context, _ string, _ string, _ io.Reader, _ string) (uuid.UUID, error) {
			mu.Lock()
			count++
			c := count
			mu.Unlock()
			switch c {
			case 1:
				close(firstSubmitted)
			case 2:
				close(secondSubmitted)
			}
			return uuid.Must(uuid.NewV4()), nil
		}

		type result struct {
			res ProcessImagesResult
			err error
		}
		resCh := make(chan result, 1)
		go func() {
			r, err := indexer.ProcessImagesForMessages(t.Context(), []*model.Message{msg}, ProcessImagesOptions{
				MaxPending:          2,
				PendingPollInterval: 5 * time.Millisecond,
			})
			resCh <- result{r, err}
		}()

		// 1件目は未完了数1 < MaxPending(2) のため即座に投入される
		select {
		case <-firstSubmitted:
		case <-time.After(time.Second):
			t.Fatal("timed out waiting for first submission")
		}

		// 未完了数が2になったため、2件目はブロックされる
		select {
		case <-secondSubmitted:
			t.Fatal("second submission should be blocked while unfinished >= maxPending")
		case <-time.After(25 * time.Millisecond):
		}

		// 既存ジョブを完了させて空きを作る
		require.NoError(t, repo.UpdateImageEmbeddingJobStatus(t.Context(), existingJobID, model.ImageEmbeddingJobCompleted))

		select {
		case got := <-resCh:
			if assert.NoError(t, got.err) {
				assert.Equal(t, ProcessImagesResult{ProcessedMessages: 1, SubmittedJobs: 2}, got.res)
			}
		case <-time.After(time.Second):
			t.Fatal("timed out waiting for ProcessImagesForMessages to resume")
		}
	})

	t.Run("returns context error when cancelled while waiting", func(t *testing.T) {
		t.Parallel()

		existingJob := &model.ImageEmbeddingJob{
			JobID:     uuid.Must(uuid.NewV4()),
			MessageID: uuid.Must(uuid.NewV4()),
			FileID:    uuid.Must(uuid.NewV4()),
			Status:    model.ImageEmbeddingJobProcessing,
		}
		f1 := uuid.Must(uuid.NewV4())
		msg := &model.Message{
			ID:   uuid.Must(uuid.NewV4()),
			Text: formatTestFileAttachment(f1),
		}

		indexer, _, _ := setupProcessImagesTestEnv(t, "", []uuid.UUID{f1}, existingJob)
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()

		go func() {
			time.Sleep(20 * time.Millisecond)
			cancel()
		}()

		res, err := indexer.ProcessImagesForMessages(ctx, []*model.Message{msg}, ProcessImagesOptions{
			MaxPending:          1,
			PendingPollInterval: 5 * time.Millisecond,
		})
		assert.Zero(t, res)
		assert.ErrorIs(t, err, context.Canceled)
	})
}

func TestImageIndexer_ProcessImagesForMessages_Interval(t *testing.T) {
	t.Parallel()

	t.Run("enforces minimum interval between submissions", func(t *testing.T) {
		t.Parallel()

		f1 := uuid.Must(uuid.NewV4())
		f2 := uuid.Must(uuid.NewV4())
		f3 := uuid.Must(uuid.NewV4())
		msg := &model.Message{
			ID:   uuid.Must(uuid.NewV4()),
			Text: formatTestFileAttachment(f1) + " " + formatTestFileAttachment(f2) + " " + formatTestFileAttachment(f3),
		}

		indexer, _, submittedFiles := setupProcessImagesTestEnv(t, "", []uuid.UUID{f1, f2, f3})
		interval := 25 * time.Millisecond
		start := time.Now()

		res, err := indexer.ProcessImagesForMessages(t.Context(), []*model.Message{msg}, ProcessImagesOptions{
			Interval: interval,
		})
		elapsed := time.Since(start)

		if assert.NoError(t, err) {
			assert.Equal(t, ProcessImagesResult{ProcessedMessages: 1, SubmittedJobs: 3}, res)
		}
		assert.Len(t, *submittedFiles, 3)
		assert.GreaterOrEqual(t, elapsed, 2*interval)
	})

	t.Run("returns context error when cancelled during interval wait", func(t *testing.T) {
		t.Parallel()

		f1 := uuid.Must(uuid.NewV4())
		f2 := uuid.Must(uuid.NewV4())
		msg := &model.Message{
			ID:   uuid.Must(uuid.NewV4()),
			Text: formatTestFileAttachment(f1) + " " + formatTestFileAttachment(f2),
		}

		indexer, _, _ := setupProcessImagesTestEnv(t, "", []uuid.UUID{f1, f2})
		firstDone := make(chan struct{})
		indexer.images.embeddingClient.(*searchTestEmbeddingClient).submitImageFn = func(_ context.Context, _ string, _ string, _ io.Reader, _ string) (uuid.UUID, error) {
			close(firstDone)
			return uuid.Must(uuid.NewV4()), nil
		}

		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()

		go func() {
			<-firstDone
			cancel()
		}()

		res, err := indexer.ProcessImagesForMessages(ctx, []*model.Message{msg}, ProcessImagesOptions{
			Interval: 5 * time.Second,
		})
		assert.Equal(t, ProcessImagesResult{ProcessedMessages: 0, SubmittedJobs: 1}, res)
		assert.ErrorIs(t, err, context.Canceled)
	})
}

func TestImageIndexer_ProcessImagesForMessages_SkipExistingAndRetryFailed(t *testing.T) {
	t.Parallel()

	msgID := uuid.Must(uuid.NewV4())
	indexedID := uuid.Must(uuid.NewV4())
	pendingID := uuid.Must(uuid.NewV4())
	processingID := uuid.Must(uuid.NewV4())
	completedID := uuid.Must(uuid.NewV4())
	failedID := uuid.Must(uuid.NewV4())
	failedAndPendingID := uuid.Must(uuid.NewV4())
	pendingAndFailedID := uuid.Must(uuid.NewV4())
	newID := uuid.Must(uuid.NewV4())

	allFiles := []uuid.UUID{indexedID, pendingID, processingID, completedID, failedID, failedAndPendingID, pendingAndFailedID, newID}
	var parts []string
	for _, id := range allFiles {
		parts = append(parts, formatTestFileAttachment(id))
	}
	msg := &model.Message{
		ID:   msgID,
		Text: strings.Join(parts, " "),
	}

	esHits := fmt.Sprintf(`{"hits":{"hits":[{"_id":%q,"_source":{"imageVector":[{"fileId":%q}]}}]}}`,
		msgID.String(), indexedID.String())

	existingJobs := []*model.ImageEmbeddingJob{
		{JobID: uuid.Must(uuid.NewV4()), MessageID: msgID, FileID: pendingID, Status: model.ImageEmbeddingJobPending},
		{JobID: uuid.Must(uuid.NewV4()), MessageID: msgID, FileID: processingID, Status: model.ImageEmbeddingJobProcessing},
		{JobID: uuid.Must(uuid.NewV4()), MessageID: msgID, FileID: completedID, Status: model.ImageEmbeddingJobCompleted},
		{JobID: uuid.Must(uuid.NewV4()), MessageID: msgID, FileID: failedID, Status: model.ImageEmbeddingJobFailed},
		{JobID: uuid.Must(uuid.NewV4()), MessageID: msgID, FileID: failedAndPendingID, Status: model.ImageEmbeddingJobFailed},
		{JobID: uuid.Must(uuid.NewV4()), MessageID: msgID, FileID: failedAndPendingID, Status: model.ImageEmbeddingJobPending},
		{JobID: uuid.Must(uuid.NewV4()), MessageID: msgID, FileID: pendingAndFailedID, Status: model.ImageEmbeddingJobCompleted},
		{JobID: uuid.Must(uuid.NewV4()), MessageID: msgID, FileID: pendingAndFailedID, Status: model.ImageEmbeddingJobFailed},
	}

	t.Run("RetryFailed false skips failed", func(t *testing.T) {
		t.Parallel()

		indexer, _, submittedFiles := setupProcessImagesTestEnv(t, esHits, allFiles, existingJobs...)
		res, err := indexer.ProcessImagesForMessages(t.Context(), []*model.Message{msg}, ProcessImagesOptions{RetryFailed: false})
		if assert.NoError(t, err) {
			assert.Equal(t, ProcessImagesResult{ProcessedMessages: 1, SubmittedJobs: 1}, res)
		}
		assert.Equal(t, []string{newID.String() + ".png"}, *submittedFiles)
	})

	t.Run("RetryFailed true retries failed only", func(t *testing.T) {
		t.Parallel()

		indexer, _, submittedFiles := setupProcessImagesTestEnv(t, esHits, allFiles, existingJobs...)
		res, err := indexer.ProcessImagesForMessages(t.Context(), []*model.Message{msg}, ProcessImagesOptions{RetryFailed: true})
		if assert.NoError(t, err) {
			assert.Equal(t, ProcessImagesResult{ProcessedMessages: 1, SubmittedJobs: 2}, res)
		}
		assert.Equal(t, []string{failedID.String() + ".png", newID.String() + ".png"}, *submittedFiles)
	})
}

func TestImageIndexer_ProcessImagesForMessages_SubmitErrorContinues(t *testing.T) {
	t.Parallel()

	failID := uuid.Must(uuid.NewV4())
	okID := uuid.Must(uuid.NewV4())
	msg := &model.Message{
		ID:   uuid.Must(uuid.NewV4()),
		Text: formatTestFileAttachment(failID) + " " + formatTestFileAttachment(okID),
	}

	indexer, repo, _ := setupProcessImagesTestEnv(t, "", []uuid.UUID{failID, okID})
	var attempted []string
	indexer.images.embeddingClient.(*searchTestEmbeddingClient).submitImageFn = func(_ context.Context, filename, _ string, _ io.Reader, _ string) (uuid.UUID, error) {
		attempted = append(attempted, filename)
		if filename == failID.String()+".png" {
			return uuid.Nil, errors.New("embedding server error")
		}
		return uuid.Must(uuid.NewV4()), nil
	}

	interval := 20 * time.Millisecond
	start := time.Now()
	res, err := indexer.ProcessImagesForMessages(t.Context(), []*model.Message{msg}, ProcessImagesOptions{
		Interval: interval,
	})
	elapsed := time.Since(start)

	if assert.NoError(t, err) {
		assert.Equal(t, ProcessImagesResult{ProcessedMessages: 1, SubmittedJobs: 1}, res)
	}
	assert.Equal(t, []string{failID.String() + ".png", okID.String() + ".png"}, attempted)
	assert.GreaterOrEqual(t, elapsed, interval)
	assert.Len(t, repo.jobs, 1)
}

func TestImageIndexer_GetUnprocessedImageMessageIDs(t *testing.T) {
	t.Parallel()

	msgIndexed := uuid.Must(uuid.NewV4())
	msgFailed := uuid.Must(uuid.NewV4())
	msgFailedAndPending := uuid.Must(uuid.NewV4())
	msgUnprocessed := uuid.Must(uuid.NewV4())

	fileIndexed := uuid.Must(uuid.NewV4())
	fileFailed := uuid.Must(uuid.NewV4())
	fileFailedAndPending := uuid.Must(uuid.NewV4())
	fileUnprocessed := uuid.Must(uuid.NewV4())

	repo := newSearchTestRepositoryWithJobs(
		&model.ImageEmbeddingJob{JobID: uuid.Must(uuid.NewV4()), MessageID: msgFailed, FileID: fileFailed, Status: model.ImageEmbeddingJobFailed},
		&model.ImageEmbeddingJob{JobID: uuid.Must(uuid.NewV4()), MessageID: msgFailedAndPending, FileID: fileFailedAndPending, Status: model.ImageEmbeddingJobFailed},
		&model.ImageEmbeddingJob{JobID: uuid.Must(uuid.NewV4()), MessageID: msgFailedAndPending, FileID: fileFailedAndPending, Status: model.ImageEmbeddingJobPending},
	)
	repo.files = map[uuid.UUID]*model.FileMeta{
		fileIndexed:          {ID: fileIndexed, Mime: "image/png", Size: 10},
		fileFailed:           {ID: fileFailed, Mime: "image/png", Size: 10},
		fileFailedAndPending: {ID: fileFailedAndPending, Mime: "image/png", Size: 10},
		fileUnprocessed:      {ID: fileUnprocessed, Mime: "image/png", Size: 10},
	}
	repo.messages = map[uuid.UUID]*model.Message{
		msgIndexed:          {ID: msgIndexed, Text: formatTestFileAttachment(fileIndexed)},
		msgFailed:           {ID: msgFailed, Text: formatTestFileAttachment(fileFailed)},
		msgFailedAndPending: {ID: msgFailedAndPending, Text: formatTestFileAttachment(fileFailedAndPending)},
		msgUnprocessed:      {ID: msgUnprocessed, Text: formatTestFileAttachment(fileUnprocessed)},
	}

	// 1ページ目 (1000件) + 2ページ目 (1件) で PIT + search_after を検証する
	page1Hits := make([]esSearchHit, 0, 1000)
	page1Hits = append(page1Hits,
		esSearchHit{ID: msgIndexed.String(), Source: esMessageDoc{ImageVectors: []esImageVector{{FileID: fileIndexed.String()}}}, Sort: []any{1}},
		esSearchHit{ID: msgFailed.String(), Sort: []any{2}},
		esSearchHit{ID: msgFailedAndPending.String(), Sort: []any{3}},
	)
	for i := len(page1Hits); i < 1000; i++ {
		id := uuid.Must(uuid.NewV4())
		page1Hits = append(page1Hits, esSearchHit{ID: id.String(), Sort: []any{i + 1}})
	}
	page2Hits := []esSearchHit{
		{ID: msgUnprocessed.String(), Sort: []any{1001}},
	}

	run := func(t *testing.T, retryFailed bool, want []uuid.UUID) {
		t.Helper()

		var pitOpened, pitClosed atomic.Bool
		var searchCalls atomic.Int32
		var closedPitID string

		client := newSearchTestESClient(t, func(req *http.Request) (*http.Response, error) {
			switch {
			case req.Method == http.MethodPost && req.URL.Path == "/traq_message/_pit":
				pitOpened.Store(true)
				assert.Equal(t, "5m", req.URL.Query().Get("keep_alive"))
				return searchTestResponse(http.StatusOK, `{"id":"pit-1"}`), nil
			case req.Method == http.MethodDelete && req.URL.Path == "/_pit":
				pitClosed.Store(true)
				var body map[string]string
				require.NoError(t, json.NewDecoder(req.Body).Decode(&body))
				closedPitID = body["id"]
				return searchTestResponse(http.StatusOK, `{"succeeded":true}`), nil
			case req.Method == http.MethodPost && req.URL.Path == "/_search":
				call := searchCalls.Add(1)
				var body map[string]any
				require.NoError(t, json.NewDecoder(req.Body).Decode(&body))
				assert.Equal(t, []any{"imageVector.fileId"}, body["_source"])
				assert.Equal(t, false, body["track_total_hits"])
				pit := body["pit"].(map[string]any)

				var hits []esSearchHit
				var nextPit string
				if call == 1 {
					assert.Equal(t, "pit-1", pit["id"])
					assert.Nil(t, body["search_after"])
					hits = page1Hits
					nextPit = "pit-2"
				} else {
					assert.Equal(t, "pit-2", pit["id"])
					assert.Equal(t, []any{float64(1000)}, body["search_after"])
					hits = page2Hits
					nextPit = "pit-2"
				}
				respBytes, err := json.Marshal(map[string]any{
					"pit_id": nextPit,
					"hits":   map[string]any{"hits": hits},
				})
				require.NoError(t, err)
				return searchTestResponse(http.StatusOK, string(respBytes)), nil
			default:
				return searchTestResponse(http.StatusNotFound, `{}`), nil
			}
		})

		indexer := &ImageIndexer{
			images: &imageJobHandler{client: client, repo: repo, l: zap.NewNop()},
		}
		got, err := indexer.GetUnprocessedImageMessageIDs(t.Context(), retryFailed)
		if assert.NoError(t, err) {
			assert.Equal(t, want, got)
		}
		assert.True(t, pitOpened.Load())
		assert.True(t, pitClosed.Load())
		assert.Equal(t, "pit-2", closedPitID)
		assert.Equal(t, int32(2), searchCalls.Load())
	}

	run(t, false, []uuid.UUID{msgUnprocessed})
	run(t, true, []uuid.UUID{msgFailed, msgUnprocessed})
}

func TestImageIndexer_ClearImageIndex(t *testing.T) {
	t.Parallel()

	t.Run("uses nested exists query and clears jobs", func(t *testing.T) {
		t.Parallel()

		repo := newSearchTestRepositoryWithJobs(&model.ImageEmbeddingJob{
			JobID:  uuid.Must(uuid.NewV4()),
			Status: model.ImageEmbeddingJobCompleted,
		})
		var gotQuery string
		var gotBody map[string]any
		client := newSearchTestESClient(t, func(req *http.Request) (*http.Response, error) {
			assert.Equal(t, http.MethodPost, req.Method)
			assert.Equal(t, "/traq_message/_update_by_query", req.URL.Path)
			gotQuery = req.URL.RawQuery
			require.NoError(t, json.NewDecoder(req.Body).Decode(&gotBody))
			return searchTestResponse(http.StatusOK, `{"updated":1,"version_conflicts":0,"failures":[]}`), nil
		})
		indexer := &ImageIndexer{
			images: &imageJobHandler{client: client, repo: repo, l: zap.NewNop()},
		}

		if assert.NoError(t, indexer.ClearImageIndex(t.Context())) {
			assert.Contains(t, gotQuery, "conflicts=proceed")
			assert.Contains(t, gotQuery, "refresh=true")

			query := gotBody["query"].(map[string]any)
			nested := query["nested"].(map[string]any)
			assert.Equal(t, "imageVector", nested["path"])
			nestedQuery := nested["query"].(map[string]any)
			assert.Equal(t, map[string]any{"field": "imageVector.fileId"}, nestedQuery["exists"])

			script := gotBody["script"].(map[string]any)
			assert.Contains(t, script["source"], "ctx.op = 'noop'")
		}

		assert.Equal(t, 1, repo.deleteAllCalls)
		assert.Empty(t, repo.jobs)
	})

	t.Run("returns error and preserves jobs when ES reports failures", func(t *testing.T) {
		t.Parallel()

		repo := newSearchTestRepositoryWithJobs(&model.ImageEmbeddingJob{
			JobID:  uuid.Must(uuid.NewV4()),
			Status: model.ImageEmbeddingJobCompleted,
		})
		client := newSearchTestESClient(t, func(*http.Request) (*http.Response, error) {
			return searchTestResponse(http.StatusOK, `{"updated":0,"failures":[{"status":500,"cause":{"type":"error"}}]}`), nil
		})
		indexer := &ImageIndexer{
			images: &imageJobHandler{client: client, repo: repo, l: zap.NewNop()},
		}

		err := indexer.ClearImageIndex(t.Context())
		assert.ErrorContains(t, err, "failure")
		assert.Zero(t, repo.deleteAllCalls)
		assert.Len(t, repo.jobs, 1)
	})
}
