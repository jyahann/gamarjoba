// Package llm defines provider-independent structured generation contracts.
package llm

import (
	"context"
	"encoding/json"
)

// ResultSpec describes the structured output expected from a model.
// JSONSchema is passed through to adapters that support schema-constrained generation.
type ResultSpec struct {
	Name       string
	JSONSchema json.RawMessage
}

// Request is a provider-neutral structured generation request.
type Request struct {
	SystemPrompt string
	Prompt       string
	Result       ResultSpec
	Metadata     map[string]string
}

// Usage reports model usage when the provider makes it available.
type Usage struct {
	InputTokens  int64
	OutputTokens int64
	TotalTokens  int64
}

// Response contains the structured model output and provider metadata.
type Response struct {
	Result   json.RawMessage
	Usage    Usage
	Provider string
	Model    string
}

// Provider executes structured LLM requests.
// Implementations must honor context cancellation and must not leak provider types.
type Provider interface {
	Name() string
	Model() string
	Generate(ctx context.Context, request Request) (Response, error)
}
