// Package resumeupload coordinates secure resume storage without provider types.
package resumeupload

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/takshibayev-r/gamarjoba/internal/filesource"
	"github.com/takshibayev-r/gamarjoba/internal/notifications"
	"github.com/takshibayev-r/gamarjoba/internal/objectstorage"
	"github.com/takshibayev-r/gamarjoba/internal/onboarding"
	"github.com/takshibayev-r/gamarjoba/internal/resumes"
	"github.com/takshibayev-r/gamarjoba/internal/searchplans"
	"github.com/takshibayev-r/gamarjoba/internal/telegramupdates"
	"github.com/takshibayev-r/gamarjoba/internal/users"
)

type TransactionManager interface {
	WithinTransaction(ctx context.Context, fn func(onboarding.Repositories) error) error
}

type Settings struct {
	Bucket       string
	MaxFileBytes int64
	StaleAfter   time.Duration
}

type Service struct {
	transactions TransactionManager
	source       filesource.Source
	storage      objectstorage.Storage
	settings     Settings
	now          func() time.Time
	tempDir      string
}

func NewService(
	transactions TransactionManager,
	source filesource.Source,
	storage objectstorage.Storage,
	settings Settings,
) *Service {
	return &Service{
		transactions: transactions,
		source:       source,
		storage:      storage,
		settings:     settings,
		now:          time.Now,
	}
}

func (s *Service) Handle(
	ctx context.Context,
	update notifications.IncomingUpdate,
) (onboarding.Result, error) {
	if update.Message.Kind == notifications.MessageDocument {
		return s.handleDocument(ctx, update)
	}
	switch parseCommand(update.Message.Text) {
	case "resume":
		return s.handleResume(ctx, update)
	case "delete_resume":
		return s.handleDelete(ctx, update)
	default:
		return onboarding.Result{Outcome: "ignored_unsupported"}, nil
	}
}

