package search

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/utils/storage"
)

func TestEsMessageMapping_ImageVector(t *testing.T) {
	t.Parallel()

	properties := esMessageMapping()["properties"].(m)

	// テキストベクトルは _source・マッピングに含めず、画像ベクトルのみnestedで持つ
	_, imageTextMapped := properties["imageText"]
	assert.False(t, imageTextMapped, "imageText must not be mapped")

	imageVector, ok := properties["imageVector"].(m)
	require.True(t, ok, "imageVector must be mapped")
	assert.Equal(t, "nested", imageVector["type"])

	nested := imageVector["properties"].(m)
	vector := nested["vector"].(m)
	assert.Equal(t, "dense_vector", vector["type"])
	assert.Equal(t, EmbeddingDimension, vector["dims"])
	assert.Equal(t, "cosine", vector["similarity"])
	for _, field := range []string{"jobId", "fileId"} {
		assert.Equal(t, "keyword", nested[field].(m)["type"], "%s must be keyword", field)
	}
}

func TestIsEmbeddableImage(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		meta *model.FileMeta
		want bool
	}{
		{"png", &model.FileMeta{Mime: "image/png", Size: 1}, true},
		{"jpeg", &model.FileMeta{Mime: "image/jpeg", Size: 1}, true},
		{"webp", &model.FileMeta{Mime: "image/webp", Size: 1}, true},
		{"gif", &model.FileMeta{Mime: "image/gif", Size: 1}, false},
		{"animated", &model.FileMeta{Mime: "image/png", Size: 1, IsAnimatedImage: true}, false},
		{"too-large", &model.FileMeta{Mime: "image/png", Size: maxEmbeddingImageSize + 1}, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tt.want, isEmbeddableImage(tt.meta))
		})
	}
}

func TestESEngine_CompleteImageJob_DocumentMissing(t *testing.T) {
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
	engine := &esEngine{client: client, repo: repo, l: zap.NewNop()}

	err := engine.completeImageJob(context.Background(), jobID, []float64{0.1, 0.2})
	require.NoError(t, err)
	assert.Equal(t, model.ImageEmbeddingJobCompleted, repo.jobs[jobID].Status)
}

func TestESEngine_CompleteImageJob_ESUpdateError(t *testing.T) {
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
			engine := &esEngine{client: client, repo: repo, l: zap.NewNop()}

			err := engine.completeImageJob(context.Background(), jobID, []float64{0.1, 0.2})
			require.Error(t, err)
			assert.Equal(t, model.ImageEmbeddingJobProcessing, repo.jobs[jobID].Status)
		})
	}
}

func TestESEngine_ReconcileImageJobs_FailsAfterTimeout(t *testing.T) {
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
			engine := &esEngine{
				client: client,
				repo:   repo,
				l:      zap.NewNop(),
				imageClient: &searchTestImageClient{
					available: true,
					status:    ImageJobCompleted,
					vector:    []float64{0.1, 0.2},
				},
				imageConfig: ImageSearchConfig{JobTimeout: 6 * time.Hour},
			}

			require.NoError(t, engine.reconcileImageJobs(context.Background()))
			assert.Equal(t, tc.want, repo.jobs[jobID].Status)
		})
	}
}

func formatTestFileAttachment(fileID uuid.UUID) string {
	return fmt.Sprintf(`!{"type":"file","raw":"","id":"%s"}`, fileID)
}

func setupProcessImagesTestEnv(t *testing.T, esHitsJSON string, fileIDs []uuid.UUID, existingJobs ...*model.ImageEmbeddingJob) (*esEngine, *searchTestRepository, *[]string) {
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
	imageClient := &searchTestImageClient{
		available: true,
		submitImageFn: func(_ context.Context, filename, _ string, _ io.Reader, _ string) (uuid.UUID, error) {
			mu.Lock()
			submittedFiles = append(submittedFiles, filename)
			mu.Unlock()
			return uuid.Must(uuid.NewV4()), nil
		},
	}

	engine := &esEngine{
		client:      client,
		repo:        repo,
		fs:          fs,
		imageClient: imageClient,
		l:           zap.NewNop(),
	}
	return engine, repo, &submittedFiles
}

