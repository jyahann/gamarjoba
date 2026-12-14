package searchplans

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
)

// ErrNotFound indicates that a search profile does not exist.
var ErrNotFound = errors.New("search profile not found")

// OnboardingStep describes the next input expected from the user.
type OnboardingStep string

const (
	StepAwaitingRole   OnboardingStep = "awaiting_role"
	StepAwaitingMarket OnboardingStep = "awaiting_market"
	StepCompleted      OnboardingStep = "completed"
)

// Profile is the minimal job-search profile used during onboarding.
type Profile struct {
	UserID         uuid.UUID
	DesiredRole    *string
	TargetMarket   *string
	OnboardingStep OnboardingStep
	CompletedAt    *time.Time
	CreatedAt      time.Time
	UpdatedAt      time.Time
}

// Repository contains operations required by onboarding and profile display.
type Repository interface {
	GetByUserID(ctx context.Context, userID uuid.UUID) (Profile, error)
	Create(ctx context.Context, userID uuid.UUID, now time.Time) (Profile, error)
	SaveDesiredRole(ctx context.Context, userID uuid.UUID, role string, now time.Time) (Profile, error)
	SaveTargetMarketAndComplete(
		ctx context.Context,
		userID uuid.UUID,
		market string,
		now time.Time,
	) (Profile, error)
	ResetOnboarding(ctx context.Context, userID uuid.UUID, now time.Time) (Profile, error)
	GetCompleted(ctx context.Context, userID uuid.UUID) (Profile, error)
}
