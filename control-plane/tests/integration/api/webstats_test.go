package api_test

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"transform-deploy/control-plane/internal/requestlog"
	"transform-deploy/control-plane/internal/webstats"
	"transform-deploy/control-plane/tests/support"
)

const chromeMac = "Mozilla/5.0 (Macintosh; Intel Mac OS X 14_0) AppleWebKit/537.36 Chrome/120 Safari/537.36"
const safariPhone = "Mozilla/5.0 (iPhone; CPU iPhone OS 17_0 like Mac OS X) AppleWebKit/605.1.15 Mobile/15E148 Safari/604.1"

// Analytics counts page views from the request log with the dashboard's rules; Speed Insights reads what the routers'
// beacon reported. Both are off until an admin on a plan that has them turns them on.
func TestWebAnalyticsAndSpeedInsights(t *testing.T) {
	w := newWorld(t)
	se := support.SeedServiceEnv(t, w.app, w.alphaProject, "web", "production")
	base := fmt.Sprintf("/api/v1/orgs/alpha/service-envs/%s", se)
	if r := w.viewer.Do("GET", base+"/analytics/config", nil); r.Status != 200 || r.Body != `{"enabled":false,"since":null}`+"\n" {
		t.Fatalf("default: %d %s", r.Status, r.Body)
	}
	if r := w.viewer.Do("GET", base+"/analytics", nil); r.Status != 409 || !strings.Contains(r.Body, "Web Analytics is off for this service.") {
		t.Fatalf("off: %d %s", r.Status, r.Body)
	}
	if r := w.admin.Do("PUT", base+"/analytics/config", map[string]bool{"enabled": true}); r.Status != 402 || !strings.Contains(r.Body, "Web Analytics is part of Pro.") {
		t.Fatalf("hobby: %d %s", r.Status, r.Body)
	}
	support.SetPlan(t, w.app, "alpha", "team")
	if r := w.dev.Do("PUT", base+"/analytics/config", map[string]bool{"enabled": true}); r.Status != 403 {
		t.Fatalf("developer: %d", r.Status)
	}
	for _, kind := range []string{"analytics", "insights"} {
		if r := w.admin.Do("PUT", base+"/"+kind+"/config", map[string]bool{"enabled": true}); r.Status != 200 || !strings.Contains(r.Body, `"enabled":true`) || strings.Contains(r.Body, `"since":null`) {
			t.Fatalf("%s on: %d %s", kind, r.Status, r.Body)
		}
	}

	// As if they had been on for two days.
	if _, err := w.app.Store.Pool.Exec(context.Background(), `update web_stats set analytics_since = now() - interval '2 days', insights_since = now() - interval '2 days'`); err != nil {
		t.Fatal(err)
	}
	token := addEdge(t, w.app, "edge-w")
	now := time.Now()
	rec := func(ip, ua, path string, status int, ref, utm string, at time.Time) requestlog.Record {
		return requestlog.Record{TS: at.UnixMilli(), ServiceEnvID: se, Host: "www.example.org", Path: path, Route: path, Method: "GET", Status: status,
			IP: ip, UA: ua, Referrer: ref, UTMSource: utm, Country: "US", W: 1}
	}
	recs := []requestlog.Record{
		rec("198.51.100.1", chromeMac, "/", 200, "https://www.google.com/", "", now.Add(-time.Hour)),
		rec("198.51.100.1", chromeMac, "/pricing", 200, "", "", now.Add(-time.Hour)),
		rec("198.51.100.2", safariPhone, "/", 200, "", "newsletter", now.Add(-time.Hour)),
		rec("198.51.100.3", chromeMac, "/app.js", 200, "", "", now.Add(-time.Hour)),  // a file
		rec("198.51.100.4", chromeMac, "/missing", 404, "", "", now.Add(-time.Hour)), // failed
		rec("198.51.100.5", "curl/8.4", "/", 200, "", "", now.Add(-time.Hour)),       // not a browser
		rec("198.51.100.6", chromeMac, "/", 200, "", "", now.Add(-10*24*time.Hour)),  // before it was turned on
	}
	bot := rec("192.0.2.9", "Googlebot", "/", 200, "", "", now.Add(-time.Hour))
	bot.BotName = "Googlebot"
	if r := postRecords(w.app, token, append(recs, bot)...); r.Status != 200 {
		t.Fatalf("records: %d %s", r.Status, r.Body)
	}
	type rowList []struct {
		Key      string
		Visitors int64
	}
	var an struct {
		Totals struct {
			Visitors   int64
			PageViews  int64   `json:"page_views"`
			BounceRate float64 `json:"bounce_rate"`
		}
		Series []map[string]any
		Rows   map[string]rowList
	}
	r := w.viewer.Do("GET", base+"/analytics", nil)
	r.JSON(&an)
	if r.Status != 200 || an.Totals.Visitors != 2 || an.Totals.PageViews != 3 || an.Totals.BounceRate != 0.5 || len(an.Series) == 0 {
		t.Fatalf("totals: %d %s", r.Status, r.Body)
	}
	if an.Rows["page"][0].Key != "/" || an.Rows["page"][0].Visitors != 2 || an.Rows["referrer"][0].Key != "Direct" ||
		an.Rows["referrer"][1].Key != "google.com" || len(an.Rows["utm_source"]) != 1 || an.Rows["utm_source"][0].Key != "newsletter" ||
		an.Rows["device"][0].Key != "Desktop" || an.Rows["os"][0].Key != "iOS" || an.Rows["browser"][0].Key != "Chrome" {
		t.Fatalf("rows: %s", r.Body)
	}
	w.viewer.Do("GET", base+"/analytics?filter=device:Mobile", nil).JSON(&an)
	if an.Totals.Visitors != 1 || an.Totals.PageViews != 1 {
		t.Fatalf("filtered: %+v", an.Totals)
	}

	// Speed Insights: a router reports what the beacon measured.
	vit := func(path, device string, lcp float64) webstats.Vital {
		return webstats.Vital{ServiceEnvID: se, TS: now.Add(-time.Hour).UnixMilli(), Route: path, Path: path, Country: "US", Device: device, Nav: "hard",
			Values: map[string]float64{"lcp": lcp, "cls": 0.01, "fcp": 900, "ttfb": 300}}
	}
	batch := webstats.Batch{Vitals: []webstats.Vital{vit("/", "desktop", 1200), vit("/", "desktop", 2000), vit("/pricing", "desktop", 4500), vit("/", "mobile", 3000)}}
	if r := w.app.Anonymous("POST", "/internal/edge/vitals", batch, "Authorization", "Bearer "+token); r.Status != 200 || !strings.Contains(r.Body, `"stored":4`) {
		t.Fatalf("vitals: %d %s", r.Status, r.Body)
	}
	var in struct {
		Samples int64
		Metrics []struct {
			ID    string
			Value float64
			Score float64
		}
		Routes []struct {
			Key     string
			Samples int64
		}
	}
	r = w.viewer.Do("GET", base+"/insights?metric=lcp&pct=75", nil)
	r.JSON(&in)
	if r.Status != 200 || in.Samples != 3 || len(in.Metrics) != 6 || in.Routes[0].Key != "/" || in.Routes[0].Samples != 2 {
		t.Fatalf("insights: %d %s", r.Status, r.Body)
	}
	for _, m := range in.Metrics {
		if m.ID == "lcp" && m.Value != 4500 {
			t.Fatalf("lcp p75: %+v", m)
		}
	}
	if r := w.viewer.Do("GET", base+"/insights?device=mobile", nil); r.Status != 200 || !strings.Contains(r.Body, `"samples":1`) {
		t.Fatalf("mobile: %d %s", r.Status, r.Body)
	}
	if r := w.viewer.Do("GET", base+"/insights?pct=50", nil); r.Status != 400 {
		t.Fatalf("bad pct: %d", r.Status)
	}
}
