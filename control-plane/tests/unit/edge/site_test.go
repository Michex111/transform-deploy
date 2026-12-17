package edge_test

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"transform-deploy/control-plane/internal/edge"
)

type memObject struct {
	*bytes.Reader
	info edge.SiteInfo
}

func (m *memObject) Close() error        { return nil }
func (m *memObject) Info() edge.SiteInfo { return m.info }

// memSites is a site store in memory. It records every key it was asked for.
type memSites struct {
	files map[string]edge.SiteInfo
	data  map[string]string
	asked []string
}

func (m *memSites) Open(_ context.Context, key string) (edge.SiteObject, error) {
	m.asked = append(m.asked, key)
	info, ok := m.files[key]
	if !ok {
		return nil, edge.ErrNoObject
	}
	info.Size = int64(len(m.data[key]))
	return &memObject{Reader: bytes.NewReader([]byte(m.data[key])), info: info}, nil
}

const prefix = "sites/org-1/env-1"

func newSites(files map[string]string) *memSites {
	m := &memSites{files: map[string]edge.SiteInfo{}, data: map[string]string{}}
	mod := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	for name, body := range files {
		ct := ""
		switch {
		case strings.HasSuffix(name, ".html"):
			ct = "text/html; charset=utf-8"
		case strings.HasSuffix(name, ".js"):
			ct = "text/javascript"
		}
		m.files[prefix+"/"+name] = edge.SiteInfo{ContentType: ct, CacheControl: "public, max-age=60", ETag: "etag-" + name, ModTime: mod}
		m.data[prefix+"/"+name] = body
	}
	return m
}

func siteRig(t *testing.T, files map[string]string) (*rig, *memSites) {
	store := newSites(files)
	rt := edge.Route{Host: "docs.example.org", Static: true, Org: "acme", Service: "docs", SitePrefix: prefix}
	return newRig(t, []edge.Route{rt}, func(h *edge.Handler) { h.Sites = store }), store
}

var siteFiles = map[string]string{
	"index.html":               "<h1>home</h1>",
	"about/index.html":         "<h1>about</h1>",
	"guide.html":               "<h1>guide</h1>",
	"guide/index.html":         "<h1>guide dir</h1>",
	"_next/static/app.js":      "console.log(1)",
	".well-known/security.txt": "Contact: x",
	"assets/logo":              "PNG...",
	"404.html":                 "<h1>nothing here</h1>",
	".transform-manifest.json": `{"files":{"secret":"hash"}}`,
}

func TestStaticSitesAnswerWithTheirFiles(t *testing.T) {
	r, _ := siteRig(t, siteFiles)
	for path, want := range map[string]string{
		"/":                         "<h1>home</h1>",
		"/index.html":               "<h1>home</h1>",
		"/about":                    "<h1>about</h1>",
		"/about/":                   "<h1>about</h1>",
		"/guide.html":               "<h1>guide</h1>",
		"/guide":                    "<h1>guide dir</h1>", // an exact file name is tried first, then the directory
		"/_next/static/app.js":      "console.log(1)",
		"/.well-known/security.txt": "Contact: x",
		"/about//":                  "<h1>about</h1>",
		"/?utm=1":                   "<h1>home</h1>",
	} {
		resp, body := r.do("docs.example.org", "GET", path, nil)
		if resp.StatusCode != 200 || body != want {
			t.Errorf("%s -> %d %q, want %q", path, resp.StatusCode, body, want)
		}
	}
	resp, _ := r.do("docs.example.org", "GET", "/", nil)
	if resp.Header.Get("Content-Type") != "text/html; charset=utf-8" || resp.Header.Get("Cache-Control") != "public, max-age=60" ||
		resp.Header.Get("X-Content-Type-Options") != "nosniff" || resp.Header.Get("ETag") != `"etag-index.html"` || resp.Header.Get("Last-Modified") == "" {
		t.Fatalf("%v", resp.Header)
	}
}

func TestStaticSitesAnswerMissingFilesWithTheirOwn404Page(t *testing.T) {
	r, _ := siteRig(t, siteFiles)
	resp, body := r.do("docs.example.org", "GET", "/nope/never", nil)
	if resp.StatusCode != 404 || body != "<h1>nothing here</h1>" || resp.Header.Get("Content-Length") != fmt.Sprint(len(body)) {
		t.Fatalf("%d %q", resp.StatusCode, body)
	}
	r2, _ := siteRig(t, map[string]string{"index.html": "x"})
	if resp, body := r2.do("docs.example.org", "GET", "/nope", nil); resp.StatusCode != 404 || strings.Contains(body, "<") {
		t.Fatalf("%d %q", resp.StatusCode, body)
	}
}

func TestTheAgentsBookkeepingFileIsNotContent(t *testing.T) {
	r, store := siteRig(t, siteFiles)
	for _, p := range []string{"/.transform-manifest.json", "/./.transform-manifest.json", "/x/../.transform-manifest.json", "/%2Etransform-manifest.json"} {
		resp, body := r.do("docs.example.org", "GET", p, nil)
		if resp.StatusCode == 200 || strings.Contains(body, "secret") {
			t.Errorf("%s -> %d %q", p, resp.StatusCode, body)
		}
	}
	for _, k := range store.asked {
		if strings.HasSuffix(k, ".transform-manifest.json") {
			t.Errorf("the store was asked for %q", k)
		}
	}
}

