package postgres

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/takshibayev-r/gamarjoba/internal/onboarding"
	"github.com/takshibayev-r/gamarjoba/internal/resumes"
	"github.com/takshibayev-r/gamarjoba/internal/searchplans"
	"github.com/takshibayev-r/gamarjoba/internal/telegramupdates"
	"github.com/takshibayev-r/gamarjoba/internal/users"
)

// Store is the transaction manager for the onboarding vertical slice.
type Store struct {
	pool *pgxpool.Pool
}

// NewStore creates a Store backed by a connection pool.
func NewStore(pool *pgxpool.Pool) *Store {
	return &Store{pool: pool}
}

// WithinTransaction runs fn in one transaction and rolls back on any error.
func (s *Store) WithinTransaction(
	ctx context.Context,
	fn func(onboarding.Repositories) error,
) error {
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return err
	}
	defer func() {
		_ = tx.Rollback(context.Background())
	}()

	repositories := &transactionRepositories{
		users:    &UsersRepository{queries: tx},
		profiles: &SearchProfilesRepository{queries: tx},
		updates:  &TelegramUpdatesRepository{queries: tx},
		resumes:  &ResumesRepository{queries: tx},
	}
	if err := fn(repositories); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

type transactionRepositories struct {
	users    users.Repository
	profiles searchplans.Repository
	updates  telegramupdates.Repository
	resumes  resumes.Repository
}

func (r *transactionRepositories) Users() users.Repository {
	return r.users
}

func (r *transactionRepositories) SearchProfiles() searchplans.Repository {
	return r.profiles
}

func (r *transactionRepositories) TelegramUpdates() telegramupdates.Repository {
	return r.updates
}

func (r *transactionRepositories) Resumes() resumes.Repository {
	return r.resumes
}
