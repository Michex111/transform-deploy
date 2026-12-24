// Package blob stores build artifacts and archived build logs: a directory on
// disk for development and single-machine installs, S3 for everything else.
package blob

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
)

// Errors.
var (
	// ErrNotFound: no object has that key.
	ErrNotFound = errors.New("blob not found")
	// ErrNoPresign: the store cannot make a download URL (the directory store).
	ErrNoPresign = errors.New("this store cannot presign URLs")
	// ErrTooLarge: the object is larger than the limit given to Put.
	ErrTooLarge = errors.New("blob too large")
)

// Store is the object storage the control plane needs.
type Store interface {
	// Put stores r under key. A max above zero makes Put fail with ErrTooLarge,
	// and store nothing, when r is longer.
	Put(ctx context.Context, key string, r io.Reader, max int64) error
	// Get opens an object. The caller closes it.
	Get(ctx context.Context, key string) (io.ReadCloser, error)
	// PresignGet makes a time-limited download URL.
	PresignGet(ctx context.Context, key string, ttl time.Duration) (string, error)
	// Delete removes an object; a missing one is not an error.
	Delete(ctx context.Context, key string) error
}

// keyPattern is the only shape of key the control plane produces. Checking it
// in every store means a key built from untrusted input cannot escape a directory.
var keyPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*(/[A-Za-z0-9][A-Za-z0-9._-]*)*$`)

func checkKey(key string) error {
	if len(key) > 512 || !keyPattern.MatchString(key) || strings.Contains(key, "..") {
		return fmt.Errorf("invalid blob key %q", key)
	}
	return nil
}

// limitReader fails with ErrTooLarge instead of silently truncating.
type limitReader struct {
	r    io.Reader
	left int64
}

func (l *limitReader) Read(p []byte) (int, error) {
	if l.left < 0 {
		return 0, ErrTooLarge
	}
	if int64(len(p)) > l.left+1 {
		p = p[:l.left+1]
	}
	n, err := l.r.Read(p)
	l.left -= int64(n)
	if l.left < 0 {
		return n, ErrTooLarge
	}
	return n, err
}

func limited(r io.Reader, max int64) io.Reader {
	if max <= 0 {
		return r
	}
	return &limitReader{r: r, left: max}
}

// FS is a Store on a directory.
type FS struct{ Root string }

// NewFS creates the directory if needed.
func NewFS(root string) (*FS, error) {
	if err := os.MkdirAll(root, 0o700); err != nil {
		return nil, err
	}
	return &FS{Root: root}, nil
}

func (f *FS) path(key string) (string, error) {
	if err := checkKey(key); err != nil {
		return "", err
	}
	return filepath.Join(f.Root, filepath.FromSlash(key)), nil
}

// Put implements Store. The object appears all at once or not at all.
func (f *FS) Put(_ context.Context, key string, r io.Reader, max int64) error {
	p, err := f.path(key)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(p), ".put-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	if _, err := io.Copy(tmp, limited(r, max)); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), p)
}

// Get implements Store.
func (f *FS) Get(_ context.Context, key string) (io.ReadCloser, error) {
	p, err := f.path(key)
	if err != nil {
		return nil, err
	}
	file, err := os.Open(p) //nolint:gosec // p is built from a key that checkKey validated
	if errors.Is(err, os.ErrNotExist) {
		return nil, ErrNotFound
	}
	return file, err
}

// PresignGet implements Store.
func (*FS) PresignGet(context.Context, string, time.Duration) (string, error) {
	return "", ErrNoPresign
}

// Delete implements Store.
func (f *FS) Delete(_ context.Context, key string) error {
	p, err := f.path(key)
	if err != nil {
		return err
	}
	if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// S3Config says where the bucket is.
type S3Config struct {
	Endpoint  string // host:port, no scheme
	Bucket    string
	AccessKey string
	SecretKey string
	Region    string
	Secure    bool // https
}

// S3 is a Store on an S3-compatible bucket.
type S3 struct {
	c      *minio.Client
	bucket string
}

// NewS3 connects (lazily: no request is made until first use).
func NewS3(cfg S3Config) (*S3, error) {
	c, err := minio.New(cfg.Endpoint, &minio.Options{
		Creds:        credentials.NewStaticV4(cfg.AccessKey, cfg.SecretKey, ""),
		Secure:       cfg.Secure,
		Region:       cfg.Region,
		BucketLookup: minio.BucketLookupPath,
	})
	if err != nil {
		return nil, fmt.Errorf("s3: %w", err)
	}
	return &S3{c: c, bucket: cfg.Bucket}, nil
}

// Put implements Store. The object is sent in parts, so memory use is bounded.
func (s *S3) Put(ctx context.Context, key string, r io.Reader, max int64) error {
	if err := checkKey(key); err != nil {
		return err
	}
	lr := limited(r, max)
	_, err := s.c.PutObject(ctx, s.bucket, key, lr, -1, minio.PutObjectOptions{PartSize: 16 << 20})
	if err != nil && max > 0 {
		// minio wraps reader errors; report the cause callers test for.
		if _, ok := lr.(*limitReader); ok && lr.(*limitReader).left < 0 {
			return ErrTooLarge
		}
	}
	return err
}

// Get implements Store.
func (s *S3) Get(ctx context.Context, key string) (io.ReadCloser, error) {
	if err := checkKey(key); err != nil {
		return nil, err
	}
	obj, err := s.c.GetObject(ctx, s.bucket, key, minio.GetObjectOptions{})
	if err != nil {
		return nil, err
	}
	// GetObject is lazy: the first read reports a missing key.
	if _, err := obj.Stat(); err != nil {
		_ = obj.Close()
		if minio.ToErrorResponse(err).Code == "NoSuchKey" {
			return nil, ErrNotFound
		}
		return nil, err
	}
	return obj, nil
}

// PresignGet implements Store.
func (s *S3) PresignGet(ctx context.Context, key string, ttl time.Duration) (string, error) {
	if err := checkKey(key); err != nil {
		return "", err
	}
	u, err := s.c.PresignedGetObject(ctx, s.bucket, key, ttl, nil)
	if err != nil {
		return "", err
	}
	return u.String(), nil
}

// Delete implements Store.
func (s *S3) Delete(ctx context.Context, key string) error {
	if err := checkKey(key); err != nil {
		return err
	}
	return s.c.RemoveObject(ctx, s.bucket, key, minio.RemoveObjectOptions{})
}

// EnsureBucket creates the bucket when it does not exist (development and tests).
func (s *S3) EnsureBucket(ctx context.Context) error {
	ok, err := s.c.BucketExists(ctx, s.bucket)
	if err != nil || ok {
		return err
	}
	return s.c.MakeBucket(ctx, s.bucket, minio.MakeBucketOptions{})
}

// PrefixDeleter is a Store that can delete every object under a prefix (what a deleted project or organization left).
type PrefixDeleter interface {
	// DeletePrefix removes every object whose key starts with prefix, which must end with "/". It returns how many.
	DeletePrefix(ctx context.Context, prefix string) (int, error)
}

// ErrNoPrefixDelete is returned by DeletePrefix for a store that cannot list its objects.
var ErrNoPrefixDelete = errors.New("this object storage cannot delete by prefix")

// DeletePrefix removes everything under prefix from s.
func DeletePrefix(ctx context.Context, s Store, prefix string) (int, error) {
	if !strings.HasSuffix(prefix, "/") || checkKey(strings.TrimSuffix(prefix, "/")) != nil {
		return 0, fmt.Errorf("invalid blob prefix %q", prefix)
	}
	d, ok := s.(PrefixDeleter)
	if !ok {
		return 0, ErrNoPrefixDelete
	}
	return d.DeletePrefix(ctx, prefix)
}

// DeletePrefix implements PrefixDeleter: the directory that holds the prefix, and everything in it.
func (f *FS) DeletePrefix(_ context.Context, prefix string) (int, error) {
	p, err := f.path(strings.TrimSuffix(prefix, "/"))
	if err != nil {
		return 0, err
	}
	n := 0
	err = filepath.WalkDir(p, func(_ string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			n++
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	if err := os.RemoveAll(p); err != nil {
		return 0, err
	}
	return n, nil
}

// DeletePrefix implements PrefixDeleter.
func (s *S3) DeletePrefix(ctx context.Context, prefix string) (int, error) {
	objects := s.c.ListObjects(ctx, s.bucket, minio.ListObjectsOptions{Prefix: prefix, Recursive: true})
	keys := make(chan minio.ObjectInfo)
	var listErr error
	go func() {
		defer close(keys)
		for o := range objects {
			if o.Err != nil {
				listErr = o.Err
				return
			}
			keys <- o
		}
	}()
	n := 0
	counted := make(chan minio.ObjectInfo)
	go func() {
		defer close(counted)
		for o := range keys {
			n++
			counted <- o
		}
	}()
	for e := range s.c.RemoveObjects(ctx, s.bucket, counted, minio.RemoveObjectsOptions{}) {
		if e.Err != nil {
			return n, e.Err
		}
	}
	return n, listErr
}
