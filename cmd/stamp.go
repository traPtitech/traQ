package cmd

import (
	"github.com/leandro-lugaresi/hub"
	"github.com/spf13/cobra"
	"go.uber.org/zap"

	"github.com/traPtitech/traQ/repository/gorm"
	"github.com/traPtitech/traQ/service/file"
	"github.com/traPtitech/traQ/service/imaging"
	"github.com/traPtitech/traQ/service/stamp"
	"github.com/traPtitech/traQ/utils/twemoji"
)

// stampCommand traQスタンプ操作コマンド
func stampCommand() *cobra.Command {
	cmd := cobra.Command{
		Use:   "stamp",
		Short: "manage stamps",
	}

	cmd.AddCommand(
		stampInstallEmojisCommand(),
	)

	return &cmd
}

// stampInstallEmojisCommand ユニコード絵文字スタンプをインストールするコマンド
func stampInstallEmojisCommand() *cobra.Command {
	var update bool

	cmd := cobra.Command{
		Use:   "install-emojis",
		Short: "download and install Unicode emojiMeta stamps",
		Run: func(_ *cobra.Command, _ []string) {
			// Logger
			logger, gormLogger := getCLILoggers()
			defer logger.Sync()

			// Database
			logger.Info("connecting database...")
			db, err := c.getDatabase()
			if err != nil {
				logger.Fatal("failed to connect database", zap.Error(err))
			}
			db.Logger = gormLogger
			sqlDB, err := db.DB()
			if err != nil {
				logger.Fatal("failed to get *sql.DB", zap.Error(err))
			}
			defer sqlDB.Close()

			// FileStorage
			fs, err := c.getFileStorage()
			if err != nil {
				logger.Fatal("failed to setup file storage", zap.Error(err))
			}

			// Repository
			h := hub.New()
			defer h.Close()
			repo, _, err := gorm.NewGormRepository(db, h, logger, false)
			if err != nil {
				logger.Fatal("failed to initialize repository", zap.Error(err))
			}
			fm, err := file.InitFileManager(repo, gorm.NewTransactionManager(db), fs, imaging.NewProcessor(provideImageProcessorConfig(&c)), logger)
			stamps := stamp.NewService(repo, gorm.NewTransactionManager(db), h)
			if err != nil {
				logger.Fatal("failed to initialize file manager", zap.Error(err))
			}

			if err := twemoji.Install(stamps, fm, logger, update); err != nil {
				logger.Fatal(err.Error())
			}
		},
	}

	flags := cmd.Flags()
	flags.BoolVar(&update, "update", false, "update(replace) existing Unicode emojiMeta stamp's image files")

	return &cmd
}
