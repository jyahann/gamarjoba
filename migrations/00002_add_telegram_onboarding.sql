-- +goose Up
CREATE TABLE users (
    id UUID PRIMARY KEY,
    telegram_user_id BIGINT NOT NULL UNIQUE,
    primary_chat_id BIGINT NOT NULL,
    username TEXT NULL,
    first_name TEXT NULL,
    last_name TEXT NULL,
    language_code TEXT NULL,
    status TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL,
    last_seen_at TIMESTAMPTZ NOT NULL,
    CONSTRAINT users_status_check CHECK (status IN ('active'))
);

CREATE TABLE job_search_profiles (
    user_id UUID PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    desired_role TEXT NULL,
    target_market TEXT NULL,
    onboarding_step TEXT NOT NULL,
    completed_at TIMESTAMPTZ NULL,
    created_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL,
    CONSTRAINT job_search_profiles_onboarding_step_check
        CHECK (onboarding_step IN ('awaiting_role', 'awaiting_market', 'completed'))
);

CREATE TABLE telegram_updates (
    update_id BIGINT PRIMARY KEY,
    telegram_user_id BIGINT NULL,
    chat_id BIGINT NULL,
    update_kind TEXT NOT NULL,
    status TEXT NOT NULL,
    attempt_count INTEGER NOT NULL DEFAULT 0,
    claimed_at TIMESTAMPTZ NULL,
    processed_at TIMESTAMPTZ NULL,
    last_error TEXT NULL,
    created_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL,
    CONSTRAINT telegram_updates_status_check
        CHECK (status IN ('processing', 'processed', 'failed')),
    CONSTRAINT telegram_updates_attempt_count_check CHECK (attempt_count >= 0)
);

-- +goose Down
DROP TABLE telegram_updates;
DROP TABLE job_search_profiles;
DROP TABLE users;