func TestESEngine_ProcessImagesForMessages_Limit(t *testing.T) {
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

	engine, _, submittedFiles := setupProcessImagesTestEnv(t, "", []uuid.UUID{f1, f2, f3, f4})

	// 1回目: Limit=1 で msg1 の途中(f1のみ)で停止する
	submitted, err := engine.ProcessImagesForMessages(context.Background(), []*model.Message{msg1, msg2}, ProcessImagesOptions{
		Limit: 1,
	})
	require.NoError(t, err)
	assert.Equal(t, 1, submitted)
	assert.Equal(t, []string{f1.String() + ".png"}, *submittedFiles)

	// 2回目: 既に登録済みのf1と重複記載のf1はスキップされ、Limit=2 で f2, f3 が投入される
	*submittedFiles = nil
	submitted, err = engine.ProcessImagesForMessages(context.Background(), []*model.Message{msg1, msg2}, ProcessImagesOptions{
		Limit: 2,
	})
	require.NoError(t, err)
	assert.Equal(t, 2, submitted)
	assert.Equal(t, []string{f2.String() + ".png", f3.String() + ".png"}, *submittedFiles)
}

func TestESEngine_ProcessImagesForMessages_MaxPending(t *testing.T) {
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

		engine, repo, _ := setupProcessImagesTestEnv(t, "", []uuid.UUID{f1, f2}, existingJob)
		firstSubmitted := make(chan struct{})
		secondSubmitted := make(chan struct{})
		var mu sync.Mutex
		count := 0
		engine.imageClient.(*searchTestImageClient).submitImageFn = func(_ context.Context, _ string, _ string, _ io.Reader, _ string) (uuid.UUID, error) {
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
			submitted int
			err       error
		}
		resCh := make(chan result, 1)
		go func() {
			n, err := engine.ProcessImagesForMessages(context.Background(), []*model.Message{msg}, ProcessImagesOptions{
				MaxPending:          2,
				PendingPollInterval: 5 * time.Millisecond,
			})
			resCh <- result{n, err}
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
		require.NoError(t, repo.UpdateImageEmbeddingJobStatus(context.Background(), existingJobID, model.ImageEmbeddingJobCompleted))

		select {
		case res := <-resCh:
			require.NoError(t, res.err)
			assert.Equal(t, 2, res.submitted)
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

		engine, _, _ := setupProcessImagesTestEnv(t, "", []uuid.UUID{f1}, existingJob)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		go func() {
			time.Sleep(20 * time.Millisecond)
			cancel()
		}()

		submitted, err := engine.ProcessImagesForMessages(ctx, []*model.Message{msg}, ProcessImagesOptions{
			MaxPending:          1,
			PendingPollInterval: 5 * time.Millisecond,
		})
		assert.Equal(t, 0, submitted)
		assert.ErrorIs(t, err, context.Canceled)
	})
}

func TestESEngine_ProcessImagesForMessages_Interval(t *testing.T) {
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

		engine, _, submittedFiles := setupProcessImagesTestEnv(t, "", []uuid.UUID{f1, f2, f3})
		interval := 25 * time.Millisecond
		start := time.Now()

		submitted, err := engine.ProcessImagesForMessages(context.Background(), []*model.Message{msg}, ProcessImagesOptions{
			Interval: interval,
		})
		elapsed := time.Since(start)

		require.NoError(t, err)
		assert.Equal(t, 3, submitted)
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

		engine, _, _ := setupProcessImagesTestEnv(t, "", []uuid.UUID{f1, f2})
		firstDone := make(chan struct{})
		engine.imageClient.(*searchTestImageClient).submitImageFn = func(_ context.Context, _ string, _ string, _ io.Reader, _ string) (uuid.UUID, error) {
			close(firstDone)
			return uuid.Must(uuid.NewV4()), nil
		}

		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		go func() {
			<-firstDone
			time.Sleep(15 * time.Millisecond)
			cancel()
		}()

		submitted, err := engine.ProcessImagesForMessages(ctx, []*model.Message{msg}, ProcessImagesOptions{
			Interval: 5 * time.Second,
		})
		assert.Equal(t, 1, submitted)
		assert.ErrorIs(t, err, context.Canceled)
	})
}

