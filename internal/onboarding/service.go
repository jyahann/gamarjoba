// Package onboarding implements the first Telegram user vertical slice.
package onboarding

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/takshibayev-r/gamarjoba/internal/notifications"
	"github.com/takshibayev-r/gamarjoba/internal/resumes"
	"github.com/takshibayev-r/gamarjoba/internal/searchplans"
	"github.com/takshibayev-r/gamarjoba/internal/telegramupdates"
	"github.com/takshibayev-r/gamarjoba/internal/users"
)

// ErrorCategory is safe to store in the update ledger and operational logs.
type ErrorCategory string

const (
	CategoryValidation  ErrorCategory = "validation"
	CategoryTelegram    ErrorCategory = "temporary_telegram"
	CategoryDatabase    ErrorCategory = "database"
	CategoryUnsupported ErrorCategory = "unsupported_update"
	CategoryInternal    ErrorCategory = "internal"
)

// ProcessingError preserves an internal cause while exposing only a safe category.
type ProcessingError struct {
	Category ErrorCategory
	Cause    error
}

func (e *ProcessingError) Error() string {
	return string(e.Category)
}

func (e *ProcessingError) Unwrap() error {
	return e.Cause
}

// Repositories are transaction-scoped ports required by this service.
type Repositories interface {
	Users() users.Repository
	SearchProfiles() searchplans.Repository
	TelegramUpdates() telegramupdates.Repository
	Resumes() resumes.Repository
}

// TransactionManager runs one callback in a PostgreSQL transaction.
type TransactionManager interface {
	WithinTransaction(ctx context.Context, fn func(Repositories) error) error
}

// Result contains response actions and privacy-safe processing metadata.
type Result struct {
	Actions        []notifications.OutgoingMessage
	UserID         uuid.UUID
	ResumeID       uuid.UUID
	TelegramUserID int64
	UpdateID       int64
	Operation      string
	Outcome        string
	MediaType      string
	FileSizeClass  string
}

// Service handles one normalized Telegram update.
type Service struct {
	transactions TransactionManager
	staleAfter   time.Duration
	now          func() time.Time
}

// NewService constructs the onboarding application service.
func NewService(transactions TransactionManager, staleAfter time.Duration) *Service {
	return &Service{
		transactions: transactions,
		staleAfter:   staleAfter,
		now:          time.Now,
	}
}

// Handle applies one update transactionally and returns response actions to send after commit.
func (s *Service) Handle(ctx context.Context, update notifications.IncomingUpdate) (Result, error) {
	result := Result{
		UpdateID:       update.ID,
		TelegramUserID: update.Actor.TelegramUserID,
		Operation:      detectOperation(update),
	}

	if update.Chat.Type != notifications.ChatPrivate {
		result.Outcome = "ignored_non_private"
		return result, nil
	}
	if update.ID <= 0 || update.Actor.TelegramUserID == 0 || update.Chat.ID == 0 {
		result.Outcome = "ignored_unsupported"
		return result, nil
	}

	now := s.now().UTC()
	ledgerUpdate := newLedgerUpdate(update)
	claimed := false

	err := s.transactions.WithinTransaction(ctx, func(repositories Repositories) error {
		claim, err := repositories.TelegramUpdates().Claim(ctx, ledgerUpdate, now, s.staleAfter)
		if err != nil {
			return err
		}
		switch claim {
		case telegramupdates.AlreadyProcessed:
			result.Outcome = "duplicate_processed"
			return nil
		case telegramupdates.AlreadyProcessing:
			result.Outcome = "duplicate_processing"
			return nil
		case telegramupdates.Claimed:
			claimed = true
		default:
			return fmt.Errorf("unknown claim outcome")
		}

		user, err := repositories.Users().UpsertTelegramIdentity(
			ctx,
			users.TelegramIdentity{
				TelegramUserID: update.Actor.TelegramUserID,
				PrivateChatID:  update.Chat.ID,
				Username:       users.OptionalMetadata(update.Actor.Username),
				FirstName:      users.OptionalMetadata(update.Actor.FirstName),
				LastName:       users.OptionalMetadata(update.Actor.LastName),
				LanguageCode:   users.OptionalMetadata(update.Actor.LanguageCode),
			},
			now,
		)
		if err != nil {
			return err
		}
		result.UserID = user.ID

		actions, operation, err := s.route(ctx, repositories, user, update, now)
		result.Operation = operation
		if err != nil {
			return err
		}
		result.Actions = actions
		result.Outcome = "processed"

		return repositories.TelegramUpdates().MarkProcessed(ctx, update.ID, now)
	})
	if err == nil {
		return result, nil
	}

	category := categoryForTransactionError(err)
	if claimed && ctx.Err() == nil {
		_ = s.transactions.WithinTransaction(ctx, func(repositories Repositories) error {
			return repositories.TelegramUpdates().MarkFailed(
				ctx,
				ledgerUpdate,
				s.now().UTC(),
				string(category),
			)
		})
	}
	result.Outcome = "failed"
	return result, &ProcessingError{Category: category, Cause: err}
}

func categoryForTransactionError(err error) ErrorCategory {
	var processingError *ProcessingError
	if errors.As(err, &processingError) {
		return processingError.Category
	}
	return CategoryDatabase
}

