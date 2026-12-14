// Package filesource defines a bounded provider-neutral binary download source.
package filesource

import (
	"context"
	"errors"
	"io"
)

var ErrTooLarge = errors.New("download exceeds configured limit")

type Source interface {
	Download(ctx context.Context, fileID string, destination io.Writer, maxBytes int64) (int64, error)
}
