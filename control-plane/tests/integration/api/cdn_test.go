package api_test

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"transform-deploy/control-plane/internal/requestlog"
	"transform-deploy/control-plane/tests/support"
)

type redirectList struct {
	Items []struct {
		ID, Source, Destination string
		Status                  int
		CaseSensitive           bool `json:"case_sensitive"`
	}
	Limit int
}

// Redirects: the plan's count, duplicates (by case unless case-sensitive), all-or-nothing imports; what the routers
// load follows at once.
func TestRedirects(t *testing.T) {
	w := newWorld(t)
	se := support.SeedServiceEnv(t, w.app, w.alphaProject, "api", "production")
	base := fmt.Sprintf("/api/v1/orgs/alpha/service-envs/%s/cdn/redirects", se)
	if r := w.dev.Do("POST", base, map[string]any{"source": "/old", "destination": "/new"}); r.Status != 409 || !strings.Contains(r.Body, "Redirects are part of Pro.") {
		t.Fatalf("hobby: %d %s", r.Status, r.Body)
	}
	support.SetPlan(t, w.app, "alpha", "team")
	if r := w.viewer.Do("POST", base, map[string]any{"source": "/old", "destination": "/new"}); r.Status != 403 {
		t.Fatalf("viewer: %d", r.Status)
	}
	if r := w.dev.Do("POST", base, map[string]any{"source": "old", "destination": "/new"}); r.Status != 400 || !strings.Contains(r.Body, "The source must be a path") {
		t.Fatalf("bad source: %d %s", r.Status, r.Body)
	}
	r := w.dev.Do("POST", base, map[string]any{"source": "/Old", "destination": "/new"})
	if r.Status != 201 || !strings.Contains(r.Body, `"status":308`) {
		t.Fatalf("create: %d %s", r.Status, r.Body)
	}
	if r := w.dev.Do("POST", base, map[string]any{"source": "/old", "destination": "/x", "status": 301}); r.Status != 409 || !strings.Contains(r.Body, "/old already has a redirect.") {
		t.Fatalf("duplicate: %d %s", r.Status, r.Body)
	}
	r = w.dev.Do("POST", base+"/import", map[string]any{"items": []map[string]any{
		{"source": "/a", "destination": "/b"}, {"source": "/OLD", "destination": "/c"}, {"source": "/a", "destination": "/d"},
		{"source": "/Case", "destination": "/e", "case_sensitive": true}}})
	if r.Status != 201 || r.Body != `{"added":2,"skipped":2}`+"\n" {
		t.Fatalf("import: %d %s", r.Status, r.Body)
	}
	if r := w.dev.Do("POST", base+"/import", map[string]any{"items": []map[string]any{{"source": "/z", "destination": "/y"}, {"source": "bad", "destination": "/y"}}}); r.Status != 400 ||
		!strings.Contains(r.Body, "Redirect 2:") {
		t.Fatalf("bad import: %d %s", r.Status, r.Body)
	}
	var list redirectList
	w.viewer.Do("GET", base, nil).JSON(&list)
	if len(list.Items) != 3 || list.Limit != 1000 || list.Items[0].Source != "/Old" {
		t.Fatalf("%+v", list)
	}
	id := list.Items[0].ID
	if r := w.dev.Do("PUT", base+"/"+id, map[string]any{"source": "/case", "destination": "/q", "status": 302}); r.Status != 200 {
		t.Fatalf("update: %d %s", r.Status, r.Body)
	}
	if r := w.dev.Do("PUT", base+"/"+list.Items[1].ID, map[string]any{"source": "/CASE", "destination": "/q"}); r.Status != 409 {
		t.Fatalf("update onto another: %d %s", r.Status, r.Body)
	}
	if r := w.dev.Do("DELETE", base+"/nope", nil); r.Status != 404 {
		t.Fatalf("garbage: %d", r.Status)
	}
	if r := w.dev.Do("DELETE", base+"/"+id, nil); r.Status != 204 {
		t.Fatalf("delete: %d", r.Status)
	}
	rows, err := w.app.Store.ListCdnConfigs(context.Background())
	if err != nil || len(rows) != 1 || strings.Count(string(rows[0].Redirects), `"source"`) != 2 {
		t.Fatalf("what the routers load: %v %+v", err, rows)
	}
}

type ruleList struct {
	Items []struct {
		ID, Name string
		Enabled  bool
	}
	Limit int
}

func routingRule(name, path string) map[string]any {
	return map[string]any{"name": name, "conditions": [][]map[string]string{{{"id": "c", "attr": "path", "op": "starts", "value": path}}},
		"actions": []map[string]any{{"action": "response_header", "params": map[string]string{"name": "X-Frame-Options", "value": "DENY"}}}}
}

