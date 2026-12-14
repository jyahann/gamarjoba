package postgres

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/takshibayev-r/gamarjoba/internal/users"
)

// UsersRepository persists user identities in PostgreSQL.
type UsersRepository struct {
	queries querier
}

func (r *UsersRepository) FindByTelegramID(
	ctx context.Context,
	telegramUserID int64,
) (users.User, error) {
	return scanUser(r.queries.QueryRow(ctx, `
		SELECT id, telegram_user_id, primary_chat_id, username, first_name,
		       last_name, language_code, status, created_at, updated_at, last_seen_at
		FROM users
		WHERE telegram_user_id = $1
	`, telegramUserID))
}

func (r *UsersRepository) GetByID(ctx context.Context, id uuid.UUID) (users.User, error) {
	return scanUser(r.queries.QueryRow(ctx, `
		SELECT id, telegram_user_id, primary_chat_id, username, first_name,
		       last_name, language_code, status, created_at, updated_at, last_seen_at
		FROM users
		WHERE id = $1
	`, id))
}

func (r *UsersRepository) UpsertTelegramIdentity(
	ctx context.Context,
	identity users.TelegramIdentity,
	seenAt time.Time,
) (users.User, error) {
	return scanUser(r.queries.QueryRow(ctx, `
		INSERT INTO users (
		    id, telegram_user_id, primary_chat_id, username, first_name,
		    last_name, language_code, status, created_at, updated_at, last_seen_at
		)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $9, $9)
		ON CONFLICT (telegram_user_id) DO UPDATE SET
		    primary_chat_id = EXCLUDED.primary_chat_id,
		    username = COALESCE(EXCLUDED.username, users.username),
		    first_name = COALESCE(EXCLUDED.first_name, users.first_name),
		    last_name = COALESCE(EXCLUDED.last_name, users.last_name),
		    language_code = COALESCE(EXCLUDED.language_code, users.language_code),
		    updated_at = EXCLUDED.updated_at,
		    last_seen_at = EXCLUDED.last_seen_at
		RETURNING id, telegram_user_id, primary_chat_id, username, first_name,
		          last_name, language_code, status, created_at, updated_at, last_seen_at
	`,
		uuid.New(),
		identity.TelegramUserID,
		identity.PrivateChatID,
		identity.Username,
		identity.FirstName,
		identity.LastName,
		identity.LanguageCode,
		users.StatusActive,
		seenAt,
	))
}

func (r *UsersRepository) UpdateLastSeen(
	ctx context.Context,
	id uuid.UUID,
	seenAt time.Time,
) error {
	tag, err := r.queries.Exec(ctx, `
		UPDATE users
		SET last_seen_at = $2, updated_at = $2
		WHERE id = $1
	`, id, seenAt)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return users.ErrNotFound
	}
	return nil
}

func scanUser(row pgx.Row) (users.User, error) {
	var (
		user                          users.User
		username, firstName, lastName pgtype.Text
		languageCode                  pgtype.Text
	)
	err := row.Scan(
		&user.ID,
		&user.TelegramUserID,
		&user.PrimaryChatID,
		&username,
		&firstName,
		&lastName,
		&languageCode,
		&user.Status,
		&user.CreatedAt,
		&user.UpdatedAt,
		&user.LastSeenAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return users.User{}, users.ErrNotFound
	}
	if err != nil {
		return users.User{}, err
	}
	user.Username = textPointer(username)
	user.FirstName = textPointer(firstName)
	user.LastName = textPointer(lastName)
	user.LanguageCode = textPointer(languageCode)
	return user, nil
}

func textPointer(value pgtype.Text) *string {
	if !value.Valid {
		return nil
	}
	return &value.String
}
