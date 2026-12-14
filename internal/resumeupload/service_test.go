package resumeupload

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"strings"
	"testing"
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

var testNow = time.Date(2026, 7, 23, 12, 0, 0, 0, time.UTC)

func TestResumeUploadLifecycleAndCommands(t *testing.T) {
	store, source, storage, service := newResumeTestService(t)

	first := documentUpdate(1, "file-1", "unique-1", "резюме.pdf")
	result := mustResumeHandle(t, service, first)
	if result.Outcome != "resume_stored" || len(storage.objects) != 1 {
		t.Fatalf("first result = %+v, objects=%d", result, len(storage.objects))
	}
	firstActive := store.activeResume(t)
	if firstActive.Status != resumes.StatusStored || !firstActive.IsActive {
		t.Fatalf("first active = %+v", firstActive)
	}

	status := mustResumeHandle(t, service, textCommand(2, "/resume"))
	if status.Outcome != "resume_shown" || len(status.Actions) != 1 {
		t.Fatalf("status = %+v", status)
	}
	if bytes.Contains([]byte(status.Actions[0].Text), []byte(firstActive.ID.String())) {
		t.Fatal("status exposed internal UUID")
	}

	source.content = []byte("%PDF-1.7\nnew body")
	second := documentUpdate(3, "file-2", "unique-2", "new.pdf")
	replaced := mustResumeHandle(t, service, second)
	if replaced.Outcome != "resume_stored" || len(storage.objects) != 2 {
		t.Fatalf("replacement = %+v", replaced)
	}
	secondActive := store.activeResume(t)
	if secondActive.ID == firstActive.ID || store.resumes[firstActive.ID].IsActive {
		t.Fatal("active resume was not replaced transactionally")
	}

	deleted := mustResumeHandle(t, service, textCommand(4, "/delete_resume"))
	if deleted.Outcome != "resume_deleted" || len(storage.objects) != 1 {
		t.Fatalf("deleted = %+v, objects=%d", deleted, len(storage.objects))
	}
	repeated := mustResumeHandle(t, service, textCommand(5, "/delete_resume"))
	if repeated.Outcome != "nothing_to_delete" {
		t.Fatalf("repeated delete = %+v", repeated)
	}
}

func TestDuplicateTelegramAndChecksumAvoidObjects(t *testing.T) {
	store, source, storage, service := newResumeTestService(t)
	mustResumeHandle(t, service, documentUpdate(1, "file-1", "unique-1", "cv.pdf"))
	initialCalls := source.calls
	initialObjects := len(storage.objects)

	duplicateUnique := documentUpdate(2, "another-id", "unique-1", "copy.pdf")
	result := mustResumeHandle(t, service, duplicateUnique)
	if result.Outcome != "duplicate_telegram_file_activated" {
		t.Fatalf("unique duplicate = %+v", result)
	}
	if source.calls != initialCalls || len(storage.objects) != initialObjects {
		t.Fatal("Telegram unique duplicate downloaded or stored another object")
	}

	duplicateChecksum := documentUpdate(3, "different-id", "different-unique", "other.pdf")
	result = mustResumeHandle(t, service, duplicateChecksum)
	if result.Outcome != "duplicate_checksum_activated" {
		t.Fatalf("checksum duplicate = %+v", result)
	}
	if len(storage.objects) != initialObjects {
		t.Fatal("checksum duplicate created another object")
	}

	before := source.calls
	mustResumeHandle(t, service, duplicateChecksum)
	if source.calls != before {
		t.Fatal("duplicate Telegram update repeated mutation")
	}
	if store.updates[3].Status != telegramupdates.StatusProcessed {
		t.Fatalf("update status = %q", store.updates[3].Status)
	}
}

func TestMissingDuplicateObjectIsRecoveredByUpload(t *testing.T) {
	store, source, storage, service := newResumeTestService(t)
	mustResumeHandle(t, service, documentUpdate(1, "file-1", "unique-1", "cv.pdf"))
	first := store.activeResume(t)
	for key := range storage.objects {
		delete(storage.objects, key)
	}

	callsBefore := source.calls
	recovered := mustResumeHandle(
		t,
		service,
		documentUpdate(2, "file-2", "unique-1", "copy.pdf"),
	)
	if recovered.Outcome != "resume_stored" || source.calls != callsBefore+1 ||
		len(storage.objects) != 1 {
		t.Fatalf(
			"recovered=%+v source_calls=%d objects=%d",
			recovered,
			source.calls,
			len(storage.objects),
		)
	}
	if active := store.activeResume(t); active.ID == first.ID {
		t.Fatal("missing stored object was reactivated instead of replaced")
	}
}

