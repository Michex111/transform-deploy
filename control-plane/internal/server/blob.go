package server

import (
	"context"
	"fmt"
	"time"

	"transform-deploy/control-plane/internal/blob"
	"transform-deploy/control-plane/internal/config"
)

// OpenBlob opens the configured object storage. In development (insecure mode)
// a missing S3 bucket is created; in production it must already exist.
func OpenBlob(ctx context.Context, c config.Blob, dev bool) (blob.Store, error) {
	if c.Dir != "" {
		return blob.NewFS(c.Dir)
	}
	s3, err := blob.NewS3(blob.S3Config{
		Endpoint: c.S3Endpoint, Bucket: c.S3Bucket, AccessKey: c.S3AccessKey, SecretKey: c.S3SecretKey,
		Region: c.S3Region, Secure: c.S3Secure,
	})
	if err != nil {
		return nil, err
	}
	if dev {
		cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		if err := s3.EnsureBucket(cctx); err != nil {
			return nil, fmt.Errorf("s3 bucket %s: %w", c.S3Bucket, err)
		}
	}
	return s3, nil
}
