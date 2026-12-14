package app

import (
	"context"
	"encoding/json"
	"time"
)

// JobType names a background operation without coupling domain code to a queue product.
type JobType string

// Job describes a serializable unit of background work.
type Job struct {
	ID             string
	Type           JobType
	Payload        json.RawMessage
	IdempotencyKey string
	Retry          RetryMetadata
}

// RetryMetadata carries delivery-attempt information supplied by a queue adapter.
type RetryMetadata struct {
	Attempt     int
	MaxAttempts int
	NotBefore   time.Time
	LastError   string
}

// EnqueueResult identifies an accepted job.
type EnqueueResult struct {
	JobID      string
	EnqueuedAt time.Time
}

// JobHandler processes one delivered job.
type JobHandler func(context.Context, Job) error

// JobQueue is the minimal boundary implemented by a future Redis-backed adapter.
// Consume must stop when ctx is canceled; retry policy remains an adapter concern.
type JobQueue interface {
	Enqueue(ctx context.Context, job Job) (EnqueueResult, error)
	Consume(ctx context.Context, jobType JobType, handler JobHandler) error
}