func TestValidationSizeFailuresAndTempCleanup(t *testing.T) {
	tests := []struct {
		name       string
		update     notifications.IncomingUpdate
		content    []byte
		wantStatus telegramupdates.Status
	}{
		{
			name:       "unsupported extension",
			update:     documentUpdate(1, "file", "unique", "cv.exe"),
			content:    []byte("binary"),
			wantStatus: telegramupdates.StatusProcessed,
		},
		{
			name:       "oversized declared",
			update:     documentUpdateWithSize(1, "cv.pdf", 101),
			content:    []byte("%PDF-"),
			wantStatus: telegramupdates.StatusProcessed,
		},
		{
			name:       "oversized streamed",
			update:     documentUpdate(1, "file", "unique", "cv.pdf"),
			content:    bytes.Repeat([]byte("x"), 101),
			wantStatus: telegramupdates.StatusFailed,
		},
		{
			name:       "invalid signature",
			update:     documentUpdate(1, "file", "unique", "cv.pdf"),
			content:    []byte("not-pdf"),
			wantStatus: telegramupdates.StatusFailed,
		},
		{
			name:       "empty file",
			update:     documentUpdate(1, "file", "unique", "cv.pdf"),
			content:    nil,
			wantStatus: telegramupdates.StatusFailed,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			store, source, _, service := newResumeTestService(t)
			source.content = tt.content
			service.settings.MaxFileBytes = 100
			tempDir := t.TempDir()
			service.tempDir = tempDir
			result := mustResumeHandle(t, service, tt.update)
			if len(result.Actions) != 1 {
				t.Fatalf("result = %+v", result)
			}
			if store.updates[tt.update.ID].Status != tt.wantStatus {
				t.Fatalf("update status = %q", store.updates[tt.update.ID].Status)
			}
			entries, err := os.ReadDir(tempDir)
			if err != nil || len(entries) != 0 {
				t.Fatalf("temporary files remain: %v, %v", entries, err)
			}
		})
	}
}

