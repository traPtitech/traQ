package search

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/gofrs/uuid"
	"go.uber.org/zap"

	"github.com/traPtitech/traQ/model"
	"github.com/traPtitech/traQ/repository"
	"github.com/traPtitech/traQ/utils/jsonutil"
	"github.com/traPtitech/traQ/utils/optional"
	"github.com/traPtitech/traQ/utils/storage"
)

const (
	imageJobPendingPollInterval = 5 * time.Second
	imageJobWaitLogInterval     = 30 * time.Second
)

// ProcessImagesOptions バッチ画像処理の流量制御オプション
type ProcessImagesOptions struct {
	// MaxPending 未完了ジョブ(pending/processing)数の上限。0以下は無制限
	MaxPending int
	// Interval 画像ジョブ投入の最小間隔。0以下は待機なし
	Interval time.Duration
	// Limit 投入する画像ジョブの最大件数。0以下は無制限
	Limit int
	// PendingPollInterval MaxPending超過時の再確認間隔。0以下はデフォルト値を使用
	PendingPollInterval time.Duration
	// RetryFailed 失敗済みジョブを持つ画像も再投入するかどうか
	RetryFailed bool
}

// ProcessImagesResult バッチ画像処理の実行結果
type ProcessImagesResult struct {
	// ProcessedMessages 処理が完了したメッセージ数
	ProcessedMessages int
	// SubmittedJobs 投入した画像埋め込みジョブ数
	SubmittedJobs int
}

// ImageIndexer CLIバッチ用の画像インデックス操作クライアント
type ImageIndexer struct {
	images *imageJobHandler
}

// NewImageIndexer CLIバッチ用の画像インデックス操作クライアントを生成します
func NewImageIndexer(repo repository.Repository, fs storage.FileStorage, logger *zap.Logger, config ESEngineConfig) (*ImageIndexer, error) {
	client, err := newESClient(config, logger)
	if err != nil {
		return nil, err
	}

	return &ImageIndexer{
		images: &imageJobHandler{
			client: client,
			repo:   repo,
			fs:     fs,
			embeddingClient: NewEmbeddingClient(EmbeddingClientConfig{
				URL:         config.ImageSearch.URL,
				APIKey:      config.ImageSearch.APIKey,
				TextTimeout: config.ImageSearch.TextTimeout,
			}),
			imageConfig: config.ImageSearch,
			l:           logger.Named("image-indexer"),
		},
	}, nil
}

type imageJobSummary struct {
	hasNonFailed bool
	hasFailed    bool
}

func (s imageJobSummary) shouldSkip(retryFailed bool) bool {
	if s.hasNonFailed {
		return true
	}
	return s.hasFailed && !retryFailed
}

func summarizeImageJobs(jobs []*model.ImageEmbeddingJob) map[uuid.UUID]map[uuid.UUID]imageJobSummary {
	summary := make(map[uuid.UUID]map[uuid.UUID]imageJobSummary)
	for _, job := range jobs {
		byFile := summary[job.MessageID]
		if byFile == nil {
			byFile = make(map[uuid.UUID]imageJobSummary)
			summary[job.MessageID] = byFile
		}
		entry := byFile[job.FileID]
		if job.Status == model.ImageEmbeddingJobFailed {
			entry.hasFailed = true
		} else {
			entry.hasNonFailed = true
		}
		byFile[job.FileID] = entry
	}
	return summary
}

func extractIndexedImageFileIDs(hits []esSearchHit, logger *zap.Logger) ([]uuid.UUID, map[uuid.UUID]map[uuid.UUID]bool) {
	indexedByMessage := make(map[uuid.UUID]map[uuid.UUID]bool, len(hits))
	messageIDs := make([]uuid.UUID, 0, len(hits))
	for _, hit := range hits {
		messageID, err := uuid.FromString(hit.ID)
		if err != nil {
			if logger != nil {
				logger.Warn("invalid message ID in ES", zap.String("id", hit.ID))
			}
			continue
		}
		messageIDs = append(messageIDs, messageID)
		for _, vector := range hit.Source.ImageVectors {
			fileID, err := uuid.FromString(vector.FileID)
			if err != nil {
				continue
			}
			if indexedByMessage[messageID] == nil {
				indexedByMessage[messageID] = make(map[uuid.UUID]bool)
			}
			indexedByMessage[messageID][fileID] = true
		}
	}
	return messageIDs, indexedByMessage
}

