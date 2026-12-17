package edge_test

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
	"github.com/prometheus/client_golang/prometheus"
	"log/slog"

	"transform-deploy/control-plane/internal/edge"
	"transform-deploy/control-plane/tests/support"
)

// The agent publishes a site as plain objects with a content type and cache headers; the router must read
// exactly what it wrote, including names the control plane's own blob store would refuse (_next, .well-known).
func TestStaticSitesAreReadFromRealObjectStorage(t *testing.T) {
	endpoint, _ := support.S3MockEndpoint(t)

	cl, err := minio.New(endpoint, &minio.Options{Creds: credentials.NewStaticV4("test", "test", ""), Secure: false})
	if err != nil {
		t.Fatal(err)
	}
	org, env, other := uuid.New(), uuid.New(), uuid.New()
	prefix := edge.SiteKeyPrefix("sites", org, env)
	put := func(key, body, ct, cache string) {
		t.Helper()
		_, err := cl.PutObject(context.Background(), "cp-it", key, strings.NewReader(body), int64(len(body)), minio.PutObjectOptions{ContentType: ct, CacheControl: cache})
		if err != nil {
			t.Fatal(err)
		}
	}
	put(prefix+"/index.html", "<h1>shop</h1>", "text/html; charset=utf-8", "public, max-age=0, must-revalidate")
	put(prefix+"/_next/static/chunk-abc.js", "console.log('x')", "text/javascript", "public, max-age=31536000, immutable")
	put(prefix+"/.well-known/security.txt", "Contact: ops", "text/plain", "")
	put(prefix+"/404.html", "<h1>gone</h1>", "text/html; charset=utf-8", "")
	put(prefix+"/.transform-manifest.json", `{"files":{}}`, "application/json", "")
	put(edge.SiteKeyPrefix("sites", org, other)+"/index.html", "ANOTHER SITE", "text/html", "")

	sites, err := edge.NewS3Sites(edge.S3Config{Endpoint: endpoint, Bucket: "cp-it", AccessKey: "test", SecretKey: "test", Region: "us-east-1"})
	if err != nil {
		t.Fatal(err)
	}
	h := &edge.Handler{
		Table: func() *edge.Table {
			return edge.NewTable(edge.Route{Host: "shop.example.org", Static: true, SitePrefix: prefix})
		},
		Log:       slog.New(slog.DiscardHandler),
		Sites:     sites,
		Transport: http.DefaultTransport,
		Breakers:  &edge.Breakers{},
		Metrics:   edge.NewMetrics(prometheus.NewRegistry()),
	}
	front := httptest.NewServer(h)
	defer front.Close()
	type answer struct {
		StatusCode int
		Header     http.Header
	}
	get := func(path string, hdr ...string) (*answer, string) {
		t.Helper()
		req, _ := http.NewRequestWithContext(context.Background(), "GET", front.URL+path, nil)
		req.Host = "shop.example.org"
		for i := 0; i+1 < len(hdr); i += 2 {
			req.Header.Set(hdr[i], hdr[i+1])
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		b, _ := io.ReadAll(resp.Body)
		return &answer{resp.StatusCode, resp.Header}, string(b)
	}

	resp, body := get("/")
	if resp.StatusCode != 200 || body != "<h1>shop</h1>" || !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/html") ||
		resp.Header.Get("Cache-Control") != "public, max-age=0, must-revalidate" || resp.Header.Get("ETag") == "" || resp.Header.Get("Last-Modified") == "" {
		t.Fatalf("%d %q %v", resp.StatusCode, body, resp.Header)
	}
	resp, body = get("/_next/static/chunk-abc.js")
	if resp.StatusCode != 200 || body != "console.log('x')" || resp.Header.Get("Cache-Control") != "public, max-age=31536000, immutable" || !strings.Contains(resp.Header.Get("Content-Type"), "javascript") {
		t.Fatalf("%d %q %v", resp.StatusCode, body, resp.Header)
	}
	if resp, body = get("/.well-known/security.txt"); resp.StatusCode != 200 || body != "Contact: ops" {
		t.Fatalf("%d %q", resp.StatusCode, body)
	}
	// A range and a revalidation work through the object store's reads.
	if resp, body = get("/_next/static/chunk-abc.js", "Range", "bytes=0-6"); resp.StatusCode != 206 || body != "console" {
		t.Fatalf("%d %q", resp.StatusCode, body)
	}
	etag := func() string { r, _ := get("/"); return r.Header.Get("ETag") }()
	if resp, body = get("/", "If-None-Match", etag); resp.StatusCode != 304 || body != "" {
		t.Fatalf("%d %q", resp.StatusCode, body)
	}
	// A missing file gets the site's own page; the bookkeeping file and other sites' files are out of reach.
	if resp, body = get("/nope"); resp.StatusCode != 404 || body != "<h1>gone</h1>" {
		t.Fatalf("%d %q", resp.StatusCode, body)
	}
	for _, p := range []string{"/.transform-manifest.json", "/../" + other.String() + "/index.html", "/..%2f" + other.String() + "/index.html"} {
		if resp, body = get(p); strings.Contains(body, "ANOTHER SITE") || strings.Contains(body, `"files"`) {
			t.Errorf("%s -> %d %q", p, resp.StatusCode, body)
		}
	}
	// An unreachable store is a gateway error, not a 404 that a browser would cache as "gone".
	broken, _ := edge.NewS3Sites(edge.S3Config{Endpoint: "127.0.0.1:1", Bucket: "cp-it", AccessKey: "x", SecretKey: "y", Region: "us-east-1"})
	h.Sites = broken
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", front.URL+"/", bytes.NewReader(nil))
	req.Host = "shop.example.org"
	resp2, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp2.Body.Close()
	if resp2.StatusCode != http.StatusBadGateway {
		t.Fatalf("%d", resp2.StatusCode)
	}
}
