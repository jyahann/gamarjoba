// Package telegramupdates owns the durable idempotency ledger for Telegram updates.
package telegramupdates

import (
	"context"
	"time"
)

// Status describes durable processing state.
type Status string

const (
	StatusProcessing Status = "processing"
	StatusProcessed  Status = "processed"
	StatusFailed     Status = "failed"
)

// Kind is a privacy-safe update classification.
type Kind string

const (
	KindMessage     Kind = "message"
	KindUnsupported Kind = "unsupported"
)

// Update is the metadata stored in the ledger. It intentionally has no text or raw payload.
type Update struct {
	ID             int64
	TelegramUserID *int64
	ChatID         *int64
	Kind           Kind
	Status         Status
	AttemptCount   int
	ClaimedAt      *time.Time
	ProcessedAt    *time.Time
	LastError      *string
	CreatedAt      time.Time
	UpdatedAt      time.Time
}

// ClaimOutcome reports whether application logic should run.
type ClaimOutcome string

const (
	Claimed           ClaimOutcome = "claimed"
	AlreadyProcessed  ClaimOutcome = "already_processed"
	AlreadyProcessing ClaimOutcome = "already_processing"
)

// Repository contains operations needed for at-least-once-safe update handling.
type Repository interface {
	Claim(ctx context.Context, update Update, now time.Time, staleAfter time.Duration) (ClaimOutcome, error)
	MarkProcessed(ctx context.Context, updateID int64, processedAt time.Time) error
	MarkFailed(ctx context.Context, update Update, failedAt time.Time, safeError string) error
}
