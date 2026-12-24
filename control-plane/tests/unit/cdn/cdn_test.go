package cdn_test

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"transform-deploy/control-plane/internal/cdn"
	"transform-deploy/control-plane/internal/rules"
)

func TestChecksUseTheDashboardsSentences(t *testing.T) {
	for _, tc := range []struct {
		r    cdn.Redirect
		want string
	}{
		{cdn.Redirect{Source: "/a", Destination: "/b", Status: 308}, ""},
		{cdn.Redirect{Source: "a", Destination: "/b", Status: 308}, "The source must be a path starting with /"},
		{cdn.Redirect{Source: "/a", Destination: "ftp://b", Status: 308}, "The destination must be a path"},
		{cdn.Redirect{Source: "/a", Destination: "/b", Status: 303}, "The status must be 301, 302, 307 or 308."},
		{cdn.Redirect{Source: "/a", Destination: "/a", Status: 301}, "A redirect cannot point at itself."},
	} {
		if got := cdn.RedirectError(tc.r); (tc.want == "") != (got == "") || !strings.Contains(got, tc.want) {
			t.Errorf("%+v: %q", tc.r, got)
		}
	}
	rule := func(actions ...cdn.Action) cdn.Rule {
		return cdn.Rule{Name: "R", Conditions: rules.Groups{{{ID: "c", Attr: "path", Op: "starts", Value: "/"}}}, Actions: actions}
	}
	for _, tc := range []struct {
		r    cdn.Rule
		want string
	}{
		{rule(cdn.Action{Action: "rewrite", Params: map[string]string{"to": "/x"}}), ""},
		{rule(), "Add at least one action."},
		{rule(cdn.Action{Action: "rewrite", Params: map[string]string{}}), "Rewrite: to is required."},
		{rule(cdn.Action{Action: "redirect", Params: map[string]string{"to": "/x", "status": "303"}}), "Redirect: the status must be 301, 302, 307 or 308."},
		{rule(cdn.Action{Action: "status", Params: map[string]string{"code": "99"}}), "Set Status Code: use a code from 100 to 599."},
		{rule(cdn.Action{Action: "response_header", Params: map[string]string{"name": "Bad Header", "value": "x"}}), "Header names use letters, numbers and hyphens."},
		{cdn.Rule{Name: " ", Actions: []cdn.Action{{Action: "status", Params: map[string]string{"code": "404"}}}}, "Give the rule a name."},
	} {
		if got := cdn.RuleError(tc.r); (tc.want == "") != (got == "") || !strings.Contains(got, tc.want) {
			t.Errorf("%+v: %q", tc.r, got)
		}
	}
	if cdn.PurgeError("path", []string{"no-slash"}) != "Paths start with /." || cdn.PurgeError("tag", nil) != "Enter at least one cache tag." ||
		cdn.PurgeError("all", nil) != "" || len(cdn.SplitList([]string{"a, b", "a", " "})) != 2 {
		t.Fatal("purges")
	}
}

func TestRedirectsAndRoutingRules(t *testing.T) {
	cond := func(attr, op, value string) rules.Groups {
		return rules.Groups{{{ID: "c", Attr: attr, Op: op, Value: value}}}
	}
	rt, err := cdn.Compile(
		[]cdn.Redirect{{Source: "/Old", Destination: "/new", Status: 308}, {Source: "/Exact", Destination: "/e", Status: 301, CaseSensitive: true}},
		[]cdn.Rule{
			{ID: "h", Name: "Headers", Conditions: cond("path", "starts", "/"), Actions: []cdn.Action{{Action: "response_header", Params: map[string]string{"name": "X-Frame-Options", "value": "DENY"}}}},
			{ID: "b", Name: "Blog", Conditions: cond("path", "eq", "/blog/:slug"), Actions: []cdn.Action{
				{Action: "request_header", Params: map[string]string{"name": "X-From", "value": "edge"}},
				{Action: "rewrite", Params: map[string]string{"to": "/articles/:slug"}}}},
			{ID: "never", Name: "After rewrite", Conditions: cond("path", "starts", "/"), Actions: []cdn.Action{{Action: "status", Params: map[string]string{"code": "418"}}}},
		})
	if err != nil {
		t.Fatal(err)
	}
	if r, ok := rt.Redirect("/old"); !ok || r.Destination != "/new" {
		t.Fatal("case-insensitive redirect")
	}
	if _, ok := rt.Redirect("/exact"); ok {
		t.Fatal("a case-sensitive redirect matched another case")
	}
	if r, ok := rt.Redirect("/Exact"); !ok || r.Status != 301 {
		t.Fatal("case-sensitive redirect")
	}
	out := rt.Route(cdn.Request{Path: "/Blog/Hello-World", Method: "GET"})
	if out.Rewrite != "/articles/Hello-World" || len(out.ResponseHeaders) != 1 || len(out.RequestHeaders) != 1 || out.Status != 0 ||
		strings.Join(out.Rules, ",") != "Headers,Blog" {
		t.Fatalf("%+v", out)
	}
	if out := rt.Route(cdn.Request{Path: "/other"}); out.Status != 418 || !out.Ended() {
		t.Fatalf("%+v", out)
	}
}

