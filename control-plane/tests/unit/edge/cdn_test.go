package edge_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"transform-deploy/control-plane/internal/cdn"
	"transform-deploy/control-plane/internal/edge"
	"transform-deploy/control-plane/internal/rules"
)

func TestRedirectsRoutingRulesAndTheEdgeCache(t *testing.T) {
	var calls atomic.Int64
	var lastPath, lastHeader string
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		lastPath, lastHeader = r.URL.RequestURI(), r.Header.Get("X-From")
		if r.URL.Path == "/cached" {
			w.Header().Set("Cache-Control", "public, s-maxage=300")
			w.Header().Set("Cache-Tag", "catalog, home")
		}
		_, _ = fmt.Fprintf(w, "service %s %d", r.URL.Path, calls.Load())
	}))
	defer up.Close()
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = fmt.Fprintf(w, "other origin %s cookie=%q", r.URL.Path, r.Header.Get("Cookie"))
	}))
	defer other.Close()
	cond := func(attr, op, value string) rules.Groups {
		return rules.Groups{{{ID: "c", Attr: attr, Op: op, Value: value}}}
	}
	router, err := cdn.Compile([]cdn.Redirect{{Source: "/old-pricing", Destination: "/pricing", Status: 308}}, []cdn.Rule{
		{ID: "h", Name: "Frame", Conditions: cond("path", "starts", "/"), Actions: []cdn.Action{{Action: "response_header", Params: map[string]string{"name": "X-Frame-Options", "value": "DENY"}}}},
		{ID: "b", Name: "Blog", Conditions: cond("path", "eq", "/blog/:slug"), Actions: []cdn.Action{
			{Action: "request_header", Params: map[string]string{"name": "X-From", "value": "edge"}},
			{Action: "rewrite", Params: map[string]string{"to": "/articles/:slug"}}}},
		{ID: "g", Name: "Gone", Conditions: cond("path", "eq", "/gone"), Actions: []cdn.Action{{Action: "status", Params: map[string]string{"code": "410"}}}},
		{ID: "x", Name: "Docs elsewhere", Conditions: cond("path", "starts", "/ext"), Actions: []cdn.Action{{Action: "rewrite", Params: map[string]string{"to": other.URL + "/docs"}}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	cache := cdn.NewCache(8 << 20)
	rt := route("a.example.org", up.Listener.Addr().String())
	rt.Env = edge.NewEnvConfig(rt.ServiceEnvID, map[string]any{"cdn": &edge.CdnPolicy{Router: router}})
	r := newRig(t, []edge.Route{rt}, func(h *edge.Handler) {
		h.Redirects, h.Routing, h.Cache = edge.RedirectStage{}, &edge.RoutingStage{AllowPrivateRewrites: true}, &edge.CacheStage{Cache: cache}
	})

	if a, _ := r.do("a.example.org", "GET", "/old-pricing?ref=x", nil); a.StatusCode != 308 || a.Header.Get("Location") != "/pricing?ref=x" {
		t.Fatalf("redirect: %d %v", a.StatusCode, a.Header)
	}
	a, body := r.do("a.example.org", "GET", "/blog/Hello", nil)
	if a.StatusCode != 200 || body != "service /articles/Hello 1" || lastHeader != "edge" || a.Header.Get("X-Frame-Options") != "DENY" {
		t.Fatalf("rewrite: %d %q %q %v", a.StatusCode, body, lastHeader, a.Header)
	}
	if a, _ := r.do("a.example.org", "GET", "/gone", nil); a.StatusCode != 410 {
		t.Fatalf("status: %d", a.StatusCode)
	}
	if a, body := r.do("a.example.org", "GET", "/ext", map[string]string{"Cookie": "session=secret"}); a.StatusCode != 200 || body != `other origin /docs cookie=""` {
		t.Fatalf("external rewrite: %d %q", a.StatusCode, body)
	}

	// The cache keeps what the service allows, without its Cache-Tag, and serves it again with the rule's header.
	before := calls.Load()
	a, first := r.do("a.example.org", "GET", "/cached", nil)
	if a.Header.Get("X-Transform-Cache") != "MISS" || a.Header.Get("Cache-Tag") != "" {
		t.Fatalf("miss: %v", a.Header)
	}
	a, again := r.do("a.example.org", "GET", "/cached", nil)
	if again != first || calls.Load() != before+1 || a.Header.Get("X-Transform-Cache") != "HIT" || a.Header.Get("Age") == "" || a.Header.Get("X-Frame-Options") != "DENY" {
		t.Fatalf("hit: %q %q %d %v", first, again, calls.Load()-before, a.Header)
	}
	if a, _ := r.do("a.example.org", "GET", "/cached", map[string]string{"Authorization": "Bearer x"}); a.Header.Get("X-Transform-Cache") == "HIT" {
		t.Fatal("a request with credentials was served from the cache")
	}
	if n := cache.Purge(rt.ServiceEnvID, "tag", []string{"home"}); n != 1 {
		t.Fatalf("purged %d", n)
	}
	if a, _ := r.do("a.example.org", "GET", "/cached", nil); a.Header.Get("X-Transform-Cache") != "MISS" {
		t.Fatal("served after a purge")
	}
	_ = lastPath
}