// ProcessImagesForMessages バッチ用: 指定メッセージの画像ジョブを投入する
// 完了待ちはせず、結果の反映はwebhook/reconcileに任せる
func (idx *ImageIndexer) ProcessImagesForMessages(ctx context.Context, messages []*model.Message, opts ProcessImagesOptions) (ProcessImagesResult, error) {
	if idx == nil || !idx.images.available() || idx.images.fs == nil {
		return ProcessImagesResult{}, ErrImageSearchUnavailable
	}
	if len(messages) == 0 {
		return ProcessImagesResult{}, nil
	}

	messageIDs := make([]uuid.UUID, 0, len(messages))
	for _, msg := range messages {
		messageIDs = append(messageIDs, msg.ID)
	}
	indexed, err := idx.getIndexedImageFileIDs(ctx, messageIDs)
	if err != nil {
		return ProcessImagesResult{}, err
	}

	existingJobs, err := idx.images.repo.GetImageEmbeddingJobsByMessageIDs(ctx, messageIDs)
	if err != nil {
		return ProcessImagesResult{}, err
	}
	jobSummary := summarizeImageJobs(existingJobs)

	var res ProcessImagesResult
	var lastAttemptAt time.Time
	var lastWaitLogAt time.Time

	for _, msg := range messages {
		if err := ctx.Err(); err != nil {
			return res, err
		}
		if opts.Limit > 0 && res.SubmittedJobs >= opts.Limit {
			return res, nil
		}

		fileIDs := collectEmbeddableImageFileIDs(ctx, idx.images.repo, idx.images.l, msg)
		if err := ctx.Err(); err != nil {
			return res, err
		}
		for _, fileID := range fileIDs {
			if indexed[msg.ID][fileID] || jobSummary[msg.ID][fileID].shouldSkip(opts.RetryFailed) {
				continue
			}
			if opts.Limit > 0 && res.SubmittedJobs >= opts.Limit {
				return res, nil
			}

			if opts.MaxPending > 0 {
				if err := idx.waitForPendingSlot(ctx, opts.MaxPending, opts.PendingPollInterval, &lastWaitLogAt); err != nil {
					return res, err
				}
			}

			if opts.Interval > 0 && !lastAttemptAt.IsZero() {
				if wait := opts.Interval - time.Since(lastAttemptAt); wait > 0 {
					select {
					case <-ctx.Done():
						return res, ctx.Err()
					case <-time.After(wait):
					}
				}
			}

			task := imageProcessTask{
				MessageID: msg.ID,
				FileID:    fileID,
			}
			_, err := idx.images.submitImageTask(ctx, task)
			lastAttemptAt = time.Now()
			if err != nil {
				idx.images.l.Warn("batch: failed to submit image task",
					zap.Stringer("messageID", msg.ID),
					zap.Stringer("fileID", fileID),
					zap.Error(err))
			} else {
				res.SubmittedJobs++
				if jobSummary[msg.ID] == nil {
					jobSummary[msg.ID] = make(map[uuid.UUID]imageJobSummary)
				}
				entry := jobSummary[msg.ID][fileID]
				entry.hasNonFailed = true
				jobSummary[msg.ID][fileID] = entry
			}

			if err := ctx.Err(); err != nil {
				return res, err
			}
		}

		res.ProcessedMessages++
	}

	return res, nil
}

func (idx *ImageIndexer) waitForPendingSlot(ctx context.Context, maxPending int, pollInterval time.Duration, lastLogAt *time.Time) error {
	if pollInterval <= 0 {
		pollInterval = imageJobPendingPollInterval
	}
	for {
		count, err := idx.images.repo.CountUnfinishedImageEmbeddingJobs(ctx)
		if err != nil {
			return fmt.Errorf("failed to count unfinished image embedding jobs: %w", err)
		}
		if count < int64(maxPending) {
			return nil
		}
		if lastLogAt.IsZero() || time.Since(*lastLogAt) >= imageJobWaitLogInterval {
			idx.images.l.Info("waiting for unfinished image embedding jobs to decrease",
				zap.Int64("unfinished", count),
				zap.Int("maxPending", maxPending))
			*lastLogAt = time.Now()
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(pollInterval):
		}
	}
}

