// Package minio implements private S3-compatible object storage.
package minio

import (
	"context"
	"errors"
	"net/url"
	"strings"

	minio "github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"

	"github.com/takshibayev-r/gamarjoba/internal/objectstorage"
)

type Config struct {
	Endpoint  string
	AccessKey string
	SecretKey string
	Region    string
	UseSSL    bool
}

type Storage struct {
	client *minio.Client
	region string
}

func New(config Config) (*Storage, error) {
	endpoint, secure, err := normalizeEndpoint(config.Endpoint, config.UseSSL)
	if err != nil {
		return nil, errors.New("invalid object storage endpoint")
	}
	client, err := minio.New(endpoint, &minio.Options{
		Creds:  credentials.NewStaticV4(config.AccessKey, config.SecretKey, ""),
		Secure: secure,
		Region: config.Region,
	})
	if err != nil {
		return nil, errors.New("initialize object storage")
	}
	return &Storage{client: client, region: config.Region}, nil
}

func (s *Storage) Ready(ctx context.Context, bucket string, autoCreate bool) error {
	exists, err := s.client.BucketExists(ctx, bucket)
	if err != nil {
		return errors.New("object storage is unavailable")
	}
	if exists {
		return nil
	}
	if !autoCreate {
		return errors.New("object storage bucket is unavailable")
	}
	if err := s.client.MakeBucket(ctx, bucket, minio.MakeBucketOptions{Region: s.region}); err != nil {
		exists, checkErr := s.client.BucketExists(ctx, bucket)
		if checkErr != nil || !exists {
			return errors.New("create object storage bucket")
		}
	}
	return nil
}

func (s *Storage) Put(
	ctx context.Context,
	request objectstorage.PutRequest,
) (objectstorage.PutResult, error) {
	info, err := s.client.PutObject(
		ctx,
		request.Bucket,
		request.Key,
		request.Reader,
		request.ContentLength,
		minio.PutObjectOptions{
			ContentType:  request.ContentType,
			UserMetadata: request.Metadata,
		},
	)
	if err != nil {
		return objectstorage.PutResult{}, errors.New("store private object")
	}
	return objectstorage.PutResult{
		Bucket: request.Bucket,
		Key:    request.Key,
		ETag:   info.ETag,
		Size:   info.Size,
	}, nil
}

func (s *Storage) Delete(ctx context.Context, bucket, key string) error {
	if err := s.client.RemoveObject(ctx, bucket, key, minio.RemoveObjectOptions{}); err != nil {
		return errors.New("delete private object")
	}
	return nil
}

func (s *Storage) Exists(ctx context.Context, bucket, key string) (bool, error) {
	_, err := s.client.StatObject(ctx, bucket, key, minio.StatObjectOptions{})
	if err == nil {
		return true, nil
	}
	code := minio.ToErrorResponse(err).Code
	switch code {
	case "NoSuchKey", "NoSuchObject", "NotFound":
		return false, nil
	default:
		return false, errors.New("inspect private object")
	}
}

func normalizeEndpoint(raw string, useSSL bool) (string, bool, error) {
	value := strings.TrimSpace(raw)
	if value == "" {
		return "", false, errors.New("empty endpoint")
	}
	if !strings.Contains(value, "://") {
		return value, useSSL, nil
	}
	parsed, err := url.Parse(value)
	if err != nil || parsed.Host == "" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		return "", false, errors.New("invalid endpoint")
	}
	if parsed.Path != "" && parsed.Path != "/" {
		return "", false, errors.New("endpoint path is not supported")
	}
	switch parsed.Scheme {
	case "http":
		return parsed.Host, false, nil
	case "https":
		return parsed.Host, true, nil
	default:
		return "", false, errors.New("unsupported endpoint scheme")
	}
}
