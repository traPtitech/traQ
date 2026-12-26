package search

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/elastic/go-elasticsearch/v8"
	"github.com/gofrs/uuid"
	"go.uber.org/zap"

	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/repository"
	"github.com/traPtitech/traQ/utils/jsonutil"
	"github.com/traPtitech/traQ/utils/storage"
)

const (
	imageReconcileInterval        = 1 * time.Minute
	imageJobReconcileLimit        = 500
	imageJobRetention             = 7 * 24 * time.Hour
	imageJobCleanupInterval       = 24 * time.Hour
	imageJobSubmitTimeout         = 1 * time.Minute
	imageJobStatusTimeout         = 10 * time.Second
	defaultImageJobTimeout        = 6 * time.Hour
	imageTaskQueueSize            = 256
	maxReconcileConsecutiveErrors = 5
)

// errESDocumentMissing ES上でメッセージのドキュメントが既に削除されていることを表す
var errESDocumentMissing = errors.New("message document is missing in ES")

// imageProcessTask 非同期画像処理のタスク
type imageProcessTask struct {
	MessageID uuid.UUID
	FileID    uuid.UUID
}

type imageJobHandler struct {
	client      *elasticsearch.Client
	repo        repository.Repository
	fs          storage.FileStorage
	imageClient ImageSearchClient
	imageConfig ImageSearchConfig
	l           *zap.Logger
}

func (h *imageJobHandler) available() bool {
	return h != nil && h.imageClient != nil && h.imageClient.Available()
}

func (h *imageJobHandler) submitWorker(ctx context.Context, ch <-chan imageProcessTask) {
	for {
		select {
		case <-ctx.Done():
			return
		case task, ok := <-ch:
			if !ok {
				return
			}
			if _, err := h.submitImageTask(ctx, task); err != nil && ctx.Err() == nil {
				h.l.Warn("failed to submit image job",
					zap.Stringer("messageID", task.MessageID),
					zap.Stringer("fileID", task.FileID),
					zap.Error(err))
			}
		}
	}
}

// submitImageTasks 画像ジョブを順次登録する
// 失敗時は警告ログを出力してスキップし、自動再試行はしない（必要なら image-index create で補完する）
func (h *imageJobHandler) submitImageTasks(ctx context.Context, tasks []imageProcessTask) {
	for _, task := range tasks {
		if ctx.Err() != nil {
			return
		}
		if _, err := h.submitImageTask(ctx, task); err != nil {
			h.l.Warn("failed to submit image job",
				zap.Stringer("messageID", task.MessageID),
				zap.Stringer("fileID", task.FileID),
				zap.Error(err))
		}
	}
}

// submitImageTask 1画像分の埋め込みジョブを登録する
func (h *imageJobHandler) submitImageTask(ctx context.Context, task imageProcessTask) (uuid.UUID, error) {
	meta, err := h.repo.GetFileMeta(ctx, task.FileID)
	if err != nil {
		return uuid.Nil, fmt.Errorf("failed to get file meta: %w", err)
	}

	fileType := meta.Type
	if fileType == 0 {
		fileType = model.FileTypeUserFile
	}
	src, err := h.fs.OpenFileByKey(task.FileID.String(), fileType)
	if err != nil {
		return uuid.Nil, fmt.Errorf("failed to open image: %w", err)
	}
	defer src.Close()

	submitCtx, cancel := context.WithTimeout(ctx, imageJobSubmitTimeout)
	defer cancel()

	jobID, err := h.imageClient.SubmitImageJob(submitCtx, meta.Name, meta.Mime, src, h.imageConfig.WebhookURL)
	if err != nil {
		return uuid.Nil, fmt.Errorf("failed to submit image job: %w", err)
	}

	job := &model.ImageEmbeddingJob{
		JobID:     jobID,
		MessageID: task.MessageID,
		FileID:    task.FileID,
		Status:    model.ImageEmbeddingJobPending,
	}
	if err := h.repo.CreateImageEmbeddingJob(ctx, job); err != nil {
		// Submit済みのため外部サーバー側に孤児ジョブが残る。webhook到達時はErrNotFoundで無視され、次回バッチで再投入される
		return uuid.Nil, fmt.Errorf("failed to save image job %s: %w", jobID, err)
	}

	return jobID, nil
}

