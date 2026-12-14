package onboarding

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/takshibayev-r/gamarjoba/internal/notifications"
	"github.com/takshibayev-r/gamarjoba/internal/resumes"
	"github.com/takshibayev-r/gamarjoba/internal/searchplans"
	"github.com/takshibayev-r/gamarjoba/internal/telegramupdates"
	"github.com/takshibayev-r/gamarjoba/internal/users"
)

var fixedNow = time.Date(2026, time.July, 23, 12, 0, 0, 0, time.UTC)

func TestNewUserStart(t *testing.T) {
	store, service := newTestService()

	result, err := service.Handle(context.Background(), textUpdate(1, "/start"))
	if err != nil {
		t.Fatalf("Handle() error = %v", err)
	}

	if result.Outcome != "processed" || len(result.Actions) != 1 {
		t.Fatalf("result = %+v, want processed response", result)
	}
	if !strings.Contains(result.Actions[0].Text, "должность") {
		t.Errorf("response = %q, want role prompt", result.Actions[0].Text)
	}
	if len(store.usersByTelegram) != 1 {
		t.Fatalf("users = %d, want 1", len(store.usersByTelegram))
	}
	profile := store.profileForTelegram(t, testTelegramUserID)
	if profile.OnboardingStep != searchplans.StepAwaitingRole {
		t.Errorf("step = %q, want awaiting role", profile.OnboardingStep)
	}
	if store.updates[1].Status != telegramupdates.StatusProcessed {
		t.Errorf("update status = %q, want processed", store.updates[1].Status)
	}
}

func TestRepeatedStartPreservesEveryOnboardingStep(t *testing.T) {
	tests := []struct {
		name          string
		prepare       []string
		wantStep      searchplans.OnboardingStep
		wantSubstring string
	}{
		{
			name:          "awaiting role",
			wantStep:      searchplans.StepAwaitingRole,
			wantSubstring: "желаемую должность",
		},
		{
			name:          "awaiting market",
			prepare:       []string{"Backend Go Developer"},
			wantStep:      searchplans.StepAwaitingMarket,
			wantSubstring: "рынок или локацию",
		},
		{
			name:          "completed",
			prepare:       []string{"Backend Go Developer", "Казахстан"},
			wantStep:      searchplans.StepCompleted,
			wantSubstring: "уже настроен",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			store, service := newTestService()
			mustHandle(t, service, textUpdate(1, "/start"))
			for index, text := range tt.prepare {
				mustHandle(t, service, textUpdate(int64(index+2), text))
			}

			before := store.profileForTelegram(t, testTelegramUserID)
			result := mustHandle(t, service, textUpdate(20, "/start@gamarjoba_bot"))
			after := store.profileForTelegram(t, testTelegramUserID)

			if after.OnboardingStep != tt.wantStep {
				t.Errorf("step = %q, want %q", after.OnboardingStep, tt.wantStep)
			}
			if value(after.DesiredRole) != value(before.DesiredRole) ||
				value(after.TargetMarket) != value(before.TargetMarket) {
				t.Error("repeated /start changed profile values")
			}
			if !strings.Contains(result.Actions[0].Text, tt.wantSubstring) {
				t.Errorf("response = %q, want %q", result.Actions[0].Text, tt.wantSubstring)
			}
		})
	}
}

func TestOnboardingSavesRoleAndMarket(t *testing.T) {
	store, service := newTestService()
	mustHandle(t, service, textUpdate(1, "/start"))

	roleResult := mustHandle(t, service, textUpdate(2, "  Flutter Developer  "))
	profile := store.profileForTelegram(t, testTelegramUserID)
	if value(profile.DesiredRole) != "Flutter Developer" {
		t.Errorf("desired role = %q", value(profile.DesiredRole))
	}
	if profile.OnboardingStep != searchplans.StepAwaitingMarket {
		t.Errorf("step = %q, want awaiting market", profile.OnboardingStep)
	}
	if !strings.Contains(roleResult.Actions[0].Text, "рынок") {
		t.Errorf("role response = %q", roleResult.Actions[0].Text)
	}

	marketResult := mustHandle(t, service, textUpdate(3, "  Казахстан / Remote  "))
	profile = store.profileForTelegram(t, testTelegramUserID)
	if value(profile.TargetMarket) != "Казахстан / Remote" {
		t.Errorf("target market = %q", value(profile.TargetMarket))
	}
	if profile.OnboardingStep != searchplans.StepCompleted || profile.CompletedAt == nil {
		t.Errorf("profile = %+v, want completed", profile)
	}
	if !strings.Contains(marketResult.Actions[0].Text, "Профиль готов") {
		t.Errorf("market response = %q", marketResult.Actions[0].Text)
	}
}

