package s3

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	awshttp "github.com/aws/aws-sdk-go-v2/aws/transport/http"
	"github.com/aws/aws-sdk-go-v2/credentials"
	awss3 "github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"

	coreobjectstorage "github.com/parstis/bnpl-backend/pkg/core/objectstorage"
)

var _ coreobjectstorage.Store = (*Store)(nil)

// Store persists immutable objects in one S3 bucket.
type Store struct {
	client        *awss3.Client
	bucket        string
	prefix        string
	maxObjectSize int64
}

// New validates cfg and creates the S3 client. It performs no network call.
func New(cfg Config) (*Store, error) {
	const op = "s3.New"

	err := cfg.validate()
	if err != nil {
		return nil, fmt.Errorf("%s: %w", op, err)
	}

	options := awss3.Options{
		Region:       cfg.Region,
		Credentials:  credentials.NewStaticCredentialsProvider(cfg.AccessKeyID, cfg.SecretAccessKey, ""),
		UsePathStyle: cfg.UsePathStyle,
		// S3-compatible providers do not all accept the default CRC trailers.
		RequestChecksumCalculation: aws.RequestChecksumCalculationWhenRequired,
		ResponseChecksumValidation: aws.ResponseChecksumValidationWhenRequired,
	}

	if endpoint := strings.TrimSpace(cfg.Endpoint); endpoint != "" {
		options.BaseEndpoint = aws.String(endpoint)
	}

	maxObjectSize := cfg.MaxObjectSize
	if maxObjectSize == 0 {
		maxObjectSize = DefaultMaxObjectSize
	}

	return &Store{
		client:        awss3.New(options),
		bucket:        cfg.Bucket,
		prefix:        strings.Trim(cfg.KeyPrefix, "/"),
		maxObjectSize: maxObjectSize,
	}, nil
}

// PutIfAbsent creates an object without overwriting an existing key. It
// returns ErrExists when the key already exists.
func (s *Store) PutIfAbsent(
	ctx context.Context,
	key string,
	body io.Reader,
	size int64,
	opts coreobjectstorage.PutOptions,
) (coreobjectstorage.ObjectInfo, error) {
	const op = "s3.Store.PutIfAbsent"

	objectKey, err := s.objectKey(key)
	if err != nil {
		return coreobjectstorage.ObjectInfo{}, fmt.Errorf("%s: %w", op, err)
	}

	data, err := io.ReadAll(io.LimitReader(body, s.maxObjectSize+1))
	if err != nil {
		return coreobjectstorage.ObjectInfo{}, fmt.Errorf("%s: read body: %w", op, err)
	}

	if int64(len(data)) > s.maxObjectSize {
		return coreobjectstorage.ObjectInfo{}, fmt.Errorf("%s: object exceeds %d bytes", op, s.maxObjectSize)
	}

	if size >= 0 && int64(len(data)) != size {
		return coreobjectstorage.ObjectInfo{}, fmt.Errorf(
			"%s: object size mismatch: expected=%d read=%d",
			op,
			size,
			len(data),
		)
	}

	input := &awss3.PutObjectInput{
		Bucket:        aws.String(s.bucket),
		Key:           aws.String(objectKey),
		Body:          bytes.NewReader(data),
		ContentLength: aws.Int64(int64(len(data))),
		IfNoneMatch:   aws.String("*"),
		Metadata:      cloneMetadata(opts.Metadata),
	}

	if opts.ContentType != "" {
		input.ContentType = aws.String(opts.ContentType)
	}

	out, err := s.client.PutObject(ctx, input)
	if err != nil {
		if isPreconditionFailed(err) {
			return coreobjectstorage.ObjectInfo{}, coreobjectstorage.ErrExists
		}

		return coreobjectstorage.ObjectInfo{}, fmt.Errorf("%s: put object: %w", op, err)
	}

	return coreobjectstorage.ObjectInfo{
		Key:          key,
		Size:         int64(len(data)),
		ContentType:  opts.ContentType,
		ETag:         aws.ToString(out.ETag),
		LastModified: time.Now().UTC(),
		Metadata:     cloneMetadata(opts.Metadata),
	}, nil
}