func TestUploadPreconditionsAndFailures(t *testing.T) {
	t.Run("onboarding incomplete", func(t *testing.T) {
		store, source, _, service := newResumeTestService(t)
		store.profile.OnboardingStep = searchplans.StepAwaitingMarket
		result := mustResumeHandle(t, service, documentUpdate(1, "file", "unique", "cv.pdf"))
		if result.Outcome != "onboarding_incomplete" || source.calls != 0 {
			t.Fatalf("result = %+v, source calls=%d", result, source.calls)
		}
	})

	t.Run("group ignored", func(t *testing.T) {
		store, source, _, service := newResumeTestService(t)
		update := documentUpdate(1, "file", "unique", "cv.pdf")
		update.Chat.Type = notifications.ChatGroup
		result := mustResumeHandle(t, service, update)
		if result.Outcome != "ignored_non_private" || source.calls != 0 || len(store.updates) != 0 {
			t.Fatalf("result = %+v", result)
		}
	})

	t.Run("storage failure", func(t *testing.T) {
		store, _, storage, service := newResumeTestService(t)
		storage.failPut = true
		result := mustResumeHandle(t, service, documentUpdate(1, "file", "unique", "cv.pdf"))
		if result.Outcome != "resume_failed" || store.updates[1].Status != telegramupdates.StatusFailed {
			t.Fatalf("result = %+v", result)
		}
	})

	t.Run("retry after storage failure", func(t *testing.T) {
		store, _, storage, service := newResumeTestService(t)
		update := documentUpdate(1, "file", "unique", "cv.pdf")
		storage.failPut = true
		failed := mustResumeHandle(t, service, update)
		if failed.Outcome != "resume_failed" {
			t.Fatalf("failed result = %+v", failed)
		}
		storage.failPut = false
		retried := mustResumeHandle(t, service, update)
		if retried.Outcome != "resume_stored" ||
			store.updates[1].Status != telegramupdates.StatusProcessed ||
			len(storage.objects) != 1 {
			t.Fatalf("retried result=%+v objects=%d", retried, len(storage.objects))
		}
	})

	t.Run("database failure", func(t *testing.T) {
		store, _, _, service := newResumeTestService(t)
		store.failNext = true
		_, err := service.Handle(context.Background(), documentUpdate(1, "file", "unique", "cv.pdf"))
		if err == nil {
			t.Fatal("database failure was hidden")
		}
	})

	t.Run("final database failure cleans uploaded object", func(t *testing.T) {
		store, _, storage, service := newResumeTestService(t)
		store.failOnCall = 3
		_, err := service.Handle(
			context.Background(),
			documentUpdate(1, "file", "unique", "cv.pdf"),
		)
		if err == nil || len(storage.objects) != 0 {
			t.Fatalf("error=%v orphan_objects=%d", err, len(storage.objects))
		}
	})

	t.Run("download cancellation", func(t *testing.T) {
		store, source, _, service := newResumeTestService(t)
		source.waitForContext = true
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		result, err := service.Handle(ctx, documentUpdate(1, "file", "unique", "cv.pdf"))
		if err != nil || result.Outcome != "resume_failed" ||
			store.updates[1].Status != telegramupdates.StatusFailed {
			t.Fatalf("result=%+v err=%v", result, err)
		}
	})

	t.Run("upload cancellation", func(t *testing.T) {
		store, _, storage, service := newResumeTestService(t)
		storage.cancelPut = true
		result := mustResumeHandle(
			t,
			service,
			documentUpdate(1, "file", "unique", "cv.pdf"),
		)
		if result.Outcome != "resume_failed" ||
			store.updates[1].Status != telegramupdates.StatusFailed {
			t.Fatalf("result=%+v update=%+v", result, store.updates[1])
		}
	})

	t.Run("delete storage failure", func(t *testing.T) {
		store, _, storage, service := newResumeTestService(t)
		mustResumeHandle(t, service, documentUpdate(1, "file", "unique", "cv.pdf"))
		storage.failDelete = true
		result := mustResumeHandle(t, service, textCommand(2, "/delete_resume"))
		if result.Outcome != "delete_failed" || !store.activeResume(t).IsActive {
			t.Fatalf("result = %+v", result)
		}
	})

	t.Run("safe user error", func(t *testing.T) {
		_, source, _, service := newResumeTestService(t)
		source.err = errors.New("secret-token private.pdf storage-key")
		result := mustResumeHandle(t, service, documentUpdate(1, "file", "unique", "cv.pdf"))
		for _, sensitive := range []string{"secret-token", "private.pdf", "storage-key"} {
			if strings.Contains(result.Actions[0].Text, sensitive) {
				t.Fatalf("response exposed %q: %q", sensitive, result.Actions[0].Text)
			}
		}
	})
}

func newResumeTestService(
	t *testing.T,
) (*fakeStore, *fakeSource, *fakeStorage, *Service) {
	t.Helper()
	userID := uuid.New()
	store := &fakeStore{
		user: users.User{
			ID: userID, TelegramUserID: 77, PrimaryChatID: 77, Status: users.StatusActive,
		},
		profile: searchplans.Profile{
			UserID: userID, OnboardingStep: searchplans.StepCompleted,
		},
		updates: make(map[int64]telegramupdates.Update),
		resumes: make(map[uuid.UUID]resumes.Resume),
	}
	source := &fakeSource{content: []byte("%PDF-1.7\nresume")}
	storage := &fakeStorage{objects: make(map[string][]byte)}
	service := NewService(store, source, storage, Settings{
		Bucket: "test-bucket", MaxFileBytes: 1024, StaleAfter: 5 * time.Minute,
	})
	service.now = func() time.Time { return testNow }
	return store, source, storage, service
}

func documentUpdate(id int64, fileID, uniqueID, name string) notifications.IncomingUpdate {
	return notifications.IncomingUpdate{
		ID: id, Kind: "message",
		Actor: notifications.Actor{TelegramUserID: 77},
		Chat:  notifications.Chat{ID: 77, Type: notifications.ChatPrivate},
		Message: notifications.Message{
			Kind: notifications.MessageDocument,
			Document: &notifications.Document{
				FileID: fileID, FileUniqueID: uniqueID, OriginalName: name,
				DeclaredMIME: string(resumes.MediaTypePDF), DeclaredSize: 20,
			},
		},
	}
}

