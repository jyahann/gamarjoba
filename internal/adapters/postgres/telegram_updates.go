package postgres

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/takshibayev-r/gamarjoba/internal/telegramupdates"
)

// TelegramUpdatesRepository persists privacy-safe Telegram processing state.
type TelegramUpdatesRepository struct {
	queries querier
}

func (r *TelegramUpdatesRepository) Claim(
	ctx context.Context,
	update telegramupdates.Update,
	now time.Time,
	staleAfter time.Duration,
) (telegramupdates.ClaimOutcome, error) {
	tag, err := r.queries.Exec(ctx, `
		INSERT INTO telegram_updates (
		    update_id, telegram_user_id, chat_id, update_kind, status,
		    attempt_count, claimed_at, created_at, updated_at
		)
		VALUES ($1, $2, $3, $4, $5, 0, $6, $6, $6)
		ON CONFLICT (update_id) DO NOTHING
	`,
		update.ID,
		update.TelegramUserID,
		update.ChatID,
		update.Kind,
		telegramupdates.StatusProcessing,
		now,
	)
	if err != nil {
		return "", err
	}
	if tag.RowsAffected() == 1 {
		return telegramupdates.Claimed, nil
	}

	var (
		status    telegramupdates.Status
		claimedAt pgtype.Timestamptz
	)
	err = r.queries.QueryRow(ctx, `
		SELECT status, claimed_at
		FROM telegram_updates
		WHERE update_id = $1
		FOR UPDATE
	`, update.ID).Scan(&status, &claimedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", errors.New("telegram update disappeared during claim")
	}
	if err != nil {
		return "", err
	}

	switch status {
	case telegramupdates.StatusProcessed:
		return telegramupdates.AlreadyProcessed, nil
	case telegramupdates.StatusFailed:
		// Failed updates are immediately reclaimable.
	case telegramupdates.StatusProcessing:
		if claimedAt.Valid && now.Sub(claimedAt.Time) < staleAfter {
			return telegramupdates.AlreadyProcessing, nil
		}
	default:
		return "", errors.New("telegram update has invalid status")
	}

	_, err = r.queries.Exec(ctx, `
		UPDATE telegram_updates
		SET telegram_user_id = COALESCE($2, telegram_user_id),
		    chat_id = COALESCE($3, chat_id),
		    update_kind = $4,
		    status = $5,
		    claimed_at = $6,
		    processed_at = NULL,
		    last_error = NULL,
		    updated_at = $6
		WHERE update_id = $1
	`,
		update.ID,
		update.TelegramUserID,
		update.ChatID,
		update.Kind,
		telegramupdates.StatusProcessing,
		now,
	)
	if err != nil {
		return "", err
	}
	return telegramupdates.Claimed, nil
}

func (r *TelegramUpdatesRepository) MarkProcessed(
	ctx context.Context,
	updateID int64,
	processedAt time.Time,
) error {
	tag, err := r.queries.Exec(ctx, `
		UPDATE telegram_updates
		SET status = $2,
		    processed_at = $3,
		    last_error = NULL,
		    updated_at = $3
		WHERE update_id = $1
		  AND status = $4
	`,
		updateID,
		telegramupdates.StatusProcessed,
		processedAt,
		telegramupdates.StatusProcessing,
	)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return errors.New("telegram update is not processing")
	}
	return nil
}

func (r *TelegramUpdatesRepository) MarkFailed(
	ctx context.Context,
	update telegramupdates.Update,
	failedAt time.Time,
	safeError string,
) error {
	_, err := r.queries.Exec(ctx, `
		INSERT INTO telegram_updates (
		    update_id, telegram_user_id, chat_id, update_kind, status,
		    attempt_count, claimed_at, last_error, created_at, updated_at
		)
		VALUES ($1, $2, $3, $4, $5, 1, NULL, $6, $7, $7)
		ON CONFLICT (update_id) DO UPDATE SET
		    status = EXCLUDED.status,
		    attempt_count = telegram_updates.attempt_count + 1,
		    claimed_at = NULL,
		    processed_at = NULL,
		    last_error = EXCLUDED.last_error,
		    updated_at = EXCLUDED.updated_at
		WHERE telegram_updates.status <> $8
	`,
		update.ID,
		update.TelegramUserID,
		update.ChatID,
		update.Kind,
		telegramupdates.StatusFailed,
		safeError,
		failedAt,
		telegramupdates.StatusProcessed,
	)
	return err
}