// Routing rules: order, the history's sentences, the plan's count; purges and the overview.
func TestRoutingRulesPurgesAndTheOverview(t *testing.T) {
	w := newWorld(t)
	se := support.SeedServiceEnv(t, w.app, w.alphaProject, "api", "production")
	base := fmt.Sprintf("/api/v1/orgs/alpha/service-envs/%s/cdn", se)
	bad := routingRule("Bad", "/")
	bad["actions"] = []map[string]any{{"action": "redirect", "params": map[string]string{"to": "/x", "status": "303"}}}
	if r := w.dev.Do("POST", base+"/routes", bad); r.Status != 400 || !strings.Contains(r.Body, "Redirect: the status must be 301, 302, 307 or 308.") {
		t.Fatalf("bad: %d %s", r.Status, r.Body)
	}
	var ids []string
	for _, n := range []string{"One", "Two", "Three"} {
		r := w.dev.Do("POST", base+"/routes", routingRule(n, "/"+strings.ToLower(n)))
		if r.Status != 201 {
			t.Fatalf("%s: %d %s", n, r.Status, r.Body)
		}
		var made struct{ ID string }
		r.JSON(&made)
		ids = append(ids, made.ID)
	}
	if r := w.dev.Do("PUT", base+"/routes/order", map[string]any{"ids": []string{ids[2], ids[0]}}); r.Status != 400 || !strings.Contains(r.Body, "exactly once") {
		t.Fatalf("partial order: %d %s", r.Status, r.Body)
	}
	var list ruleList
	r := w.dev.Do("PUT", base+"/routes/order", map[string]any{"ids": []string{ids[2], ids[0], ids[1]}})
	r.JSON(&list)
	if r.Status != 200 || list.Items[0].Name != "Three" || list.Items[2].Name != "Two" {
		t.Fatalf("order: %d %s", r.Status, r.Body)
	}
	off := routingRule("One", "/one")
	off["enabled"] = false
	if r := w.dev.Do("PUT", base+"/routes/"+ids[0], off); r.Status != 200 || !strings.Contains(r.Body, `"enabled":false`) {
		t.Fatalf("disable: %d %s", r.Status, r.Body)
	}
	if r := w.dev.Do("DELETE", base+"/routes/"+ids[1], nil); r.Status != 204 {
		t.Fatalf("delete: %d", r.Status)
	}
	w.viewer.Do("GET", base+"/routes", nil).JSON(&list)
	if len(list.Items) != 2 || list.Limit != 10 {
		t.Fatalf("%+v", list)
	}
	var hist struct {
		Items []struct{ Text, Actor string }
	}
	w.viewer.Do("GET", base+"/routes/history", nil).JSON(&hist)
	var texts []string
	for _, h := range hist.Items {
		texts = append(texts, h.Text)
	}
	if strings.Join(texts, "|") != "You deleted rule “Two”|You disabled rule “One”|You changed the order of the routing rules|You created rule “Three”|You created rule “Two”|You created rule “One”" {
		t.Fatalf("%v", texts)
	}
	if rows, _ := w.app.Store.ListCdnConfigs(context.Background()); len(rows) != 1 || strings.Count(string(rows[0].Routes), `"actions"`) != 1 {
		t.Fatalf("the routers load enabled rules only: %+v", rows)
	}

	// Purges.
	if r := w.dev.Do("POST", base+"/purge", map[string]any{"kind": "path", "paths": []string{"docs"}}); r.Status != 400 || !strings.Contains(r.Body, "Paths start with /.") {
		t.Fatalf("bad purge: %d %s", r.Status, r.Body)
	}
	if r := w.dev.Do("POST", base+"/purge", map[string]any{"kind": "all"}); r.Status != 400 || !strings.Contains(r.Body, "layer must be edge or origin") {
		t.Fatalf("no layer: %d %s", r.Status, r.Body)
	}
	if r := w.dev.Do("POST", base+"/purge", map[string]any{"kind": "tag", "tags": []string{"catalog, home", "catalog"}}); r.Status != 201 ||
		!strings.Contains(r.Body, `"targets":["catalog","home"]`) || !strings.Contains(r.Body, `"layer":"edge"`) {
		t.Fatalf("purge: %d %s", r.Status, r.Body)
	}
	if r := w.viewer.Do("GET", base+"/purges", nil); r.Status != 200 || strings.Count(r.Body, `"kind":"tag"`) != 1 {
		t.Fatalf("purges: %d %s", r.Status, r.Body)
	}

	// The overview reads the request log.
	token := addEdge(t, w.app, "edge-2")
	now := time.Now().Add(-time.Hour)
	rec := func(path, cache string, status int, bytes int64) requestlog.Record {
		return requestlog.Record{TS: now.UnixMilli(), ServiceEnvID: se, Host: "api.example.org", Path: path, Route: path, Method: "GET",
			Status: status, Cache: cache, BytesOut: bytes, TTFBMS: 30, MS: 40, W: 1}
	}
	if r := postRecords(w.app, token, rec("/app.js", "HIT", 200, 1000), rec("/app.js", "MISS", 200, 1000), rec("/", "BYPASS", 200, 10),
		rec("/api", "BYPASS", 503, 10)); r.Status != 200 {
		t.Fatalf("records: %d %s", r.Status, r.Body)
	}
	var sum struct {
		Routers  []struct{ Name string }
		Requests struct {
			Total     int64
			ErrorRate float64 `json:"error_rate"`
			Series    []int64
		}
		Caching struct {
			HitRate float64 `json:"hit_rate"`
			Hits    int64
		}
		Static struct {
			Requests, Bytes int64
			Top             []struct{ Path string }
		}
	}
	r = w.viewer.Do("GET", base+"/summary", nil)
	r.JSON(&sum)
	if r.Status != 200 || sum.Requests.Total != 4 || sum.Requests.ErrorRate != 0.25 || len(sum.Requests.Series) != 12 || sum.Caching.Hits != 1 ||
		sum.Static.Requests != 2 || sum.Static.Bytes != 2000 || len(sum.Static.Top) != 1 || sum.Static.Top[0].Path != "/app.js" ||
		len(sum.Routers) != 1 || sum.Routers[0].Name != "edge-2" {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
}