func TestProfileCommandAtEveryState(t *testing.T) {
	tests := []struct {
		name          string
		prepare       []string
		wantSubstring string
	}{
		{name: "missing", wantSubstring: "ещё не настроен"},
		{name: "empty", prepare: []string{"/start"}, wantSubstring: "Должность: не указана"},
		{
			name:          "partial",
			prepare:       []string{"/start", "Product Designer"},
			wantSubstring: "Рынок: не указан",
		},
		{
			name:          "completed",
			prepare:       []string{"/start", "Product Designer", "Европа"},
			wantSubstring: "/resume",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, service := newTestService()
			for index, text := range tt.prepare {
				mustHandle(t, service, textUpdate(int64(index+1), text))
			}
			result := mustHandle(t, service, textUpdate(50, "/profile"))
			if !strings.Contains(result.Actions[0].Text, tt.wantSubstring) {
				t.Errorf("response = %q, want %q", result.Actions[0].Text, tt.wantSubstring)
			}
		})
	}
}

func TestRestartClearsProfile(t *testing.T) {
	store, service := newTestService()
	mustHandle(t, service, textUpdate(1, "/start"))
	mustHandle(t, service, textUpdate(2, "Backend Go Developer"))
	mustHandle(t, service, textUpdate(3, "Germany"))

	result := mustHandle(t, service, textUpdate(4, "/restart"))
	profile := store.profileForTelegram(t, testTelegramUserID)
	if profile.DesiredRole != nil || profile.TargetMarket != nil || profile.CompletedAt != nil {
		t.Errorf("profile was not cleared: %+v", profile)
	}
	if profile.OnboardingStep != searchplans.StepAwaitingRole {
		t.Errorf("step = %q, want awaiting role", profile.OnboardingStep)
	}
	if !strings.Contains(result.Actions[0].Text, "сброшена") {
		t.Errorf("response = %q", result.Actions[0].Text)
	}
}

func TestHelpListsOnlySupportedCommands(t *testing.T) {
	_, service := newTestService()
	result := mustHandle(t, service, textUpdate(1, "/help"))
	for _, command := range []string{
		"/start", "/help", "/profile", "/restart", "/resume", "/delete_resume",
	} {
		if !strings.Contains(result.Actions[0].Text, command) {
			t.Errorf("help does not contain %s", command)
		}
	}
	if strings.Contains(strings.ToLower(result.Actions[0].Text), "ваканс") {
		t.Error("help advertises unavailable vacancy functionality")
	}
}

func TestCompletedProfileIgnoresUnexpectedText(t *testing.T) {
	store, service := newTestService()
	mustHandle(t, service, textUpdate(1, "/start"))
	mustHandle(t, service, textUpdate(2, "Backend Go Developer"))
	mustHandle(t, service, textUpdate(3, "Remote worldwide"))
	before := store.profileForTelegram(t, testTelegramUserID)

	result := mustHandle(t, service, textUpdate(4, "Product Designer"))
	after := store.profileForTelegram(t, testTelegramUserID)

	if value(after.DesiredRole) != value(before.DesiredRole) ||
		value(after.TargetMarket) != value(before.TargetMarket) {
		t.Error("unexpected text changed a completed profile")
	}
	if !strings.Contains(result.Actions[0].Text, "/restart") {
		t.Errorf("response = %q, want command hint", result.Actions[0].Text)
	}
}

func TestDuplicateUpdateDoesNotRepeatMutation(t *testing.T) {
	store, service := newTestService()
	store.updates[1] = telegramupdates.Update{
		ID:        1,
		Status:    telegramupdates.StatusProcessed,
		CreatedAt: fixedNow,
		UpdatedAt: fixedNow,
	}

	result := mustHandle(t, service, textUpdate(1, "/start"))
	if result.Outcome != "duplicate_processed" {
		t.Errorf("outcome = %q, want duplicate_processed", result.Outcome)
	}
	if len(result.Actions) != 0 || len(store.usersByTelegram) != 0 || len(store.profiles) != 0 {
		t.Error("duplicate update repeated state mutation or response")
	}
}

