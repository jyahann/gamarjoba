package config

import (
	"log/slog"
	"testing"
	"time"
)

func TestLoadFromDefaults(t *testing.T) {
	cfg, err := LoadFrom(func(string) string { return "" })
	if err != nil {
		t.Fatalf("LoadFrom() error = %v", err)
	}

	if cfg.AppEnv != "development" {
		t.Errorf("AppEnv = %q, want development", cfg.AppEnv)
	}
	if cfg.LogLevel != slog.LevelInfo {
		t.Errorf("LogLevel = %v, want info", cfg.LogLevel)
	}
	if got := cfg.API.Address(); got != "0.0.0.0:8080" {
		t.Errorf("API.Address() = %q, want 0.0.0.0:8080", got)
	}
	if cfg.API.ShutdownTimeout != 10*time.Second {
		t.Errorf("ShutdownTimeout = %v, want 10s", cfg.API.ShutdownTimeout)
	}
	if cfg.Database.ConnectTimeout != 10*time.Second {
		t.Errorf("Database.ConnectTimeout = %v, want 10s", cfg.Database.ConnectTimeout)
	}
	if cfg.Telegram.PollTimeout != 30*time.Second {
		t.Errorf("Telegram.PollTimeout = %v, want 30s", cfg.Telegram.PollTimeout)
	}
	if cfg.Telegram.HandlerConcurrency != 1 {
		t.Errorf("Telegram.HandlerConcurrency = %v, want 1", cfg.Telegram.HandlerConcurrency)
	}
	if cfg.Resume.MaxFileSizeBytes != 10*1024*1024 {
		t.Errorf("Resume.MaxFileSizeBytes = %d", cfg.Resume.MaxFileSizeBytes)
	}
}

func TestLoadFromOverrides(t *testing.T) {
	values := map[string]string{
		"APP_ENV":                      "test",
		"LOG_LEVEL":                    "debug",
		"API_HOST":                     "127.0.0.1",
		"API_PORT":                     "9090",
		"SHUTDOWN_TIMEOUT":             "3s",
		"DATABASE_URL":                 "postgres://database",
		"DATABASE_CONNECT_TIMEOUT":     "4s",
		"S3_USE_SSL":                   "true",
		"S3_REGION":                    "eu-test-1",
		"S3_AUTO_CREATE_BUCKET":        "true",
		"RESUME_MAX_FILE_SIZE_BYTES":   "2048",
		"TELEGRAM_BOT_TOKEN":           " token ",
		"TELEGRAM_POLL_TIMEOUT":        "20s",
		"TELEGRAM_RETRY_MIN_BACKOFF":   "2s",
		"TELEGRAM_RETRY_MAX_BACKOFF":   "10s",
		"TELEGRAM_UPDATE_STALE_AFTER":  "2m",
		"TELEGRAM_HANDLER_CONCURRENCY": "1",
	}

	cfg, err := LoadFrom(func(key string) string { return values[key] })
	if err != nil {
		t.Fatalf("LoadFrom() error = %v", err)
	}

	if cfg.LogLevel != slog.LevelDebug {
		t.Errorf("LogLevel = %v, want debug", cfg.LogLevel)
	}
	if got := cfg.API.Address(); got != "127.0.0.1:9090" {
		t.Errorf("API.Address() = %q, want 127.0.0.1:9090", got)
	}
	if cfg.API.ShutdownTimeout != 3*time.Second {
		t.Errorf("ShutdownTimeout = %v, want 3s", cfg.API.ShutdownTimeout)
	}
	if !cfg.S3.UseSSL {
		t.Error("S3.UseSSL = false, want true")
	}
	if !cfg.S3.AutoCreateBucket || cfg.S3.Region != "eu-test-1" {
		t.Errorf("S3 = %+v", cfg.S3)
	}
	if cfg.Resume.MaxFileSizeBytes != 2048 {
		t.Errorf("Resume.MaxFileSizeBytes = %d", cfg.Resume.MaxFileSizeBytes)
	}
	if cfg.Telegram.BotToken != "token" {
		t.Errorf("Telegram.BotToken = %q, want trimmed token", cfg.Telegram.BotToken)
	}
	if cfg.Database.URL != "postgres://database" {
		t.Errorf("Database.URL = %q, want configured URL", cfg.Database.URL)
	}
	if cfg.Telegram.RetryMaxBackoff != 10*time.Second {
		t.Errorf("RetryMaxBackoff = %v, want 10s", cfg.Telegram.RetryMaxBackoff)
	}
}

func TestLoadFromRejectsInvalidValues(t *testing.T) {
	tests := []struct {
		name  string
		key   string
		value string
	}{
		{name: "port", key: "API_PORT", value: "70000"},
		{name: "log level", key: "LOG_LEVEL", value: "verbose"},
		{name: "shutdown", key: "SHUTDOWN_TIMEOUT", value: "later"},
		{name: "S3 TLS", key: "S3_USE_SSL", value: "sometimes"},
		{name: "S3 auto create", key: "S3_AUTO_CREATE_BUCKET", value: "sometimes"},
		{name: "resume max bytes", key: "RESUME_MAX_FILE_SIZE_BYTES", value: "0"},
		{name: "poll timeout", key: "TELEGRAM_POLL_TIMEOUT", value: "never"},
		{name: "handler concurrency", key: "TELEGRAM_HANDLER_CONCURRENCY", value: "0"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := LoadFrom(func(key string) string {
				if key == tt.key {
					return tt.value
				}
				return ""
			})
			if err == nil {
				t.Fatal("LoadFrom() error = nil, want validation error")
			}
		})
	}
}

func TestProcessSpecificValidation(t *testing.T) {
	base, err := LoadFrom(func(string) string { return "" })
	if err != nil {
		t.Fatalf("LoadFrom() error = %v", err)
	}
	if err := base.ValidateAPI(); err == nil {
		t.Fatal("ValidateAPI() error = nil without DATABASE_URL")
	}
	if err := base.ValidateBot(); err == nil {
		t.Fatal("ValidateBot() error = nil without token and DATABASE_URL")
	}

	base.Database.URL = "postgres://database"
	if err := base.ValidateAPI(); err != nil {
		t.Fatalf("ValidateAPI() error = %v", err)
	}
	base.Telegram.BotToken = "token"
	base.S3.Endpoint = "http://storage:9000"
	base.S3.AccessKey = "access"
	base.S3.SecretKey = "secret"
	base.S3.Bucket = "bucket"
	if err := base.ValidateBot(); err != nil {
		t.Fatalf("ValidateBot() error = %v", err)
	}
}
