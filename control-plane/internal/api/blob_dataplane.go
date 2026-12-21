package api

import (
	"bufio"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"transform-deploy/control-plane/internal/store"
	"transform-deploy/control-plane/internal/store/db"
)

// The blob data plane, outside /api/v1 (no small body limit, no short read timeout):
//
//	GET|HEAD|PUT|DELETE /blob/v1/{store}/{pathname...}  with Authorization: Bearer trf_blob_rw_…/trf_blob_ro_…
//	GET /blob/v1/{store}?prefix=                         a listing
//
// A public store's objects are readable without a token. The S3-compatible API (path style, SigV4 in the
// Authorization header) answers at /s3 and, when CP_BLOB_S3_HOST is set, at the root of that host.

// MaxBlobObject is the largest object one request may store.
const MaxBlobObject = 5 << 30

// blobCaller is who a data-plane request is.
type blobCaller struct {
	store db.BlobStore
	write bool // may write
	read  bool // may read (a public store's anonymous reader can read only)
}

func blobError(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": msg})
}

// overOps refuses an operation past the plan's monthly count for the store.
func (s *Server) overOps(ctx context.Context, st db.BlobStore, advanced bool) (bool, error) {
	l, err := s.blobLimits(ctx, st.OrgID)
	if err != nil {
		return false, err
	}
	use, err := s.Store.BlobMonthUsage(ctx, st.ID)
	if err != nil {
		return false, err
	}
	if advanced {
		return l.Blob.AdvancedOps >= 0 && use.Advanced >= l.Blob.AdvancedOps, nil
	}
	return (l.Blob.SimpleOps >= 0 && use.Simple >= l.Blob.SimpleOps) || (l.Blob.TransferBytes >= 0 && use.Transfer >= l.Blob.TransferBytes), nil
}

