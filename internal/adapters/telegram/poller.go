package telegram

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/google/uuid"

	"github.com/takshibayev-r/gamarjoba/internal/notifications"
	"github.com/takshibayev-r/gamarjoba/internal/onboarding"
)

// UpdateHandler processes one normalized update before any response is sent.
type UpdateHandler interface {
	Handle(ctx context.Context, update notifications.IncomingUpdate) (onboarding.Result, error)
}

// PollerSettings controls long polling and bounded retry behavior.
type PollerSettings struct {
	PollTimeout     time.Duration
	RetryMinBackoff time.Duration
	RetryMaxBackoff time.Duration
}

// Poller receives and processes updates sequentially.
type Poller struct {
	api      API
	handler  UpdateHandler
	settings PollerSettings
	logger   *slog.Logger
}

// NewPoller creates a sequential long poller.
func NewPoller(
	api API,
	handler UpdateHandler,
	settings PollerSettings,
	logger *slog.Logger,
) *Poller {
	return &Poller{
		api:      api,
		handler:  handler,
		settings: settings,
		logger:   logger,
	}
}

// Run polls until ctx is canceled.
//
// Telegram confirms update N only when a later getUpdates call uses offset > N.
// Offset advances in memory only after the durable handler returns. On restart,
// offset starts at zero and Telegram redelivers still-unconfirmed updates; the
// PostgreSQL ledger suppresses repeated state mutation.
func (p *Poller) Run(ctx context.Context) error {
	var offset int64
	backoff := p.settings.RetryMinBackoff

	for {
		updates, err := p.api.GetUpdates(ctx, offset, p.settings.PollTimeout)
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			p.logger.Warn(
				"telegram polling failed",
				slog.String("operation", "get_updates"),
				slog.String("processing_result", "retrying"),
				slog.String("error_category", string(onboarding.CategoryTelegram)),
				slog.Duration("retry_after", backoff),
			)
			if !waitForRetry(ctx, backoff) {
				return nil
			}
			backoff = nextBackoff(backoff, p.settings.RetryMaxBackoff)
			continue
		}
		backoff = p.settings.RetryMinBackoff

		retryBatch := false
		for _, update := range updates {
			normalized, supported := normalizeUpdate(update)
			if !supported {
				offset = update.ID + 1
				continue
			}

			started := time.Now()
			result, handleErr := p.handler.Handle(ctx, normalized)
			if handleErr != nil {
				if ctx.Err() != nil {
					return nil
				}
				p.logResult(result, started, errorCategory(handleErr))
				if !waitForRetry(ctx, backoff) {
					return nil
				}
				backoff = nextBackoff(backoff, p.settings.RetryMaxBackoff)
				retryBatch = true
				break
			}

			p.logResult(result, started, "")
			backoff = p.settings.RetryMinBackoff

			for _, action := range result.Actions {
				if err := p.api.SendMessage(ctx, action.ChatID, action.Text); err != nil {
					if ctx.Err() != nil {
						return nil
					}
					p.logger.Warn(
						"telegram response failed",
						slog.Int64("update_id", result.UpdateID),
						slog.Int64("telegram_user_id", result.TelegramUserID),
						slog.String("operation", result.Operation),
						slog.String("processing_result", "response_not_sent"),
						slog.String("error_category", string(onboarding.CategoryTelegram)),
					)
				}
			}

			offset = update.ID + 1
		}
		if retryBatch {
			continue
		}
	}
}

func (p *Poller) logResult(result onboarding.Result, started time.Time, category string) {
	attributes := []any{
		slog.Int64("update_id", result.UpdateID),
		slog.Int64("telegram_user_id", result.TelegramUserID),
		slog.String("operation", result.Operation),
		slog.String("processing_result", result.Outcome),
		slog.Duration("duration", time.Since(started)),
	}
	if result.UserID != uuid.Nil {
		attributes = append(attributes, slog.String("user_id", result.UserID.String()))
	}
	if result.ResumeID != uuid.Nil {
		attributes = append(attributes, slog.String("resume_id", result.ResumeID.String()))
	}
	if result.MediaType != "" {
		attributes = append(attributes, slog.String("media_type", result.MediaType))
	}
	if result.FileSizeClass != "" {
		attributes = append(attributes, slog.String("file_size_class", result.FileSizeClass))
	}
	if category != "" {
		attributes = append(attributes, slog.String("error_category", category))
		p.logger.Error("telegram update failed", attributes...)
		return
	}
	p.logger.Info("telegram update handled", attributes...)
}

func normalizeUpdate(update Update) (notifications.IncomingUpdate, bool) {
	if update.ID <= 0 || update.Message == nil || update.Message.From == nil {
		return notifications.IncomingUpdate{}, false
	}

	kind := notifications.MessageUnsupported
	if update.Message.Text != "" {
		kind = notifications.MessageText
	} else if update.Message.Document != nil {
		kind = notifications.MessageDocument
	}

	return notifications.IncomingUpdate{
		ID:   update.ID,
		Kind: "message",
		Actor: notifications.Actor{
			TelegramUserID: update.Message.From.ID,
			Username:       update.Message.From.Username,
			FirstName:      update.Message.From.FirstName,
			LastName:       update.Message.From.LastName,
			LanguageCode:   update.Message.From.LanguageCode,
		},
		Chat: notifications.Chat{
			ID:   update.Message.Chat.ID,
			Type: normalizeChatType(update.Message.Chat.Type),
		},
		Message: notifications.Message{
			Kind:     kind,
			Text:     update.Message.Text,
			Document: normalizeDocument(update.Message.Document),
		},
	}, true
}

func normalizeDocument(document *Document) *notifications.Document {
	if document == nil {
		return nil
	}
	return &notifications.Document{
		FileID:       document.FileID,
		FileUniqueID: document.FileUniqueID,
		OriginalName: document.FileName,
		DeclaredMIME: document.MIMEType,
		DeclaredSize: document.FileSize,
	}
}

func normalizeChatType(value string) notifications.ChatType {
	switch value {
	case "private":
		return notifications.ChatPrivate
	case "group":
		return notifications.ChatGroup
	case "supergroup":
		return notifications.ChatSupergroup
	case "channel":
		return notifications.ChatChannel
	default:
		return notifications.ChatUnknown
	}
}

func errorCategory(err error) string {
	var processingError *onboarding.ProcessingError
	if errors.As(err, &processingError) {
		return string(processingError.Category)
	}
	return string(onboarding.CategoryInternal)
}

func waitForRetry(ctx context.Context, duration time.Duration) bool {
	timer := time.NewTimer(duration)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

func nextBackoff(current, maximum time.Duration) time.Duration {
	if current >= maximum/2 {
		return maximum
	}
	return current * 2
}
