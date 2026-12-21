package web_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"transform-deploy/control-plane/internal/web"
)

func build(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	must := func(err error) {
		if err != nil {
			t.Fatal(err)
		}
	}
	must(os.MkdirAll(filepath.Join(dir, "assets"), 0o755))
	must(os.WriteFile(filepath.Join(dir, "index.html"), []byte("<!doctype html><div id=root></div>"), 0o644))
	must(os.WriteFile(filepath.Join(dir, "assets", "app-1a2b.js"), []byte("console.log(1)"), 0o644))
	must(os.WriteFile(filepath.Join(dir, "favicon.svg"), []byte("<svg/>"), 0o644))
	return dir
}

func get(t *testing.T, h http.Handler, method, path string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequestWithContext(context.Background(), method, path, nil))
	return rec
}

func TestTheDashboardIsServedWithItsRoutesFallingBackToIndex(t *testing.T) {
	h, err := web.Handler(build(t))
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		path, body, cache string
		status            int
	}{
		{"/", "<!doctype html><div id=root></div>", "no-cache", 200},
		{"/orgs/acme/projects/1/settings", "<!doctype html><div id=root></div>", "no-cache", 200},
		{"/assets/app-1a2b.js", "console.log(1)", "public, max-age=31536000, immutable", 200},
		{"/favicon.svg", "<svg/>", "no-cache", 200},
		{"/assets/gone-9z.js", "404 page not found\n", "", 404},
		{"/api/v1/nothing", "404 page not found\n", "", 404},
		{"/auth/whatever", "404 page not found\n", "", 404},
		{"/s3/bucket", "404 page not found\n", "", 404},
		{"/../../etc/passwd", "<!doctype html><div id=root></div>", "no-cache", 200},
	} {
		rec := get(t, h, "GET", c.path)
		if rec.Code != c.status || rec.Body.String() != c.body || rec.Header().Get("Cache-Control") != c.cache {
			t.Errorf("%s: %d %q %q", c.path, rec.Code, rec.Body.String(), rec.Header().Get("Cache-Control"))
		}
	}
	if rec := get(t, h, "GET", "/"); rec.Header().Get("X-Frame-Options") != "DENY" || rec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Errorf("headers: %v", rec.Header())
	}
	if rec := get(t, h, "POST", "/orgs"); rec.Code != 405 {
		t.Errorf("POST: %d", rec.Code)
	}
	if rec := get(t, h, "HEAD", "/orgs"); rec.Code != 200 || rec.Body.Len() != 0 {
		t.Errorf("HEAD: %d %d", rec.Code, rec.Body.Len())
	}
	if _, err := web.Handler(t.TempDir()); err == nil {
		t.Error("a directory without index.html was accepted")
	}
}
