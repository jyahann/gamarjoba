package main

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"time"

	minioadapter "github.com/takshibayev-r/gamarjoba/internal/adapters/minio"
	"github.com/takshibayev-r/gamarjoba/internal/adapters/postgres"
	telegramadapter "github.com/takshibayev-r/gamarjoba/internal/adapters/telegram"
	"github.com/takshibayev-r/gamarjoba/internal/app"
	"github.com/takshibayev-r/gamarjoba/internal/botapp"
	"github.com/takshibayev-r/gamarjoba/internal/config"
	"github.com/takshibayev-r/gamarjoba/internal/onboarding"
	"github.com/takshibayev-r/gamarjoba/internal/resumeupload"
)

func main() {
	if err := run(); err != nil {
		slog.Error("bot stopped with error", slog.Any("error", err))
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}

	logger := app.NewLogger(os.Stdout, cfg.LogLevel, "bot", cfg.AppEnv)
	slog.SetDefault(logger)

	if err := cfg.ValidateBot(); err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	connectCtx, cancelConnect := context.WithTimeout(ctx, cfg.Database.ConnectTimeout)
	pool, err := postgres.Open(connectCtx, cfg.Database.URL)
	cancelConnect()
	if err != nil {
		return err
	}
	defer pool.Close()

	storage, err := minioadapter.New(minioadapter.Config{
		Endpoint:  cfg.S3.Endpoint,
		AccessKey: cfg.S3.AccessKey,
		SecretKey: cfg.S3.SecretKey,
		Region:    cfg.S3.Region,
		UseSSL:    cfg.S3.UseSSL,
	})
	if err != nil {
		return err
	}
	storageCtx, cancelStorage := context.WithTimeout(ctx, cfg.Database.ConnectTimeout)
	err = storage.Ready(storageCtx, cfg.S3.Bucket, cfg.S3.AutoCreateBucket)
	cancelStorage()
	if err != nil {
		return err
	}

	client := telegramadapter.NewClient(
		cfg.Telegram.BotToken,
		cfg.Telegram.PollTimeout+10*time.Second,
	)
	checkCtx, cancelCheck := context.WithTimeout(ctx, 10*time.Second)
	err = client.Check(checkCtx)
	cancelCheck()
	if err != nil {
		return err
	}

	store := postgres.NewStore(pool)
	onboardingService := onboarding.NewService(
		store,
		cfg.Telegram.UpdateStaleAfter,
	)
	resumeService := resumeupload.NewService(
		store,
		client,
		storage,
		resumeupload.Settings{
			Bucket:       cfg.S3.Bucket,
			MaxFileBytes: cfg.Resume.MaxFileSizeBytes,
			StaleAfter:   cfg.Telegram.UpdateStaleAfter,
		},
	)
	service := botapp.New(onboardingService, resumeService)
	poller := telegramadapter.NewPoller(
		client,
		service,
		telegramadapter.PollerSettings{
			PollTimeout:     cfg.Telegram.PollTimeout,
			RetryMinBackoff: cfg.Telegram.RetryMinBackoff,
			RetryMaxBackoff: cfg.Telegram.RetryMaxBackoff,
		},
		logger,
	)

	logger.Info(
		"bot process started",
		slog.String("transport", "telegram_long_polling"),
		slog.String("status", "polling"),
		slog.Int("handler_concurrency", cfg.Telegram.HandlerConcurrency),
	)
	if err := poller.Run(ctx); err != nil {
		return err
	}
	reason := "polling completed"
	if ctx.Err() != nil {
		reason = ctx.Err().Error()
	}
	logger.Info("bot process stopped", slog.String("reason", reason))
	return nil
}
