package postgres

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/takshibayev-r/gamarjoba/internal/searchplans"
)

// SearchProfilesRepository persists onboarding state in PostgreSQL.
type SearchProfilesRepository struct {
	queries querier
}

func (r *SearchProfilesRepository) GetByUserID(
	ctx context.Context,
	userID uuid.UUID,
) (searchplans.Profile, error) {
	return scanProfile(r.queries.QueryRow(ctx, profileSelect+` WHERE user_id = $1`, userID))
}

func (r *SearchProfilesRepository) Create(
	ctx context.Context,
	userID uuid.UUID,
	now time.Time,
) (searchplans.Profile, error) {
	return scanProfile(r.queries.QueryRow(ctx, `
		INSERT INTO job_search_profiles (
		    user_id, onboarding_step, created_at, updated_at
		)
		VALUES ($1, $2, $3, $3)
		ON CONFLICT (user_id) DO UPDATE
		SET updated_at = job_search_profiles.updated_at
		RETURNING user_id, desired_role, target_market, onboarding_step,
		          completed_at, created_at, updated_at
	`, userID, searchplans.StepAwaitingRole, now))
}

func (r *SearchProfilesRepository) SaveDesiredRole(
	ctx context.Context,
	userID uuid.UUID,
	role string,
	now time.Time,
) (searchplans.Profile, error) {
	return scanProfile(r.queries.QueryRow(ctx, `
		UPDATE job_search_profiles
		SET desired_role = $2,
		    target_market = NULL,
		    onboarding_step = $3,
		    completed_at = NULL,
		    updated_at = $4
		WHERE user_id = $1
		RETURNING user_id, desired_role, target_market, onboarding_step,
		          completed_at, created_at, updated_at
	`, userID, role, searchplans.StepAwaitingMarket, now))
}

func (r *SearchProfilesRepository) SaveTargetMarketAndComplete(
	ctx context.Context,
	userID uuid.UUID,
	market string,
	now time.Time,
) (searchplans.Profile, error) {
	return scanProfile(r.queries.QueryRow(ctx, `
		UPDATE job_search_profiles
		SET target_market = $2,
		    onboarding_step = $3,
		    completed_at = $4,
		    updated_at = $4
		WHERE user_id = $1
		  AND onboarding_step = $5
		RETURNING user_id, desired_role, target_market, onboarding_step,
		          completed_at, created_at, updated_at
	`,
		userID,
		market,
		searchplans.StepCompleted,
		now,
		searchplans.StepAwaitingMarket,
	))
}

func (r *SearchProfilesRepository) ResetOnboarding(
	ctx context.Context,
	userID uuid.UUID,
	now time.Time,
) (searchplans.Profile, error) {
	return scanProfile(r.queries.QueryRow(ctx, `
		UPDATE job_search_profiles
		SET desired_role = NULL,
		    target_market = NULL,
		    onboarding_step = $2,
		    completed_at = NULL,
		    updated_at = $3
		WHERE user_id = $1
		RETURNING user_id, desired_role, target_market, onboarding_step,
		          completed_at, created_at, updated_at
	`, userID, searchplans.StepAwaitingRole, now))
}

func (r *SearchProfilesRepository) GetCompleted(
	ctx context.Context,
	userID uuid.UUID,
) (searchplans.Profile, error) {
	return scanProfile(r.queries.QueryRow(
		ctx,
		profileSelect+` WHERE user_id = $1 AND onboarding_step = $2`,
		userID,
		searchplans.StepCompleted,
	))
}

const profileSelect = `
	SELECT user_id, desired_role, target_market, onboarding_step,
	       completed_at, created_at, updated_at
	FROM job_search_profiles
`

func scanProfile(row pgx.Row) (searchplans.Profile, error) {
	var (
		profile                   searchplans.Profile
		desiredRole, targetMarket pgtype.Text
		completedAt               pgtype.Timestamptz
	)
	err := row.Scan(
		&profile.UserID,
		&desiredRole,
		&targetMarket,
		&profile.OnboardingStep,
		&completedAt,
		&profile.CreatedAt,
		&profile.UpdatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return searchplans.Profile{}, searchplans.ErrNotFound
	}
	if err != nil {
		return searchplans.Profile{}, err
	}
	profile.DesiredRole = textPointer(desiredRole)
	profile.TargetMarket = textPointer(targetMarket)
	if completedAt.Valid {
		profile.CompletedAt = &completedAt.Time
	}
	return profile, nil
}