// Get opens an object for reading.
func (s *Store) Get(
	ctx context.Context,
	key string,
) (io.ReadCloser, coreobjectstorage.ObjectInfo, error) {
	const op = "s3.Store.Get"

	objectKey, err := s.objectKey(key)
	if err != nil {
		return nil, coreobjectstorage.ObjectInfo{}, fmt.Errorf("%s: %w", op, err)
	}

	out, err := s.client.GetObject(ctx, &awss3.GetObjectInput{
		Bucket: aws.String(s.bucket),
		Key:    aws.String(objectKey),
	})
	if err != nil {
		if isNotFound(err) {
			return nil, coreobjectstorage.ObjectInfo{}, coreobjectstorage.ErrNotFound
		}

		return nil, coreobjectstorage.ObjectInfo{}, fmt.Errorf("%s: get object: %w", op, err)
	}

	info := coreobjectstorage.ObjectInfo{
		Key:          key,
		Size:         aws.ToInt64(out.ContentLength),
		ContentType:  aws.ToString(out.ContentType),
		ETag:         aws.ToString(out.ETag),
		LastModified: aws.ToTime(out.LastModified),
		Metadata:     cloneMetadata(out.Metadata),
	}

	return out.Body, info, nil
}

// Head returns object metadata without reading the body.
func (s *Store) Head(ctx context.Context, key string) (coreobjectstorage.ObjectInfo, error) {
	const op = "s3.Store.Head"

	objectKey, err := s.objectKey(key)
	if err != nil {
		return coreobjectstorage.ObjectInfo{}, fmt.Errorf("%s: %w", op, err)
	}

	out, err := s.client.HeadObject(ctx, &awss3.HeadObjectInput{
		Bucket: aws.String(s.bucket),
		Key:    aws.String(objectKey),
	})
	if err != nil {
		if isNotFound(err) {
			return coreobjectstorage.ObjectInfo{}, coreobjectstorage.ErrNotFound
		}

		return coreobjectstorage.ObjectInfo{}, fmt.Errorf("%s: head object: %w", op, err)
	}

	return coreobjectstorage.ObjectInfo{
		Key:          key,
		Size:         aws.ToInt64(out.ContentLength),
		ContentType:  aws.ToString(out.ContentType),
		ETag:         aws.ToString(out.ETag),
		LastModified: aws.ToTime(out.LastModified),
		Metadata:     cloneMetadata(out.Metadata),
	}, nil
}

// Close releases no long-lived resources; the HTTP client is shared.
func (s *Store) Close() error {
	return nil
}

// Disabled reports that this store durably persists objects.
func (s *Store) Disabled() bool { return false }

// objectKey validates a logical key and applies the configured prefix.
func (s *Store) objectKey(key string) (string, error) {
	if key == "" || strings.HasPrefix(key, "/") || strings.Contains(key, "\\") {
		return "", fmt.Errorf("invalid object key %q", key)
	}

	for _, segment := range strings.Split(key, "/") {
		if segment == "" || segment == "." || segment == ".." {
			return "", fmt.Errorf("invalid object key %q", key)
		}
	}

	if s.prefix == "" {
		return key, nil
	}

	return path.Join(s.prefix, key), nil
}

func isPreconditionFailed(err error) bool {
	if responseStatus(err) == http.StatusPreconditionFailed {
		return true
	}

	// 409 ConditionalRequestConflict signals a concurrent writer for the key.
	return responseStatus(err) == http.StatusConflict
}

func isNotFound(err error) bool {
	if _, ok := errors.AsType[*types.NoSuchKey](err); ok {
		return true
	}

	if _, ok := errors.AsType[*types.NotFound](err); ok {
		return true
	}

	return responseStatus(err) == http.StatusNotFound
}

func responseStatus(err error) int {
	if responseErr, ok := errors.AsType[*awshttp.ResponseError](err); ok {
		return responseErr.HTTPStatusCode()
	}

	return 0
}

func cloneMetadata(in map[string]string) map[string]string {
	if len(in) == 0 {
		return nil
	}

	out := make(map[string]string, len(in))
	for k, v := range in {
		out[k] = v
	}

	return out
}
