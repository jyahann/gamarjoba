//go:build integration

package minio

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	miniogo "github.com/minio/minio-go/v7"

	"github.com/takshibayev-r/gamarjoba/internal/objectstorage"
)

func TestMinIOStorageIntegration(t *testing.T) {
	endpoint := os.Getenv("S3_ENDPOINT")
	accessKey := os.Getenv("S3_ACCESS_KEY")
	secretKey := os.Getenv("S3_SECRET_KEY")
	if endpoint == "" || accessKey == "" || secretKey == "" {
		t.Skip("S3 integration environment is not configured")
	}

	storage, err := New(Config{
		Endpoint: endpoint, AccessKey: accessKey, SecretKey: secretKey,
		Region: os.Getenv("S3_REGION"), UseSSL: false,
	})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	ctx := context.Background()
	bucket := "gamarjoba-test-" + strings.ToLower(uuid.NewString())
	if err := storage.Ready(ctx, bucket, true); err != nil {
		t.Fatalf("Ready() error = %v", err)
	}
	t.Cleanup(func() {
		_ = storage.client.RemoveBucket(context.Background(), bucket)
	})

	prefix := "integration/" + uuid.NewString()
	key := prefix + "/original.pdf"
	content := []byte("%PDF-1.7\nintegration")
	put, err := storage.Put(ctx, objectstorage.PutRequest{
		Bucket: bucket, Key: key, Reader: bytes.NewReader(content),
		ContentLength: int64(len(content)), ContentType: "application/pdf",
	})
	if err != nil || put.Size != int64(len(content)) {
		t.Fatalf("Put() = %+v, %v", put, err)
	}
	t.Cleanup(func() { _ = storage.Delete(context.Background(), bucket, key) })

	exists, err := storage.Exists(ctx, bucket, key)
	if err != nil || !exists {
		t.Fatalf("Exists() = %v, %v", exists, err)
	}
	stat, err := storage.client.StatObject(ctx, bucket, key, miniogo.StatObjectOptions{})
	if err != nil || stat.Size != int64(len(content)) {
		t.Fatalf("StatObject() size=%d err=%v", stat.Size, err)
	}

	publicURL := fmt.Sprintf("%s/%s/%s", strings.TrimRight(endpoint, "/"), bucket, key)
	response, err := (&http.Client{Timeout: 3 * time.Second}).Get(publicURL)
	if err != nil {
		t.Fatalf("private access probe: %v", err)
	}
	_ = response.Body.Close()
	if response.StatusCode >= http.StatusOK && response.StatusCode < http.StatusMultipleChoices {
		t.Fatalf("private object was publicly readable: HTTP %d", response.StatusCode)
	}

	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := storage.Put(canceled, objectstorage.PutRequest{
		Bucket: bucket, Key: prefix + "/canceled.pdf", Reader: bytes.NewReader(content),
		ContentLength: int64(len(content)), ContentType: "application/pdf",
	}); err == nil {
		t.Fatal("canceled Put() succeeded")
	}

	if err := storage.Delete(ctx, bucket, key); err != nil {
		t.Fatalf("Delete() error = %v", err)
	}
	if err := storage.Delete(ctx, bucket, key); err != nil {
		t.Fatalf("repeated Delete() error = %v", err)
	}
	exists, err = storage.Exists(ctx, bucket, key)
	if err != nil || exists {
		t.Fatalf("deleted Exists() = %v, %v", exists, err)
	}
}