func (h *imageJobHandler) reconcileLoop(ctx context.Context) {
	var lastCleanup time.Time
	for {
		h.cleanupImageJobs(ctx, &lastCleanup)
		if err := h.reconcileImageJobs(ctx); err != nil && ctx.Err() == nil {
			h.l.Warn("failed to reconcile image embedding jobs", zap.Error(err))
		}

		if err := waitWithContext(ctx, imageReconcileInterval); err != nil {
			return
		}
	}
}

// reconcileImageJobs 未完了の画像ジョブを確認し、結果を反映する
func (h *imageJobHandler) reconcileImageJobs(ctx context.Context) error {
	now := time.Now()
	timeout := h.imageConfig.JobTimeout
	if timeout <= 0 {
		timeout = defaultImageJobTimeout
	}

	jobs, err := h.repo.GetUnfinishedImageEmbeddingJobs(ctx, imageJobReconcileLimit)
	if err != nil {
		return err
	}

	consecutiveErrors := 0
	for _, job := range jobs {
		if err := ctx.Err(); err != nil {
			return err
		}

		var status ImageJobStatus
		var vector []float64
		if consecutiveErrors < maxReconcileConsecutiveErrors {
			var err error
			status, vector, err = h.getJobStatus(ctx, job.JobID)
			if err != nil {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				if errors.Is(err, errImageJobNotFound) {
					consecutiveErrors = 0
					status = ImageJobFailed
				} else {
					consecutiveErrors++
					h.l.Debug("failed to get image job status", zap.Stringer("jobID", job.JobID), zap.Error(err))
					status = ""
				}
			} else {
				consecutiveErrors = 0
			}
		}

		if err := h.applyJobStatus(ctx, job, status, vector); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			h.l.Warn("failed to update image job status", zap.Stringer("jobID", job.JobID), zap.Error(err))
		} else if status == ImageJobCompleted || status == ImageJobFailed {
			continue
		}

		if now.Sub(job.CreatedAt) > timeout {
			if err := h.repo.UpdateImageEmbeddingJobStatus(ctx, job.JobID, model.ImageEmbeddingJobFailed); err != nil {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				h.l.Warn("failed to mark stale image job as failed", zap.Stringer("jobID", job.JobID), zap.Error(err))
			}
		}
	}

	return nil
}

func (h *imageJobHandler) handleImageWebhook(ctx context.Context, jobID uuid.UUID) error {
	if h == nil {
		return ErrImageSearchUnavailable
	}

	job, err := h.repo.GetImageEmbeddingJob(ctx, jobID)
	if err != nil {
		return err
	}
	if job.Status.IsFinished() {
		return nil
	}
	if !h.available() {
		return ErrImageSearchUnavailable
	}

	status, vector, err := h.getJobStatus(ctx, jobID)
	if err != nil {
		if errors.Is(err, errImageJobNotFound) {
			return h.repo.UpdateImageEmbeddingJobStatus(ctx, jobID, model.ImageEmbeddingJobFailed)
		}
		return err
	}

	return h.applyJobStatus(ctx, job, status, vector)
}

func (h *imageJobHandler) getJobStatus(ctx context.Context, jobID uuid.UUID) (ImageJobStatus, []float64, error) {
	jobCtx, cancel := context.WithTimeout(ctx, imageJobStatusTimeout)
	defer cancel()
	return h.imageClient.GetJob(jobCtx, jobID)
}

func (h *imageJobHandler) applyJobStatus(ctx context.Context, job *model.ImageEmbeddingJob, status ImageJobStatus, vector []float64) error {
	switch status {
	case ImageJobCompleted:
		return h.completeImageJob(ctx, job.JobID, vector)
	case ImageJobFailed:
		return h.repo.UpdateImageEmbeddingJobStatus(ctx, job.JobID, model.ImageEmbeddingJobFailed)
	case ImageJobProcessing:
		if job.Status != model.ImageEmbeddingJobProcessing {
			return h.repo.UpdateImageEmbeddingJobStatus(ctx, job.JobID, model.ImageEmbeddingJobProcessing)
		}
		return nil
	default:
		return nil
	}
}

