package edge

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
)

// S3Sites reads static sites from an S3 bucket.
type S3Sites struct {
	client *minio.Client
	bucket string
}

// S3Config says where the sites are.
type S3Config struct {
	Endpoint, Bucket, AccessKey, SecretKey, Region string
	Secure                                         bool
}

// NewS3Sites connects to the bucket (it does not call it).
func NewS3Sites(c S3Config) (*S3Sites, error) {
	cl, err := minio.New(c.Endpoint, &minio.Options{
		Creds: credentials.NewStaticV4(c.AccessKey, c.SecretKey, ""), Secure: c.Secure, Region: c.Region,
	})
	if err != nil {
		return nil, fmt.Errorf("s3: %w", err)
	}
	return &S3Sites{client: cl, bucket: c.Bucket}, nil
}

type s3Object struct {
	*minio.Object
	info SiteInfo
}

func (o *s3Object) Info() SiteInfo { return o.info }

// Open implements SiteStore. It asks for the object's metadata first, so a missing file is known
// before any byte is sent.
func (s *S3Sites) Open(ctx context.Context, key string) (SiteObject, error) {
	obj, err := s.client.GetObject(ctx, s.bucket, key, minio.GetObjectOptions{})
	if err != nil {
		return nil, mapS3(err)
	}
	st, err := obj.Stat()
	if err != nil {
		_ = obj.Close()
		return nil, mapS3(err)
	}
	return &s3Object{Object: obj, info: SiteInfo{
		ContentType: st.ContentType, CacheControl: st.Metadata.Get("Cache-Control"), ETag: st.ETag, ModTime: st.LastModified, Size: st.Size,
	}}, nil
}

func mapS3(err error) error {
	var er minio.ErrorResponse
	if errors.As(err, &er) && (er.StatusCode == http.StatusNotFound || er.Code == "NoSuchKey") {
		return ErrNoObject
	}
	return err
}