func TestFreshProcessingUpdateIsNotReclaimed(t *testing.T) {
	store, service := newTestService()
	store.updates[8] = telegramupdates.Update{
		ID:        8,
		Status:    telegramupdates.StatusProcessing,
		ClaimedAt: timePointer(fixedNow.Add(-time.Minute)),
		CreatedAt: fixedNow.Add(-time.Minute),
		UpdatedAt: fixedNow.Add(-time.Minute),
	}

	result := mustHandle(t, service, textUpdate(8, "/start"))
	if result.Outcome != "duplicate_processing" {
		t.Errorf("outcome = %q, want duplicate_processing", result.Outcome)
	}
	if len(store.usersByTelegram) != 0 || len(result.Actions) != 0 {
		t.Error("fresh processing update was reclaimed")
	}
}

func TestFailedAndStaleUpdatesCanBeReclaimed(t *testing.T) {
	tests := []struct {
		name   string
		update telegramupdates.Update
	}{
		{
			name: "failed",
			update: telegramupdates.Update{
				ID:        7,
				Status:    telegramupdates.StatusFailed,
				CreatedAt: fixedNow.Add(-time.Hour),
				UpdatedAt: fixedNow.Add(-time.Minute),
			},
		},
		{
			name: "stale processing",
			update: telegramupdates.Update{
				ID:        7,
				Status:    telegramupdates.StatusProcessing,
				ClaimedAt: timePointer(fixedNow.Add(-10 * time.Minute)),
				CreatedAt: fixedNow.Add(-time.Hour),
				UpdatedAt: fixedNow.Add(-10 * time.Minute),
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			store, service := newTestService()
			store.updates[7] = tt.update
			result := mustHandle(t, service, textUpdate(7, "/start"))
			if result.Outcome != "processed" {
				t.Errorf("outcome = %q, want processed", result.Outcome)
			}
			if store.updates[7].Status != telegramupdates.StatusProcessed {
				t.Errorf("status = %q, want processed", store.updates[7].Status)
			}
		})
	}
}

func TestUnsupportedAndNonPrivateUpdates(t *testing.T) {
	t.Run("group is silently ignored", func(t *testing.T) {
		store, service := newTestService()
		update := textUpdate(1, "/start")
		update.Chat.Type = notifications.ChatGroup

		result := mustHandle(t, service, update)
		if result.Outcome != "ignored_non_private" || len(result.Actions) != 0 {
			t.Errorf("result = %+v", result)
		}
		if len(store.usersByTelegram) != 0 || len(store.profiles) != 0 || len(store.updates) != 0 {
			t.Error("group update persisted state")
		}
	})

	t.Run("unsupported message gets hint", func(t *testing.T) {
		store, service := newTestService()
		update := textUpdate(1, "")
		update.Message.Kind = notifications.MessageUnsupported

		result := mustHandle(t, service, update)
		if !strings.Contains(result.Actions[0].Text, "PDF/DOCX") {
			t.Errorf("response = %q", result.Actions[0].Text)
		}
		if store.updates[1].Status != telegramupdates.StatusProcessed {
			t.Errorf("status = %q", store.updates[1].Status)
		}
	})

	t.Run("malformed update is ignored", func(t *testing.T) {
		store, service := newTestService()
		update := textUpdate(1, "/start")
		update.Actor.TelegramUserID = 0
		result := mustHandle(t, service, update)
		if result.Outcome != "ignored_unsupported" {
			t.Errorf("outcome = %q", result.Outcome)
		}
		if len(store.updates) != 0 {
			t.Error("malformed update was persisted")
		}
	})
}

func TestOnboardingValidationDoesNotMutateProfile(t *testing.T) {
	tests := []struct {
		name string
		text string
	}{
		{name: "empty", text: "  \t "},
		{name: "too long", text: strings.Repeat("я", MaxTextLength+1)},
		{name: "malformed", text: string([]byte{0xff, 0xfe})},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			store, service := newTestService()
			mustHandle(t, service, textUpdate(1, "/start"))
			result := mustHandle(t, service, textUpdate(2, tt.text))
			profile := store.profileForTelegram(t, testTelegramUserID)
			if profile.OnboardingStep != searchplans.StepAwaitingRole || profile.DesiredRole != nil {
				t.Errorf("profile mutated: %+v", profile)
			}
			if len(result.Actions) != 1 {
				t.Fatal("validation response missing")
			}
		})
	}
}