func (h *imageJobHandler) completeImageJob(ctx context.Context, jobID uuid.UUID, vector []float64) error {
	job, err := h.repo.GetImageEmbeddingJob(ctx, jobID)
	if err != nil {
		return err
	}
	if job.Status.IsFinished() {
		return nil
	}
	if err := h.applyImageVector(ctx, job, vector); err != nil {
		if errors.Is(err, errESDocumentMissing) {
			// メッセージが既に削除されている場合はESへの反映をスキップしてジョブを完了とする
			h.l.Info("message document already deleted, skipping image vector update",
				zap.Stringer("messageID", job.MessageID),
				zap.Stringer("fileID", job.FileID),
				zap.Stringer("jobID", job.JobID))
			return h.repo.UpdateImageEmbeddingJobStatus(ctx, jobID, model.ImageEmbeddingJobCompleted)
		}
		return err
	}
	return h.repo.UpdateImageEmbeddingJobStatus(ctx, jobID, model.ImageEmbeddingJobCompleted)
}

// applyImageVector ESのimageVectorにベクトルを追記する
func (h *imageJobHandler) applyImageVector(ctx context.Context, job *model.ImageEmbeddingJob, vector []float64) error {
	entry := m{
		"jobId":  job.JobID.String(),
		"fileId": job.FileID.String(),
		"vector": vector,
	}
	body := m{
		"script": m{
			"lang": "painless",
			"source": `if (ctx._source.imageVector == null) { ctx._source.imageVector = new ArrayList(); }
boolean found = false;
for (def v : ctx._source.imageVector) {
  if (v.jobId == params.entry.jobId || v.fileId == params.entry.fileId) {
    found = true;
    break;
  }
}
if (!found) {
  ctx._source.imageVector.add(params.entry);
}`,
			"params": m{"entry": entry},
		},
	}

	data, err := jsonutil.Marshal(body)
	if err != nil {
		return fmt.Errorf("failed to marshal image update: %w", err)
	}

	res, err := h.client.Update(
		getIndexName(esMessageIndex),
		job.MessageID.String(),
		bytes.NewReader(data),
		h.client.Update.WithContext(ctx),
		h.client.Update.WithRetryOnConflict(3),
	)
	if err != nil {
		return fmt.Errorf("failed to update image data in ES: %w", err)
	}
	defer res.Body.Close()

	if res.IsError() {
		body, _ := io.ReadAll(io.LimitReader(res.Body, 4096))
		if res.StatusCode == http.StatusNotFound && isESDocumentMissingError(body) {
			return errESDocumentMissing
		}
		return fmt.Errorf("ES update error for message %s: [%d] %s", job.MessageID, res.StatusCode, strings.TrimSpace(string(body)))
	}

	h.l.Info("updated image data for message",
		zap.Stringer("messageID", job.MessageID),
		zap.Stringer("fileID", job.FileID),
		zap.Stringer("jobID", job.JobID))
	return nil
}

// isESDocumentMissingError ESのエラーレスポンスがdocument_missing_exceptionかどうかを返す
func isESDocumentMissingError(body []byte) bool {
	var res struct {
		Error struct {
			Type string `json:"type"`
		} `json:"error"`
	}
	return jsonutil.Unmarshal(body, &res) == nil && res.Error.Type == "document_missing_exception"
}

// cleanupImageJobs 保持期間を過ぎた終了済みジョブを削除する
func (h *imageJobHandler) cleanupImageJobs(ctx context.Context, lastCleanup *time.Time) {
	now := time.Now()
	if !lastCleanup.IsZero() && now.Sub(*lastCleanup) < imageJobCleanupInterval {
		return
	}
	if err := h.repo.DeleteFinishedImageEmbeddingJobsBefore(ctx, now.Add(-imageJobRetention)); err != nil {
		if ctx.Err() == nil {
			h.l.Warn("failed to clean up image embedding jobs", zap.Error(err))
		}
		return
	}
	*lastCleanup = now
}

func waitWithContext(ctx context.Context, d time.Duration) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func readESErrorBody(r io.Reader) string {
	body, _ := io.ReadAll(io.LimitReader(r, 4096))
	return strings.TrimSpace(string(body))
}
