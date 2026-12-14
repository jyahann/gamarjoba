package postgres

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/takshibayev-r/gamarjoba/internal/resumes"
)

type ResumesRepository struct {
	queries querier
}

func (r *ResumesRepository) CreatePending(
	ctx context.Context,
	pending resumes.Pending,
	now time.Time,
) (resumes.Resume, error) {
	return scanResume(r.queries.QueryRow(ctx, `
		INSERT INTO resumes (
		    id, user_id, telegram_file_id, telegram_file_unique_id,
		    original_filename, media_type, file_extension, file_size_bytes,
		    status, created_at, updated_at
		)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $10)
		RETURNING `+resumeColumns,
		pending.ID,
		pending.UserID,
		pending.TelegramFileID,
		pending.TelegramFileUniqueID,
		pending.OriginalFilename,
		pending.MediaType,
		pending.FileExtension,
		pending.FileSizeBytes,
		resumes.StatusPending,
		now,
	))
}

func (r *ResumesRepository) GetByIDAndUser(
	ctx context.Context,
	id, userID uuid.UUID,
) (resumes.Resume, error) {
	return scanResume(r.queries.QueryRow(
		ctx,
		`SELECT `+resumeColumns+` FROM resumes WHERE id = $1 AND user_id = $2`,
		id,
		userID,
	))
}

func (r *ResumesRepository) GetActiveByUser(
	ctx context.Context,
	userID uuid.UUID,
) (resumes.Resume, error) {
	return scanResume(r.queries.QueryRow(ctx, `
		SELECT `+resumeColumns+`
		FROM resumes
		WHERE user_id = $1 AND is_active = TRUE AND status = $2
	`, userID, resumes.StatusStored))
}

func (r *ResumesRepository) FindStoredByChecksum(
	ctx context.Context,
	userID uuid.UUID,
	checksum string,
) (resumes.Resume, error) {
	return scanResume(r.queries.QueryRow(ctx, `
		SELECT `+resumeColumns+`
		FROM resumes
		WHERE user_id = $1 AND sha256_hex = $2 AND status = $3
		ORDER BY created_at DESC
		LIMIT 1
	`, userID, checksum, resumes.StatusStored))
}

func (r *ResumesRepository) FindStoredByTelegramFileUniqueID(
	ctx context.Context,
	userID uuid.UUID,
	fileUniqueID string,
) (resumes.Resume, error) {
	return scanResume(r.queries.QueryRow(ctx, `
		SELECT `+resumeColumns+`
		FROM resumes
		WHERE user_id = $1 AND telegram_file_unique_id = $2 AND status = $3
		ORDER BY created_at DESC
		LIMIT 1
	`, userID, fileUniqueID, resumes.StatusStored))
}

func (r *ResumesRepository) MarkDownloading(
	ctx context.Context,
	id, userID uuid.UUID,
	now time.Time,
) error {
	tag, err := r.queries.Exec(ctx, `
		UPDATE resumes
		SET status = $3, failure_category = NULL, updated_at = $4
		WHERE id = $1 AND user_id = $2 AND status IN ($5, $6)
	`, id, userID, resumes.StatusDownloading, now, resumes.StatusPending, resumes.StatusFailed)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return resumes.ErrNotFound
	}
	return nil
}

func (r *ResumesRepository) MarkStored(
	ctx context.Context,
	id, userID uuid.UUID,
	stored resumes.Stored,
	now time.Time,
) (resumes.Resume, error) {
	return scanResume(r.queries.QueryRow(ctx, `
		UPDATE resumes
		SET sha256_hex = $3,
		    storage_bucket = $4,
		    storage_key = $5,
		    file_size_bytes = $6,
		    status = $7,
		    failure_category = NULL,
		    uploaded_at = $8,
		    deleted_at = NULL,
		    updated_at = $9
		WHERE id = $1 AND user_id = $2 AND status = $10
		RETURNING `+resumeColumns,
		id,
		userID,
		stored.SHA256Hex,
		stored.StorageBucket,
		stored.StorageKey,
		stored.FileSizeBytes,
		resumes.StatusStored,
		stored.UploadedAt,
		now,
		resumes.StatusDownloading,
	))
}