func TestMarketValidationDoesNotCompleteProfile(t *testing.T) {
	store, service := newTestService()
	mustHandle(t, service, textUpdate(1, "/start"))
	mustHandle(t, service, textUpdate(2, "Product Designer"))
	result := mustHandle(t, service, textUpdate(3, " "))

	profile := store.profileForTelegram(t, testTelegramUserID)
	if profile.OnboardingStep != searchplans.StepAwaitingMarket || profile.CompletedAt != nil {
		t.Errorf("profile = %+v, want awaiting market", profile)
	}
	if len(result.Actions) != 1 {
		t.Fatal("market validation response missing")
	}
}

func TestUnicodeOnboardingInput(t *testing.T) {
	store, service := newTestService()
	mustHandle(t, service, textUpdate(1, "/start"))
	mustHandle(t, service, textUpdate(2, "Разработчик"))

	profile := store.profileForTelegram(t, testTelegramUserID)
	if value(profile.DesiredRole) != "Разработчик" {
		t.Errorf("desired role = %q", value(profile.DesiredRole))
	}
}

func TestRepositoryErrorRollsBackAndMarksUpdateFailed(t *testing.T) {
	store, service := newTestService()
	store.failUserUpsert = true

	result, err := service.Handle(context.Background(), textUpdate(9, "/start"))
	if err == nil {
		t.Fatal("Handle() error = nil")
	}
	var processingError *ProcessingError
	if !errors.As(err, &processingError) || processingError.Category != CategoryDatabase {
		t.Fatalf("error = %#v, want database category", err)
	}
	if result.Outcome != "failed" {
		t.Errorf("outcome = %q, want failed", result.Outcome)
	}
	if len(store.usersByTelegram) != 0 || len(store.profiles) != 0 {
		t.Error("failed transaction left domain state")
	}
	failed := store.updates[9]
	if failed.Status != telegramupdates.StatusFailed || failed.AttemptCount != 1 {
		t.Errorf("failed update = %+v", failed)
	}
	if value(failed.LastError) != string(CategoryDatabase) {
		t.Errorf("last error = %q", value(failed.LastError))
	}
}

func TestValidateTextBoundaries(t *testing.T) {
	if got, err := ValidateText("  Германия  "); err != nil || got != "Германия" {
		t.Fatalf("ValidateText() = %q, %v", got, err)
	}
	if _, err := ValidateText("я"); !errors.Is(err, ErrTextTooShort) {
		t.Errorf("one rune error = %v", err)
	}
	if _, err := ValidateText(strings.Repeat("界", MaxTextLength)); err != nil {
		t.Errorf("max Unicode input error = %v", err)
	}
}

const testTelegramUserID int64 = 1001

func textUpdate(id int64, text string) notifications.IncomingUpdate {
	return notifications.IncomingUpdate{
		ID:   id,
		Kind: string(telegramupdates.KindMessage),
		Actor: notifications.Actor{
			TelegramUserID: testTelegramUserID,
			Username:       "mutable_username",
			FirstName:      "Test",
			LanguageCode:   "ru",
		},
		Chat: notifications.Chat{
			ID:   testTelegramUserID,
			Type: notifications.ChatPrivate,
		},
		Message: notifications.Message{
			Kind: notifications.MessageText,
			Text: text,
		},
	}
}

func mustHandle(
	t *testing.T,
	service *Service,
	update notifications.IncomingUpdate,
) Result {
	t.Helper()
	result, err := service.Handle(context.Background(), update)
	if err != nil {
		t.Fatalf("Handle() error = %v", err)
	}
	return result
}

func newTestService() (*memoryStore, *Service) {
	store := newMemoryStore()
	service := NewService(store, 5*time.Minute)
	service.now = func() time.Time { return fixedNow }
	return store, service
}

type memoryStore struct {
	usersByTelegram map[int64]users.User
	usersByID       map[uuid.UUID]users.User
	profiles        map[uuid.UUID]searchplans.Profile
	updates         map[int64]telegramupdates.Update
	failUserUpsert  bool
}

func newMemoryStore() *memoryStore {
	return &memoryStore{
		usersByTelegram: make(map[int64]users.User),
		usersByID:       make(map[uuid.UUID]users.User),
		profiles:        make(map[uuid.UUID]searchplans.Profile),
		updates:         make(map[int64]telegramupdates.Update),
	}
}