// BlobAPI serves /blob/v1.
func (s *Server) BlobAPI(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	rest := strings.TrimPrefix(r.URL.Path, "/blob/v1/")
	storeRaw, pathname, _ := strings.Cut(rest, "/")
	id, err := uuid.Parse(storeRaw)
	if err != nil {
		blobError(w, http.StatusNotFound, "no such store")
		return
	}
	st, err := s.Store.GetBlobStoreByID(ctx, id)
	if err != nil {
		if errors.Is(store.NotFound(err), store.ErrNotFound) {
			blobError(w, http.StatusNotFound, "no such store")
			return
		}
		blobError(w, http.StatusServiceUnavailable, "unavailable")
		return
	}
	caller, ok := s.blobBearer(r, st)
	if !ok {
		s.Rates.authFailed(r)
		blobError(w, http.StatusUnauthorized, "a token for this store is needed")
		return
	}
	if s.Blob == nil {
		blobError(w, http.StatusServiceUnavailable, "object storage is not configured")
		return
	}
	write := r.Method == http.MethodPut || r.Method == http.MethodDelete
	if write && !caller.write {
		blobError(w, http.StatusForbidden, "this token cannot write")
		return
	}
	if over, err := s.overOps(ctx, st, write); err != nil {
		blobError(w, http.StatusServiceUnavailable, "unavailable")
		return
	} else if over {
		blobError(w, http.StatusTooManyRequests, "this store reached its plan's monthly operations or transfer")
		return
	}
	switch {
	case pathname == "" && r.Method == http.MethodGet:
		out, err := s.listing(ctx, st.ID, r.URL.Query().Get("prefix"), "")
		if err != nil {
			blobError(w, http.StatusServiceUnavailable, "unavailable")
			return
		}
		s.countBlob(ctx, st, 1, 0, 0, 0)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(out)
	case r.Method == http.MethodGet || r.Method == http.MethodHead:
		s.blobGet(w, r, st, pathname)
	case r.Method == http.MethodPut:
		p, ok := cleanPathname(pathname)
		if !ok {
			blobError(w, http.StatusBadRequest, "give the blob a name, like images/logo.png")
			return
		}
		o, err := s.storePut(ctx, st, p, r.Header.Get("Content-Type"), http.MaxBytesReader(w, r.Body, MaxBlobObject))
		if err != nil {
			var e *Error
			if errors.As(err, &e) {
				blobError(w, e.Status, e.Detail)
				return
			}
			blobError(w, http.StatusServiceUnavailable, "the blob could not be stored")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(s.objectView(st.ID, o))
	case r.Method == http.MethodDelete:
		n, err := s.storeDelete(ctx, st, pathname)
		if err != nil {
			blobError(w, http.StatusServiceUnavailable, "unavailable")
			return
		}
		if n == 0 {
			blobError(w, http.StatusNotFound, "no such blob")
			return
		}
		w.WriteHeader(http.StatusNoContent)
	default:
		w.Header().Set("Allow", "GET, HEAD, PUT, DELETE")
		blobError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

// blobBearer checks a request's token for st; a public store lets anyone read.
func (s *Server) blobBearer(r *http.Request, st db.BlobStore) (blobCaller, bool) {
	tok, has := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !has || tok == "" {
		public := st.Access == "public" && (r.Method == http.MethodGet || r.Method == http.MethodHead) && !strings.HasSuffix(r.URL.Path, st.ID.String())
		return blobCaller{store: st, read: public}, public
	}
	t, err := s.Store.GetBlobTokenByHash(r.Context(), hashBlobToken(strings.TrimSpace(tok)))
	if err != nil || t.StoreID != st.ID || t.RevokedAt != nil || (t.ExpiresAt != nil && !t.ExpiresAt.After(time.Now())) {
		return blobCaller{}, false
	}
	_ = s.Store.TouchBlobToken(r.Context(), t.ID)
	return blobCaller{store: st, read: true, write: t.Kind == "read_write"}, true
}

// blobGet answers one object (GET or HEAD).
func (s *Server) blobGet(w http.ResponseWriter, r *http.Request, st db.BlobStore, pathname string) {
	ctx := r.Context()
	o, err := s.Store.GetBlobObject(ctx, db.GetBlobObjectParams{StoreID: st.ID, Pathname: pathname})
	if err != nil {
		blobError(w, http.StatusNotFound, "no such blob")
		return
	}
	w.Header().Set("Content-Type", o.ContentType)
	w.Header().Set("Last-Modified", o.UploadedAt.UTC().Format(http.TimeFormat))
	if r.Method == http.MethodHead {
		w.Header().Set("Content-Length", strconv.FormatInt(o.Size, 10))
		s.countBlob(ctx, st, 1, 0, 0, 0)
		return
	}
	rc, err := s.Blob.Get(ctx, blobObjectKey(st.ID, pathname))
	if err != nil {
		blobError(w, http.StatusServiceUnavailable, "the blob could not be read")
		return
	}
	defer func() { _ = rc.Close() }()
	n, _ := io.Copy(w, rc)
	s.countBlob(ctx, st, 1, 0, 0, n)
}

// ------------------------------------------------------------------------------------------------- S3-compatible API

type s3Error struct {
	XMLName xml.Name `xml:"Error"`
	Code    string   `xml:"Code"`
	Message string   `xml:"Message"`
}

func writeS3Error(w http.ResponseWriter, status int, code, msg string) {
	w.Header().Set("Content-Type", "application/xml")
	w.WriteHeader(status)
	_ = xml.NewEncoder(w).Encode(s3Error{Code: code, Message: msg})
}

// S3API serves the S3-compatible API; prefix is the path it is mounted under ("" on its own host, "/s3" here).
func (s *Server) S3API(prefix string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		rest := strings.TrimPrefix(strings.TrimPrefix(r.URL.Path, prefix), "/")
		bucket, key, _ := strings.Cut(rest, "/")
		if bucket == "" {
			writeS3Error(w, http.StatusBadRequest, "InvalidRequest", "name a bucket (the store id) in the path")
			return
		}
		akid, err := s.verifySigV4(r)
		if err != nil {
			s.Rates.authFailed(r)
			writeS3Error(w, http.StatusForbidden, "SignatureDoesNotMatch", err.Error())
			return
		}
		k, err := s.Store.GetBlobKeyByAccessKey(ctx, akid)
		if err != nil || k.RevokedAt != nil || k.StoreID.String() != bucket {
			writeS3Error(w, http.StatusForbidden, "AccessDenied", "this key cannot use that bucket")
			return
		}
		_ = s.Store.TouchBlobKey(ctx, k.ID)
		st, err := s.Store.GetBlobStoreByID(ctx, k.StoreID)
		if err != nil {
			writeS3Error(w, http.StatusNotFound, "NoSuchBucket", "no such bucket")
			return
		}
		if s.Blob == nil {
			writeS3Error(w, http.StatusServiceUnavailable, "ServiceUnavailable", "object storage is not configured")
			return
		}
		write := r.Method == http.MethodPut || r.Method == http.MethodDelete
		if over, err := s.overOps(ctx, st, write); err != nil || over {
			writeS3Error(w, http.StatusServiceUnavailable, "SlowDown", "this store reached its plan's monthly operations or transfer")
			return
		}
		key, _ = url.PathUnescape(key)
		switch {
		case key == "" && r.Method == http.MethodHead:
			w.WriteHeader(http.StatusOK)
		case key == "" && r.Method == http.MethodGet && r.URL.Query().Has("location"):
			w.Header().Set("Content-Type", "application/xml")
			_, _ = io.WriteString(w, `<?xml version="1.0" encoding="UTF-8"?><LocationConstraint xmlns="http://s3.amazonaws.com/doc/2006-03-01/">`+st.Region+`</LocationConstraint>`)
		case key == "" && r.Method == http.MethodGet:
			s.s3List(w, r, st)
		case r.Method == http.MethodGet || r.Method == http.MethodHead:
			o, err := s.Store.GetBlobObject(ctx, db.GetBlobObjectParams{StoreID: st.ID, Pathname: key})
			if err != nil {
				writeS3Error(w, http.StatusNotFound, "NoSuchKey", "no such key")
				return
			}
			w.Header().Set("ETag", `"`+etagOf(o)+`"`)
			w.Header().Set("Content-Length", strconv.FormatInt(o.Size, 10))
			s.blobGet(w, r, st, key)
		case r.Method == http.MethodPut:
			p, ok := cleanPathname(key)
			if !ok {
				writeS3Error(w, http.StatusBadRequest, "InvalidArgument", "bad key")
				return
			}
			var body io.Reader = http.MaxBytesReader(w, r.Body, MaxBlobObject)
			if strings.HasPrefix(r.Header.Get("X-Amz-Content-Sha256"), "STREAMING-") {
				body = newAWSChunkedReader(body)
			}
			o, err := s.storePut(ctx, st, p, r.Header.Get("Content-Type"), body)
			if err != nil {
				var e *Error
				if errors.As(err, &e) && e.Status == http.StatusConflict {
					writeS3Error(w, http.StatusForbidden, "QuotaExceeded", e.Detail)
					return
				}
				writeS3Error(w, http.StatusInternalServerError, "InternalError", "the object could not be stored")
				return
			}
			w.Header().Set("ETag", `"`+etagOf(o)+`"`)
			w.WriteHeader(http.StatusOK)
		case r.Method == http.MethodDelete:
			if _, err := s.storeDelete(ctx, st, key); err != nil {
				writeS3Error(w, http.StatusInternalServerError, "InternalError", "the object could not be deleted")
				return
			}
			w.WriteHeader(http.StatusNoContent)
		default:
			writeS3Error(w, http.StatusNotImplemented, "NotImplemented", "this operation is not supported")
		}
	})
}

func etagOf(o db.BlobObject) string {
	h := sha256.Sum256([]byte(o.Pathname + "|" + strconv.FormatInt(o.Size, 10) + "|" + o.UploadedAt.String()))
	return hex.EncodeToString(h[:16])
}

type s3Contents struct {
	Key          string `xml:"Key"`
	LastModified string `xml:"LastModified"`
	ETag         string `xml:"ETag"`
	Size         int64  `xml:"Size"`
	StorageClass string `xml:"StorageClass"`
}

type s3Prefix struct {
	Prefix string `xml:"Prefix"`
}

type s3ListResult struct {
	XMLName               xml.Name     `xml:"http://s3.amazonaws.com/doc/2006-03-01/ ListBucketResult"`
	Name                  string       `xml:"Name"`
	Prefix                string       `xml:"Prefix"`
	KeyCount              int          `xml:"KeyCount"`
	MaxKeys               int          `xml:"MaxKeys"`
	Delimiter             string       `xml:"Delimiter,omitempty"`
	IsTruncated           bool         `xml:"IsTruncated"`
	ContinuationToken     string       `xml:"ContinuationToken,omitempty"`
	NextContinuationToken string       `xml:"NextContinuationToken,omitempty"`
	StartAfter            string       `xml:"StartAfter,omitempty"`
	Contents              []s3Contents `xml:"Contents"`
	CommonPrefixes        []s3Prefix   `xml:"CommonPrefixes"`
}

// s3List is ListObjectsV2 (and V1's basics): prefix, delimiter, max-keys, continuation by key.
func (s *Server) s3List(w http.ResponseWriter, r *http.Request, st db.BlobStore) {
	q := r.URL.Query()
	prefix, delim := q.Get("prefix"), q.Get("delimiter")
	maxKeys := 1000
	if v, err := strconv.Atoi(q.Get("max-keys")); err == nil && v >= 0 && v < 1000 {
		maxKeys = v
	}
	after := q.Get("start-after")
	if tok := q.Get("continuation-token"); tok != "" {
		if raw, err := hex.DecodeString(tok); err == nil {
			after = string(raw)
		}
	}
	if m := q.Get("marker"); m != "" {
		after = m
	}
	rows, err := s.Store.ListBlobObjects(r.Context(), db.ListBlobObjectsParams{StoreID: st.ID, Prefix: prefix})
	if err != nil {
		writeS3Error(w, http.StatusInternalServerError, "InternalError", "the listing failed")
		return
	}
	out := s3ListResult{Name: st.ID.String(), Prefix: prefix, MaxKeys: maxKeys, Delimiter: delim, ContinuationToken: q.Get("continuation-token"), StartAfter: q.Get("start-after")}
	seen := map[string]bool{}
	last := ""
	for _, o := range rows {
		if o.Pathname <= after {
			continue
		}
		if out.KeyCount >= maxKeys {
			out.IsTruncated = true
			out.NextContinuationToken = hex.EncodeToString([]byte(last))
			break
		}
		rest := strings.TrimPrefix(o.Pathname, prefix)
		if delim != "" {
			if i := strings.Index(rest, delim); i >= 0 {
				cp := prefix + rest[:i+len(delim)]
				if !seen[cp] {
					seen[cp] = true
					out.CommonPrefixes = append(out.CommonPrefixes, s3Prefix{Prefix: cp})
					out.KeyCount++
				}
				last = o.Pathname
				continue
			}
		}
		out.Contents = append(out.Contents, s3Contents{Key: o.Pathname, LastModified: o.UploadedAt.UTC().Format("2006-01-02T15:04:05.000Z"),
			ETag: `"` + etagOf(o) + `"`, Size: o.Size, StorageClass: "STANDARD"})
		out.KeyCount++
		last = o.Pathname
	}
	s.countBlob(r.Context(), st, 1, 0, 0, 0)
	w.Header().Set("Content-Type", "application/xml")
	_, _ = io.WriteString(w, xml.Header)
	_ = xml.NewEncoder(w).Encode(out)
}

// verifySigV4 checks an AWS Signature Version 4 in the Authorization header and returns the access key id.
func (s *Server) verifySigV4(r *http.Request) (string, error) {
	h := r.Header.Get("Authorization")
	const algo = "AWS4-HMAC-SHA256 "
	if !strings.HasPrefix(h, algo) {
		return "", errors.New("sign the request with AWS Signature Version 4")
	}
	parts := map[string]string{}
	for _, p := range strings.Split(strings.TrimPrefix(h, algo), ",") {
		k, v, _ := strings.Cut(strings.TrimSpace(p), "=")
		parts[k] = v
	}
	cred := strings.Split(parts["Credential"], "/")
	if len(cred) != 5 || cred[3] != "s3" || cred[4] != "aws4_request" || parts["SignedHeaders"] == "" || parts["Signature"] == "" {
		return "", errors.New("a malformed signature")
	}
	akid, date, region := cred[0], cred[1], cred[2]
	amzDate := r.Header.Get("X-Amz-Date")
	t, err := time.Parse("20060102T150405Z", amzDate)
	if err != nil || !strings.HasPrefix(amzDate, date) || time.Since(t).Abs() > 15*time.Minute {
		return "", errors.New("the request's date is missing or more than 15 minutes off")
	}
	k, err := s.Store.GetBlobKeyByAccessKey(r.Context(), akid)
	if err != nil || s.Vault == nil {
		return "", errors.New("the access key does not exist")
	}
	secret, err := s.Vault.Open(r.Context(), k.OrgID, uuid.Nil, blobKeySecretName(akid), k.SecretEnc)
	if err != nil {
		return "", errors.New("the access key cannot be used")
	}
	signed := strings.Split(parts["SignedHeaders"], ";")
	var ch strings.Builder
	for _, name := range signed {
		v := r.Header.Values(http.CanonicalHeaderKey(name))
		if name == "host" {
			v = []string{r.Host}
		}
		vals := make([]string, len(v))
		for i, x := range v {
			vals[i] = strings.Join(strings.Fields(x), " ")
		}
		ch.WriteString(name + ":" + strings.Join(vals, ",") + "\n")
	}
	payload := r.Header.Get("X-Amz-Content-Sha256")
	if payload == "" {
		payload = "UNSIGNED-PAYLOAD"
	}
	canonical := strings.Join([]string{r.Method, canonicalURI(r.URL.EscapedPath()), canonicalQuery(r.URL.Query()), ch.String(), parts["SignedHeaders"], payload}, "\n")
	sum := sha256.Sum256([]byte(canonical))
	scope := date + "/" + region + "/s3/aws4_request"
	toSign := "AWS4-HMAC-SHA256\n" + amzDate + "\n" + scope + "\n" + hex.EncodeToString(sum[:])
	mac := func(key []byte, data string) []byte {
		m := hmac.New(sha256.New, key)
		m.Write([]byte(data))
		return m.Sum(nil)
	}
	kd := mac(mac(mac(mac([]byte("AWS4"+string(secret)), date), region), "s3"), "aws4_request")
	want := hex.EncodeToString(mac(kd, toSign))
	if !hmac.Equal([]byte(want), []byte(parts["Signature"])) {
		return "", errors.New("the signature does not match")
	}
	return akid, nil
}

// canonicalURI re-encodes a path the way SigV4 expects (each segment URI-encoded once).
func canonicalURI(escaped string) string {
	if escaped == "" {
		return "/"
	}
	segs := strings.Split(escaped, "/")
	for i, sg := range segs {
		raw, err := url.PathUnescape(sg)
		if err != nil {
			raw = sg
		}
		segs[i] = awsEscape(raw)
	}
	return strings.Join(segs, "/")
}

func canonicalQuery(q url.Values) string {
	keys := make([]string, 0, len(q))
	for k := range q {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var out []string
	for _, k := range keys {
		vs := slices.Clone(q[k])
		sort.Strings(vs)
		for _, v := range vs {
			out = append(out, awsEscape(k)+"="+awsEscape(v))
		}
	}
	return strings.Join(out, "&")
}

func awsEscape(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-' || c == '_' || c == '.' || c == '~' {
			b.WriteByte(c)
			continue
		}
		fmt.Fprintf(&b, "%%%02X", c)
	}
	return b.String()
}