func documentUpdateWithSize(id int64, name string, size int64) notifications.IncomingUpdate {
	update := documentUpdate(id, "file", "unique", name)
	update.Message.Document.DeclaredSize = size
	return update
}

func textCommand(id int64, text string) notifications.IncomingUpdate {
	return notifications.IncomingUpdate{
		ID: id, Kind: "message",
		Actor:   notifications.Actor{TelegramUserID: 77},
		Chat:    notifications.Chat{ID: 77, Type: notifications.ChatPrivate},
		Message: notifications.Message{Kind: notifications.MessageText, Text: text},
	}
}

func mustResumeHandle(
	t *testing.T,
	service *Service,
	update notifications.IncomingUpdate,
) onboarding.Result {
	t.Helper()
	result, err := service.Handle(context.Background(), update)
	if err != nil {
		t.Fatalf("Handle() error = %v", err)
	}
	return result
}

type fakeStore struct {
	user       users.User
	profile    searchplans.Profile
	updates    map[int64]telegramupdates.Update
	resumes    map[uuid.UUID]resumes.Resume
	failNext   bool
	failOnCall int
	calls      int
}

func (s *fakeStore) WithinTransaction(
	_ context.Context,
	fn func(onboarding.Repositories) error,
) error {
	s.calls++
	if s.failNext {
		s.failNext = false
		return errors.New("database unavailable")
	}
	if s.failOnCall > 0 && s.calls == s.failOnCall {
		return errors.New("database unavailable")
	}
	return fn(fakeRepositories{s})
}

type fakeRepositories struct{ store *fakeStore }

func (r fakeRepositories) Users() users.Repository                     { return fakeUsers{r.store} }
func (r fakeRepositories) SearchProfiles() searchplans.Repository      { return fakeProfiles{r.store} }
func (r fakeRepositories) TelegramUpdates() telegramupdates.Repository { return fakeUpdates{r.store} }
func (r fakeRepositories) Resumes() resumes.Repository                 { return fakeResumes{r.store} }

type fakeUsers struct{ store *fakeStore }

func (r fakeUsers) FindByTelegramID(context.Context, int64) (users.User, error) {
	return r.store.user, nil
}
func (r fakeUsers) GetByID(context.Context, uuid.UUID) (users.User, error) {
	return r.store.user, nil
}
func (r fakeUsers) UpsertTelegramIdentity(
	_ context.Context,
	identity users.TelegramIdentity,
	now time.Time,
) (users.User, error) {
	r.store.user.TelegramUserID = identity.TelegramUserID
	r.store.user.PrimaryChatID = identity.PrivateChatID
	r.store.user.LastSeenAt = now
	return r.store.user, nil
}
func (r fakeUsers) UpdateLastSeen(context.Context, uuid.UUID, time.Time) error { return nil }

type fakeProfiles struct{ store *fakeStore }

func (r fakeProfiles) GetByUserID(context.Context, uuid.UUID) (searchplans.Profile, error) {
	return r.store.profile, nil
}
func (r fakeProfiles) GetCompleted(context.Context, uuid.UUID) (searchplans.Profile, error) {
	if r.store.profile.OnboardingStep != searchplans.StepCompleted {
		return searchplans.Profile{}, searchplans.ErrNotFound
	}
	return r.store.profile, nil
}
func (r fakeProfiles) Create(context.Context, uuid.UUID, time.Time) (searchplans.Profile, error) {
	return r.store.profile, nil
}
func (r fakeProfiles) SaveDesiredRole(
	context.Context, uuid.UUID, string, time.Time,
) (searchplans.Profile, error) {
	return r.store.profile, nil
}
func (r fakeProfiles) SaveTargetMarketAndComplete(
	context.Context, uuid.UUID, string, time.Time,
) (searchplans.Profile, error) {
	return r.store.profile, nil
}
func (r fakeProfiles) ResetOnboarding(
	context.Context, uuid.UUID, time.Time,
) (searchplans.Profile, error) {
	return r.store.profile, nil
}