func (s *memoryStore) WithinTransaction(
	_ context.Context,
	fn func(Repositories) error,
) error {
	tx := s.clone()
	if err := fn(tx); err != nil {
		return err
	}
	s.usersByTelegram = tx.usersByTelegram
	s.usersByID = tx.usersByID
	s.profiles = tx.profiles
	s.updates = tx.updates
	return nil
}

func (s *memoryStore) Users() users.Repository                     { return s }
func (s *memoryStore) SearchProfiles() searchplans.Repository      { return s }
func (s *memoryStore) TelegramUpdates() telegramupdates.Repository { return s }
func (s *memoryStore) Resumes() resumes.Repository                 { return nil }

func (s *memoryStore) clone() *memoryStore {
	clone := newMemoryStore()
	clone.failUserUpsert = s.failUserUpsert
	for key, value := range s.usersByTelegram {
		clone.usersByTelegram[key] = value
	}
	for key, value := range s.usersByID {
		clone.usersByID[key] = value
	}
	for key, value := range s.profiles {
		clone.profiles[key] = value
	}
	for key, value := range s.updates {
		clone.updates[key] = value
	}
	return clone
}

func (s *memoryStore) FindByTelegramID(
	_ context.Context,
	telegramUserID int64,
) (users.User, error) {
	user, ok := s.usersByTelegram[telegramUserID]
	if !ok {
		return users.User{}, users.ErrNotFound
	}
	return user, nil
}

func (s *memoryStore) GetByID(_ context.Context, id uuid.UUID) (users.User, error) {
	user, ok := s.usersByID[id]
	if !ok {
		return users.User{}, users.ErrNotFound
	}
	return user, nil
}

func (s *memoryStore) UpsertTelegramIdentity(
	_ context.Context,
	identity users.TelegramIdentity,
	seenAt time.Time,
) (users.User, error) {
	if s.failUserUpsert {
		return users.User{}, errors.New("repository unavailable")
	}
	user, exists := s.usersByTelegram[identity.TelegramUserID]
	if !exists {
		user = users.User{
			ID:             uuid.New(),
			TelegramUserID: identity.TelegramUserID,
			Status:         users.StatusActive,
			CreatedAt:      seenAt,
		}
	}
	user.PrimaryChatID = identity.PrivateChatID
	if identity.Username != nil {
		user.Username = identity.Username
	}
	if identity.FirstName != nil {
		user.FirstName = identity.FirstName
	}
	if identity.LastName != nil {
		user.LastName = identity.LastName
	}
	if identity.LanguageCode != nil {
		user.LanguageCode = identity.LanguageCode
	}
	user.UpdatedAt = seenAt
	user.LastSeenAt = seenAt
	s.usersByTelegram[user.TelegramUserID] = user
	s.usersByID[user.ID] = user
	return user, nil
}

func (s *memoryStore) UpdateLastSeen(
	_ context.Context,
	id uuid.UUID,
	seenAt time.Time,
) error {
	user, ok := s.usersByID[id]
	if !ok {
		return users.ErrNotFound
	}
	user.LastSeenAt = seenAt
	user.UpdatedAt = seenAt
	s.usersByID[id] = user
	s.usersByTelegram[user.TelegramUserID] = user
	return nil
}

func (s *memoryStore) GetByUserID(
	_ context.Context,
	userID uuid.UUID,
) (searchplans.Profile, error) {
	profile, ok := s.profiles[userID]
	if !ok {
		return searchplans.Profile{}, searchplans.ErrNotFound
	}
	return profile, nil
}

func (s *memoryStore) Create(
	_ context.Context,
	userID uuid.UUID,
	now time.Time,
) (searchplans.Profile, error) {
	if profile, ok := s.profiles[userID]; ok {
		return profile, nil
	}
	profile := searchplans.Profile{
		UserID:         userID,
		OnboardingStep: searchplans.StepAwaitingRole,
		CreatedAt:      now,
		UpdatedAt:      now,
	}
	s.profiles[userID] = profile
	return profile, nil
}

func (s *memoryStore) SaveDesiredRole(
	_ context.Context,
	userID uuid.UUID,
	role string,
	now time.Time,
) (searchplans.Profile, error) {
	profile, ok := s.profiles[userID]
	if !ok {
		return searchplans.Profile{}, searchplans.ErrNotFound
	}
	profile.DesiredRole = stringPointer(role)
	profile.TargetMarket = nil
	profile.OnboardingStep = searchplans.StepAwaitingMarket
	profile.CompletedAt = nil
	profile.UpdatedAt = now
	s.profiles[userID] = profile
	return profile, nil
}

