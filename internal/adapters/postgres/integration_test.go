//go:build integration

package postgres

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/takshibayev-r/gamarjoba/internal/onboarding"
	"github.com/takshibayev-r/gamarjoba/internal/resumes"
	"github.com/takshibayev-r/gamarjoba/internal/searchplans"
	"github.com/takshibayev-r/gamarjoba/internal/telegramupdates"
	"github.com/takshibayev-r/gamarjoba/internal/users"
)

func TestPostgresOnboardingRepositories(t *testing.T) {
	databaseURL := os.Getenv("DATABASE_URL")
	if databaseURL == "" {
		t.Skip("DATABASE_URL is not set")
	}

	ctx := context.Background()
	pool, err := Open(ctx, databaseURL)
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	defer pool.Close()

	if _, err := pool.Exec(
		ctx,
		`TRUNCATE resumes, telegram_updates, job_search_profiles, users CASCADE`,
	); err != nil {
		t.Fatalf("truncate test tables: %v", err)
	}
	store := NewStore(pool)
	now := time.Date(2026, time.July, 23, 12, 0, 0, 0, time.UTC)

	var user users.User
	mustTransaction(t, store, func(repositories onboarding.Repositories) error {
		var err error
		user, err = repositories.Users().UpsertTelegramIdentity(
			ctx,
			users.TelegramIdentity{
				TelegramUserID: 9001,
				PrivateChatID:  9001,
				Username:       users.OptionalMetadata("first_username"),
				FirstName:      users.OptionalMetadata("First"),
			},
			now,
		)
		return err
	})
	if user.ID == uuid.Nil {
		t.Fatal("upsert returned nil UUID")
	}

	var updated users.User
	mustTransaction(t, store, func(repositories onboarding.Repositories) error {
		var err error
		updated, err = repositories.Users().UpsertTelegramIdentity(
			ctx,
			users.TelegramIdentity{
				TelegramUserID: 9001,
				PrivateChatID:  9001,
				FirstName:      users.OptionalMetadata("Updated"),
			},
			now.Add(time.Minute),
		)
		return err
	})
	if updated.ID != user.ID {
		t.Error("idempotent upsert changed internal UUID")
	}
	if updated.Username == nil || *updated.Username != "first_username" {
		t.Error("empty metadata overwrote existing username")
	}
	if updated.FirstName == nil || *updated.FirstName != "Updated" {
		t.Error("mutable metadata was not updated")
	}

	_, err = pool.Exec(ctx, `
		INSERT INTO users (
		    id, telegram_user_id, primary_chat_id, status,
		    created_at, updated_at, last_seen_at
		)
		VALUES ($1, $2, $3, 'active', $4, $4, $4)
	`, uuid.New(), int64(9001), int64(9010), now)
	if err == nil {
		t.Fatal("telegram_user_id uniqueness was not enforced")
	}

	mustTransaction(t, store, func(repositories onboarding.Repositories) error {
		profile, err := repositories.SearchProfiles().Create(ctx, user.ID, now)
		if err != nil {
			return err
		}
		if profile.OnboardingStep != searchplans.StepAwaitingRole {
			t.Fatalf("new profile step = %q", profile.OnboardingStep)
		}
		profile, err = repositories.SearchProfiles().SaveDesiredRole(
			ctx,
			user.ID,
			"Backend Go Developer",
			now.Add(time.Minute),
		)
		if err != nil {
			return err
		}
		if profile.OnboardingStep != searchplans.StepAwaitingMarket {
			t.Fatalf("role step = %q", profile.OnboardingStep)
		}
		profile, err = repositories.SearchProfiles().SaveTargetMarketAndComplete(
			ctx,
			user.ID,
			"Germany",
			now.Add(2*time.Minute),
		)
		if err != nil {
			return err
		}
		if profile.OnboardingStep != searchplans.StepCompleted || profile.CompletedAt == nil {
			t.Fatalf("completed profile = %+v", profile)
		}
		if _, err := repositories.SearchProfiles().GetCompleted(ctx, user.ID); err != nil {
			return err
		}
		profile, err = repositories.SearchProfiles().ResetOnboarding(
			ctx,
			user.ID,
			now.Add(3*time.Minute),
		)
		if err != nil {
			return err
		}
		if profile.DesiredRole != nil || profile.TargetMarket != nil || profile.CompletedAt != nil {
			t.Fatal("reset did not clear profile")
		}
		return nil
	})

	firstResumeID := uuid.New()
	secondResumeID := uuid.New()
	mustTransaction(t, store, func(repositories onboarding.Repositories) error {
		pending, err := repositories.Resumes().CreatePending(ctx, resumes.Pending{
			ID: firstResumeID, UserID: user.ID, TelegramFileID: "file-1",
			TelegramFileUniqueID: stringPointer("unique-1"),
			OriginalFilename:     "cv.pdf", MediaType: resumes.MediaTypePDF,
			FileExtension: ".pdf", FileSizeBytes: 100,
		}, now)
		if err != nil || pending.Status != resumes.StatusPending {
			t.Fatalf("pending resume = %+v, %v", pending, err)
		}
		if err := repositories.Resumes().MarkDownloading(
			ctx, firstResumeID, user.ID, now,
		); err != nil {
			return err
		}
		stored, err := repositories.Resumes().MarkStored(
			ctx,
			firstResumeID,
			user.ID,
			resumes.Stored{
				SHA256Hex: strings.Repeat("a", 64), StorageBucket: "bucket",
				StorageKey: "key-1", FileSizeBytes: 100, UploadedAt: now,
			},
			now,
		)
		if err != nil || stored.Status != resumes.StatusStored {
			t.Fatalf("stored resume = %+v, %v", stored, err)
		}
		_, err = repositories.Resumes().ActivateStored(ctx, user.ID, firstResumeID, now)
		return err
	})
	mustTransaction(t, store, func(repositories onboarding.Repositories) error {
		if _, err := repositories.Resumes().FindStoredByChecksum(
			ctx, user.ID, strings.Repeat("a", 64),
		); err != nil {
			return err
		}
		if _, err := repositories.Resumes().FindStoredByTelegramFileUniqueID(
			ctx, user.ID, "unique-1",
		); err != nil {
			return err
		}
		if _, err := repositories.Resumes().CreatePending(ctx, resumes.Pending{
			ID: secondResumeID, UserID: user.ID, TelegramFileID: "file-2",
			TelegramFileUniqueID: stringPointer("unique-2"),
			OriginalFilename:     "cv.docx", MediaType: resumes.MediaTypeDOCX,
			FileExtension: ".docx", FileSizeBytes: 200,
		}, now); err != nil {
			return err
		}
		if err := repositories.Resumes().MarkDownloading(
			ctx, secondResumeID, user.ID, now,
		); err != nil {
			return err
		}
		if _, err := repositories.Resumes().MarkStored(
			ctx,
			secondResumeID,
			user.ID,
			resumes.Stored{
				SHA256Hex: strings.Repeat("b", 64), StorageBucket: "bucket",
				StorageKey: "key-2", FileSizeBytes: 200, UploadedAt: now,
			},
			now,
		); err != nil {
			return err
		}
		active, err := repositories.Resumes().ActivateStored(ctx, user.ID, secondResumeID, now)
		if err != nil || active.ID != secondResumeID {
			t.Fatalf("replacement active = %+v, %v", active, err)
		}
		return nil
	})
	var activeCount int
	if err := pool.QueryRow(
		ctx,
		`SELECT COUNT(*) FROM resumes WHERE user_id = $1 AND is_active = TRUE`,
		user.ID,
	).Scan(&activeCount); err != nil || activeCount != 1 {
		t.Fatalf("active resume count = %d, %v", activeCount, err)
	}
	if _, err := pool.Exec(
		ctx,
		`UPDATE resumes SET is_active = TRUE WHERE user_id = $1 AND status = 'stored'`,
		user.ID,
	); err == nil {
		t.Fatal("partial unique index allowed two active resumes")
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO resumes (
		    id, user_id, telegram_file_id, original_filename,
		    media_type, file_extension, file_size_bytes, status,
		    created_at, updated_at
		)
		VALUES ($1, $2, 'invalid-stored', 'invalid.pdf',
		        'application/pdf', '.pdf', 1, 'stored', $3, $3)
	`, uuid.New(), user.ID, now); err == nil {
		t.Fatal("stored metadata constraint accepted missing checksum and object location")
	}

	failedResumeID := uuid.New()
	mustTransaction(t, store, func(repositories onboarding.Repositories) error {
		if _, err := repositories.Resumes().CreatePending(ctx, resumes.Pending{
			ID: failedResumeID, UserID: user.ID, TelegramFileID: "failed-file",
			OriginalFilename: "failed.pdf", MediaType: resumes.MediaTypePDF,
			FileExtension: ".pdf", FileSizeBytes: 1,
		}, now); err != nil {
			return err
		}
		return repositories.Resumes().MarkFailed(
			ctx, failedResumeID, user.ID, "object_storage", now,
		)
	})
	mustTransaction(t, store, func(repositories onboarding.Repositories) error {
		return repositories.Resumes().MarkDeleted(ctx, secondResumeID, user.ID, now)
	})
	var deletedStatus resumes.Status
	var deletedAt time.Time
	if err := pool.QueryRow(
		ctx,
		`SELECT status, deleted_at FROM resumes WHERE id = $1`,
		secondResumeID,
	).Scan(&deletedStatus, &deletedAt); err != nil ||
		deletedStatus != resumes.StatusDeleted {
		t.Fatalf("deleted lifecycle = %q, %v", deletedStatus, err)
	}

	ledgerUpdate := telegramupdates.Update{
		ID:             100,
		TelegramUserID: int64Pointer(9001),
		ChatID:         int64Pointer(9001),
		Kind:           telegramupdates.KindMessage,
	}
	mustTransaction(t, store, func(repositories onboarding.Repositories) error {
		claim, err := repositories.TelegramUpdates().Claim(ctx, ledgerUpdate, now, 5*time.Minute)
		if err != nil {
			return err
		}
		if claim != telegramupdates.Claimed {
			t.Fatalf("new claim = %q", claim)
		}
		return repositories.TelegramUpdates().MarkProcessed(ctx, ledgerUpdate.ID, now)
	})
	mustTransaction(t, store, func(repositories onboarding.Repositories) error {
		claim, err := repositories.TelegramUpdates().Claim(ctx, ledgerUpdate, now, 5*time.Minute)
		if err != nil {
			return err
		}
		if claim != telegramupdates.AlreadyProcessed {
			t.Fatalf("duplicate claim = %q", claim)
		}
		return nil
	})

	failedUpdate := ledgerUpdate
	failedUpdate.ID = 101
	mustTransaction(t, store, func(repositories onboarding.Repositories) error {
		return repositories.TelegramUpdates().MarkFailed(
			ctx,
			failedUpdate,
			now,
			"database",
		)
	})
	mustTransaction(t, store, func(repositories onboarding.Repositories) error {
		claim, err := repositories.TelegramUpdates().Claim(ctx, failedUpdate, now, 5*time.Minute)
		if err != nil {
			return err
		}
		if claim != telegramupdates.Claimed {
			t.Fatalf("failed retry claim = %q", claim)
		}
		return nil
	})

	staleUpdate := ledgerUpdate
	staleUpdate.ID = 102
	mustTransaction(t, store, func(repositories onboarding.Repositories) error {
		claim, err := repositories.TelegramUpdates().Claim(
			ctx,
			staleUpdate,
			now.Add(-10*time.Minute),
			5*time.Minute,
		)
		if err != nil || claim != telegramupdates.Claimed {
			t.Fatalf("initial stale claim = %q, %v", claim, err)
		}
		return nil
	})
	mustTransaction(t, store, func(repositories onboarding.Repositories) error {
		claim, err := repositories.TelegramUpdates().Claim(ctx, staleUpdate, now, 5*time.Minute)
		if err != nil {
			return err
		}
		if claim != telegramupdates.Claimed {
			t.Fatalf("stale recovery claim = %q", claim)
		}
		return nil
	})

	rollbackTelegramID := int64(9999)
	sentinel := errors.New("force rollback")
	err = store.WithinTransaction(ctx, func(repositories onboarding.Repositories) error {
		if _, err := repositories.Users().UpsertTelegramIdentity(
			ctx,
			users.TelegramIdentity{
				TelegramUserID: rollbackTelegramID,
				PrivateChatID:  rollbackTelegramID,
			},
			now,
		); err != nil {
			return err
		}
		rollbackUpdate := telegramupdates.Update{
			ID:             103,
			TelegramUserID: &rollbackTelegramID,
			ChatID:         &rollbackTelegramID,
			Kind:           telegramupdates.KindMessage,
		}
		if _, err := repositories.TelegramUpdates().Claim(ctx, rollbackUpdate, now, time.Minute); err != nil {
			return err
		}
		return sentinel
	})
	if !errors.Is(err, sentinel) {
		t.Fatalf("rollback error = %v", err)
	}

	var userCount, updateCount int
	if err := pool.QueryRow(
		ctx,
		`SELECT COUNT(*) FROM users WHERE telegram_user_id = $1`,
		rollbackTelegramID,
	).Scan(&userCount); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(
		ctx,
		`SELECT COUNT(*) FROM telegram_updates WHERE update_id = 103`,
	).Scan(&updateCount); err != nil {
		t.Fatal(err)
	}
	if userCount != 0 || updateCount != 0 {
		t.Fatalf("rollback left rows: users=%d updates=%d", userCount, updateCount)
	}
}

func mustTransaction(
	t *testing.T,
	store *Store,
	fn func(onboarding.Repositories) error,
) {
	t.Helper()
	if err := store.WithinTransaction(context.Background(), fn); err != nil {
		t.Fatalf("transaction error = %v", err)
	}
}

func int64Pointer(value int64) *int64 {
	return &value
}

func stringPointer(value string) *string {
	return &value
}
