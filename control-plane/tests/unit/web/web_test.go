package web_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"transform-deploy/control-plane/internal/web"
)

func handler() http.Handler {
	return web.Handler(fstest.MapFS{
		"index.html":      {Data: []byte(`<div id="root"></div>`)},
		"assets/app-1.js": {Data: []byte("console.log(1)")},
		"secret.txt":      {Data: []byte("not for the web")},
	})
}

func do(h http.Handler, method, path string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequestWithContext(t0(), method, path, nil))
	return rec
}

func TestTheAppsOwnPagesGetTheIndex(t *testing.T) {
	h := handler()
	for _, p := range []string{"/", "/orgs", "/orgs/acme", "/orgs/acme/services/abc/events", "/hosts"} {
		rec := do(h, "GET", p)
		if rec.Code != 200 || !strings.Contains(rec.Body.String(), `id="root"`) {
			t.Errorf("%s: %d %q", p, rec.Code, rec.Body.String())
		}
		if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
			t.Errorf("%s: content type %q", p, ct)
		}
		// The index names hashed assets; a stale copy would load files that no longer exist.
		if cc := rec.Header().Get("Cache-Control"); cc != "no-cache" {
			t.Errorf("%s: cache control %q", p, cc)
		}
	}
}

func TestNothingElseIsServed(t *testing.T) {
	h := handler()
	for _, p := range []string{
		"/metrics", "/admin", "/internal/x", "/debug/pprof/", "/secret.txt", "/index.html", "/assets/missing.js",
		"/assets", "/orgsx", "/api", "/.env", "/assets/../secret.txt", "/%2e%2e/secret.txt",
	} {
		if rec := do(h, "GET", p); rec.Code != 404 {
			t.Errorf("%s: %d, want 404", p, rec.Code)
		}
	}
}

func TestAssetsAreCachedForeverAndOnlyAssets(t *testing.T) {
	rec := do(handler(), "GET", "/assets/app-1.js")
	if rec.Code != 200 || rec.Body.String() != "console.log(1)" {
		t.Fatalf("%d %q", rec.Code, rec.Body.String())
	}
	if cc := rec.Header().Get("Cache-Control"); !strings.Contains(cc, "immutable") {
		t.Errorf("cache control %q", cc)
	}
}

func TestEveryAnswerCarriesTheSecurityHeaders(t *testing.T) {
	for _, p := range []string{"/", "/assets/app-1.js", "/orgs/x"} {
		h := do(handler(), "GET", p).Header()
		csp := h.Get("Content-Security-Policy")
		for _, want := range []string{"default-src 'self'", "script-src 'self'", "frame-ancestors 'none'", "object-src 'none'"} {
			if !strings.Contains(csp, want) {
				t.Errorf("%s: CSP lacks %q: %s", p, want, csp)
			}
		}
		if strings.Contains(csp, "unsafe-inline") || strings.Contains(csp, "unsafe-eval") {
			t.Errorf("%s: CSP allows inline or eval: %s", p, csp)
		}
		if h.Get("X-Content-Type-Options") != "nosniff" || h.Get("X-Frame-Options") != "DENY" || h.Get("Referrer-Policy") != "same-origin" {
			t.Errorf("%s: %v", p, h)
		}
	}
}

func TestOnlyReadingMethodsAreAllowedOnItsPages(t *testing.T) {
	h := handler()
	if rec := do(h, "HEAD", "/orgs/acme"); rec.Code != 200 || rec.Body.Len() != 0 {
		t.Errorf("HEAD: %d with %d bytes", rec.Code, rec.Body.Len())
	}
	for _, m := range []string{"POST", "PUT", "DELETE", "PATCH"} {
		rec := do(h, m, "/orgs/acme")
		if rec.Code != 405 || rec.Header().Get("Allow") != "GET, HEAD" {
			t.Errorf("%s: %d %v", m, rec.Code, rec.Header())
		}
		// An address that is not the app's stays a plain 404 whatever the method.
		if rec := do(h, m, "/nope"); rec.Code != 404 {
			t.Errorf("%s /nope: %d", m, rec.Code)
		}
	}
}

func TestTheDefaultBuildServesAHelpfulPlaceholder(t *testing.T) {
	if web.Built {
		t.Skip("this build embeds the real bundle")
	}
	rec := do(web.Handler(web.Assets()), "GET", "/")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "make build-web") {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
}
