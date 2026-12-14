// Package objectstorage defines provider-neutral private object storage.
package objectstorage

import (
	"context"
	"io"
)

type PutRequest struct {
	Bucket        string
	Key           string
	Reader        io.Reader
	ContentLength int64
	ContentType   string
	Metadata      map[string]string
}

type PutResult struct {
	Bucket string
	Key    string
	ETag   string
	Size   int64
}

type Storage interface {
	Ready(ctx context.Context, bucket string, autoCreate bool) error
	Put(ctx context.Context, request PutRequest) (PutResult, error)
	Delete(ctx context.Context, bucket, key string) error
	Exists(ctx context.Context, bucket, key string) (bool, error)
}
