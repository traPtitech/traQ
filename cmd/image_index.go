package cmd

import (
	"context"
	"fmt"
	"time"

	"github.com/spf13/cobra"
	"go.uber.org/zap"
	"gorm.io/gorm/logger"

	"github.com/traPtitech/traQ/repository"
	"github.com/traPtitech/traQ/repository/gorm"
	"github.com/traPtitech/traQ/service/channel"
	"github.com/traPtitech/traQ/service/message"
	"github.com/traPtitech/traQ/service/search"
	"github.com/traPtitech/traQ/utils/optional"
)

const (
	imageIndexBatchSize         = 100
	defaultImageIndexMaxPending = 20
)

// setupImageIndexDependencies image-index系コマンド共通の依存初期化を行う
func setupImageIndexDependencies(cliLogger *zap.Logger, gormLogger logger.Interface) (repository.Repository, search.Engine, func()) {
	// Database
	engine, err := c.getDatabase()
	if err != nil {
		cliLogger.Fatal("failed to connect database", zap.Error(err))
	}
	engine.Logger = gormLogger
	db, err := engine.DB()
	if err != nil {
		cliLogger.Fatal("failed to get *sql.DB", zap.Error(err))
	}

	// FileStorage
	fs, err := c.getFileStorage()
	if err != nil {
		cliLogger.Fatal("failed to setup file storage", zap.Error(err))
	}

	// Repository
	repo, _, err := gorm.NewGormRepository(engine, nil, cliLogger, false)
	if err != nil {
		cliLogger.Fatal("failed to initialize repository", zap.Error(err))
	}

	// Channel Manager
	cm, err := channel.InitChannelManager(repo, cliLogger)
	if err != nil {
		cliLogger.Fatal("failed to initialize channel manager", zap.Error(err))
	}

	// Message Manager
	mm, err := message.NewMessageManager(repo, cm, cliLogger)
	if err != nil {
		cliLogger.Fatal("failed to initialize message manager", zap.Error(err))
	}

	// Search Engine
	esConfig := provideESEngineConfig(&c)
	esConfig.DisableSyncLoop = true
	searchEngine, err := search.NewESEngine(mm, cm, repo, fs, cliLogger, esConfig)
	if err != nil {
		cliLogger.Fatal("failed to initialize search engine", zap.Error(err))
	}

	cleanup := func() {
		_ = searchEngine.Close()
		_ = db.Close()
	}
	return repo, searchEngine, cleanup
}

