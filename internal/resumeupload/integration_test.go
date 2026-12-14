//go:build integration

package resumeupload

import (
	"bytes"
	"context"
	"io"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"

	minioadapter "github.com/takshibayev-r/gamarjoba/internal/adapters/minio"
	"github.com/takshibayev-r/gamarjoba/internal/adapters/postgres"
	"github.com/takshibayev-r/gamarjoba/internal/notifications"
	"github.com/takshibayev-r/gamarjoba/internal/onboarding"
	"github.com/takshibayev-r/gamarjoba/internal/users"
)

func TestControlledResumeFlowWithPostgresAndMinIO(t *testing.T) {
	databaseURL := os.Getenv("DATABASE_URL")
	endpoint := os.Getenv("S3_ENDPOINT")
	accessKey := os.Getenv("S3_ACCESS_KEY")
	secretKey := os.Getenv("S3_SECRET_KEY")
	if databaseURL == "" || endpoint == "" || accessKey == "" || secretKey == "" {
		t.Skip("integration environment is not configured")
	}
	ctx := context.Background()
	pool, err := postgres.Open(ctx, databaseURL)
	if err != nil {
		t.Fatalf("postgres.Open() error = %v", err)
	}
	defer pool.Close()
	store := postgres.NewStore(pool)

	storage, err := minioadapter.New(minioadapter.Config{
		Endpoint: endpoint, AccessKey: accessKey, SecretKey: secretKey,
		Region: os.Getenv("S3_REGION"),
	})
	if err != nil {
		t.Fatalf("minio.New() error = %v", err)
	}
	bucket := "gamarjoba-controlled-resume-test"
	if err := storage.Ready(ctx, bucket, true); err != nil {
		t.Fatalf("storage.Ready() error = %v", err)
	}

	telegramID := time.Now().UnixNano()
	updateID := telegramID
	now := time.Now().UTC()
	var userID uuid.UUID
	if err := store.WithinTransaction(ctx, func(repositories onboarding.Repositories) error {
		user, err := repositories.Users().UpsertTelegramIdentity(
			ctx,
			users.TelegramIdentity{
				TelegramUserID: telegramID,
				PrivateChatID:  telegramID,
			},
			now,
		)
		if err != nil {
			return err
		}
		userID = user.ID
		if _, err := repositories.SearchProfiles().Create(ctx, user.ID, now); err != nil {
			return err
		}
		if _, err := repositories.SearchProfiles().SaveDesiredRole(
			ctx, user.ID, "Backend Developer", now,
		); err != nil {
			return err
		}
		_, err = repositories.SearchProfiles().SaveTargetMarketAndComplete(
			ctx, user.ID, "Remote", now,
		)
		return err
	}); err != nil {
		t.Fatalf("seed profile: %v", err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM users WHERE id = $1`, userID)
	})

	source := integrationSource{content: []byte("%PDF-1.7\ncontrolled integration")}
	service := NewService(store, source, storage, Settings{
		Bucket: bucket, MaxFileBytes: 10 << 20, StaleAfter: time.Minute,
	})
	upload := integrationUpdate(telegramID, updateID, notifications.MessageDocument)
	upload.Message.Document = &notifications.Document{
		FileID: "controlled-file", FileUniqueID: uuid.NewString(),
		OriginalName: "controlled.pdf", DeclaredMIME: "application/pdf",
		DeclaredSize: int64(len(source.content)),
	}
	result, err := service.Handle(ctx, upload)
	if err != nil || result.Outcome != "resume_stored" {
		t.Fatalf("upload result=%+v err=%v", result, err)
	}

	var bucketName, key string
	if err := store.WithinTransaction(ctx, func(repositories onboarding.Repositories) error {
		active, err := repositories.Resumes().GetActiveByUser(ctx, userID)
		if err != nil {
			return err
		}
		bucketName, key = *active.StorageBucket, *active.StorageKey
		return nil
	}); err != nil {
		t.Fatalf("load active: %v", err)
	}
	exists, err := storage.Exists(ctx, bucketName, key)
	if err != nil || !exists {
		t.Fatalf("stored object exists=%v err=%v", exists, err)
	}

	deleteUpdate := integrationUpdate(telegramID, updateID+1, notifications.MessageText)
	deleteUpdate.Message.Text = "/delete_resume"
	result, err = service.Handle(ctx, deleteUpdate)
	if err != nil || result.Outcome != "resume_deleted" {
		t.Fatalf("delete result=%+v err=%v", result, err)
	}
	exists, err = storage.Exists(ctx, bucketName, key)
	if err != nil || exists {
		t.Fatalf("deleted object exists=%v err=%v", exists, err)
	}
}

type integrationSource struct{ content []byte }

func (s integrationSource) Download(
	ctx context.Context,
	_ string,
	destination io.Writer,
	_ int64,
) (int64, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	n, err := io.Copy(destination, bytes.NewReader(s.content))
	return n, err
}

func integrationUpdate(
	telegramID, updateID int64,
	kind notifications.MessageKind,
) notifications.IncomingUpdate {
	return notifications.IncomingUpdate{
		ID: updateID, Kind: "message",
		Actor:   notifications.Actor{TelegramUserID: telegramID},
		Chat:    notifications.Chat{ID: telegramID, Type: notifications.ChatPrivate},
		Message: notifications.Message{Kind: kind},
	}
}
