package main

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/takshibayev-r/gamarjoba/internal/app"
	"github.com/takshibayev-r/gamarjoba/internal/config"
)

func main() {
	if err := run(); err != nil {
		slog.Error("worker stopped with error", slog.Any("error", err))
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}

	logger := app.NewLogger(os.Stdout, cfg.LogLevel, "worker", cfg.AppEnv)
	slog.SetDefault(logger)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	logger.Info("worker started; waiting for queue implementation")
	<-ctx.Done()
	logger.Info("worker stopped", slog.String("reason", ctx.Err().Error()))
	return nil
}
