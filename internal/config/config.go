// Package config loads and validates process configuration from environment variables.
package config

import (
	"fmt"
	"log/slog"
	"net"
	"strconv"
	"strings"
	"time"
)

const (
	defaultAPIHost        = "0.0.0.0"
	defaultAPIPort        = 8080
	defaultShutdownPeriod = 10 * time.Second
)

// Config contains configuration shared by the api, bot, and worker processes.
type Config struct {
	AppEnv   string
	LogLevel slog.Level
	API      API
	Database Database
	RedisURL string
	S3       S3
	Telegram Telegram
	Resume   Resume
}

// API contains HTTP server settings.
type API struct {
	Host            string
	Port            int
	ShutdownTimeout time.Duration
}

// Database contains PostgreSQL connection settings.
type Database struct {
	URL            string
	ConnectTimeout time.Duration
}

// Telegram contains long polling settings.
type Telegram struct {
	BotToken           string
	PollTimeout        time.Duration
	RetryMinBackoff    time.Duration
	RetryMaxBackoff    time.Duration
	UpdateStaleAfter   time.Duration
	HandlerConcurrency int
}

// Address returns the host:port address used by the HTTP server.
func (c API) Address() string {
	return net.JoinHostPort(c.Host, strconv.Itoa(c.Port))
}

// S3 contains settings for an S3-compatible object store.
type S3 struct {
	Endpoint         string
	AccessKey        string
	SecretKey        string
	Bucket           string
	Region           string
	UseSSL           bool
	AutoCreateBucket bool
}

type Resume struct {
	MaxFileSizeBytes int64
}

// Load reads configuration from the process environment.
func Load() (Config, error) {
	return LoadFrom(lookupEnvironment)
}

// LoadFrom loads configuration through a supplied lookup function.
// It is exported so callers can test configuration without mutating process-global state.
func LoadFrom(getenv func(string) string) (Config, error) {
	if getenv == nil {
		return Config{}, fmt.Errorf("environment lookup function is required")
	}

	port, err := parseInt(getenv("API_PORT"), defaultAPIPort)
	if err != nil || port < 1 || port > 65535 {
		return Config{}, fmt.Errorf("API_PORT must be an integer between 1 and 65535")
	}

	shutdownTimeout, err := parseDuration(getenv("SHUTDOWN_TIMEOUT"), defaultShutdownPeriod)
	if err != nil || shutdownTimeout <= 0 {
		return Config{}, fmt.Errorf("SHUTDOWN_TIMEOUT must be a positive duration")
	}

	databaseConnectTimeout, err := parsePositiveDuration(
		getenv("DATABASE_CONNECT_TIMEOUT"),
		10*time.Second,
		"DATABASE_CONNECT_TIMEOUT",
	)
	if err != nil {
		return Config{}, err
	}
	pollTimeout, err := parsePositiveDuration(
		getenv("TELEGRAM_POLL_TIMEOUT"),
		30*time.Second,
		"TELEGRAM_POLL_TIMEOUT",
	)
	if err != nil {
		return Config{}, err
	}
	retryMinBackoff, err := parsePositiveDuration(
		getenv("TELEGRAM_RETRY_MIN_BACKOFF"),
		time.Second,
		"TELEGRAM_RETRY_MIN_BACKOFF",
	)
	if err != nil {
		return Config{}, err
	}
	retryMaxBackoff, err := parsePositiveDuration(
		getenv("TELEGRAM_RETRY_MAX_BACKOFF"),
		30*time.Second,
		"TELEGRAM_RETRY_MAX_BACKOFF",
	)
	if err != nil {
		return Config{}, err
	}
	if retryMinBackoff > retryMaxBackoff {
		return Config{}, fmt.Errorf("TELEGRAM_RETRY_MIN_BACKOFF must not exceed TELEGRAM_RETRY_MAX_BACKOFF")
	}
	updateStaleAfter, err := parsePositiveDuration(
		getenv("TELEGRAM_UPDATE_STALE_AFTER"),
		5*time.Minute,
		"TELEGRAM_UPDATE_STALE_AFTER",
	)
	if err != nil {
		return Config{}, err
	}
	handlerConcurrency, err := parseInt(getenv("TELEGRAM_HANDLER_CONCURRENCY"), 1)
	if err != nil || handlerConcurrency < 1 {
		return Config{}, fmt.Errorf("TELEGRAM_HANDLER_CONCURRENCY must be a positive integer")
	}

	level, err := parseLogLevel(getenv("LOG_LEVEL"))
	if err != nil {
		return Config{}, err
	}

	useSSL, err := parseBool(getenv("S3_USE_SSL"), false)
	if err != nil {
		return Config{}, fmt.Errorf("S3_USE_SSL: %w", err)
	}
	autoCreateBucket, err := parseBool(getenv("S3_AUTO_CREATE_BUCKET"), false)
	if err != nil {
		return Config{}, fmt.Errorf("S3_AUTO_CREATE_BUCKET: %w", err)
	}
	maxResumeBytes, err := parsePositiveInt64(
		getenv("RESUME_MAX_FILE_SIZE_BYTES"),
		10*1024*1024,
		"RESUME_MAX_FILE_SIZE_BYTES",
	)
	if err != nil {
		return Config{}, err
	}

	return Config{
		AppEnv:   valueOrDefault(getenv("APP_ENV"), "development"),
		LogLevel: level,
		API: API{
			Host:            valueOrDefault(getenv("API_HOST"), defaultAPIHost),
			Port:            port,
			ShutdownTimeout: shutdownTimeout,
		},
		Database: Database{
			URL:            strings.TrimSpace(getenv("DATABASE_URL")),
			ConnectTimeout: databaseConnectTimeout,
		},
		RedisURL: getenv("REDIS_URL"),
		S3: S3{
			Endpoint:         strings.TrimSpace(getenv("S3_ENDPOINT")),
			AccessKey:        strings.TrimSpace(getenv("S3_ACCESS_KEY")),
			SecretKey:        strings.TrimSpace(getenv("S3_SECRET_KEY")),
			Bucket:           strings.TrimSpace(getenv("S3_BUCKET")),
			Region:           strings.TrimSpace(getenv("S3_REGION")),
			UseSSL:           useSSL,
			AutoCreateBucket: autoCreateBucket,
		},
		Resume: Resume{MaxFileSizeBytes: maxResumeBytes},
		Telegram: Telegram{
			BotToken:           strings.TrimSpace(getenv("TELEGRAM_BOT_TOKEN")),
			PollTimeout:        pollTimeout,
			RetryMinBackoff:    retryMinBackoff,
			RetryMaxBackoff:    retryMaxBackoff,
			UpdateStaleAfter:   updateStaleAfter,
			HandlerConcurrency: handlerConcurrency,
		},
	}, nil
}

