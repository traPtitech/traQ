package cmd

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/leandro-lugaresi/hub"
	"github.com/spf13/cobra"
	"go.uber.org/zap"
	"gorm.io/gorm/logger"

	"github.com/traPtitech/traQ/repository"
	"github.com/traPtitech/traQ/repository/gorm"
	"github.com/traPtitech/traQ/service/search"
	"github.com/traPtitech/traQ/utils/optional"
	"github.com/traPtitech/traQ/utils/storage"
)

const (
	imageIndexBatchSize         = 100
	defaultImageIndexMaxPending = 20
)

func imageIndexCommand() *cobra.Command {
	cmd := cobra.Command{
		Use:   "image-index",
		Short: "Manage image search index",
	}

	cmd.AddCommand(
		imageIndexCreateCommand(),
		imageIndexClearCommand(),
	)

	return &cmd
}

func validateImageIndexClearConfig(esURL string) error {
	if strings.TrimSpace(esURL) == "" {
		return errors.New("elasticsearch is not configured: es.url is empty")
	}
	return nil
}

func validateImageIndexCreateOptions(esURL, imageSearchURL string, maxPending int, interval time.Duration, limit int) error {
	if err := validateImageIndexClearConfig(esURL); err != nil {
		return err
	}
	if strings.TrimSpace(imageSearchURL) == "" {
		return errors.New("image search is not configured: imageSearch.url is empty")
	}
	if maxPending < 0 {
		return fmt.Errorf("invalid --max-pending (%d): must be >= 0", maxPending)
	}
	if interval < 0 {
		return fmt.Errorf("invalid --interval (%s): must be >= 0", interval)
	}
	if limit < 0 {
		return fmt.Errorf("invalid --limit (%d): must be >= 0", limit)
	}
	return nil
}

func setupImageIndexer(cliLogger *zap.Logger, gormLogger logger.Interface, withFileStorage bool) (repository.Repository, *search.ImageIndexer, func(), error) {
	engine, err := c.getDatabase()
	if err != nil {
		return nil, nil, nil, fmt.Errorf("failed to connect database: %w", err)
	}
	engine.Logger = gormLogger
	db, err := engine.DB()
	if err != nil {
		return nil, nil, nil, fmt.Errorf("failed to get *sql.DB: %w", err)
	}

	var fs storage.FileStorage
	if withFileStorage {
		fs, err = c.getFileStorage()
		if err != nil {
			_ = db.Close()
			return nil, nil, nil, fmt.Errorf("failed to setup file storage: %w", err)
		}
	}

	repo, _, err := gorm.NewGormRepository(engine, hub.New(), cliLogger, false)
	if err != nil {
		_ = db.Close()
		return nil, nil, nil, fmt.Errorf("failed to initialize repository: %w", err)
	}

	indexer, err := search.NewImageIndexer(repo, fs, cliLogger, provideESEngineConfig(&c))
	if err != nil {
		_ = db.Close()
		return nil, nil, nil, fmt.Errorf("failed to initialize image indexer: %w", err)
	}

	cleanup := func() {
		_ = db.Close()
	}
	return repo, indexer, cleanup, nil
}

func imageIndexCreateCommand() *cobra.Command {
	var clearIndex bool
	var retryFailed bool
	var maxPending int
	var interval time.Duration
	var limit int

	cmd := cobra.Command{
		Use:   "create",
		Short: "Index unprocessed message images for Elasticsearch",
		Long: `Process messages with image attachments incrementally and submit embedding jobs
to update Elasticsearch imageVector fields.

Only images that have not yet been indexed or queued are targeted.
Use --clear to remove existing image index data before processing.
Use --retry-failed to retry images whose previous embedding jobs failed.
Use --max-pending, --interval, and --limit to control submission rate and batch size.`,
		Run: func(_ *cobra.Command, _ []string) {
			logger, gormLogger := getCLILoggers()
			if err := runImageIndexCreate(logger, gormLogger, clearIndex, retryFailed, maxPending, interval, limit); err != nil {
				logger.Error("image-index create failed", zap.Error(err))
				_ = logger.Sync()
				os.Exit(1)
			}
			_ = logger.Sync()
		},
	}

	cmd.Flags().BoolVar(&clearIndex, "clear", false, "Clear existing image index data before processing (use when embedding model has changed)")
	cmd.Flags().BoolVar(&retryFailed, "retry-failed", false, "Retry images whose previous embedding jobs failed")
	cmd.Flags().IntVar(&maxPending, "max-pending", defaultImageIndexMaxPending, "Maximum number of unfinished (pending/processing) image embedding jobs allowed before waiting (0 for unlimited)")
	cmd.Flags().DurationVar(&interval, "interval", 0, "Minimum interval between image job submissions (e.g. 500ms, 1s; 0 for no wait)")
	cmd.Flags().IntVar(&limit, "limit", 0, "Maximum number of image embedding jobs to submit in this run (0 for unlimited)")

	return &cmd
}