// getIndexedImageFileIDs ESに登録済みの画像ファイルIDをメッセージごとに取得する
func (idx *ImageIndexer) getIndexedImageFileIDs(ctx context.Context, messageIDs []uuid.UUID) (map[uuid.UUID]map[uuid.UUID]bool, error) {
	if len(messageIDs) == 0 {
		return map[uuid.UUID]map[uuid.UUID]bool{}, nil
	}

	ids := make([]string, 0, len(messageIDs))
	for _, id := range messageIDs {
		ids = append(ids, id.String())
	}

	body := m{
		"query":   m{"ids": m{"values": ids}},
		"_source": []string{"imageVector.fileId"},
		"size":    len(ids),
	}
	b, err := jsonutil.Marshal(body)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal query: %w", err)
	}

	sr, err := idx.images.client.Search(
		idx.images.client.Search.WithContext(ctx),
		idx.images.client.Search.WithIndex(getIndexName(esMessageIndex)),
		idx.images.client.Search.WithBody(bytes.NewReader(b)),
	)
	if err != nil {
		return nil, fmt.Errorf("failed to search indexed images: %w", err)
	}
	defer sr.Body.Close()

	if sr.IsError() {
		return nil, fmt.Errorf("failed to search indexed images: [%d] %s", sr.StatusCode, readESErrorBody(sr.Body))
	}

	var res esSearchResponse
	if err := jsonutil.Decode(sr.Body, &res); err != nil {
		return nil, fmt.Errorf("failed to decode search response: %w", err)
	}

	_, indexed := extractIndexedImageFileIDs(res.Hits.Hits, nil)
	return indexed, nil
}

// GetUnprocessedImageMessageIDs 画像付きだがインデックス未処理のメッセージIDを取得する
func (idx *ImageIndexer) GetUnprocessedImageMessageIDs(ctx context.Context, retryFailed bool) ([]uuid.UUID, error) {
	if idx == nil || idx.images == nil {
		return nil, ErrImageSearchUnavailable
	}

	const (
		pitKeepAlive = "5m"
		pitPageSize  = 1000
		dbBatchSize  = 100
	)

	pitRes, err := idx.images.client.OpenPointInTime(
		[]string{getIndexName(esMessageIndex)},
		pitKeepAlive,
		idx.images.client.OpenPointInTime.WithContext(ctx),
	)
	if err != nil {
		return nil, fmt.Errorf("failed to open point in time: %w", err)
	}
	var pit struct {
		ID string `json:"id"`
	}
	if pitRes.IsError() {
		errBody := readESErrorBody(pitRes.Body)
		pitRes.Body.Close()
		return nil, fmt.Errorf("failed to open point in time: [%d] %s", pitRes.StatusCode, errBody)
	}
	err = jsonutil.Decode(pitRes.Body, &pit)
	pitRes.Body.Close()
	if err != nil {
		return nil, fmt.Errorf("failed to decode point in time response: %w", err)
	}
	if pit.ID == "" {
		return nil, errors.New("empty point in time id returned from ES")
	}

	pitID := pit.ID
	defer func() {
		closeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		closeBody, err := jsonutil.Marshal(m{"id": pitID})
		if err != nil {
			idx.images.l.Warn("failed to marshal close point in time body", zap.Error(err))
			return
		}
		closeRes, err := idx.images.client.ClosePointInTime(
			idx.images.client.ClosePointInTime.WithContext(closeCtx),
			idx.images.client.ClosePointInTime.WithBody(bytes.NewReader(closeBody)),
		)
		if err != nil {
			idx.images.l.Warn("failed to close point in time", zap.Error(err))
			return
		}
		defer closeRes.Body.Close()
		if closeRes.IsError() {
			idx.images.l.Warn("failed to close point in time",
				zap.Int("statusCode", closeRes.StatusCode),
				zap.String("body", readESErrorBody(closeRes.Body)))
		}
	}()

	var searchAfter []any
	var unprocessed []uuid.UUID

	for {
		body := m{
			"query":            m{"term": m{"hasImage": m{"value": true}}},
			"size":             pitPageSize,
			"sort":             []m{{"_shard_doc": "asc"}},
			"pit":              m{"id": pitID, "keep_alive": pitKeepAlive},
			"_source":          []string{"imageVector.fileId"},
			"track_total_hits": false,
		}
		if searchAfter != nil {
			body["search_after"] = searchAfter
		}

		b, err := jsonutil.Marshal(body)
		if err != nil {
			return nil, fmt.Errorf("failed to marshal query: %w", err)
		}

		sr, err := idx.images.client.Search(
			idx.images.client.Search.WithContext(ctx),
			idx.images.client.Search.WithBody(bytes.NewReader(b)),
		)
		if err != nil {
			return nil, fmt.Errorf("failed to search image messages: %w", err)
		}

		if sr.IsError() {
			errBody := readESErrorBody(sr.Body)
			sr.Body.Close()
			return nil, fmt.Errorf("failed to search image messages: [%d] %s", sr.StatusCode, errBody)
		}

		var res esSearchResponse
		err = jsonutil.Decode(sr.Body, &res)
		sr.Body.Close()
		if err != nil {
			return nil, fmt.Errorf("failed to decode search response: %w", err)
		}
		if res.PitID != "" {
			pitID = res.PitID
		}

		hits := res.Hits.Hits
		if len(hits) == 0 {
			break
		}

		pageUnprocessed, err := idx.filterUnprocessedPage(ctx, hits, retryFailed, dbBatchSize)
		if err != nil {
			return nil, err
		}
		unprocessed = append(unprocessed, pageUnprocessed...)

		lastHit := hits[len(hits)-1]
		if len(lastHit.Sort) == 0 || len(hits) < pitPageSize {
			break
		}
		searchAfter = lastHit.Sort
	}

	return unprocessed, nil
}

