package telegram

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/takshibayev-r/gamarjoba/internal/notifications"
	"github.com/takshibayev-r/gamarjoba/internal/onboarding"
)

func TestPollerStopsOnContextCancellation(t *testing.T) {
	started := make(chan struct{})
	api := &fakeAPI{
		getUpdates: func(ctx context.Context, _ int64, _ time.Duration) ([]Update, error) {
			close(started)
			<-ctx.Done()
			return nil, ctx.Err()
		},
	}
	poller := testPoller(api, &fakeHandler{})

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- poller.Run(ctx)
	}()

	<-started
	cancel()

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run() error = %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("poller did not stop after cancellation")
	}
}

func TestPollerAdvancesOffsetOnlyAfterDurableHandler(t *testing.T) {
	var (
		mu      sync.Mutex
		offsets []int64
		calls   int
	)
	ctx, cancel := context.WithCancel(context.Background())
	api := &fakeAPI{}
	api.getUpdates = func(_ context.Context, offset int64, _ time.Duration) ([]Update, error) {
		mu.Lock()
		offsets = append(offsets, offset)
		calls++
		call := calls
		mu.Unlock()

		if call == 1 {
			return []Update{telegramTextUpdate(42, "/help")}, nil
		}
		cancel()
		return nil, context.Canceled
	}

	handler := &fakeHandler{
		handle: func(_ context.Context, update notifications.IncomingUpdate) (onboarding.Result, error) {
			return onboarding.Result{
				UpdateID:       update.ID,
				TelegramUserID: update.Actor.TelegramUserID,
				Operation:      "help",
				Outcome:        "processed",
				Actions: []notifications.OutgoingMessage{{
					ChatID: update.Chat.ID,
					Text:   "help",
				}},
			}, nil
		},
	}

	if err := testPoller(api, handler).Run(ctx); err != nil {
		t.Fatalf("Run() error = %v", err)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(offsets) < 2 || offsets[0] != 0 || offsets[1] != 43 {
		t.Fatalf("offsets = %v, want [0 43]", offsets)
	}
	if api.sent != 1 {
		t.Errorf("sent messages = %d, want 1", api.sent)
	}
}

func TestNormalizeUpdate(t *testing.T) {
	normalized, ok := normalizeUpdate(telegramTextUpdate(5, "/start@gamarjoba_bot"))
	if !ok {
		t.Fatal("normalizeUpdate() rejected message")
	}
	if normalized.Actor.TelegramUserID != 1001 ||
		normalized.Chat.Type != notifications.ChatPrivate ||
		normalized.Message.Kind != notifications.MessageText {
		t.Errorf("normalized update = %+v", normalized)
	}

	if _, ok := normalizeUpdate(Update{ID: 6}); ok {
		t.Error("normalizeUpdate() accepted unsupported update")
	}

	documentUpdate := telegramTextUpdate(7, "")
	documentUpdate.Message.Document = &Document{
		FileID: "file", FileUniqueID: "unique", FileName: "cv.pdf",
		MIMEType: "application/pdf", FileSize: 42,
	}
	normalized, ok = normalizeUpdate(documentUpdate)
	if !ok || normalized.Message.Kind != notifications.MessageDocument ||
		normalized.Message.Document == nil ||
		normalized.Message.Document.FileUniqueID != "unique" {
		t.Fatalf("normalized document = %+v", normalized)
	}
}

func TestPollerRetriesHandlerFailureWithoutAdvancingOffset(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	var offsets []int64
	api := &fakeAPI{
		getUpdates: func(_ context.Context, offset int64, _ time.Duration) ([]Update, error) {
			offsets = append(offsets, offset)
			if len(offsets) == 1 {
				return []Update{telegramTextUpdate(9, "/start")}, nil
			}
			cancel()
			return nil, context.Canceled
		},
	}
	handler := &fakeHandler{
		handle: func(context.Context, notifications.IncomingUpdate) (onboarding.Result, error) {
			return onboarding.Result{UpdateID: 9, Outcome: "failed"}, &onboarding.ProcessingError{
				Category: onboarding.CategoryDatabase,
				Cause:    errors.New("database unavailable"),
			}
		},
	}
	poller := NewPoller(
		api,
		handler,
		PollerSettings{
			PollTimeout:     time.Second,
			RetryMinBackoff: time.Millisecond,
			RetryMaxBackoff: 2 * time.Millisecond,
		},
		slog.New(slog.NewJSONHandler(io.Discard, nil)),
	)

	if err := poller.Run(ctx); err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if len(offsets) < 2 || offsets[1] != 0 {
		t.Errorf("offsets = %v, failed update was acknowledged", offsets)
	}
}

func testPoller(api API, handler UpdateHandler) *Poller {
	return NewPoller(
		api,
		handler,
		PollerSettings{
			PollTimeout:     time.Second,
			RetryMinBackoff: time.Millisecond,
			RetryMaxBackoff: 5 * time.Millisecond,
		},
		slog.New(slog.NewJSONHandler(io.Discard, nil)),
	)
}

func telegramTextUpdate(id int64, text string) Update {
	return Update{
		ID: id,
		Message: &Message{
			From: &User{
				ID:           1001,
				Username:     "not_logged",
				FirstName:    "not_logged",
				LanguageCode: "ru",
			},
			Chat: Chat{ID: 1001, Type: "private"},
			Text: text,
		},
	}
}

type fakeAPI struct {
	getUpdates func(context.Context, int64, time.Duration) ([]Update, error)
	sent       int
}

func (f *fakeAPI) Check(context.Context) error {
	return nil
}

func (f *fakeAPI) GetUpdates(
	ctx context.Context,
	offset int64,
	timeout time.Duration,
) ([]Update, error) {
	return f.getUpdates(ctx, offset, timeout)
}

func (f *fakeAPI) SendMessage(context.Context, int64, string) error {
	f.sent++
	return nil
}

type fakeHandler struct {
	handle func(context.Context, notifications.IncomingUpdate) (onboarding.Result, error)
}

func (f *fakeHandler) Handle(
	ctx context.Context,
	update notifications.IncomingUpdate,
) (onboarding.Result, error) {
	if f.handle == nil {
		return onboarding.Result{}, nil
	}
	return f.handle(ctx, update)
}
