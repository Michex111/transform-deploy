package api_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"

	"transform-deploy/control-plane/internal/entitlements"
	"transform-deploy/control-plane/internal/requestlog"
	"transform-deploy/control-plane/tests/support"
)

func postRecords(app *support.App, token string, recs ...requestlog.Record) *support.Reply {
	h := []string{}
	if token != "" {
		h = append(h, "Authorization", "Bearer "+token)
	}
	return app.Anonymous("POST", "/internal/edge/requests", requestlog.Batch{Records: recs}, h...)
}

type edgeSummary struct {
	From, To int64
	Step     int
	Total    int64
	Group    string
	Series   []struct {
		T                                                   int64
		Requests, S2xx, S3xx, S4xx, S5xx, Hit, Miss, Bypass int64
		BytesOut                                            int64 `json:"bytes_out"`
		BytesIn                                             int64 `json:"bytes_in"`
	}
	Groups []struct {
		Key       string
		Ref       *string
		ProjectID *string `json:"project_id"`
		Requests  int64
		Errors    int64
		Cached    int64
		BytesOut  int64   `json:"bytes_out"`
		P75MS     float64 `json:"p75_ms"`
		Series    []int64
	}
	Environments *[]string
}

// A router's records are believed no further than its token: the service environment must exist, and the organization
// and the router's name come from the control plane's own rows.
func TestRequestRecordsAreStoredForTheServiceThatServedThem(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	token := addEdge(t, w.app, "edge-7")
	se := support.SeedServiceEnv(t, w.app, w.alphaProject, "api", "production")
	now := time.Now()
	rec := requestlog.Record{TS: now.UnixMilli(), ServiceEnvID: se, Host: "Api.Example.org", Path: "/v1/orders/1", Route: "/v1/orders/:id",
		Method: "get", Status: 200, MS: 40, IP: "::ffff:198.51.100.9", Country: "gb", W: 3}
	if r := postRecords(w.app, "", rec); r.Status != 401 {
		t.Fatalf("no token: %d", r.Status)
	}
	if r := postRecords(w.app, "edg_not-a-real-token", rec); r.Status != 401 {
		t.Fatalf("a wrong token: %d", r.Status)
	}
	stranger := rec
	stranger.ServiceEnvID = uuid.New()
	old := rec
	old.TS = now.Add(-3 * 24 * time.Hour).UnixMilli()
	r := postRecords(w.app, token, rec, stranger, old)
	if r.Status != 200 || r.Body != "{\"refused\":2,\"stored\":1}\n" {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	var org uuid.UUID
	var host, method, router, ip, country string
	var wt int
	err := w.app.Store.Pool.QueryRow(ctx, `select org_id, host, method, router, host(ip), country, w from edge_requests`).
		Scan(&org, &host, &method, &router, &ip, &country, &wt)
	if err != nil {
		t.Fatal(err)
	}
	var alpha uuid.UUID
	_ = w.app.Store.Pool.QueryRow(ctx, `select id from orgs where slug = 'alpha'`).Scan(&alpha)
	if org != alpha || host != "api.example.org" || method != "GET" || router != "edge-7" || ip != "198.51.100.9" || country != "GB" || wt != 3 {
		t.Fatalf("%s %s %s %s %s %s %d", org, host, method, router, ip, country, wt)
	}
}

// The per-service summary is the dashboard's: 48 buckets of whole minutes, weights summed, groups by requests with a
// nearest-rank p75 and twelve slices of the range.
func TestTheEdgeSummaryAddsUpWhatWasServed(t *testing.T) {
	w := newWorld(t)
	token := addEdge(t, w.app, "edge-1")
	se := support.SeedServiceEnv(t, w.app, w.alphaProject, "api", "production")
	other := support.SeedServiceEnv(t, w.app, w.alphaProject, "worker", "production")
	to := time.Now().Truncate(time.Minute)
	from := to.Add(-48 * time.Minute) // one-minute steps
	at := func(min int) int64 { return from.Add(time.Duration(min)*time.Minute + 10*time.Second).UnixMilli() }
	recs := []requestlog.Record{
		{TS: at(0), ServiceEnvID: se, Path: "/a", Route: "/a", Status: 200, MS: 10, BytesOut: 100, Cache: "HIT", W: 2},
		{TS: at(0), ServiceEnvID: se, Path: "/a", Route: "/a", Status: 500, MS: 30, BytesOut: 10},
		{TS: at(47), ServiceEnvID: se, Path: "/b", Route: "/b", Status: 404, MS: 20, Cache: "MISS"},
		{TS: at(47), ServiceEnvID: se, Path: "/a", Route: "/a", Status: 302, MS: 40},
		// Another service and a request outside the range are not counted.
		{TS: at(10), ServiceEnvID: other, Path: "/x", Status: 200, MS: 5},
		{TS: from.Add(-time.Minute).UnixMilli(), ServiceEnvID: se, Path: "/old", Status: 200, MS: 5},
	}
	if r := postRecords(w.app, token, recs...); r.Status != 200 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	path := fmt.Sprintf("/api/v1/orgs/alpha/service-envs/%s/edge/summary?from=%d&to=%d&group=route", se, from.Unix(), to.Unix())
	r := w.viewer.Do("GET", path, nil)
	if r.Status != 200 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	var s edgeSummary
	r.JSON(&s)
	if s.Step != 60 || len(s.Series) != 48 || s.Total != 5 || s.Group != "route" {
		t.Fatalf("step %d, %d buckets, total %d", s.Step, len(s.Series), s.Total)
	}
	b0, b47 := s.Series[0], s.Series[47]
	if b0.T != from.Unix() || b0.Requests != 3 || b0.S2xx != 2 || b0.S5xx != 1 || b0.Hit != 2 || b0.Bypass != 1 || b0.BytesOut != 210 {
		t.Fatalf("first bucket: %+v", b0)
	}
	if b47.Requests != 2 || b47.S3xx != 1 || b47.S4xx != 1 || b47.Miss != 1 {
		t.Fatalf("last bucket: %+v", b47)
	}
	if len(s.Groups) != 2 || s.Groups[0].Key != "/a" || s.Groups[0].Requests != 4 || s.Groups[0].Errors != 1 || s.Groups[0].Cached != 2 ||
		s.Groups[0].P75MS != 40 || s.Groups[1].Key != "/b" || s.Groups[1].Requests != 1 {
		t.Fatalf("groups: %+v", s.Groups)
	}
	if g := s.Groups[0].Series; len(g) != 12 || g[0] != 3 || g[11] != 1 {
		t.Fatalf("twelve slices: %v", g)
	}

	// Bad input and other organizations.
	if r := w.viewer.Do("GET", fmt.Sprintf("/api/v1/orgs/alpha/service-envs/%s/edge/summary?from=%d&to=%d", se, to.Unix(), from.Unix()), nil); r.Status != 400 {
		t.Fatalf("to before from: %d", r.Status)
	}
	if r := w.viewer.Do("GET", fmt.Sprintf("/api/v1/orgs/alpha/service-envs/%s/edge/summary?group=nope", se), nil); r.Status != 400 {
		t.Fatalf("an unknown group: %d", r.Status)
	}
	if r := w.otherOwner.Do("GET", fmt.Sprintf("/api/v1/orgs/bravo/service-envs/%s/edge/summary", se), nil); r.Status != 404 {
		t.Fatalf("another organization's service: %d", r.Status)
	}
}

// The organization's summary covers the services in scope; grouped by service, each has a row (even without
// traffic) that names it and links to it.
func TestTheObservabilitySummaryCoversTheServicesInScope(t *testing.T) {
	w := newWorld(t)
	token := addEdge(t, w.app, "edge-1")
	api := support.SeedServiceEnv(t, w.app, w.alphaProject, "api", "production")
	stg := support.SeedServiceEnv(t, w.app, w.alphaProject, "api", "staging")
	quiet := support.SeedServiceEnv(t, w.app, w.alphaProject, "worker", "production")
	bravo := support.SeedServiceEnv(t, w.app, w.bravoProject, "api", "production")
	now := time.Now().UnixMilli()
	if r := postRecords(w.app, token,
		requestlog.Record{TS: now - 60000, ServiceEnvID: api, Path: "/", Status: 200, MS: 1, W: 5},
		requestlog.Record{TS: now - 60000, ServiceEnvID: stg, Path: "/", Status: 200, MS: 1, W: 2},
		requestlog.Record{TS: now - 60000, ServiceEnvID: bravo, Path: "/", Status: 200, MS: 1, W: 100},
	); r.Status != 200 {
		t.Fatal(r.Body)
	}
	read := func(q string) edgeSummary {
		t.Helper()
		r := w.viewer.Do("GET", "/api/v1/orgs/alpha/observability/summary?"+q, nil)
		if r.Status != 200 {
			t.Fatalf("%s: %d %s", q, r.Status, r.Body)
		}
		var s edgeSummary
		r.JSON(&s)
		return s
	}
	s := read("group=service")
	if s.Total != 7 || s.Environments == nil || fmt.Sprint(*s.Environments) != "[production staging]" {
		t.Fatalf("total %d, environments %v", s.Total, s.Environments)
	}
	rows := map[string]int64{}
	for _, g := range s.Groups {
		rows[g.Key] = g.Requests
		if g.Ref == nil || g.ProjectID == nil || *g.ProjectID != w.alphaProject.String() {
			t.Fatalf("a row without its service: %+v", g)
		}
		if g.Key == "worker · production" && *g.Ref != quiet.String() {
			t.Fatalf("ref: %+v", g)
		}
	}
	if len(rows) != 3 || rows["api · production"] != 5 || rows["api · staging"] != 2 || rows["worker · production"] != 0 {
		t.Fatalf("rows: %v", rows)
	}
	if s := read("env=staging&group=service"); s.Total != 2 || len(s.Groups) != 1 {
		t.Fatalf("one environment: %+v", s)
	}
	if s := read("service_env=" + api.String()); s.Total != 5 {
		t.Fatalf("one service: %d", s.Total)
	}
	// Another organization's service is not in scope even when named.
	if s := read("service_env=" + bravo.String()); s.Total != 0 {
		t.Fatalf("another organization's service: %d", s.Total)
	}
}

// Older days are thinned to a sample whose weights keep every service's hourly totals exact, and a day leaves when the
// plan's retention ends.
func TestOldDaysAreThinnedWithoutChangingTotalsAndExpireByPlan(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	se := support.SeedServiceEnv(t, w.app, w.alphaProject, "api", "production")
	var org uuid.UUID
	_ = w.app.Store.Pool.QueryRow(ctx, `select id from orgs where slug = 'alpha'`).Scan(&org)
	now := time.Now().UTC()
	store := requestlog.New(w.app.Store.Pool)
	store.Now = func() time.Time { return now.Add(-2 * 24 * time.Hour) } // let Append take a day that is now old
	day := now.Add(-2 * 24 * time.Hour).Truncate(24 * time.Hour).Add(time.Hour)
	var recs []requestlog.Stamped
	for i := range 1000 {
		recs = append(recs, requestlog.Stamped{OrgID: org, Record: requestlog.Record{TS: day.Add(time.Duration(i) * time.Second).UnixMilli(),
			ServiceEnvID: se, Path: "/", Status: 200 + 100*(i%4), MS: i, W: 1 + i%3}})
	}
	if n, _, err := store.Append(ctx, recs); err != nil || n != 1000 {
		t.Fatalf("%d %v", n, err)
	}
	total := func() (rows, weight int64) {
		_ = w.app.Store.Pool.QueryRow(ctx, `select count(*), coalesce(sum(w), 0) from edge_requests`).Scan(&rows, &weight)
		return
	}
	_, before := total()
	store.Now = nil
	keepAll := func(context.Context, uuid.UUID) (int, bool, error) { return 30, true, nil }
	rep, err := store.Maintain(ctx, keepAll, requestlog.Thinning{RawDays: 1, PerHour: 50})
	if err != nil {
		t.Fatal(err)
	}
	rows, after := total()
	if rep.Sampled != 1 || rows > 50*2 || after != before {
		t.Fatalf("sampled %d days, %d rows left, weight %d (was %d)", rep.Sampled, rows, after, before)
	}
	// A day is sampled once.
	if rep, err := store.Maintain(ctx, keepAll, requestlog.Thinning{RawDays: 1, PerHour: 10}); err != nil || rep.Sampled != 0 {
		t.Fatalf("%+v %v", rep, err)
	}
	// Hobby keeps three days of observability; a plan that keeps one day lets the day go, and the empty partition is dropped.
	rep, err = store.Maintain(ctx, requestlog.PlanRetention(entitlements.StoreSource{Q: w.app.Store.Queries}), requestlog.Thinning{})
	if err != nil || rep.Deleted != 0 {
		t.Fatalf("hobby: %+v %v", rep, err)
	}
	keepOne := func(context.Context, uuid.UUID) (int, bool, error) { return 1, true, nil }
	rep, err = store.Maintain(ctx, keepOne, requestlog.Thinning{})
	if err != nil || rep.Deleted == 0 || rep.Dropped != 1 {
		t.Fatalf("one day: %+v %v", rep, err)
	}
	if rows, _ := total(); rows != 0 {
		t.Fatalf("%d rows left", rows)
	}
}
