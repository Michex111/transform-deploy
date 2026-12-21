package config

import (
	"errors"
	"strings"
	"time"
)

// BlobRegion is a region blob stores can be made in.
type BlobRegion struct{ ID, Label string }

// BlobStores is how organizations' blob stores are offered.
type BlobStores struct {
	// Regions offered (CP_BLOB_REGIONS: "id=Label;id=Label"). Every store's bytes are in the platform's object storage
	// (CP_BLOB_*); a region is where that storage is, as the operator describes it.
	Regions []BlobRegion
	// PublicURL is the base of blob addresses (CP_BLOB_PUBLIC_URL); empty is this server's /blob/v1.
	PublicURL string
	// S3Host is a hostname whose requests are the S3-compatible API at the root (CP_BLOB_S3_HOST); without it the S3 API
	// is at /s3 on this server (path style).
	S3Host string
	// UploadTimeout is how long one request may take to send a blob (CP_BLOB_UPLOAD_TIMEOUT); the server's read
	// timeout for every other request is much shorter.
	UploadTimeout time.Duration
}

func (r *reader) loadBlobStores() BlobStores {
	b := BlobStores{
		PublicURL:     strings.TrimRight(r.str("CP_BLOB_PUBLIC_URL", ""), "/"),
		S3Host:        strings.ToLower(r.str("CP_BLOB_S3_HOST", "")),
		UploadTimeout: r.dur("CP_BLOB_UPLOAD_TIMEOUT", time.Hour),
	}
	for _, part := range strings.Split(r.str("CP_BLOB_REGIONS", "default=Default region"), ";") {
		id, label, ok := strings.Cut(strings.TrimSpace(part), "=")
		if !ok || id == "" {
			if part != "" {
				r.errs = append(r.errs, errors.New("CP_BLOB_REGIONS must be id=Label pairs separated by ;"))
			}
			continue
		}
		b.Regions = append(b.Regions, BlobRegion{ID: strings.TrimSpace(id), Label: strings.TrimSpace(label)})
	}
	return b
}
