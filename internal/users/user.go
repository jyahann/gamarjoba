package users

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
)

// ErrNotFound indicates that a user does not exist.
var ErrNotFound = errors.New("user not found")

// Status is the product-level state of a user.
type Status string

const (
	// StatusActive allows the user to interact with the product.
	StatusActive Status = "active"
)

// User is the internal user identity. Telegram usernames are metadata, not keys.
type User struct {
	ID             uuid.UUID
	TelegramUserID int64
	PrimaryChatID  int64
	Username       *string
	FirstName      *string
	LastName       *string
	LanguageCode   *string
	Status         Status
	CreatedAt      time.Time
	UpdatedAt      time.Time
	LastSeenAt     time.Time
}

// TelegramIdentity contains mutable identity metadata received from Telegram.
type TelegramIdentity struct {
	TelegramUserID int64
	PrivateChatID  int64
	Username       *string
	FirstName      *string
	LastName       *string
	LanguageCode   *string
}

// OptionalMetadata converts empty Telegram metadata to nil so an upsert does
// not overwrite an existing value with an empty value.
func OptionalMetadata(value string) *string {
	value = strings.TrimSpace(value)
	if value == "" {
		return nil
	}
	return &value
}

// Repository contains only operations required by current user use cases.
type Repository interface {
	FindByTelegramID(ctx context.Context, telegramUserID int64) (User, error)
	GetByID(ctx context.Context, id uuid.UUID) (User, error)
	UpsertTelegramIdentity(ctx context.Context, identity TelegramIdentity, seenAt time.Time) (User, error)
	UpdateLastSeen(ctx context.Context, id uuid.UUID, seenAt time.Time) error
}