// imageIndexCommand 画像インデックス再作成コマンド
func imageIndexCommand() *cobra.Command {
	var clearIndex bool
	var retryFailed bool
	var maxPending int
	var interval time.Duration
	var limit int

	cmd := cobra.Command{
		Use:   "image-index",
		Short: "Reindex image embedding data for Elasticsearch",
		Long: `Process messages with image attachments and update Elasticsearch index
with embedding vectors.

Only messages that have not yet been processed are targeted.
Use --clear to remove existing image index data before processing,
which is useful when the embedding model has been changed.
Use --retry-failed to retry images whose previous jobs failed.
Use --max-pending, --interval, and --limit to control submission rate and batch size.`,
		Run: func(_ *cobra.Command, _ []string) {
			logger, gormLogger := getCLILoggers()
			defer logger.Sync()

			if maxPending < 0 {
				logger.Fatal("invalid --max-pending: must be >= 0", zap.Int("maxPending", maxPending))
			}
			if interval < 0 {
				logger.Fatal("invalid --interval: must be >= 0", zap.Duration("interval", interval))
			}
			if limit < 0 {
				logger.Fatal("invalid --limit: must be >= 0", zap.Int("limit", limit))
			}

			logger.Info("starting image index batch",
				zap.Int("maxPending", maxPending),
				zap.Duration("interval", interval),
				zap.Int("limit", limit))

			repo, searchEngine, cleanup := setupImageIndexDependencies(logger, gormLogger)
			defer cleanup()
			if provideESEngineConfig(&c).ImageSearch.URL == "" {
				logger.Fatal("image search is not configured: imageSearch.url is empty")
			}

			ctx := context.Background()

			// --clear: 既存の画像インデックスデータをクリア
			if clearIndex {
				logger.Info("clearing existing image index data")
				if err := searchEngine.ClearImageIndex(ctx); err != nil {
					logger.Fatal("failed to clear image index", zap.Error(err))
				}
			}

			// ESから未処理のメッセージIDを取得
			unprocessedIDs, err := searchEngine.GetUnprocessedImageMessageIDs(ctx, retryFailed)
			if err != nil {
				logger.Fatal("failed to get unprocessed message IDs", zap.Error(err))
			}
			logger.Info(fmt.Sprintf("found %d unprocessed messages with images", len(unprocessedIDs)))

			// バッチごとにDBからメッセージを取得して処理
			totalProcessed := 0
			totalSubmitted := 0
			for i := 0; i < len(unprocessedIDs); i += imageIndexBatchSize {
				end := i + imageIndexBatchSize
				if end > len(unprocessedIDs) {
					end = len(unprocessedIDs)
				}
				batch := unprocessedIDs[i:end]

				messages, _, err := repo.GetMessages(ctx, repository.MessagesQuery{
					IDIn:           optional.From(batch),
					Limit:          len(batch),
					DisablePreload: true,
				})
				if err != nil {
					logger.Fatal("failed to get messages from DB", zap.Error(err))
				}

				opts := search.ProcessImagesOptions{
					MaxPending: maxPending,
					Interval:   interval,
				}
				if limit > 0 {
					opts.Limit = limit - totalSubmitted
				}

				submitted, err := searchEngine.ProcessImagesForMessages(ctx, messages, opts)
				totalSubmitted += submitted
				if err != nil {
					logger.Error("failed to process image batch, progress is saved in ES",
						zap.Error(err),
						zap.Int("processedMessages", totalProcessed),
						zap.Int("submittedJobs", totalSubmitted))
					break
				}

				if limit > 0 && totalSubmitted >= limit {
					logger.Info("reached image job submission limit",
						zap.Int("limit", limit),
						zap.Int("submittedJobs", totalSubmitted))
					break
				}

				// DBから削除済みなどで取得できなかった分も進捗として数える
				totalProcessed += len(batch)
				logger.Info(fmt.Sprintf("processed %d/%d messages (submitted %d jobs)", totalProcessed, len(unprocessedIDs), totalSubmitted))
			}

			logger.Info("image index batch completed",
				zap.Int("processed", totalProcessed),
				zap.Int("submitted", totalSubmitted))
		},
	}

	cmd.Flags().BoolVar(&clearIndex, "clear", false, "Clear existing image index data before processing (use when embedding model has changed)")
	cmd.Flags().BoolVar(&retryFailed, "retry-failed", false, "Retry images whose previous embedding jobs failed")
	cmd.Flags().IntVar(&maxPending, "max-pending", defaultImageIndexMaxPending, "Maximum number of unfinished (pending/processing) image embedding jobs allowed before waiting (0 for unlimited)")
	cmd.Flags().DurationVar(&interval, "interval", 0, "Minimum interval between image job submissions (e.g. 500ms, 1s; 0 for no wait)")
	cmd.Flags().IntVar(&limit, "limit", 0, "Maximum number of image embedding jobs to submit in this run (0 for unlimited)")

	return &cmd
}

// imageIndexClearCommand 画像インデックスデータのみをクリアするコマンド
func imageIndexClearCommand() *cobra.Command {
	cmd := cobra.Command{
		Use:   "image-index-clear",
		Short: "Clear image embedding data from Elasticsearch index",
		Long:  "Remove imageVector fields from all documents and delete image embedding jobs. Run image-index afterwards to re-process.",
		Run: func(_ *cobra.Command, _ []string) {
			logger, gormLogger := getCLILoggers()
			defer logger.Sync()

			_, searchEngine, cleanup := setupImageIndexDependencies(logger, gormLogger)
			defer cleanup()

			ctx := context.Background()
			if err := searchEngine.ClearImageIndex(ctx); err != nil {
				logger.Fatal("failed to clear image index", zap.Error(err))
			}
			logger.Info("image index data cleared successfully")
		},
	}

	return &cmd
}
