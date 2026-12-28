package cmd

import (
	"context"
	"fmt"
	"net"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/gofrs/uuid"
	"github.com/labstack/echo/v5"
	"github.com/leandro-lugaresi/hub"
	"github.com/spf13/cobra"
	"go.uber.org/zap"
	"golang.org/x/sync/errgroup"

	"github.com/traPtitech/traQ/repository"
	"github.com/traPtitech/traQ/repository/gorm"
	"github.com/traPtitech/traQ/service"
	"github.com/traPtitech/traQ/service/file"
	"github.com/traPtitech/traQ/service/qall"
	"github.com/traPtitech/traQ/service/rbac/role"
	"github.com/traPtitech/traQ/utils/jwt"
	"github.com/traPtitech/traQ/utils/random"
	"github.com/traPtitech/traQ/utils/telemetry"
	"github.com/traPtitech/traQ/utils/twemoji"
)

// serveCommand サーバー起動コマンド
func serveCommand() *cobra.Command {
	var skipInitEmojis bool

	cmd := cobra.Command{
		Use:   "serve",
		Short: "Serve traQ API",
		RunE: func(cmd *cobra.Command, _ []string) error {
			// Logger
			logger, gormLogger := getLogger()
			defer logger.Sync()

			logger.Info(fmt.Sprintf("traQ %s (revision %s)", Version, Revision))

			// OpenTelemetry
			shutdownTelemetry, err := telemetry.Init(context.Background(), "traQ")
			if err != nil {
				logger.Fatal("failed to initialize OpenTelemetry", zap.Error(err))
			}
			defer func() {
				if err := shutdownTelemetry(context.Background()); err != nil {
					logger.Error("failed to shutdown OpenTelemetry", zap.Error(err))
				}
			}()

			// Stackdriver Profiler
			if c.GCP.Stackdriver.Profiler.Enabled {
				if err := initStackdriverProfiler(&c); err != nil {
					logger.Fatal("failed to setup Stackdriver Profiler", zap.Error(err))
				}
				logger.Info("stackdriver profiler started")
			}

			// Message Hub
			hub := hub.New()

			// Database
			logger.Info("connecting database...")
			engine, err := c.getDatabase()
			if err != nil {
				logger.Fatal("failed to connect database", zap.Error(err))
			}
			engine.Logger = gormLogger
			db, err := engine.DB()
			if err != nil {
				logger.Fatal("failed to get *sql.DB", zap.Error(err))
			}
			defer db.Close()
			logger.Info("database connection was established")

			// FileStorage
			logger.Info("checking file storage...")
			fs, err := c.getFileStorage()
			if err != nil {
				logger.Fatal("failed to setup file storage", zap.Error(err))
			}
			logger.Info("file storage is ok")

			// Repository
			logger.Info("setting up repository...")
			repo, init, err := gorm.NewGormRepository(engine, hub, logger, true)
			if err != nil {
				logger.Fatal("failed to initialize repository", zap.Error(err))
			}
			logger.Info("repository was set up")

			// JWT for QRCode and OIDC
			if priv := c.JWT.Keys.Private; priv != "" {
				privRaw, err := os.ReadFile(priv)
				if err != nil {
					logger.Fatal("failed to read jwt private key", zap.Error(err))
				}
				if err := jwt.SetupSigner(privRaw); err != nil {
					logger.Fatal("failed to setup signer", zap.Error(err))
				}
			} else {
				// 一時鍵を発行
				privRaw, pubRaw := random.GenerateECDSAKey()
				_ = jwt.SetupSigner(privRaw)
				logger.Warn("a temporary key for QRCode JWT was generated. This key is valid only during this running.", zap.String("public_key", string(pubRaw)))
			}

			lifecycleCtx, stopLifecycle := context.WithCancel(cmd.Context())
			defer stopLifecycle()

			// サーバー作成
			server, err := newServer(lifecycleCtx, hub, engine, repo, fs, logger, &c)
			if err != nil {
				logger.Fatal("failed to create server", zap.Error(err))
			}

			// 初期化
			if init {
				logger.Info("data initializing...")

				// システムユーザーロール投入
				if err := repo.CreateUserRoles(context.Background(), role.SystemRoleModels()...); err != nil {
					logger.Fatal("failed to init system user roles", zap.Error(err))
				}
				if err := server.SS.RBAC.Reload(); err != nil {
					logger.Fatal("failed to reload rbac", zap.Error(err))
				}

				// 管理者ユーザーの作成
				fid, err := file.GenerateIconFile(context.Background(), server.SS.FileManager, "traq")
				if err != nil {
					logger.Fatal("failed to generate icon file", zap.Error(err))
				}
				u, err := repo.CreateUser(context.Background(), repository.CreateUserArgs{
					Name:       "traq",
					Password:   "traq",
					Role:       role.Admin,
					IconFileID: fid,
				})
				if err == nil {
					logger.Info("traq user was created", zap.Stringer("uid", u.GetID()))
				} else {
					logger.Fatal("failed to init admin user", zap.Error(err))
				}

				// generalチャンネル作成
				if ch, err := server.SS.ChannelManager.CreatePublicChannel(context.Background(), "general", uuid.Nil, uuid.Nil); err == nil {
					logger.Info("#general was created", zap.Stringer("cid", ch.ID))
				} else {
					logger.Error("failed to init general channel", zap.Error(err))
				}

				// unicodeスタンプインストール
				if !skipInitEmojis {
					if err := twemoji.Install(repo, server.SS.FileManager, logger, false); err != nil {
						logger.Error("failed to install unicode emojis", zap.Error(err))
					}
				}

				logger.Info("data initialization finished")
			}

			sigCtx, stop := signal.NotifyContext(cmd.Context(), syscall.SIGINT, syscall.SIGTERM)
			if c.LiveKit.Host != "" {
				loadQallRoomStates(sigCtx, server.SS.QallRoomStateManager, logger)
			}

			serveCtx, serveCancel := context.WithCancel(cmd.Context())
			server.routerCancel = serveCancel
			server.routerStopped = make(chan struct{})
			timeout := time.Duration(c.ShutdownTimeout) * time.Second
			serveResult := make(chan error, 1)
			go func() {
				serveResult <- server.Start(serveCtx, fmt.Sprintf(":%d", c.Port), timeout)
			}()

			var serveErr error
			select {
			case <-sigCtx.Done():
			case serveErr = <-serveResult:
			}
			stop()
			stopLifecycle()

			logger.Info("traQ shutting down...")
			ctx, cancel := context.WithTimeout(context.Background(), timeout)
			defer cancel()
			if err := server.Shutdown(ctx); err != nil {
				logger.Warn("abnormal shutdown", zap.Error(err))
			}
			logger.Info("traQ shutdown")
			if serveErr != nil {
				return fmt.Errorf("failed to serve traQ: %w", serveErr)
			}
			return nil
		},
	}

	flags := cmd.Flags()
	flags.BoolVar(&skipInitEmojis, "skip-init-emojis", false, "skip initializing Unicode Emoji stamps")

	return &cmd
}

