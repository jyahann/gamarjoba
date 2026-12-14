package onboarding

import (
	"errors"
	"strings"
	"unicode/utf8"
)

const (
	// MinTextLength prevents accidental one-character onboarding values.
	MinTextLength = 2
	// MaxTextLength keeps the current free-text fields bounded without restricting Unicode.
	MaxTextLength = 120
)

var (
	ErrTextEmpty     = errors.New("text is empty")
	ErrTextTooShort  = errors.New("text is too short")
	ErrTextTooLong   = errors.New("text is too long")
	ErrTextMalformed = errors.New("text is malformed")
)

// ValidateText normalizes and validates one onboarding value using Unicode rune counts.
func ValidateText(value string) (string, error) {
	if !utf8.ValidString(value) {
		return "", ErrTextMalformed
	}

	value = strings.TrimSpace(value)
	if value == "" {
		return "", ErrTextEmpty
	}

	length := utf8.RuneCountInString(value)
	if length < MinTextLength {
		return "", ErrTextTooShort
	}
	if length > MaxTextLength {
		return "", ErrTextTooLong
	}
	return value, nil
}
