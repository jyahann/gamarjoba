-- +goose Up
CREATE TABLE resumes (
    id UUID PRIMARY KEY,
    user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    telegram_file_id TEXT NOT NULL,
    telegram_file_unique_id TEXT NULL,
    original_filename TEXT NOT NULL,
    media_type TEXT NOT NULL,
    file_extension TEXT NOT NULL,
    file_size_bytes BIGINT NOT NULL,
    sha256_hex TEXT NULL,
    storage_bucket TEXT NULL,
    storage_key TEXT NULL,
    status TEXT NOT NULL,
    is_active BOOLEAN NOT NULL DEFAULT FALSE,
    failure_category TEXT NULL,
    uploaded_at TIMESTAMPTZ NULL,
    created_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL,
    deleted_at TIMESTAMPTZ NULL,
    CONSTRAINT resumes_status_check
        CHECK (status IN ('pending', 'downloading', 'stored', 'failed', 'deleted')),
    CONSTRAINT resumes_file_size_check CHECK (file_size_bytes >= 0),
    CONSTRAINT resumes_media_type_check CHECK (
        media_type IN (
            'application/pdf',
            'application/vnd.openxmlformats-officedocument.wordprocessingml.document'
        )
    ),
    CONSTRAINT resumes_extension_check CHECK (file_extension IN ('.pdf', '.docx')),
    CONSTRAINT resumes_stored_metadata_check CHECK (
        status <> 'stored'
        OR (
            sha256_hex IS NOT NULL
            AND length(sha256_hex) = 64
            AND storage_bucket IS NOT NULL
            AND storage_key IS NOT NULL
            AND uploaded_at IS NOT NULL
        )
    ),
    CONSTRAINT resumes_deleted_at_check CHECK (status <> 'deleted' OR deleted_at IS NOT NULL),
    CONSTRAINT resumes_active_status_check CHECK (NOT is_active OR status = 'stored')
);

CREATE UNIQUE INDEX resumes_one_active_stored_per_user_idx
    ON resumes (user_id)
    WHERE is_active = TRUE AND status = 'stored';

CREATE INDEX resumes_user_recent_idx ON resumes (user_id, created_at DESC);
CREATE INDEX resumes_user_checksum_idx
    ON resumes (user_id, sha256_hex)
    WHERE status = 'stored' AND sha256_hex IS NOT NULL;
CREATE INDEX resumes_user_telegram_unique_idx
    ON resumes (user_id, telegram_file_unique_id)
    WHERE status = 'stored' AND telegram_file_unique_id IS NOT NULL;

-- +goose Down
DROP INDEX resumes_user_telegram_unique_idx;
DROP INDEX resumes_user_checksum_idx;
DROP INDEX resumes_user_recent_idx;
DROP INDEX resumes_one_active_stored_per_user_idx;
DROP TABLE resumes;