type fakeUpdates struct{ store *fakeStore }

func (r fakeUpdates) Claim(
	_ context.Context,
	update telegramupdates.Update,
	now time.Time,
	stale time.Duration,
) (telegramupdates.ClaimOutcome, error) {
	existing, ok := r.store.updates[update.ID]
	if ok {
		if existing.Status == telegramupdates.StatusProcessed {
			return telegramupdates.AlreadyProcessed, nil
		}
		if existing.Status == telegramupdates.StatusProcessing &&
			existing.ClaimedAt != nil && now.Sub(*existing.ClaimedAt) < stale {
			return telegramupdates.AlreadyProcessing, nil
		}
	}
	update.Status = telegramupdates.StatusProcessing
	update.ClaimedAt = &now
	update.UpdatedAt = now
	r.store.updates[update.ID] = update
	return telegramupdates.Claimed, nil
}
func (r fakeUpdates) MarkProcessed(_ context.Context, id int64, now time.Time) error {
	update := r.store.updates[id]
	update.Status = telegramupdates.StatusProcessed
	update.ProcessedAt = &now
	r.store.updates[id] = update
	return nil
}
func (r fakeUpdates) MarkFailed(
	_ context.Context,
	update telegramupdates.Update,
	now time.Time,
	category string,
) error {
	existing := r.store.updates[update.ID]
	existing.Status = telegramupdates.StatusFailed
	existing.AttemptCount++
	existing.LastError = &category
	existing.UpdatedAt = now
	r.store.updates[update.ID] = existing
	return nil
}

type fakeResumes struct{ store *fakeStore }

func (r fakeResumes) CreatePending(
	_ context.Context,
	pending resumes.Pending,
	now time.Time,
) (resumes.Resume, error) {
	resume := resumes.Resume{
		ID: pending.ID, UserID: pending.UserID, TelegramFileID: pending.TelegramFileID,
		TelegramFileUniqueID: pending.TelegramFileUniqueID,
		OriginalFilename:     pending.OriginalFilename, MediaType: pending.MediaType,
		FileExtension: pending.FileExtension, FileSizeBytes: pending.FileSizeBytes,
		Status: resumes.StatusPending, CreatedAt: now, UpdatedAt: now,
	}
	r.store.resumes[resume.ID] = resume
	return resume, nil
}
func (r fakeResumes) GetByIDAndUser(
	_ context.Context, id, userID uuid.UUID,
) (resumes.Resume, error) {
	resume, ok := r.store.resumes[id]
	if !ok || resume.UserID != userID {
		return resumes.Resume{}, resumes.ErrNotFound
	}
	return resume, nil
}
func (r fakeResumes) GetActiveByUser(
	_ context.Context, userID uuid.UUID,
) (resumes.Resume, error) {
	for _, resume := range r.store.resumes {
		if resume.UserID == userID && resume.IsActive && resume.Status == resumes.StatusStored {
			return resume, nil
		}
	}
	return resumes.Resume{}, resumes.ErrNotFound
}
func (r fakeResumes) FindStoredByChecksum(
	_ context.Context, userID uuid.UUID, checksum string,
) (resumes.Resume, error) {
	for _, resume := range r.store.resumes {
		if resume.UserID == userID && resume.SHA256Hex != nil &&
			*resume.SHA256Hex == checksum && resume.Status == resumes.StatusStored {
			return resume, nil
		}
	}
	return resumes.Resume{}, resumes.ErrNotFound
}
func (r fakeResumes) FindStoredByTelegramFileUniqueID(
	_ context.Context, userID uuid.UUID, unique string,
) (resumes.Resume, error) {
	for _, resume := range r.store.resumes {
		if resume.UserID == userID && resume.TelegramFileUniqueID != nil &&
			*resume.TelegramFileUniqueID == unique && resume.Status == resumes.StatusStored {
			return resume, nil
		}
	}
	return resumes.Resume{}, resumes.ErrNotFound
}
func (r fakeResumes) MarkDownloading(
	_ context.Context, id, userID uuid.UUID, now time.Time,
) error {
	resume := r.store.resumes[id]
	resume.Status = resumes.StatusDownloading
	resume.UpdatedAt = now
	r.store.resumes[id] = resume
	return nil
}
func (r fakeResumes) MarkStored(
	_ context.Context,
	id, userID uuid.UUID,
	stored resumes.Stored,
	now time.Time,
) (resumes.Resume, error) {
	resume := r.store.resumes[id]
	resume.Status = resumes.StatusStored
	resume.SHA256Hex = &stored.SHA256Hex
	resume.StorageBucket = &stored.StorageBucket
	resume.StorageKey = &stored.StorageKey
	resume.FileSizeBytes = stored.FileSizeBytes
	resume.UploadedAt = &stored.UploadedAt
	resume.UpdatedAt = now
	r.store.resumes[id] = resume
	return resume, nil
}
func (r fakeResumes) MarkFailed(
	_ context.Context, id, userID uuid.UUID, category string, now time.Time,
) error {
	resume, ok := r.store.resumes[id]
	if !ok {
		return resumes.ErrNotFound
	}
	if resume.Status == resumes.StatusStored {
		return resumes.ErrNotFound
	}
	resume.Status = resumes.StatusFailed
	resume.FailureCategory = &category
	resume.IsActive = false
	resume.UpdatedAt = now
	r.store.resumes[id] = resume
	return nil
}
func (r fakeResumes) ActivateStored(
	_ context.Context, userID, resumeID uuid.UUID, now time.Time,
) (resumes.Resume, error) {
	for id, resume := range r.store.resumes {
		if resume.UserID == userID {
			resume.IsActive = id == resumeID
			resume.UpdatedAt = now
			r.store.resumes[id] = resume
		}
	}
	return r.store.resumes[resumeID], nil
}
func (r fakeResumes) ListRecent(
	context.Context, uuid.UUID, int,
) ([]resumes.Resume, error) {
	return nil, nil
}
func (r fakeResumes) MarkDeleted(
	_ context.Context, id, userID uuid.UUID, now time.Time,
) error {
	resume := r.store.resumes[id]
	resume.Status = resumes.StatusDeleted
	resume.IsActive = false
	resume.DeletedAt = &now
	r.store.resumes[id] = resume
	return nil
}

