// Package connectors defines boundaries for external vacancy sources.
package connectors

import (
	"context"
	"encoding/json"
	"time"
)

// SourceID is a stable identifier for a vacancy source adapter.
type SourceID string

// Credentials references user-owned credentials held outside domain records.
type Credentials struct {
	TokenReference string
	Attributes     map[string]string
}

// Availability reports whether a source can currently serve a user.
type Availability struct {
	Available bool
	Reason    string
	CheckedAt time.Time
}

// SearchRequest contains provider-neutral search inputs.
type SearchRequest struct {
	Query       string
	Location    string
	RemoteOnly  bool
	Cursor      string
	PageSize    int
	Credentials Credentials
}

// VacancyRef identifies a vacancy at a source.
type VacancyRef struct {
	Source     SourceID
	ExternalID string
	URL        string
}

// RawVacancy preserves source data until the vacancies module normalizes it.
type RawVacancy struct {
	Ref     VacancyRef
	Payload json.RawMessage
}

// RateLimit reports source quota information when supplied by the API.
type RateLimit struct {
	Limit     int
	Remaining int
	ResetAt   time.Time
	RetryAt   time.Time
}

// SearchPage is one page of source results.
type SearchPage struct {
	Vacancies  []RawVacancy
	NextCursor string
	RateLimit  RateLimit
}

// Source is implemented by public API or user-token adapters.
// Every operation must honor context cancellation.
type Source interface {
	ID() SourceID
	CheckAvailability(ctx context.Context, credentials Credentials) (Availability, error)
	Search(ctx context.Context, request SearchRequest) (SearchPage, error)
	GetDetails(ctx context.Context, ref VacancyRef, credentials Credentials) (RawVacancy, RateLimit, error)
}