func runImageIndexCreate(cliLogger *zap.Logger, gormLogger logger.Interface, clearIndex, retryFailed bool, maxPending int, interval time.Duration, limit int) error {
	if err := validateImageIndexCreateOptions(c.ES.URL, c.ImageSearch.URL, maxPending, interval, limit); err != nil {
		return err
	}

	cliLogger.Info("starting image index batch",
		zap.Int("maxPending", maxPending),
		zap.Duration("interval", interval),
		zap.Int("limit", limit))

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	repo, indexer, cleanup, err := setupImageIndexer(cliLogger, gormLogger, true)
	if err != nil {
		return err
	}
	defer cleanup()

	if clearIndex {
		cliLogger.Info("clearing existing image index data")
		if err := indexer.ClearImageIndex(ctx); err != nil {
			return fmt.Errorf("failed to clear image index: %w", err)
		}
	}

	unprocessedIDs, err := indexer.GetUnprocessedImageMessageIDs(ctx, retryFailed)
	if err != nil {
		return fmt.Errorf("failed to get unprocessed message IDs: %w", err)
	}
	cliLogger.Info(fmt.Sprintf("found %d unprocessed messages with images", len(unprocessedIDs)))

	totalProcessed := 0
	totalSubmitted := 0
	for i := 0; i < len(unprocessedIDs); i += imageIndexBatchSize {
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("image index batch interrupted (processedMessages=%d, submittedJobs=%d): %w", totalProcessed, totalSubmitted, err)
		}

		end := min(i+imageIndexBatchSize, len(unprocessedIDs))
		batch := unprocessedIDs[i:end]

		messages, _, err := repo.GetMessages(ctx, repository.MessagesQuery{
			IDIn:           optional.From(batch),
			Limit:          len(batch),
			DisablePreload: true,
		})
		if err != nil {
			return fmt.Errorf("failed to get messages from DB (processedMessages=%d, submittedJobs=%d): %w", totalProcessed, totalSubmitted, err)
		}

		opts := search.ProcessImagesOptions{
			MaxPending:  maxPending,
			Interval:    interval,
			RetryFailed: retryFailed,
		}
		if limit > 0 {
			opts.Limit = limit - totalSubmitted
		}

		res, err := indexer.ProcessImagesForMessages(ctx, messages, opts)
		totalProcessed += res.ProcessedMessages
		totalSubmitted += res.SubmittedJobs
		if err != nil {
			cliLogger.Error("failed to process image batch",
				zap.Error(err),
				zap.Int("processedMessages", totalProcessed),
				zap.Int("submittedJobs", totalSubmitted))
			return fmt.Errorf("failed to process image batch: %w", err)
		}

		if limit > 0 && totalSubmitted >= limit {
			cliLogger.Info("reached image job submission limit",
				zap.Int("limit", limit),
				zap.Int("processedMessages", totalProcessed),
				zap.Int("submittedJobs", totalSubmitted))
			break
		}

		if missing := len(batch) - len(messages); missing > 0 {
			totalProcessed += missing
		}
		cliLogger.Info(fmt.Sprintf("processed %d/%d messages (submitted %d jobs)", totalProcessed, len(unprocessedIDs), totalSubmitted))
	}

	cliLogger.Info("image index batch completed",
		zap.Int("processed", totalProcessed),
		zap.Int("submitted", totalSubmitted))
	return nil
}

func imageIndexClearCommand() *cobra.Command {
	cmd := cobra.Command{
		Use:   "clear",
		Short: "Clear image embedding data from Elasticsearch index",
		Long:  "Remove imageVector fields from all documents and delete image embedding jobs. Run 'traQ image-index create' afterwards to re-process.",
		Run: func(_ *cobra.Command, _ []string) {
			logger, gormLogger := getCLILoggers()
			if err := runImageIndexClear(logger, gormLogger); err != nil {
				logger.Error("image-index clear failed", zap.Error(err))
				_ = logger.Sync()
				os.Exit(1)
			}
			_ = logger.Sync()
		},
	}

	return &cmd
}

func runImageIndexClear(cliLogger *zap.Logger, gormLogger logger.Interface) error {
	if err := validateImageIndexClearConfig(c.ES.URL); err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	_, indexer, cleanup, err := setupImageIndexer(cliLogger, gormLogger, false)
	if err != nil {
		return err
	}
	defer cleanup()

	if err := indexer.ClearImageIndex(ctx); err != nil {
		return fmt.Errorf("failed to clear image index: %w", err)
	}
	cliLogger.Info("image index data cleared successfully")
	return nil
}
