package main

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/takshibayev-r/gamarjoba/internal/adapters/postgres"
	"github.com/takshibayev-r/gamarjoba/internal/app"
	"github.com/takshibayev-r/gamarjoba/internal/config"
)

func main() {
	if err := run(); err != nil {
		slog.Error("api stopped with error", slog.Any("error", err))
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}

	logger := app.NewLogger(os.Stdout, cfg.LogLevel, "api", cfg.AppEnv)
	slog.SetDefault(logger)

	if err := cfg.ValidateAPI(); err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	connectCtx, cancel := context.WithTimeout(ctx, cfg.Database.ConnectTimeout)
	pool, err := postgres.Open(connectCtx, cfg.Database.URL)
	cancel()
	if err != nil {
		return err
	}
	defer pool.Close()

	handler := app.NewHealthHandler("api", pool.Ping)

	return app.RunHTTPServer(
		ctx,
		cfg.API.Address(),
		handler,
		cfg.API.ShutdownTimeout,
		logger,
	)
}