func (s *fakeStore) activeResume(t *testing.T) resumes.Resume {
	t.Helper()
	resume, err := (fakeResumes{s}).GetActiveByUser(context.Background(), s.user.ID)
	if err != nil {
		t.Fatal(err)
	}
	return resume
}

type fakeSource struct {
	content        []byte
	err            error
	calls          int
	waitForContext bool
}

func (s *fakeSource) Download(
	ctx context.Context,
	_ string,
	destination io.Writer,
	_ int64,
) (int64, error) {
	s.calls++
	if s.waitForContext {
		<-ctx.Done()
		return 0, ctx.Err()
	}
	if s.err != nil {
		return 0, s.err
	}
	n, err := destination.Write(s.content)
	return int64(n), err
}

type fakeStorage struct {
	objects    map[string][]byte
	failPut    bool
	cancelPut  bool
	failDelete bool
}

func (s *fakeStorage) Ready(context.Context, string, bool) error { return nil }
func (s *fakeStorage) Put(
	ctx context.Context,
	request objectstorage.PutRequest,
) (objectstorage.PutResult, error) {
	if s.cancelPut {
		canceled, cancel := context.WithCancel(ctx)
		cancel()
		ctx = canceled
	}
	if err := ctx.Err(); err != nil {
		return objectstorage.PutResult{}, err
	}
	if s.failPut {
		return objectstorage.PutResult{}, errors.New("storage unavailable")
	}
	content, err := io.ReadAll(request.Reader)
	if err != nil {
		return objectstorage.PutResult{}, err
	}
	s.objects[request.Bucket+"/"+request.Key] = content
	return objectstorage.PutResult{
		Bucket: request.Bucket, Key: request.Key, Size: int64(len(content)),
	}, nil
}
func (s *fakeStorage) Delete(_ context.Context, bucket, key string) error {
	if s.failDelete {
		return errors.New("storage unavailable")
	}
	delete(s.objects, bucket+"/"+key)
	return nil
}
func (s *fakeStorage) Exists(
	_ context.Context, bucket, key string,
) (bool, error) {
	_, ok := s.objects[bucket+"/"+key]
	return ok, nil
}

var _ filesource.Source = (*fakeSource)(nil)