func (r *ResumesRepository) MarkFailed(
	ctx context.Context,
	id, userID uuid.UUID,
	category string,
	now time.Time,
) error {
	tag, err := r.queries.Exec(ctx, `
		UPDATE resumes
		SET status = $3,
		    is_active = FALSE,
		    failure_category = $4,
		    updated_at = $5
		WHERE id = $1 AND user_id = $2 AND status <> $6
	`, id, userID, resumes.StatusFailed, category, now, resumes.StatusStored)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return resumes.ErrNotFound
	}
	return nil
}

func (r *ResumesRepository) ActivateStored(
	ctx context.Context,
	userID, resumeID uuid.UUID,
	now time.Time,
) (resumes.Resume, error) {
	if _, err := r.queries.Exec(ctx, `
		UPDATE resumes
		SET is_active = FALSE, updated_at = $2
		WHERE user_id = $1 AND is_active = TRUE AND id <> $3
	`, userID, now, resumeID); err != nil {
		return resumes.Resume{}, err
	}
	return scanResume(r.queries.QueryRow(ctx, `
		UPDATE resumes
		SET is_active = TRUE, updated_at = $3
		WHERE id = $1 AND user_id = $2 AND status = $4
		RETURNING `+resumeColumns,
		resumeID,
		userID,
		now,
		resumes.StatusStored,
	))
}

func (r *ResumesRepository) ListRecent(
	ctx context.Context,
	userID uuid.UUID,
	limit int,
) ([]resumes.Resume, error) {
	rows, err := r.queries.Query(ctx, `
		SELECT `+resumeColumns+`
		FROM resumes
		WHERE user_id = $1
		ORDER BY created_at DESC
		LIMIT $2
	`, userID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var result []resumes.Resume
	for rows.Next() {
		resume, err := scanResume(rows)
		if err != nil {
			return nil, err
		}
		result = append(result, resume)
	}
	return result, rows.Err()
}

func (r *ResumesRepository) MarkDeleted(
	ctx context.Context,
	id, userID uuid.UUID,
	now time.Time,
) error {
	tag, err := r.queries.Exec(ctx, `
		UPDATE resumes
		SET status = $3,
		    is_active = FALSE,
		    deleted_at = $4,
		    failure_category = NULL,
		    updated_at = $4
		WHERE id = $1 AND user_id = $2 AND status = $5
	`, id, userID, resumes.StatusDeleted, now, resumes.StatusStored)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return resumes.ErrNotFound
	}
	return nil
}

const resumeColumns = `
	id, user_id, telegram_file_id, telegram_file_unique_id,
	original_filename, media_type, file_extension, file_size_bytes,
	sha256_hex, storage_bucket, storage_key, status, is_active,
	uploaded_at, created_at, updated_at, deleted_at, failure_category
`

func scanResume(row pgx.Row) (resumes.Resume, error) {
	var (
		resume                                       resumes.Resume
		fileUniqueID, checksum, bucket, key, failure pgtype.Text
		uploadedAt, deletedAt                        pgtype.Timestamptz
	)
	err := row.Scan(
		&resume.ID,
		&resume.UserID,
		&resume.TelegramFileID,
		&fileUniqueID,
		&resume.OriginalFilename,
		&resume.MediaType,
		&resume.FileExtension,
		&resume.FileSizeBytes,
		&checksum,
		&bucket,
		&key,
		&resume.Status,
		&resume.IsActive,
		&uploadedAt,
		&resume.CreatedAt,
		&resume.UpdatedAt,
		&deletedAt,
		&failure,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return resumes.Resume{}, resumes.ErrNotFound
	}
	if err != nil {
		return resumes.Resume{}, err
	}
	resume.TelegramFileUniqueID = textPointer(fileUniqueID)
	resume.SHA256Hex = textPointer(checksum)
	resume.StorageBucket = textPointer(bucket)
	resume.StorageKey = textPointer(key)
	resume.FailureCategory = textPointer(failure)
	if uploadedAt.Valid {
		resume.UploadedAt = &uploadedAt.Time
	}
	if deletedAt.Valid {
		resume.DeletedAt = &deletedAt.Time
	}
	return resume, nil
}