func (s *memoryStore) SaveTargetMarketAndComplete(
	_ context.Context,
	userID uuid.UUID,
	market string,
	now time.Time,
) (searchplans.Profile, error) {
	profile, ok := s.profiles[userID]
	if !ok {
		return searchplans.Profile{}, searchplans.ErrNotFound
	}
	profile.TargetMarket = stringPointer(market)
	profile.OnboardingStep = searchplans.StepCompleted
	profile.CompletedAt = timePointer(now)
	profile.UpdatedAt = now
	s.profiles[userID] = profile
	return profile, nil
}

func (s *memoryStore) ResetOnboarding(
	_ context.Context,
	userID uuid.UUID,
	now time.Time,
) (searchplans.Profile, error) {
	profile, ok := s.profiles[userID]
	if !ok {
		return searchplans.Profile{}, searchplans.ErrNotFound
	}
	profile.DesiredRole = nil
	profile.TargetMarket = nil
	profile.OnboardingStep = searchplans.StepAwaitingRole
	profile.CompletedAt = nil
	profile.UpdatedAt = now
	s.profiles[userID] = profile
	return profile, nil
}

func (s *memoryStore) GetCompleted(
	_ context.Context,
	userID uuid.UUID,
) (searchplans.Profile, error) {
	profile, err := s.GetByUserID(context.Background(), userID)
	if err != nil || profile.OnboardingStep != searchplans.StepCompleted {
		return searchplans.Profile{}, searchplans.ErrNotFound
	}
	return profile, nil
}

func (s *memoryStore) Claim(
	_ context.Context,
	update telegramupdates.Update,
	now time.Time,
	staleAfter time.Duration,
) (telegramupdates.ClaimOutcome, error) {
	existing, ok := s.updates[update.ID]
	if !ok {
		update.Status = telegramupdates.StatusProcessing
		update.ClaimedAt = timePointer(now)
		update.CreatedAt = now
		update.UpdatedAt = now
		s.updates[update.ID] = update
		return telegramupdates.Claimed, nil
	}
	if existing.Status == telegramupdates.StatusProcessed {
		return telegramupdates.AlreadyProcessed, nil
	}
	if existing.Status == telegramupdates.StatusProcessing &&
		existing.ClaimedAt != nil &&
		now.Sub(*existing.ClaimedAt) < staleAfter {
		return telegramupdates.AlreadyProcessing, nil
	}
	existing.Status = telegramupdates.StatusProcessing
	existing.ClaimedAt = timePointer(now)
	existing.LastError = nil
	existing.UpdatedAt = now
	s.updates[update.ID] = existing
	return telegramupdates.Claimed, nil
}

func (s *memoryStore) MarkProcessed(
	_ context.Context,
	updateID int64,
	processedAt time.Time,
) error {
	update, ok := s.updates[updateID]
	if !ok {
		return errors.New("update missing")
	}
	update.Status = telegramupdates.StatusProcessed
	update.ProcessedAt = timePointer(processedAt)
	update.LastError = nil
	update.UpdatedAt = processedAt
	s.updates[updateID] = update
	return nil
}

func (s *memoryStore) MarkFailed(
	_ context.Context,
	update telegramupdates.Update,
	failedAt time.Time,
	safeError string,
) error {
	existing, ok := s.updates[update.ID]
	if ok && existing.Status == telegramupdates.StatusProcessed {
		return nil
	}
	if ok {
		update = existing
	}
	update.Status = telegramupdates.StatusFailed
	update.AttemptCount++
	update.ClaimedAt = nil
	update.ProcessedAt = nil
	update.LastError = stringPointer(safeError)
	if update.CreatedAt.IsZero() {
		update.CreatedAt = failedAt
	}
	update.UpdatedAt = failedAt
	s.updates[update.ID] = update
	return nil
}

func (s *memoryStore) profileForTelegram(t *testing.T, telegramID int64) searchplans.Profile {
	t.Helper()
	user, ok := s.usersByTelegram[telegramID]
	if !ok {
		t.Fatal("user not found")
	}
	profile, ok := s.profiles[user.ID]
	if !ok {
		t.Fatal("profile not found")
	}
	return profile
}

func stringPointer(value string) *string     { return &value }
func timePointer(value time.Time) *time.Time { return &value }