func TestESEngine_ProcessImagesForMessages_SkipExistingAndRetryFailed(t *testing.T) {
	t.Parallel()

	msgID := uuid.Must(uuid.NewV4())
	indexedID := uuid.Must(uuid.NewV4())
	pendingID := uuid.Must(uuid.NewV4())
	processingID := uuid.Must(uuid.NewV4())
	completedID := uuid.Must(uuid.NewV4())
	failedID := uuid.Must(uuid.NewV4())
	newID := uuid.Must(uuid.NewV4())

	allFiles := []uuid.UUID{indexedID, pendingID, processingID, completedID, failedID, newID}
	var parts []string
	for _, id := range allFiles {
		parts = append(parts, formatTestFileAttachment(id))
	}
	msg := &model.Message{
		ID:   msgID,
		Text: strings.Join(parts, " "),
	}

	esHits := fmt.Sprintf(`{"hits":{"hits":[{"_id":%q,"_source":{"imageVector":[{"jobId":%q,"fileId":%q,"vector":[0.1]}]}}]}}`,
		msgID.String(), uuid.Must(uuid.NewV4()).String(), indexedID.String())

	existingJobs := []*model.ImageEmbeddingJob{
		{JobID: uuid.Must(uuid.NewV4()), MessageID: msgID, FileID: pendingID, Status: model.ImageEmbeddingJobPending},
		{JobID: uuid.Must(uuid.NewV4()), MessageID: msgID, FileID: processingID, Status: model.ImageEmbeddingJobProcessing},
		{JobID: uuid.Must(uuid.NewV4()), MessageID: msgID, FileID: completedID, Status: model.ImageEmbeddingJobCompleted},
		{JobID: uuid.Must(uuid.NewV4()), MessageID: msgID, FileID: failedID, Status: model.ImageEmbeddingJobFailed},
	}

	engine, _, submittedFiles := setupProcessImagesTestEnv(t, esHits, allFiles, existingJobs...)

	submitted, err := engine.ProcessImagesForMessages(context.Background(), []*model.Message{msg}, ProcessImagesOptions{})
	require.NoError(t, err)
	assert.Equal(t, 2, submitted)
	assert.Equal(t, []string{failedID.String() + ".png", newID.String() + ".png"}, *submittedFiles)
}

func TestESEngine_ProcessImagesForMessages_SubmitErrorContinues(t *testing.T) {
	t.Parallel()

	failID := uuid.Must(uuid.NewV4())
	okID := uuid.Must(uuid.NewV4())
	msg := &model.Message{
		ID:   uuid.Must(uuid.NewV4()),
		Text: formatTestFileAttachment(failID) + " " + formatTestFileAttachment(okID),
	}

	engine, repo, _ := setupProcessImagesTestEnv(t, "", []uuid.UUID{failID, okID})
	var attempted []string
	engine.imageClient.(*searchTestImageClient).submitImageFn = func(_ context.Context, filename, _ string, _ io.Reader, _ string) (uuid.UUID, error) {
		attempted = append(attempted, filename)
		if filename == failID.String()+".png" {
			return uuid.Nil, errors.New("embedding server error")
		}
		return uuid.Must(uuid.NewV4()), nil
	}

	interval := 20 * time.Millisecond
	start := time.Now()
	submitted, err := engine.ProcessImagesForMessages(context.Background(), []*model.Message{msg}, ProcessImagesOptions{
		Interval: interval,
	})
	elapsed := time.Since(start)

	require.NoError(t, err)
	assert.Equal(t, 1, submitted)
	assert.Equal(t, []string{failID.String() + ".png", okID.String() + ".png"}, attempted)
	assert.GreaterOrEqual(t, elapsed, interval)
	assert.Len(t, repo.jobs, 1)
}
