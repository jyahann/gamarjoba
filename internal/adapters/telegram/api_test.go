package telegram

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/takshibayev-r/gamarjoba/internal/filesource"
)

func TestClientGetUpdatesUsesControlledOffsetAndMessageFilter(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		if request.URL.Path != "/bottest-token/getUpdates" {
			t.Errorf("path = %q", request.URL.Path)
		}
		var body getUpdatesRequest
		if err := json.NewDecoder(request.Body).Decode(&body); err != nil {
			t.Fatalf("decode request: %v", err)
		}
		if body.Offset != 41 || body.Timeout != 3 {
			t.Errorf("request = %+v", body)
		}
		if len(body.AllowedUpdates) != 1 || body.AllowedUpdates[0] != "message" {
			t.Errorf("allowed updates = %v", body.AllowedUpdates)
		}
		_, _ = w.Write([]byte(`{"ok":true,"result":[{"update_id":41}]}`))
	}))
	defer server.Close()

	client := NewClient("test-token", time.Second)
	client.baseURL = server.URL
	updates, err := client.GetUpdates(context.Background(), 41, 3*time.Second)
	if err != nil {
		t.Fatalf("GetUpdates() error = %v", err)
	}
	if len(updates) != 1 || updates[0].ID != 41 {
		t.Errorf("updates = %+v", updates)
	}
}

func TestClientDownloadsFileWithBoundedStreaming(t *testing.T) {
	content := []byte("%PDF-1.7\nresume")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		switch request.URL.Path {
		case "/bottest-token/getFile":
			_, _ = w.Write([]byte(`{"ok":true,"result":{"file_path":"documents/cv.pdf"}}`))
		case "/file/bottest-token/documents/cv.pdf":
			_, _ = w.Write(content)
		default:
			t.Errorf("unexpected path = %q", request.URL.Path)
		}
	}))
	defer server.Close()

	client := NewClient("test-token", time.Second)
	client.baseURL = server.URL
	var destination bytes.Buffer
	size, err := client.Download(context.Background(), "file-id", &destination, int64(len(content)))
	if err != nil || size != int64(len(content)) || !bytes.Equal(destination.Bytes(), content) {
		t.Fatalf("Download() size=%d err=%v content=%q", size, err, destination.Bytes())
	}

	destination.Reset()
	_, err = client.Download(context.Background(), "file-id", &destination, 4)
	if !errors.Is(err, filesource.ErrTooLarge) {
		t.Fatalf("bounded Download() error = %v", err)
	}
}

func TestClientErrorDoesNotExposeTokenOrResponseBody(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"ok":false,"error_code":401,"description":"sensitive response"}`))
	}))
	defer server.Close()

	client := NewClient("secret-token", time.Second)
	client.baseURL = server.URL
	err := client.Check(context.Background())
	if err == nil {
		t.Fatal("Check() error = nil")
	}
	for _, secret := range []string{"secret-token", "sensitive response", server.URL} {
		if strings.Contains(err.Error(), secret) {
			t.Errorf("error %q exposes %q", err, secret)
		}
	}
}

func TestClientRefusesCrossOriginRedirect(t *testing.T) {
	redirectFollowed := false
	target := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		redirectFollowed = true
	}))
	defer target.Close()
	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		http.Redirect(w, request, target.URL, http.StatusFound)
	}))
	defer source.Close()

	client := NewClient("secret-token", time.Second)
	client.baseURL = source.URL
	if err := client.Check(context.Background()); err == nil {
		t.Fatal("Check() followed a cross-origin redirect")
	}
	if redirectFollowed {
		t.Fatal("cross-origin redirect target received a request")
	}
}