// ValidateAPI validates settings required by the api process.
func (c Config) ValidateAPI() error {
	if c.Database.URL == "" {
		return fmt.Errorf("DATABASE_URL is required to start the api process")
	}
	return nil
}

// ValidateBot validates settings required by the bot process.
func (c Config) ValidateBot() error {
	if c.Telegram.BotToken == "" {
		return fmt.Errorf("TELEGRAM_BOT_TOKEN is required to start the bot process")
	}
	if c.Database.URL == "" {
		return fmt.Errorf("DATABASE_URL is required to start the bot process")
	}
	if c.Telegram.HandlerConcurrency != 1 {
		return fmt.Errorf("TELEGRAM_HANDLER_CONCURRENCY must be 1 for sequential offset handling")
	}
	if c.S3.Endpoint == "" {
		return fmt.Errorf("S3_ENDPOINT is required to start the bot process")
	}
	if c.S3.AccessKey == "" {
		return fmt.Errorf("S3_ACCESS_KEY is required to start the bot process")
	}
	if c.S3.SecretKey == "" {
		return fmt.Errorf("S3_SECRET_KEY is required to start the bot process")
	}
	if c.S3.Bucket == "" {
		return fmt.Errorf("S3_BUCKET is required to start the bot process")
	}
	return nil
}

func parseLogLevel(raw string) (slog.Level, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "info":
		return slog.LevelInfo, nil
	case "debug":
		return slog.LevelDebug, nil
	case "warn", "warning":
		return slog.LevelWarn, nil
	case "error":
		return slog.LevelError, nil
	default:
		return 0, fmt.Errorf("LOG_LEVEL must be one of debug, info, warn, error")
	}
}

func parseInt(raw string, fallback int) (int, error) {
	if strings.TrimSpace(raw) == "" {
		return fallback, nil
	}
	return strconv.Atoi(raw)
}

func parsePositiveInt64(raw string, fallback int64, name string) (int64, error) {
	if strings.TrimSpace(raw) == "" {
		return fallback, nil
	}
	value, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || value <= 0 {
		return 0, fmt.Errorf("%s must be a positive integer", name)
	}
	return value, nil
}

func parseDuration(raw string, fallback time.Duration) (time.Duration, error) {
	if strings.TrimSpace(raw) == "" {
		return fallback, nil
	}
	return time.ParseDuration(raw)
}

func parsePositiveDuration(raw string, fallback time.Duration, name string) (time.Duration, error) {
	value, err := parseDuration(raw, fallback)
	if err != nil || value <= 0 {
		return 0, fmt.Errorf("%s must be a positive duration", name)
	}
	return value, nil
}

func parseBool(raw string, fallback bool) (bool, error) {
	if strings.TrimSpace(raw) == "" {
		return fallback, nil
	}
	return strconv.ParseBool(raw)
}

func valueOrDefault(value, fallback string) string {
	if strings.TrimSpace(value) == "" {
		return fallback
	}
	return value
}
