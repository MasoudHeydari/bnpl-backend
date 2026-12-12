package s3

import (
	"fmt"
	"strings"
)

// DefaultMaxObjectSize bounds one buffered object body (64 MiB).
const DefaultMaxObjectSize int64 = 64 << 20

// Config configures the S3-compatible store.
type Config struct {
	// Endpoint is the service base URL for S3-compatible providers
	// (for example https://minio.internal:9000). Empty selects Amazon S3.
	Endpoint string

	// Region is the signing region (for example us-east-1).
	Region string

	// Bucket is the bucket that holds every object.
	Bucket string

	// AccessKeyID and SecretAccessKey are static credentials.
	AccessKeyID     string
	SecretAccessKey string

	// KeyPrefix is prepended to every object key (without leading slash).
	KeyPrefix string

	// UsePathStyle selects path-style addressing, required by most
	// self-hosted S3-compatible providers.
	UsePathStyle bool

	// MaxObjectSize bounds the buffered body of one PutIfAbsent. Zero means
	// DefaultMaxObjectSize.
	MaxObjectSize int64
}

func (c Config) validate() error {
	const op = "s3.Config.validate"

	if strings.TrimSpace(c.Region) == "" {
		return fmt.Errorf("%s: region is required", op)
	}

	if strings.TrimSpace(c.Bucket) == "" {
		return fmt.Errorf("%s: bucket is required", op)
	}

	if strings.TrimSpace(c.AccessKeyID) == "" || strings.TrimSpace(c.SecretAccessKey) == "" {
		return fmt.Errorf("%s: access key id and secret access key are required", op)
	}

	if c.MaxObjectSize < 0 {
		return fmt.Errorf("%s: max object size must not be negative", op)
	}

	return nil
}
