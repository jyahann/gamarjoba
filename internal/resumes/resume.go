// Package resumes owns resume metadata and lifecycle boundaries.
package resumes

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
)

var ErrNotFound = errors.New("resume not found")

type Status string

const (
	StatusPending     Status = "pending"
	StatusDownloading Status = "downloading"
	StatusStored      Status = "stored"
	StatusFailed      Status = "failed"
	StatusDeleted     Status = "deleted"
)

type MediaType string

const (
	MediaTypePDF  MediaType = "application/pdf"
	MediaTypeDOCX MediaType = "application/vnd.openxmlformats-officedocument.wordprocessingml.document"
)

type Resume struct {
	ID                   uuid.UUID
	UserID               uuid.UUID
	TelegramFileID       string
	TelegramFileUniqueID *string
	OriginalFilename     string
	MediaType            MediaType
	FileExtension        string
	FileSizeBytes        int64
	SHA256Hex            *string
	StorageBucket        *string
	StorageKey           *string
	Status               Status
	IsActive             bool
	UploadedAt           *time.Time
	CreatedAt            time.Time
	UpdatedAt            time.Time
	DeletedAt            *time.Time
	FailureCategory      *string
}

type Pending struct {
	ID                   uuid.UUID
	UserID               uuid.UUID
	TelegramFileID       string
	TelegramFileUniqueID *string
	OriginalFilename     string
	MediaType            MediaType
	FileExtension        string
	FileSizeBytes        int64
}

type Stored struct {
	SHA256Hex     string
	StorageBucket string
	StorageKey    string
	FileSizeBytes int64
	UploadedAt    time.Time
}

// Repository contains only operations used by secure resume upload.
type Repository interface {
	CreatePending(ctx context.Context, pending Pending, now time.Time) (Resume, error)
	GetByIDAndUser(ctx context.Context, id, userID uuid.UUID) (Resume, error)
	GetActiveByUser(ctx context.Context, userID uuid.UUID) (Resume, error)
	FindStoredByChecksum(ctx context.Context, userID uuid.UUID, checksum string) (Resume, error)
	FindStoredByTelegramFileUniqueID(
		ctx context.Context,
		userID uuid.UUID,
		fileUniqueID string,
	) (Resume, error)
	MarkDownloading(ctx context.Context, id, userID uuid.UUID, now time.Time) error
	MarkStored(ctx context.Context, id, userID uuid.UUID, stored Stored, now time.Time) (Resume, error)
	MarkFailed(
		ctx context.Context,
		id, userID uuid.UUID,
		category string,
		now time.Time,
	) error
	ActivateStored(ctx context.Context, userID, resumeID uuid.UUID, now time.Time) (Resume, error)
	ListRecent(ctx context.Context, userID uuid.UUID, limit int) ([]Resume, error)
	MarkDeleted(ctx context.Context, id, userID uuid.UUID, now time.Time) error
}