func TestPathsCannotLeaveTheSite(t *testing.T) {
	r, store := siteRig(t, siteFiles)
	store.files["sites/org-2/env-2/index.html"] = edge.SiteInfo{}
	store.data["sites/org-2/env-2/index.html"] = "ANOTHER TENANT"
	for _, p := range []string{
		"/../org-2/env-2/index.html", "/..%2forg-2/env-2/index.html", "/%2e%2e/org-2/env-2/index.html", "/a/../../org-2/env-2/index.html",
		"/..\\org-2", "/a%00b", "/%5c..%5corg-2", "/" + strings.Repeat("a/", 600),
	} {
		resp, body := r.do("docs.example.org", "GET", p, nil)
		if strings.Contains(body, "ANOTHER TENANT") {
			t.Errorf("%s reached another site", p)
		}
		_ = resp
	}
	for _, k := range store.asked {
		if !strings.HasPrefix(k, prefix+"/") || strings.Contains(k, "..") || strings.Contains(k, "\\") || strings.Contains(k, "\x00") || strings.Contains(k, "//") {
			t.Errorf("the store was asked for %q", k)
		}
	}
}

func TestSiteCandidates(t *testing.T) {
	for in, want := range map[string]string{
		"/": "index.html", "/a": "a,a/index.html", "/a/": "a/index.html", "/a/b.css": "a/b.css,a/b.css/index.html", "/a//b/": "a/b/index.html",
		"/a/./b": "", "/a/../b": "", "/../a": "", "": "", "a": "", "/a\\b": "", "/.transform-manifest.json": "", "/x/\x00": "",
	} {
		got := strings.Join(edge.SiteCandidates(in), ",")
		if got != want {
			t.Errorf("%q -> %q, want %q", in, got, want)
		}
	}
}

func TestStaticSitesHonorHeadRangesAndRevalidation(t *testing.T) {
	r, _ := siteRig(t, siteFiles)
	resp, body := r.do("docs.example.org", "HEAD", "/", nil)
	if resp.StatusCode != 200 || body != "" || resp.Header.Get("Content-Length") != "13" {
		t.Fatalf("%d %q %v", resp.StatusCode, body, resp.Header)
	}
	resp, body = r.do("docs.example.org", "GET", "/_next/static/app.js", map[string]string{"Range": "bytes=0-6"})
	if resp.StatusCode != 206 || body != "console" {
		t.Fatalf("%d %q", resp.StatusCode, body)
	}
	resp, body = r.do("docs.example.org", "GET", "/", map[string]string{"If-None-Match": `"etag-index.html"`})
	if resp.StatusCode != 304 || body != "" {
		t.Fatalf("%d %q", resp.StatusCode, body)
	}
	resp, _ = r.do("docs.example.org", "GET", "/", map[string]string{"If-None-Match": `"stale"`})
	if resp.StatusCode != 200 {
		t.Fatal(resp.StatusCode)
	}
	for _, m := range []string{"POST", "PUT", "DELETE", "PATCH"} {
		resp, _ := r.do("docs.example.org", m, "/", nil)
		if resp.StatusCode != 405 || resp.Header.Get("Allow") != "GET, HEAD" {
			t.Errorf("%s -> %d", m, resp.StatusCode)
		}
	}
}

func TestStaticFilesWithoutATypeGetOneFromTheirName(t *testing.T) {
	store := newSites(map[string]string{"data.json": "{}", "style.css": "a{}", "blob.bin": "x"})
	for k, v := range store.files {
		v.ContentType = "application/octet-stream"
		store.files[k] = v
	}
	rt := edge.Route{Host: "a.example.org", Static: true, SitePrefix: prefix}
	r := newRig(t, []edge.Route{rt}, func(h *edge.Handler) { h.Sites = store })
	for p, want := range map[string]string{"/data.json": "application/json", "/style.css": "text/css", "/blob.bin": "application/octet-stream"} {
		resp, _ := r.do("a.example.org", "GET", p, nil)
		if !strings.HasPrefix(resp.Header.Get("Content-Type"), want) {
			t.Errorf("%s -> %q", p, resp.Header.Get("Content-Type"))
		}
	}
}

type failingSites struct{}

func (failingSites) Open(context.Context, string) (edge.SiteObject, error) {
	return nil, io.ErrUnexpectedEOF
}

func TestAStorageFailureIsABadGatewayNotANotFound(t *testing.T) {
	rt := edge.Route{Host: "a.example.org", Static: true, SitePrefix: prefix}
	r := newRig(t, []edge.Route{rt}, func(h *edge.Handler) { h.Sites = failingSites{} })
	if resp, body := r.do("a.example.org", "GET", "/", nil); resp.StatusCode != http.StatusBadGateway || strings.Contains(body, "EOF") {
		t.Fatalf("%d %q", resp.StatusCode, body)
	}
	r = newRig(t, []edge.Route{rt}, nil) // no object storage configured
	if resp, _ := r.do("a.example.org", "GET", "/", nil); resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatal(resp.StatusCode)
	}
}