func (idx *ImageIndexer) filterUnprocessedPage(ctx context.Context, hits []esSearchHit, retryFailed bool, dbBatchSize int) ([]uuid.UUID, error) {
	messageIDs, indexedByMessage := extractIndexedImageFileIDs(hits, idx.images.l)
	var unprocessed []uuid.UUID

	for start := 0; start < len(messageIDs); start += dbBatchSize {
		end := min(start+dbBatchSize, len(messageIDs))
		batch := messageIDs[start:end]

		messages, _, err := idx.images.repo.GetMessages(ctx, repository.MessagesQuery{
			IDIn:           optional.From(batch),
			Limit:          len(batch),
			DisablePreload: true,
		})
		if err != nil {
			return nil, err
		}

		jobs, err := idx.images.repo.GetImageEmbeddingJobsByMessageIDs(ctx, batch)
		if err != nil {
			return nil, err
		}
		jobSummary := summarizeImageJobs(jobs)

		for _, msg := range messages {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			fileIDs := collectEmbeddableImageFileIDs(ctx, idx.images.repo, idx.images.l, msg)
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			for _, fileID := range fileIDs {
				if indexedByMessage[msg.ID][fileID] || jobSummary[msg.ID][fileID].shouldSkip(retryFailed) {
					continue
				}
				unprocessed = append(unprocessed, msg.ID)
				break
			}
		}
	}

	return unprocessed, nil
}

// ClearImageIndex 全メッセージの画像ベクトルと画像埋め込みジョブを削除する
func (idx *ImageIndexer) ClearImageIndex(ctx context.Context) error {
	if idx == nil || idx.images == nil {
		return ErrImageSearchUnavailable
	}

	body := m{
		"query": m{
			"nested": m{
				"path":  "imageVector",
				"query": m{"exists": m{"field": "imageVector.fileId"}},
			},
		},
		"script": m{
			"source": "if (ctx._source.imageVector != null) { ctx._source.remove('imageVector'); } else { ctx.op = 'noop'; }",
			"lang":   "painless",
		},
	}

	b, err := jsonutil.Marshal(body)
	if err != nil {
		return fmt.Errorf("failed to marshal update_by_query body: %w", err)
	}

	res, err := idx.images.client.UpdateByQuery(
		[]string{getIndexName(esMessageIndex)},
		idx.images.client.UpdateByQuery.WithContext(ctx),
		idx.images.client.UpdateByQuery.WithBody(bytes.NewReader(b)),
		idx.images.client.UpdateByQuery.WithConflicts("proceed"),
		idx.images.client.UpdateByQuery.WithRefresh(true),
	)
	if err != nil {
		return fmt.Errorf("failed to clear image index: %w", err)
	}
	defer res.Body.Close()

	if res.IsError() {
		return fmt.Errorf("ES update_by_query error: [%d] %s", res.StatusCode, readESErrorBody(res.Body))
	}

	var updateRes struct {
		VersionConflicts int64 `json:"version_conflicts"`
		Failures         []any `json:"failures"`
	}
	if err := jsonutil.Decode(res.Body, &updateRes); err != nil {
		return fmt.Errorf("failed to decode update_by_query response: %w", err)
	}
	if len(updateRes.Failures) > 0 {
		return fmt.Errorf("ES update_by_query completed with %d failure(s)", len(updateRes.Failures))
	}
	if updateRes.VersionConflicts > 0 {
		idx.images.l.Warn("clear image index encountered version conflicts",
			zap.Int64("versionConflicts", updateRes.VersionConflicts))
	}

	if err := idx.images.repo.DeleteAllImageEmbeddingJobs(ctx); err != nil {
		return fmt.Errorf("failed to delete image embedding jobs: %w", err)
	}

	idx.images.l.Info("cleared image index data from all messages")
	return nil
}