func (s *Service) route(
	ctx context.Context,
	repositories Repositories,
	user users.User,
	update notifications.IncomingUpdate,
	now time.Time,
) ([]notifications.OutgoingMessage, string, error) {
	if update.Message.Kind != notifications.MessageText {
		return reply(update.Chat.ID, unsupportedMessageText), "unsupported_message", nil
	}

	if command := parseCommand(update.Message.Text); command != "" {
		switch command {
		case "start":
			return s.handleStart(ctx, repositories.SearchProfiles(), user.ID, update.Chat.ID, now)
		case "help":
			return reply(update.Chat.ID, helpText), "help", nil
		case "profile":
			return s.handleProfile(ctx, repositories.SearchProfiles(), user.ID, update.Chat.ID)
		case "restart":
			return s.handleRestart(ctx, repositories.SearchProfiles(), user.ID, update.Chat.ID, now)
		default:
			return reply(update.Chat.ID, unknownCommandText), "unknown_command", nil
		}
	}

	profile, err := repositories.SearchProfiles().GetByUserID(ctx, user.ID)
	if errors.Is(err, searchplans.ErrNotFound) {
		return reply(update.Chat.ID, startRequiredText), "text_without_profile", nil
	}
	if err != nil {
		return nil, "load_profile", err
	}

	switch profile.OnboardingStep {
	case searchplans.StepAwaitingRole:
		role, validationErr := ValidateText(update.Message.Text)
		if validationErr != nil {
			return reply(update.Chat.ID, validationMessage("должность", validationErr)), "validate_role", nil
		}
		if _, err := repositories.SearchProfiles().SaveDesiredRole(ctx, user.ID, role, now); err != nil {
			return nil, "save_role", err
		}
		return reply(update.Chat.ID, askMarketText), "save_role", nil

	case searchplans.StepAwaitingMarket:
		market, validationErr := ValidateText(update.Message.Text)
		if validationErr != nil {
			return reply(update.Chat.ID, validationMessage("рынок или локацию", validationErr)), "validate_market", nil
		}
		completed, err := repositories.SearchProfiles().SaveTargetMarketAndComplete(
			ctx,
			user.ID,
			market,
			now,
		)
		if err != nil {
			return nil, "save_market", err
		}
		return reply(update.Chat.ID, completedProfileText(completed)), "save_market", nil

	case searchplans.StepCompleted:
		return reply(update.Chat.ID, completedUnexpectedText), "unexpected_text", nil
	default:
		return nil, "invalid_profile_state", &ProcessingError{
			Category: CategoryInternal,
			Cause:    fmt.Errorf("invalid onboarding state"),
		}
	}
}

func (s *Service) handleStart(
	ctx context.Context,
	repository searchplans.Repository,
	userID uuid.UUID,
	chatID int64,
	now time.Time,
) ([]notifications.OutgoingMessage, string, error) {
	profile, err := repository.GetByUserID(ctx, userID)
	if errors.Is(err, searchplans.ErrNotFound) {
		if _, err := repository.Create(ctx, userID, now); err != nil {
			return nil, "start", err
		}
		return reply(chatID, welcomeText), "start", nil
	}
	if err != nil {
		return nil, "start", err
	}

	switch profile.OnboardingStep {
	case searchplans.StepAwaitingRole:
		return reply(chatID, continueRoleText), "start", nil
	case searchplans.StepAwaitingMarket:
		return reply(chatID, continueMarketText), "start", nil
	case searchplans.StepCompleted:
		return reply(chatID, existingProfileText(profile)), "start", nil
	default:
		return nil, "start", &ProcessingError{
			Category: CategoryInternal,
			Cause:    fmt.Errorf("invalid onboarding state"),
		}
	}
}

func (s *Service) handleProfile(
	ctx context.Context,
	repository searchplans.Repository,
	userID uuid.UUID,
	chatID int64,
) ([]notifications.OutgoingMessage, string, error) {
	profile, err := repository.GetByUserID(ctx, userID)
	if errors.Is(err, searchplans.ErrNotFound) {
		return reply(chatID, profileMissingText), "profile", nil
	}
	if err != nil {
		return nil, "profile", err
	}
	return reply(chatID, profileText(profile)), "profile", nil
}

func (s *Service) handleRestart(
	ctx context.Context,
	repository searchplans.Repository,
	userID uuid.UUID,
	chatID int64,
	now time.Time,
) ([]notifications.OutgoingMessage, string, error) {
	if _, err := repository.GetByUserID(ctx, userID); errors.Is(err, searchplans.ErrNotFound) {
		if _, err := repository.Create(ctx, userID, now); err != nil {
			return nil, "restart", err
		}
	} else if err != nil {
		return nil, "restart", err
	} else if _, err := repository.ResetOnboarding(ctx, userID, now); err != nil {
		return nil, "restart", err
	}
	return reply(chatID, restartText), "restart", nil
}

func newLedgerUpdate(update notifications.IncomingUpdate) telegramupdates.Update {
	userID := update.Actor.TelegramUserID
	chatID := update.Chat.ID
	kind := telegramupdates.KindUnsupported
	if update.Kind == string(telegramupdates.KindMessage) {
		kind = telegramupdates.KindMessage
	}
	return telegramupdates.Update{
		ID:             update.ID,
		TelegramUserID: &userID,
		ChatID:         &chatID,
		Kind:           kind,
	}
}

func detectOperation(update notifications.IncomingUpdate) string {
	if update.Chat.Type != notifications.ChatPrivate {
		return "ignore_non_private"
	}
	if update.Message.Kind != notifications.MessageText {
		return "unsupported_message"
	}
	if command := parseCommand(update.Message.Text); command != "" {
		return command
	}
	return "onboarding_text"
}

func parseCommand(text string) string {
	fields := strings.Fields(strings.TrimSpace(text))
	if len(fields) == 0 || !strings.HasPrefix(fields[0], "/") {
		return ""
	}
	command := strings.TrimPrefix(fields[0], "/")
	if at := strings.IndexByte(command, '@'); at >= 0 {
		command = command[:at]
	}
	return strings.ToLower(command)
}

func reply(chatID int64, text string) []notifications.OutgoingMessage {
	return []notifications.OutgoingMessage{{ChatID: chatID, Text: text}}
}