func (s *Service) handleDocument(
	ctx context.Context,
	update notifications.IncomingUpdate,
) (onboarding.Result, error) {
	result := baseResult(update, "upload_resume")
	if update.Chat.Type != notifications.ChatPrivate {
		result.Outcome = "ignored_non_private"
		return result, nil
	}

	now := s.now().UTC()
	ledger := ledgerUpdate(update)
	var (
		claimed          bool
		user             users.User
		pending          resumes.Resume
		existingByUnique *resumes.Resume
		metadata         validatedMetadata
		earlyResponse    string
	)
	err := s.transactions.WithinTransaction(ctx, func(repositories onboarding.Repositories) error {
		claim, err := repositories.TelegramUpdates().Claim(ctx, ledger, now, s.settings.StaleAfter)
		if err != nil {
			return err
		}
		if claim != telegramupdates.Claimed {
			result.Outcome = string(claim)
			return nil
		}
		claimed = true
		user, err = upsertUser(ctx, repositories, update, now)
		if err != nil {
			return err
		}
		result.UserID = user.ID

		profile, err := repositories.SearchProfiles().GetByUserID(ctx, user.ID)
		if err != nil || profile.OnboardingStep != searchplans.StepCompleted {
			if err != nil && !errors.Is(err, searchplans.ErrNotFound) {
				return err
			}
			earlyResponse = onboardingRequiredMessage(profile)
			result.Outcome = "onboarding_incomplete"
			return repositories.TelegramUpdates().MarkProcessed(ctx, update.ID, now)
		}

		metadata, err = validateMetadata(update.Message.Document, s.settings.MaxFileBytes)
		if err != nil {
			earlyResponse = validationResponse(err, s.settings.MaxFileBytes)
			result.Outcome = "validation_rejected"
			return repositories.TelegramUpdates().MarkProcessed(ctx, update.ID, now)
		}
		result.MediaType = string(metadata.MediaType)

		if uniqueID := strings.TrimSpace(update.Message.Document.FileUniqueID); uniqueID != "" {
			found, findErr := repositories.Resumes().FindStoredByTelegramFileUniqueID(
				ctx,
				user.ID,
				uniqueID,
			)
			if findErr == nil {
				existingByUnique = &found
				return nil
			}
			if !errors.Is(findErr, resumes.ErrNotFound) {
				return findErr
			}
		}

		pending, err = createPendingResume(ctx, repositories, user.ID, update, metadata, now)
		if err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		return s.databaseFailure(ctx, result, ledger, claimed, uuid.Nil, user.ID, err)
	}
	if !claimed || earlyResponse != "" {
		if earlyResponse != "" {
			result.Actions = reply(update.Chat.ID, earlyResponse)
		}
		return result, nil
	}
	if existingByUnique != nil {
		exists, existsErr := s.objectExists(ctx, *existingByUnique)
		if existsErr != nil {
			_ = s.markUpdateFailed(ctx, ledger, uuid.Nil, user.ID, "object_storage")
			result.ResumeID = existingByUnique.ID
			result.Outcome = "resume_failed"
			result.Actions = reply(update.Chat.ID, uploadTemporaryError)
			return result, nil
		}
		if exists {
			return s.activateExisting(ctx, result, ledger, user.ID, *existingByUnique, update.Chat.ID)
		}
		slog.Warn(
			"stored resume object missing; attempting replacement upload",
			slog.String("operation", "resume_duplicate_recovery"),
			slog.String("user_id", user.ID.String()),
			slog.String("resume_id", existingByUnique.ID.String()),
			slog.String("error_category", "storage_inconsistent"),
		)
		err = s.transactions.WithinTransaction(ctx, func(repositories onboarding.Repositories) error {
			var createErr error
			pending, createErr = createPendingResume(
				ctx,
				repositories,
				user.ID,
				update,
				metadata,
				s.now().UTC(),
			)
			return createErr
		})
		if err != nil {
			return s.databaseFailure(ctx, result, ledger, true, uuid.Nil, user.ID, err)
		}
	}
	result.ResumeID = pending.ID

	temp, err := os.CreateTemp(s.tempDir, "gamarjoba-resume-*")
	if err != nil {
		return s.expectedFailure(ctx, result, ledger, pending, "temporary_file", uploadTemporaryError)
	}
	tempName := temp.Name()
	defer func() {
		_ = temp.Close()
		_ = os.Remove(tempName)
	}()

	hasher := sha256.New()
	writer := &boundedWriter{
		writer:    io.MultiWriter(temp, hasher),
		remaining: s.settings.MaxFileBytes,
	}
	written, downloadErr := s.source.Download(
		ctx,
		update.Message.Document.FileID,
		writer,
		s.settings.MaxFileBytes,
	)
	if downloadErr != nil || writer.exceeded || written > s.settings.MaxFileBytes {
		category := "telegram_download"
		message := uploadTemporaryError
		if errors.Is(downloadErr, filesource.ErrTooLarge) || writer.exceeded {
			category = "file_too_large"
			message = validationResponse(ErrFileTooLarge, s.settings.MaxFileBytes)
		}
		return s.expectedFailure(ctx, result, ledger, pending, category, message)
	}
	if written != writer.written {
		return s.expectedFailure(ctx, result, ledger, pending, "download_size", uploadTemporaryError)
	}
	result.FileSizeClass = sizeClass(written)
	if err := validateContent(temp, written, metadata.MediaType); err != nil {
		return s.expectedFailure(ctx, result, ledger, pending, "invalid_content", validationResponse(err, s.settings.MaxFileBytes))
	}
	checksum := hex.EncodeToString(hasher.Sum(nil))

	var checksumDuplicate *resumes.Resume
	err = s.transactions.WithinTransaction(ctx, func(repositories onboarding.Repositories) error {
		found, findErr := repositories.Resumes().FindStoredByChecksum(ctx, user.ID, checksum)
		if findErr == nil {
			checksumDuplicate = &found
			return nil
		}
		if errors.Is(findErr, resumes.ErrNotFound) {
			return nil
		}
		return findErr
	})
	if err != nil {
		return s.databaseFailure(ctx, result, ledger, true, pending.ID, user.ID, err)
	}
	if checksumDuplicate != nil {
		exists, existsErr := s.objectExists(ctx, *checksumDuplicate)
		if existsErr != nil {
			return s.expectedFailure(
				ctx,
				result,
				ledger,
				pending,
				"object_storage",
				uploadTemporaryError,
			)
		}
		if exists {
			err = s.transactions.WithinTransaction(ctx, func(repositories onboarding.Repositories) error {
				if err := repositories.Resumes().MarkFailed(
					ctx,
					pending.ID,
					user.ID,
					"duplicate",
					s.now().UTC(),
				); err != nil {
					return err
				}
				if _, err := repositories.Resumes().ActivateStored(
					ctx,
					user.ID,
					checksumDuplicate.ID,
					s.now().UTC(),
				); err != nil {
					return err
				}
				return repositories.TelegramUpdates().MarkProcessed(ctx, update.ID, s.now().UTC())
			})
			if err != nil {
				return s.databaseFailure(ctx, result, ledger, true, pending.ID, user.ID, err)
			}
			result.ResumeID = checksumDuplicate.ID
			result.Outcome = "duplicate_checksum_activated"
			result.Actions = reply(update.Chat.ID, duplicateActivatedMessage)
			return result, nil
		}
	}

	if _, err := temp.Seek(0, io.SeekStart); err != nil {
		return s.expectedFailure(ctx, result, ledger, pending, "temporary_file", uploadTemporaryError)
	}
	key := objectKey(user.ID.String(), pending.ID.String(), metadata.Extension)
	put, err := s.storage.Put(ctx, objectstorage.PutRequest{
		Bucket:        s.settings.Bucket,
		Key:           key,
		Reader:        temp,
		ContentLength: written,
		ContentType:   string(metadata.MediaType),
	})
	if err != nil || put.Size != written {
		return s.expectedFailure(ctx, result, ledger, pending, "object_storage", uploadTemporaryError)
	}

	finishedAt := s.now().UTC()
	err = s.transactions.WithinTransaction(ctx, func(repositories onboarding.Repositories) error {
		if _, err := repositories.Resumes().MarkStored(ctx, pending.ID, user.ID, resumes.Stored{
			SHA256Hex:     checksum,
			StorageBucket: put.Bucket,
			StorageKey:    put.Key,
			FileSizeBytes: written,
			UploadedAt:    finishedAt,
		}, finishedAt); err != nil {
			return err
		}
		if _, err := repositories.Resumes().ActivateStored(
			ctx,
			user.ID,
			pending.ID,
			finishedAt,
		); err != nil {
			return err
		}
		return repositories.TelegramUpdates().MarkProcessed(ctx, update.ID, finishedAt)
	})
	if err != nil {
		cleanupCtx, cancelCleanup := context.WithTimeout(context.Background(), 10*time.Second)
		cleanupErr := s.storage.Delete(cleanupCtx, put.Bucket, put.Key)
		cancelCleanup()
		if cleanupErr != nil {
			slog.Warn(
				"resume orphan cleanup failed",
				slog.String("operation", "orphan_cleanup"),
				slog.String("user_id", user.ID.String()),
				slog.String("resume_id", pending.ID.String()),
				slog.String("error_category", "object_storage"),
			)
		}
		return s.databaseFailure(ctx, result, ledger, true, pending.ID, user.ID, err)
	}
	result.Outcome = "resume_stored"
	result.Actions = reply(update.Chat.ID, storedMessage(metadata.OriginalName, written))
	return result, nil
}

func createPendingResume(
	ctx context.Context,
	repositories onboarding.Repositories,
	userID uuid.UUID,
	update notifications.IncomingUpdate,
	metadata validatedMetadata,
	now time.Time,
) (resumes.Resume, error) {
	pending, err := repositories.Resumes().CreatePending(ctx, resumes.Pending{
		ID:                   uuid.New(),
		UserID:               userID,
		TelegramFileID:       update.Message.Document.FileID,
		TelegramFileUniqueID: optionalString(update.Message.Document.FileUniqueID),
		OriginalFilename:     metadata.OriginalName,
		MediaType:            metadata.MediaType,
		FileExtension:        metadata.Extension,
		FileSizeBytes:        max(update.Message.Document.DeclaredSize, 0),
	}, now)
	if err != nil {
		return resumes.Resume{}, err
	}
	if err := repositories.Resumes().MarkDownloading(ctx, pending.ID, userID, now); err != nil {
		return resumes.Resume{}, err
	}
	pending.Status = resumes.StatusDownloading
	pending.UpdatedAt = now
	return pending, nil
}

func (s *Service) handleResume(
	ctx context.Context,
	update notifications.IncomingUpdate,
) (onboarding.Result, error) {
	result := baseResult(update, "resume")
	if update.Chat.Type != notifications.ChatPrivate {
		result.Outcome = "ignored_non_private"
		return result, nil
	}
	now := s.now().UTC()
	ledger := ledgerUpdate(update)
	var active resumes.Resume
	err := s.transactions.WithinTransaction(ctx, func(repositories onboarding.Repositories) error {
		claim, err := repositories.TelegramUpdates().Claim(ctx, ledger, now, s.settings.StaleAfter)
		if err != nil || claim != telegramupdates.Claimed {
			result.Outcome = string(claim)
			return err
		}
		user, err := upsertUser(ctx, repositories, update, now)
		if err != nil {
			return err
		}
		result.UserID = user.ID
		active, err = repositories.Resumes().GetActiveByUser(ctx, user.ID)
		if errors.Is(err, resumes.ErrNotFound) {
			result.Outcome = "resume_missing"
			result.Actions = reply(update.Chat.ID, noResumeMessage(s.settings.MaxFileBytes))
			return repositories.TelegramUpdates().MarkProcessed(ctx, update.ID, now)
		}
		return err
	})
	if err != nil {
		return result, &onboarding.ProcessingError{Category: onboarding.CategoryDatabase, Cause: err}
	}
	if len(result.Actions) > 0 || result.Outcome != "" {
		return result, nil
	}
	exists, err := s.objectExists(ctx, active)
	finishedAt := s.now().UTC()
	if err != nil || !exists {
		logStorageInconsistency("resume_status", active)
		_ = s.transactions.WithinTransaction(ctx, func(repositories onboarding.Repositories) error {
			return repositories.TelegramUpdates().MarkProcessed(ctx, update.ID, finishedAt)
		})
		result.Outcome = "storage_inconsistent"
		result.ResumeID = active.ID
		result.Actions = reply(update.Chat.ID, resumeUnavailableMessage)
		return result, nil
	}
	if err := s.transactions.WithinTransaction(ctx, func(repositories onboarding.Repositories) error {
		return repositories.TelegramUpdates().MarkProcessed(ctx, update.ID, finishedAt)
	}); err != nil {
		return result, &onboarding.ProcessingError{Category: onboarding.CategoryDatabase, Cause: err}
	}
	result.ResumeID = active.ID
	result.MediaType = string(active.MediaType)
	result.FileSizeClass = sizeClass(active.FileSizeBytes)
	result.Outcome = "resume_shown"
	result.Actions = reply(update.Chat.ID, activeResumeMessage(active))
	return result, nil
}

func (s *Service) handleDelete(
	ctx context.Context,
	update notifications.IncomingUpdate,
) (onboarding.Result, error) {
	result := baseResult(update, "delete_resume")
	if update.Chat.Type != notifications.ChatPrivate {
		result.Outcome = "ignored_non_private"
		return result, nil
	}
	now := s.now().UTC()
	ledger := ledgerUpdate(update)
	var active resumes.Resume
	err := s.transactions.WithinTransaction(ctx, func(repositories onboarding.Repositories) error {
		claim, err := repositories.TelegramUpdates().Claim(ctx, ledger, now, s.settings.StaleAfter)
		if err != nil || claim != telegramupdates.Claimed {
			result.Outcome = string(claim)
			return err
		}
		user, err := upsertUser(ctx, repositories, update, now)
		if err != nil {
			return err
		}
		result.UserID = user.ID
		active, err = repositories.Resumes().GetActiveByUser(ctx, user.ID)
		if errors.Is(err, resumes.ErrNotFound) {
			result.Outcome = "nothing_to_delete"
			result.Actions = reply(update.Chat.ID, nothingToDeleteMessage)
			return repositories.TelegramUpdates().MarkProcessed(ctx, update.ID, now)
		}
		return err
	})
	if err != nil {
		return result, &onboarding.ProcessingError{Category: onboarding.CategoryDatabase, Cause: err}
	}
	if len(result.Actions) > 0 || result.Outcome != "" {
		return result, nil
	}
	if active.StorageBucket == nil || active.StorageKey == nil {
		logStorageInconsistency("resume_delete", active)
		_ = s.transactions.WithinTransaction(ctx, func(repositories onboarding.Repositories) error {
			return repositories.TelegramUpdates().MarkProcessed(ctx, update.ID, s.now().UTC())
		})
		result.Outcome = "storage_inconsistent"
		result.Actions = reply(update.Chat.ID, resumeUnavailableMessage)
		return result, nil
	}
	if err := s.storage.Delete(ctx, *active.StorageBucket, *active.StorageKey); err != nil {
		_ = s.markUpdateFailed(ctx, ledger, active.ID, active.UserID, "object_storage")
		result.Outcome = "delete_failed"
		result.Actions = reply(update.Chat.ID, deleteTemporaryError)
		return result, nil
	}
	finishedAt := s.now().UTC()
	err = s.transactions.WithinTransaction(ctx, func(repositories onboarding.Repositories) error {
		if err := repositories.Resumes().MarkDeleted(
			ctx,
			active.ID,
			active.UserID,
			finishedAt,
		); err != nil {
			return err
		}
		return repositories.TelegramUpdates().MarkProcessed(ctx, update.ID, finishedAt)
	})
	if err != nil {
		return result, &onboarding.ProcessingError{Category: onboarding.CategoryDatabase, Cause: err}
	}
	result.ResumeID = active.ID
	result.Outcome = "resume_deleted"
	result.Actions = reply(update.Chat.ID, deletedMessage)
	return result, nil
}

func (s *Service) activateExisting(
	ctx context.Context,
	result onboarding.Result,
	ledger telegramupdates.Update,
	userID uuid.UUID,
	existing resumes.Resume,
	chatID int64,
) (onboarding.Result, error) {
	exists, err := s.objectExists(ctx, existing)
	if err != nil || !exists {
		logStorageInconsistency("resume_duplicate", existing)
		_ = s.transactions.WithinTransaction(ctx, func(repositories onboarding.Repositories) error {
			return repositories.TelegramUpdates().MarkProcessed(ctx, ledger.ID, s.now().UTC())
		})
		result.ResumeID = existing.ID
		result.Outcome = "storage_inconsistent"
		result.Actions = reply(chatID, resumeUnavailableMessage)
		return result, nil
	}
	err = s.transactions.WithinTransaction(ctx, func(repositories onboarding.Repositories) error {
		if _, err := repositories.Resumes().ActivateStored(
			ctx,
			userID,
			existing.ID,
			s.now().UTC(),
		); err != nil {
			return err
		}
		return repositories.TelegramUpdates().MarkProcessed(ctx, ledger.ID, s.now().UTC())
	})
	if err != nil {
		return result, &onboarding.ProcessingError{Category: onboarding.CategoryDatabase, Cause: err}
	}
	result.ResumeID = existing.ID
	result.Outcome = "duplicate_telegram_file_activated"
	result.Actions = reply(chatID, duplicateActivatedMessage)
	return result, nil
}

func (s *Service) objectExists(ctx context.Context, resume resumes.Resume) (bool, error) {
	if resume.StorageBucket == nil || resume.StorageKey == nil {
		return false, nil
	}
	return s.storage.Exists(ctx, *resume.StorageBucket, *resume.StorageKey)
}

func logStorageInconsistency(operation string, resume resumes.Resume) {
	slog.Warn(
		"stored resume object is unavailable",
		slog.String("operation", operation),
		slog.String("user_id", resume.UserID.String()),
		slog.String("resume_id", resume.ID.String()),
		slog.String("error_category", "storage_inconsistent"),
	)
}

func (s *Service) expectedFailure(
	ctx context.Context,
	result onboarding.Result,
	ledger telegramupdates.Update,
	resume resumes.Resume,
	category, message string,
) (onboarding.Result, error) {
	_ = s.markUpdateFailed(ctx, ledger, resume.ID, resume.UserID, category)
	result.Outcome = "resume_failed"
	result.Actions = reply(*ledger.ChatID, message)
	return result, nil
}

func (s *Service) databaseFailure(
	ctx context.Context,
	result onboarding.Result,
	ledger telegramupdates.Update,
	claimed bool,
	resumeID, userID uuid.UUID,
	cause error,
) (onboarding.Result, error) {
	if claimed && ctx.Err() == nil {
		_ = s.markUpdateFailed(ctx, ledger, resumeID, userID, "database")
	}
	result.Outcome = "failed"
	return result, &onboarding.ProcessingError{Category: onboarding.CategoryDatabase, Cause: cause}
}

func (s *Service) markUpdateFailed(
	ctx context.Context,
	ledger telegramupdates.Update,
	resumeID, userID uuid.UUID,
	category string,
) error {
	return s.transactions.WithinTransaction(ctx, func(repositories onboarding.Repositories) error {
		now := s.now().UTC()
		if resumeID != uuid.Nil && userID != uuid.Nil {
			if err := repositories.Resumes().MarkFailed(ctx, resumeID, userID, category, now); err != nil &&
				!errors.Is(err, resumes.ErrNotFound) {
				return err
			}
		}
		return repositories.TelegramUpdates().MarkFailed(ctx, ledger, now, category)
	})
}

func upsertUser(
	ctx context.Context,
	repositories onboarding.Repositories,
	update notifications.IncomingUpdate,
	now time.Time,
) (users.User, error) {
	return repositories.Users().UpsertTelegramIdentity(ctx, users.TelegramIdentity{
		TelegramUserID: update.Actor.TelegramUserID,
		PrivateChatID:  update.Chat.ID,
		Username:       users.OptionalMetadata(update.Actor.Username),
		FirstName:      users.OptionalMetadata(update.Actor.FirstName),
		LastName:       users.OptionalMetadata(update.Actor.LastName),
		LanguageCode:   users.OptionalMetadata(update.Actor.LanguageCode),
	}, now)
}

func baseResult(update notifications.IncomingUpdate, operation string) onboarding.Result {
	return onboarding.Result{
		UpdateID:       update.ID,
		TelegramUserID: update.Actor.TelegramUserID,
		Operation:      operation,
	}
}

func ledgerUpdate(update notifications.IncomingUpdate) telegramupdates.Update {
	userID, chatID := update.Actor.TelegramUserID, update.Chat.ID
	return telegramupdates.Update{
		ID:             update.ID,
		TelegramUserID: &userID,
		ChatID:         &chatID,
		Kind:           telegramupdates.KindMessage,
	}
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

func optionalString(value string) *string {
	value = strings.TrimSpace(value)
	if value == "" {
		return nil
	}
	return &value
}

func reply(chatID int64, text string) []notifications.OutgoingMessage {
	return []notifications.OutgoingMessage{{ChatID: chatID, Text: text}}
}

func onboardingRequiredMessage(profile searchplans.Profile) string {
	switch profile.OnboardingStep {
	case searchplans.StepAwaitingMarket:
		return "Сначала заверши настройку: отправь целевой рынок или локацию."
	default:
		return "Сначала заверши настройку: отправь желаемую должность после /start."
	}
}

func validationResponse(err error, maxBytes int64) string {
	switch {
	case errors.Is(err, ErrFileTooLarge):
		return fmt.Sprintf("Файл слишком большой. Максимальный размер — %d MB.", maxBytes/(1024*1024))
	case errors.Is(err, ErrEmptyFile):
		return "Файл пустой. Отправь непустой PDF или DOCX."
	case errors.Is(err, ErrUnsupportedFormat), errors.Is(err, ErrConflictingFormat):
		return "Поддерживаются только PDF и DOCX, отправленные как файл."
	default:
		return "Не удалось подтвердить формат файла. Отправь корректный PDF или DOCX."
	}
}

func storedMessage(filename string, size int64) string {
	return fmt.Sprintf(
		"Резюме сохранено.\n\nФайл: %s\nРазмер: %s\nСтатус: загружено\n\nСодержимое пока не разбирается.",
		filename,
		humanSize(size),
	)
}

func activeResumeMessage(resume resumes.Resume) string {
	uploaded := "неизвестно"
	if resume.UploadedAt != nil {
		uploaded = resume.UploadedAt.UTC().Format("2006-01-02 15:04 UTC")
	}
	return fmt.Sprintf(
		"Активное резюме.\n\nФайл: %s\nФормат: %s\nРазмер: %s\nЗагружено: %s\nСтатус: загружено\n\nСодержимое пока не разобрано.",
		resume.OriginalFilename,
		strings.TrimPrefix(resume.FileExtension, "."),
		humanSize(resume.FileSizeBytes),
		uploaded,
	)
}

func noResumeMessage(maxBytes int64) string {
	return fmt.Sprintf(
		"Активное резюме ещё не загружено.\n\nОтправь PDF или DOCX файлом в этот чат.\nМаксимальный размер: %d MB.",
		maxBytes/(1024*1024),
	)
}

func humanSize(size int64) string {
	if size >= 1024*1024 {
		return fmt.Sprintf("%.1f MB", float64(size)/(1024*1024))
	}
	return fmt.Sprintf("%.0f KB", float64(size)/1024)
}

func sizeClass(size int64) string {
	switch {
	case size < 1<<20:
		return "under_1mib"
	case size < 5<<20:
		return "1_to_5mib"
	default:
		return "5_to_10mib"
	}
}

type boundedWriter struct {
	writer    io.Writer
	remaining int64
	written   int64
	exceeded  bool
}

func (w *boundedWriter) Write(input []byte) (int, error) {
	if int64(len(input)) > w.remaining {
		w.exceeded = true
		allowed := input[:max(w.remaining, 0)]
		n, _ := w.writer.Write(allowed)
		w.written += int64(n)
		w.remaining -= int64(n)
		return n, filesource.ErrTooLarge
	}
	n, err := w.writer.Write(input)
	w.written += int64(n)
	w.remaining -= int64(n)
	return n, err
}

const (
	duplicateActivatedMessage = "Это резюме уже сохранено. Я сделал его активным."
	uploadTemporaryError      = "Не удалось сохранить резюме из-за временной ошибки. Попробуй отправить файл ещё раз."
	deleteTemporaryError      = "Не удалось удалить резюме из-за временной ошибки. Попробуй позже."
	resumeUnavailableMessage  = "Файл резюме сейчас недоступен. Попробуй загрузить его заново."
	nothingToDeleteMessage    = "Активного резюме нет — удалять нечего."
	deletedMessage            = "Активное резюме удалено."
)
