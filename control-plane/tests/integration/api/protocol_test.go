package api_test

import (
	"encoding/json"
	"strings"
	"testing"

	"transform-deploy/control-plane/tests/support"
)

func TestErrorsAreProblemJSON(t *testing.T) {
	w := newWorld(t)
	r := w.owner.Do("GET", "/api/v1/orgs/nope", nil, "X-Request-Id", "req-12345678")
	if got := r.Header.Get("Content-Type"); got != "application/problem+json" {
		t.Fatalf("content type %q", got)
	}
	var p struct {
		Type      string `json:"type"`
		Title     string `json:"title"`
		Status    int    `json:"status"`
		Code      string `json:"code"`
		RequestID string `json:"request_id"`
	}
	r.JSON(&p)
	if p.Type != "about:blank" || p.Title == "" || p.Status != 404 || p.Code != "org_not_found" {
		t.Fatalf("%+v", p)
	}
	if p.RequestID != "req-12345678" || r.Header.Get("X-Request-Id") != "req-12345678" {
		t.Fatalf("request id not echoed: body=%q header=%q", p.RequestID, r.Header.Get("X-Request-Id"))
	}
}

func TestRequestIDsAreGeneratedAndSanitised(t *testing.T) {
	app := support.StartApp(t)
	for name, in := range map[string]string{
		"absent":     "",
		"too short":  "abc",
		"non-ascii":  "abcdefgh-é-ünïcode",
		"slashes":    "../../etc/passwd-0000",
		"has spaces": "abc def ghi jkl",
		"too long":   strings.Repeat("a", 200),
	} {
		t.Run(name, func(t *testing.T) {
			var r *support.Reply
			if in == "" {
				r = app.Anonymous("GET", "/healthz", nil)
			} else {
				r = app.Anonymous("GET", "/healthz", nil, "X-Request-Id", in)
			}
			got := r.Header.Get("X-Request-Id")
			if len(got) < 8 || len(got) > 64 || got == in || strings.ContainsAny(got, " \r\n") {
				t.Fatalf("request id %q", got)
			}
		})
	}
}

func TestMalformedRequests(t *testing.T) {
	w := newWorld(t)
	post := func(body string, headers ...string) *support.Reply {
		return w.owner.Do("POST", "/api/v1/orgs", body, headers...)
	}
	for name, tc := range map[string]struct {
		r    *support.Reply
		want int
	}{
		"not json":           {post("{nope"), 400},
		"empty body":         {post(""), 400},
		"json array":         {post("[]"), 400},
		"wrong content type": {post(`{"slug":"abc","name":"x"}`, "Content-Type", "text/plain"), 400},
		"unknown route":      {w.owner.Do("GET", "/api/v1/nothing", nil), 404},
		"unknown org route":  {w.owner.Do("GET", "/api/v1/orgs/alpha/nothing", nil), 404},
		"method not allowed": {w.owner.Do("PUT", "/api/v1/orgs", nil), 405},
		"delete on a list":   {w.owner.Do("DELETE", "/api/v1/orgs/alpha", nil), 405},
		"bad project id":     {w.owner.Do("GET", "/api/v1/orgs/alpha/projects/xyz", nil), 400},
		"bad slug in path":   {w.owner.Do("GET", "/api/v1/orgs/Alpha", nil), 400},
		"huge body":          {post(`{"slug":"abc","name":"` + strings.Repeat("x", 2<<20) + `"}`), 413},
	} {
		t.Run(name, func(t *testing.T) {
			if tc.r.Status != tc.want {
				t.Fatalf("got %d %.200s, want %d", tc.r.Status, tc.r.Body, tc.want)
			}
			if !strings.HasPrefix(tc.r.Header.Get("Content-Type"), "application/problem+json") {
				t.Fatalf("not problem+json: %q", tc.r.Header.Get("Content-Type"))
			}
			var p map[string]any
			if err := json.Unmarshal([]byte(tc.r.Body), &p); err != nil || p["code"] == nil {
				t.Fatalf("no problem body: %s", tc.r.Body)
			}
		})
	}
	var n int
	_ = w.app.Store.Pool.QueryRow(t.Context(), `select count(*) from orgs where slug in ('abc','extra')`).Scan(&n)
	if n != 0 {
		t.Fatalf("malformed requests created %d orgs", n)
	}
}

func TestAPIResponsesAreNotCacheable(t *testing.T) {
	w := newWorld(t)
	for _, r := range []*support.Reply{
		w.owner.Do("GET", "/api/v1/me", nil),
		w.owner.Do("GET", "/api/v1/orgs/nope", nil),
		w.app.Anonymous("GET", "/api/v1/me", nil),
	} {
		if r.Header.Get("Cache-Control") != "no-store" {
			t.Errorf("status %d: Cache-Control %q", r.Status, r.Header.Get("Cache-Control"))
		}
		if r.Header.Get("X-Content-Type-Options") != "nosniff" {
			t.Errorf("status %d: missing nosniff", r.Status)
		}
	}
}