type Server struct {
	L             *zap.Logger
	SS            *service.Services
	Router        *echo.Echo
	Hub           *hub.Hub
	Repo          repository.Repository
	routerCancel  context.CancelFunc
	routerStopped chan struct{}
}

func (s *Server) Start(ctx context.Context, address string, gracefulTimeout time.Duration) error {
	s.SS.StampThrottler.Start()

	if s.routerStopped == nil {
		s.routerStopped = make(chan struct{})
	}
	defer close(s.routerStopped)
	sc := echo.StartConfig{
		Address:         address,
		HideBanner:      true,
		HidePort:        true,
		GracefulTimeout: gracefulTimeout,
		ListenerAddrFunc: func(_ net.Addr) {
			s.L.Info("traQ started")
		},
	}
	return sc.Start(ctx, s.Router)
}

func (s *Server) Shutdown(ctx context.Context) error {
	originalCtx := ctx
	eg, ctx := errgroup.WithContext(ctx)
	eg.Go(func() error {
		if s.routerCancel != nil {
			s.routerCancel()
		}
		if s.routerStopped != nil {
			select {
			case <-s.routerStopped:
				s.L.Info("Router shutdown")
				return nil
			case <-originalCtx.Done():
				s.L.Warn("Router shutdown timed out", zap.Error(originalCtx.Err()))
				return originalCtx.Err()
			}
		}
		s.L.Info("Router shutdown")
		return nil
	})
	eg.Go(func() error {
		err := s.SS.WS.Close()
		s.L.Info("WebSocket shutdown")
		return err
	})
	eg.Go(func() error {
		err := s.SS.BotWS.Close()
		s.L.Info("Bot WebSocket shutdown")
		return err
	})
	eg.Go(func() error {
		err := s.SS.BOT.Shutdown(ctx)
		s.L.Info("Bot shutdown")
		return err
	})
	eg.Go(func() error {
		err := s.SS.OGP.Shutdown()
		s.L.Info("OGP shutdown")
		return err
	})
	eg.Go(func() error {
		s.SS.FCM.Close()
		s.L.Info("FCM shutdown")
		return nil
	})
	eg.Go(func() error {
		s.SS.ChannelManager.Wait()
		s.L.Info("Channel manager shutdown")
		return nil
	})
	eg.Go(func() error {
		err := s.SS.MessageManager.Wait(ctx)
		s.L.Info("Message manager shutdown")
		return err
	})
	return eg.Wait()
}

func loadQallRoomStates(ctx context.Context, manager qall.RoomStateManager, logger *zap.Logger) {
	load := func() error {
		ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		return manager.InitializeRoomState(ctx)
	}
	err := load()
	if err == nil {
		logger.Info("qall room states were loaded from livekit")
		return
	}
	logger.Warn("failed to load qall room states from livekit, retrying in the background", zap.Error(err))
	go func() {
		ticker := time.NewTicker(30 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
			if err := load(); err != nil {
				if ctx.Err() != nil {
					return
				}
				logger.Warn("failed to load qall room states from livekit", zap.Error(err))
				continue
			}
			logger.Info("qall room states were loaded from livekit")
			return
		}
	}()
}
