// Package app wires process-level infrastructure and lifecycle concerns.
package app

import (
	"io"
	"log/slog"
)

// NewLogger creates a JSON structured logger at the configured level.
func NewLogger(output io.Writer, level slog.Level, service, environment string) *slog.Logger {
	handler := slog.NewJSONHandler(output, &slog.HandlerOptions{Level: level})
	return slog.New(handler).With(
		slog.String("service", service),
		slog.String("environment", environment),
	)
}