func TestTheEdgeCacheKeepsWhatSharedCachesMayKeep(t *testing.T) {
	h := func(kv ...string) http.Header {
		out := http.Header{}
		for i := 0; i+1 < len(kv); i += 2 {
			out.Add(kv[i], kv[i+1])
		}
		return out
	}
	for _, tc := range []struct {
		status int
		h      http.Header
		ttl    time.Duration
	}{
		{200, h("Cache-Control", "public, s-maxage=60"), time.Minute},
		{200, h("CDN-Cache-Control", "max-age=30", "Cache-Control", "no-store"), 30 * time.Second},
		{200, h("Cache-Control", "max-age=60"), 0},
		{200, h("Cache-Control", "private, s-maxage=60"), 0},
		{200, h("Cache-Control", "s-maxage=60", "Set-Cookie", "a=b"), 0},
		{200, h("Cache-Control", "s-maxage=60", "Vary", "Cookie"), 0},
		{200, h("Cache-Control", "s-maxage=60", "Vary", "Accept-Encoding"), time.Minute},
		{404, h("Cache-Control", "s-maxage=60"), 0},
	} {
		ttl, ok := cdn.Storable(tc.status, tc.h)
		if ttl != tc.ttl || ok != (tc.ttl > 0) {
			t.Errorf("%d %v: %v %v", tc.status, tc.h, ttl, ok)
		}
	}
	c := cdn.NewCache(1 << 20)
	env, other := uuid.New(), uuid.New()
	now := time.Now()
	put := func(e uuid.UUID, path string, tags ...string) string {
		k := cdn.Key(e, "a.example.org", path, "")
		c.Put(k, &cdn.Entry{Status: 200, Body: []byte(path), Stored: now, Expires: now.Add(time.Minute), Tags: tags, Env: e, Path: path})
		return k
	}
	a, b, d, o := put(env, "/a", "catalog"), put(env, "/docs/1"), put(env, "/docs/2"), put(other, "/a", "catalog")
	if _, ok := c.Get(a, now.Add(2*time.Minute)); ok {
		t.Fatal("an expired entry was served")
	}
	a = put(env, "/a", "catalog")
	if n := c.Purge(env, "tag", []string{"catalog"}); n != 1 {
		t.Fatalf("tag purge removed %d", n)
	}
	if _, ok := c.Get(o, now); !ok {
		t.Fatal("a purge reached another service")
	}
	if n := c.Purge(env, "path", []string{"/docs/"}); n != 2 {
		t.Fatalf("path purge removed %d", n)
	}
	for _, k := range []string{a, b, d} {
		if _, ok := c.Get(k, now); ok {
			t.Fatal("purged entry served")
		}
	}
	// Bounded: the least recently used goes first.
	small := cdn.NewCache(64 << 10)
	for i := range 100 {
		k := cdn.Key(env, "h", "/"+strings.Repeat("x", i), "")
		small.Put(k, &cdn.Entry{Status: 200, Body: make([]byte, 4<<10), Stored: now, Expires: now.Add(time.Hour), Env: env})
	}
	if small.Len() >= 20 {
		t.Fatalf("%d entries in a 64 KiB cache", small.Len())
	}
	if len(cdn.Tags(h("Cache-Tag", "a, b", "Cache-Tag", "c"))) != 3 {
		t.Fatal("tags")
	}
}