// awsChunkedReader decodes an aws-chunked body ("<hex size>;chunk-signature=…\r\n<data>\r\n", ending with a zero-size
// chunk). The chunk signatures are not checked: the request's own signature authenticated the caller, and TLS keeps
// the body intact.
type awsChunkedReader struct {
	r    *bufio.Reader
	left int64
	done bool
}

func newAWSChunkedReader(r io.Reader) io.Reader { return &awsChunkedReader{r: bufio.NewReader(r)} }

func (c *awsChunkedReader) Read(p []byte) (int, error) {
	for c.left == 0 {
		if c.done {
			return 0, io.EOF
		}
		line, err := c.r.ReadString('\n')
		if err != nil {
			return 0, err
		}
		line = strings.TrimRight(line, "\r\n")
		if line == "" {
			continue // the CRLF after a chunk's data
		}
		sizeHex, _, _ := strings.Cut(line, ";")
		n, err := strconv.ParseInt(sizeHex, 16, 64)
		if err != nil || n < 0 {
			return 0, errors.New("a malformed aws-chunked body")
		}
		if n == 0 {
			c.done = true
			return 0, io.EOF
		}
		c.left = n
	}
	if int64(len(p)) > c.left {
		p = p[:c.left]
	}
	n, err := c.r.Read(p)
	c.left -= int64(n)
	if err == io.EOF && c.left > 0 {
		return n, io.ErrUnexpectedEOF
	}
	return n, err
}
