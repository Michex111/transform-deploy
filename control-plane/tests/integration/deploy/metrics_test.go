package deploy_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	pb "transform-deploy/control-plane/gen/deployer/v1"
	"transform-deploy/control-plane/internal/agentgw"
	"transform-deploy/control-plane/internal/config"
	"transform-deploy/control-plane/internal/edge"
	"transform-deploy/control-plane/internal/entitlements"
	"transform-deploy/control-plane/internal/metricstore"
)

const ingestToken = "an-edge-ingest-token-for-tests"

type metricPoint = []*float64

type metricSeries struct {
	Name   string        `json:"name"`
	Unit   string        `json:"unit"`
	Points []metricPoint `json:"points"`
}

type metricAnswer struct {
	From, To          int64
	StepSeconds       int `json:"step_seconds"`
	ResolutionSeconds int `json:"resolution_seconds"`
	Series            []metricSeries
}

func (m metricAnswer) get(t *testing.T, name string) metricSeries {
	t.Helper()
	for _, s := range m.Series {
		if s.Name == name {
			return s
		}
	}
	t.Fatalf("no series %s in %v", name, m.Series)
	return metricSeries{}
}

// values are the non-null values of a series, in order.
func (s metricSeries) values() []float64 {
	var out []float64
	for _, p := range s.Points {
		if p[1] != nil {
			out = append(out, *p[1])
		}
	}
	return out
}

func near(a, b float64) bool { return math.Abs(a-b) < 1e-6*math.Max(1, math.Abs(b)) }

func (w *world) metrics(who *actor, id uuid.UUID, query string) (metricAnswer, int, string) {
	w.t.Helper()
	r := who.Do("GET", "/api/v1/orgs/acme/service-envs/"+id.String()+"/metrics?"+query, nil)
	var out metricAnswer
	if r.Status == 200 {
		if err := json.Unmarshal([]byte(r.Body), &out); err != nil {
			w.t.Fatalf("%v: %s", err, r.Body)
		}
	}
	return out, r.Status, r.Body
}

// running puts the api service on a host and returns its service environment.
func (w *world) runningAPI() (*host, uuid.UUID) {
	w.t.Helper()
	h := w.addHost("host-1", capacity(8, 16384))
	_, _ = w.pushHead(zero)
	w.giveAPISecrets()
	w.finishBuild(w.lastBuild("api").ID)
	h.succeed(h.next())
	w.waitStatus(w.lastDeployment("api").ID, "succeeded")
	return h, w.serviceEnv("api").ID
}

func TestAHostsReportBecomesTheServicesSamplesAndNothingElses(t *testing.T) {
	w := newWorld(t)
	h, se := w.runningAPI()
	h2 := w.addHost("host-2", capacity(8, 16384))
	app := agentgw.AppName(se)
	report := &pb.Metrics{Host: &pb.HostMetrics{CpuPct: 5}, Containers: []*pb.ContainerMetrics{
		{App: app, CpuPct: 42.5, MemBytes: 100 << 20, MemLimit: 256 << 20, NetRx: 1000, NetTx: 2000, Restarts: 2},
		{App: "nginx", CpuPct: 99, MemBytes: 1},          // not a service
		{App: "s-0123456789ab", CpuPct: 99, MemBytes: 1}, // a service that is not here
	}}
	h2.Agent.Reply("", report) // the wrong host names the first one's service
	h.Agent.Reply("", report)
	eventually(t, 10*time.Second, "the sample", func() bool {
		return w.count(`select count(*) from service_metrics where service_env_id = $1`, se) >= 1
	})
	time.Sleep(200 * time.Millisecond)
	if n := w.count(`select count(*) from service_metrics`); n != 1 {
		t.Fatalf("%d samples stored, want only the real service on its own host", n)
	}
	var cpu float64
	var mem, lim, rx, restarts int64
	var org uuid.UUID
	w.q(`select cpu_avg, mem_avg, mem_limit, net_rx, restarts, org_id from service_metrics`).scan(&cpu, &mem, &lim, &rx, &restarts, &org)
	if cpu != 42.5 || mem != 100<<20 || lim != 256<<20 || rx != 1000 || restarts != 2 || org != w.org.ID {
		t.Fatalf("%v %d %d %d %d %s", cpu, mem, lim, rx, restarts, org)
	}
}

func TestSeriesAreReadBackWithRatesGapsAndCounterResets(t *testing.T) {
	w := newWorld(t)
	_, se := w.runningAPI()
	ctx := context.Background()
	store := w.app.App.MetricStore
	t0 := time.Now().UTC().Truncate(time.Minute).Add(-30 * time.Minute)
	sample := func(inst int32, at time.Duration, cpu float64, mem, rx, tx uint64, restarts uint32) metricstore.Sample {
		return metricstore.Sample{ServiceEnvID: se, OrgID: w.org.ID, Instance: inst, TS: t0.Add(at), CPU: cpu, Mem: mem, MemLimit: 512, NetRx: rx, NetTx: tx, Restarts: restarts}
	}
	must(t, store.AppendSamples(ctx, []metricstore.Sample{
		// Instance 0: steady, then the container restarts (counters start over) and its restart count rises.
		sample(0, 0, 10, 100, 1000, 0, 0),
		sample(0, 10*time.Second, 20, 200, 2000, 0, 0),
		sample(0, 20*time.Second, 30, 300, 3000, 0, 0),
		sample(0, 30*time.Second, 40, 400, 500, 0, 1), // started over: rx is 500 new bytes
		// Instance 1 is a second replica, only in the first minute.
		sample(1, 0, 1, 10, 0, 0, 0),
		sample(1, 10*time.Second, 3, 30, 100, 0, 0),
		// A gap of two empty minutes, then data again.
		sample(0, 4*time.Minute, 50, 500, 600, 0, 1),
	}))
	from, to := t0.Unix(), t0.Add(5*time.Minute).Unix()
	q := fmt.Sprintf("from=%d&to=%d&step=60&series=cpu,memory,memory_limit,network_rx,restarts", from, to)
	got, status, body := w.metrics(w.viewer, se, q)
	if status != 200 {
		t.Fatalf("%d %s", status, body)
	}
	if got.StepSeconds != 60 || got.ResolutionSeconds != 0 || len(got.Series) != 5 {
		t.Fatalf("%+v", got)
	}
	cpu, mem, rx, rs := got.get(t, "cpu"), got.get(t, "memory"), got.get(t, "network_rx"), got.get(t, "restarts")
	if len(cpu.Points) != 5 || cpu.Unit != "percent" || mem.Unit != "bytes" || rx.Unit != "bytes_per_second" {
		t.Fatalf("%d points, units %s %s %s", len(cpu.Points), cpu.Unit, mem.Unit, rx.Unit)
	}
	// Minute 0: instance 0 averaged 25% over its four samples, instance 1 averaged 2%: summed.
	if v := cpu.Points[0][1]; v == nil || !near(*v, 25+2) {
		t.Errorf("cpu in the first minute: %v", v)
	}
	if v := mem.Points[0][1]; v == nil || !near(*v, 250+20) {
		t.Errorf("memory in the first minute: %v", v)
	}
	// The two empty minutes are gaps, not zeros.
	if cpu.Points[1][1] != nil || cpu.Points[2][1] != nil || cpu.Points[3][1] != nil {
		t.Errorf("minutes with no samples should be null: %v", cpu.values())
	}
	if v := cpu.Points[4][1]; v == nil || *v != 50 {
		t.Errorf("cpu after the gap: %v", v)
	}
	// Received bytes: instance 0 gained 1000+1000, then restarted and counted 500 new (2500 over 30 s); instance 1 gained 100 over 10 s.
	if v := rx.Points[0][1]; v == nil || !near(*v, 2500.0/30+100.0/10) {
		t.Errorf("network_rx in the first minute: %v", v)
	}
	// One restart, seen once.
	var total float64
	for _, v := range rs.values() {
		total += v
	}
	if total != 1 {
		t.Errorf("restarts: %v", rs.values())
	}
	if lim := got.get(t, "memory_limit").Points[0][1]; lim == nil || *lim != 1024 {
		t.Errorf("limit summed over two instances: %v", lim)
	}

	// One instance alone.
	one, status, body := w.metrics(w.viewer, se, q+"&instance=1")
	if status != 200 {
		t.Fatalf("%d %s", status, body)
	}
	if v := one.get(t, "cpu").Points[0][1]; v == nil || !near(*v, 2) {
		t.Errorf("instance 1 cpu: %v", v)
	}
	if v := one.get(t, "cpu").Points[4][1]; v != nil {
		t.Errorf("instance 1 has no data after the gap: %v", *v)
	}
}

func TestMetricsAreForMembersOfTheOrganizationAndNoOneElse(t *testing.T) {
	w := newWorld(t)
	_, se := w.runningAPI()
	if r := w.outsider.Do("GET", "/api/v1/orgs/acme/service-envs/"+se.String()+"/metrics", nil); r.Status != 404 {
		t.Fatalf("a stranger: %d %s", r.Status, r.Body)
	}
	if r := w.app.Anonymous("GET", "/api/v1/orgs/acme/service-envs/"+se.String()+"/metrics", nil); r.Status != 401 {
		t.Fatalf("anonymous: %d", r.Status)
	}
	if r := w.outsider.Do("POST", "/api/v1/orgs", map[string]string{"slug": "other", "name": "Other"}); r.Status != 201 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	if r := w.outsider.Do("GET", "/api/v1/orgs/other/service-envs/"+se.String()+"/metrics", nil); r.Status != 404 {
		t.Fatalf("another organization: %d %s", r.Status, r.Body)
	}
	// The store itself never crosses organizations either.
	now := time.Now().UTC()
	must(t, w.app.App.MetricStore.AppendSamples(context.Background(), []metricstore.Sample{{ServiceEnvID: se, OrgID: w.org.ID, TS: now.Add(-time.Minute), CPU: 77, Mem: 1}}))
	must(t, w.app.App.MetricStore.AppendRequests(context.Background(), []metricstore.RequestPoint{{ServiceEnvID: se, OrgID: w.org.ID, TS: now.Add(-time.Minute), Status: [4]int64{5}}}))
	for _, org := range []uuid.UUID{w.org.ID, w.dev.ID} {
		res, _, err := w.app.App.MetricStore.Query(context.Background(), metricstore.Range{OrgID: org, ServiceEnvID: se, From: now.Add(-time.Hour), To: now}, nil)
		must(t, err)
		seen := 0
		for _, s := range res {
			for _, p := range s.Points {
				if p.V != nil {
					seen++
				}
			}
		}
		if (org == w.org.ID) == (seen == 0) {
			t.Fatalf("organization %s sees %d values: only the owner may see any", org, seen)
		}
	}
	for name, q := range map[string]string{
		"an unknown series":   "series=cpu,nonsense",
		"backwards":           "from=2000000000&to=1000000000",
		"a negative step":     "step=0",
		"too many series":     "series=" + strings.Repeat("cpu,", 25) + "cpu",
		"an instance far out": "instance=100000",
	} {
		if r := w.viewer.Do("GET", "/api/v1/orgs/acme/service-envs/"+se.String()+"/metrics?"+q, nil); r.Status != 400 {
			t.Errorf("%s: %d %s", name, r.Status, r.Body)
		}
	}
}

func TestAPlanReadsMetricsOnlyAsFarBackAsItKeeps(t *testing.T) {
	w := newWorld(t)
	w.retentionDays("hobby", 1)
	w.retentionDays("team", 7)
	w.retentionDays("scale", 30)
	_, se := w.runningAPI()
	ctx := context.Background()
	three := time.Now().UTC().Add(-3 * 24 * time.Hour).Truncate(time.Minute)
	ten := time.Now().UTC().Add(-10 * 24 * time.Hour).Truncate(time.Hour)
	// A minute point from three days ago, and an hour point from ten days ago, as the janitor leaves them.
	_, err := w.app.Store.Pool.Exec(ctx, `insert into service_metrics (service_env_id, org_id, instance, res, ts, cpu_avg, cpu_max, mem_avg, mem_max, samples) values
		($1, $2, 0, 60, $3, 33, 40, 1, 1, 10), ($1, $2, 0, 3600, $4, 44, 50, 1, 1, 100)`, se, w.org.ID, three, ten)
	must(t, err)
	qThree := fmt.Sprintf("series=cpu&from=%d&to=%d", three.Unix(), three.Add(time.Minute).Unix())
	qTen := fmt.Sprintf("series=cpu&from=%d&to=%d", ten.Unix(), ten.Add(time.Hour).Unix())
	// Hobby keeps one day here: both ranges are entirely older.
	for _, q := range []string{qThree, qTen} {
		if _, status, body := w.metrics(w.viewer, se, q); status != 400 || !strings.Contains(body, "beyond_retention") {
			t.Fatalf("free: %d %s", status, body)
		}
	}
	// Pro keeps a week here: three days back is readable, ten is not.
	_, err = w.app.Store.Pool.Exec(ctx, `update orgs set plan_id = 'team' where id = $1`, w.org.ID)
	must(t, err)
	got, status, body := w.metrics(w.viewer, se, qThree)
	if status != 200 || got.ResolutionSeconds != 60 {
		t.Fatalf("starter: %d %s", status, body)
	}
	if v := got.get(t, "cpu").Points[0][1]; v == nil || *v != 33 {
		t.Fatalf("%v", v)
	}
	if _, status, body := w.metrics(w.viewer, se, qTen); status != 400 {
		t.Fatalf("starter, ten days: %d %s", status, body)
	}
	// The plan above keeps a month, and ten days back is read from the hours.
	_, err = w.app.Store.Pool.Exec(ctx, `update orgs set plan_id = 'scale' where id = $1`, w.org.ID)
	must(t, err)
	got, status, body = w.metrics(w.viewer, se, qTen)
	if status != 200 || got.ResolutionSeconds != 3600 {
		t.Fatalf("pro: %d %s", status, body)
	}
	if v := got.get(t, "cpu").Points[0][1]; v == nil || *v != 44 {
		t.Fatalf("%v", v)
	}
}

func TestRollupsAreMadeFromWholeMinutesAndHoursAndExpiredByPlan(t *testing.T) {
	w := newWorld(t)
	w.retentionDays("hobby", 1)
	w.retentionDays("team", 7)
	w.retentionDays("scale", 30)
	_, se := w.runningAPI()
	ctx := context.Background()
	store := w.app.App.MetricStore
	retention := metricstore.PlanRetention(entitlements.StoreSource{Q: w.app.Store.Queries})
	// Two whole minutes of samples, 20 seconds apart, two hours ago (so the hour is complete), and a sample in the current minute.
	base := time.Now().UTC().Add(-2 * time.Hour).Truncate(time.Hour).Add(10 * time.Minute)
	var samples []metricstore.Sample
	for i := range 6 {
		samples = append(samples, metricstore.Sample{ServiceEnvID: se, OrgID: w.org.ID, TS: base.Add(time.Duration(i) * 20 * time.Second),
			CPU: float64(10 * (i + 1)), Mem: uint64(100 * (i + 1)), MemLimit: 1000, NetRx: uint64(1000 * (i + 1)), Restarts: uint32(i / 3)})
	}
	now := time.Now().UTC()
	samples = append(samples, metricstore.Sample{ServiceEnvID: se, OrgID: w.org.ID, TS: now, CPU: 99, Mem: 1})
	must(t, store.AppendSamples(ctx, samples))
	lat := [metricstore.LatencyBuckets]int64{4, 3, 2, 1}
	must(t, store.AppendRequests(ctx, []metricstore.RequestPoint{
		{ServiceEnvID: se, OrgID: w.org.ID, TS: base, Status: [4]int64{8, 0, 1, 1}, Latency: lat, BytesIn: 10, BytesOut: 100},
		{ServiceEnvID: se, OrgID: w.org.ID, TS: base.Add(10 * time.Second), Status: [4]int64{8, 0, 1, 1}, Latency: lat, BytesIn: 10, BytesOut: 100},
	}))

	rep, err := store.Maintain(ctx, retention)
	must(t, err)
	if rep.Rolled == 0 {
		t.Fatalf("%+v", rep)
	}
	var cpuAvg, cpuMax float64
	var memAvg, rx int64
	var restarts, n int
	w.q(`select cpu_avg, cpu_max, mem_avg, net_rx, restarts, samples from service_metrics where res = 60 and ts = $1`, base).scan(&cpuAvg, &cpuMax, &memAvg, &rx, &restarts, &n)
	// The first minute holds samples 1 to 3: cpu 10, 20, 30.
	if !near(cpuAvg, 20) || cpuMax != 30 || memAvg != 200 || rx != 3000 || restarts != 0 || n != 3 {
		t.Fatalf("minute: cpu %v max %v mem %d rx %d restarts %d samples %d", cpuAvg, cpuMax, memAvg, rx, restarts, n)
	}
	if got := w.count(`select count(*) from service_metrics where res = 60 and ts = $1`, now.Truncate(time.Minute)); got != 0 {
		t.Error("the minute that is not over was rolled up")
	}
	// The hour holds both minutes (six samples): the mean of 10..60 is 35, weighted by samples, and the last restart count.
	var hourCPU float64
	var hourSamples, hourRestarts int
	w.q(`select cpu_avg, samples, restarts from service_metrics where res = 3600 and ts = $1`, base.Truncate(time.Hour)).scan(&hourCPU, &hourSamples, &hourRestarts)
	if !near(hourCPU, 35) || hourSamples != 6 || hourRestarts != 1 {
		t.Fatalf("hour: cpu %v samples %d restarts %d", hourCPU, hourSamples, hourRestarts)
	}
	// Requests: summed, with the latency buckets added element by element.
	var c2, c5 int64
	var l []int64
	var out int64
	w.q(`select c2xx, c5xx, lat, bytes_out from request_metrics where res = 60 and ts = $1`, base.Truncate(time.Minute)).scan(&c2, &c5, &l, &out)
	if c2 != 16 || c5 != 2 || out != 200 || len(l) != metricstore.LatencyBuckets || l[0] != 8 || l[3] != 2 {
		t.Fatalf("requests: %d %d %v %d", c2, c5, l, out)
	}

	// Running it again changes nothing.
	before := w.count(`select count(*) from service_metrics`) + w.count(`select count(*) from request_metrics`)
	if _, err := store.Maintain(ctx, retention); err != nil {
		t.Fatal(err)
	}
	if after := w.count(`select count(*) from service_metrics`) + w.count(`select count(*) from request_metrics`); after != before {
		t.Fatalf("a second run changed %d rows to %d", before, after)
	}

	// Expiry: raw points past a day go, minutes past a week go, hours go by the plan (free: one day).
	_, err = w.app.Store.Pool.Exec(ctx, `insert into service_metrics (service_env_id, org_id, instance, res, ts, cpu_avg, cpu_max, mem_avg, mem_max, samples) values
		($1, $2, 0, 0, now() - interval '30 hours', 1, 1, 1, 1, 1),
		($1, $2, 0, 60, now() - interval '8 days', 1, 1, 1, 1, 1),
		($1, $2, 0, 60, now() - interval '3 days', 1, 1, 1, 1, 1),
		($1, $2, 0, 3600, now() - interval '3 days', 1, 1, 1, 1, 1),
		($1, $2, 0, 3600, now() - interval '3 hours', 1, 1, 1, 1, 1)`, se, w.org.ID)
	must(t, err)
	if _, err := store.Maintain(ctx, retention); err != nil {
		t.Fatal(err)
	}
	left := func(res int, age string) int {
		return w.count(`select count(*) from service_metrics where res = $1 and ts < now() - $2::interval and ts > now() - $2::interval - interval '2 hours'`, res, age)
	}
	if left(0, "30 hours") != 0 || left(60, "8 days") != 0 {
		t.Error("points past their keep were not removed")
	}
	if left(60, "3 days") != 1 {
		t.Error("a minute point inside its week was removed")
	}
	if left(3600, "3 days") != 0 {
		t.Error("a free organization keeps a day of hours, not three")
	}
	if got := w.count(`select count(*) from service_metrics where res = 3600 and ts > now() - interval '4 hours'`); got < 1 {
		t.Error("an hour inside the plan was removed")
	}
	// Pro keeps a week of hours here: the three-day-old one would have stayed.
	_, err = w.app.Store.Pool.Exec(ctx, `update orgs set plan_id = 'team' where id = $1`, w.org.ID)
	must(t, err)
	_, err = w.app.Store.Pool.Exec(ctx, `insert into service_metrics (service_env_id, org_id, instance, res, ts, cpu_avg, cpu_max, mem_avg, mem_max, samples)
		values ($1, $2, 0, 3600, now() - interval '3 days', 1, 1, 1, 1, 1)`, se, w.org.ID)
	must(t, err)
	if _, err := store.Maintain(ctx, retention); err != nil {
		t.Fatal(err)
	}
	if left(3600, "3 days") != 1 {
		t.Error("a starter organization lost an hour point from three days ago")
	}
}

// post sends a router's report.
func (w *world) post(token string, body any) int {
	w.t.Helper()
	b, err := json.Marshal(body)
	must(w.t, err)
	req, err := http.NewRequestWithContext(context.Background(), "POST", w.app.URL+"/internal/edge/metrics", bytes.NewReader(b))
	must(w.t, err)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	must(w.t, err)
	defer func() { _ = resp.Body.Close() }()
	return resp.StatusCode
}

func TestARoutersReportNeedsItsTokenAndIsBelievedOnlyAsFarAsTheDatabaseAgrees(t *testing.T) {
	w := newWorld(t, withEnv("CP_EDGE_INGEST_TOKEN", ingestToken))
	_, se := w.runningAPI()
	item := func(id uuid.UUID, c2, c5 int64) map[string]any {
		return map[string]any{"service_env_id": id, "status": []int64{c2, 0, 0, c5}, "latency": make([]int64, 11), "bytes_in": 5, "bytes_out": 50}
	}
	if r := w.post("", map[string]any{"items": []any{item(se, 1, 0)}}); r != 401 {
		t.Fatalf("no token: %d", r)
	}
	if r := w.post("the-wrong-token-entirely", map[string]any{"items": []any{item(se, 1, 0)}}); r != 401 {
		t.Fatalf("wrong token: %d", r)
	}
	if n := w.count(`select count(*) from request_metrics`); n != 0 {
		t.Fatalf("%d rows from refused reports", n)
	}
	huge := item(se, 1<<62, -5)
	r := w.post(ingestToken, map[string]any{"items": []any{item(se, 3, 1), item(uuid.New(), 100, 100), huge}})
	if r != 200 {
		t.Fatalf("%d", r)
	}
	if n := w.count(`select count(*) from request_metrics`); n != 1 {
		t.Fatalf("%d rows: a service environment that does not exist was stored, or the report was not added up", n)
	}
	var org uuid.UUID
	var c2, c5 int64
	w.q(`select org_id, c2xx, c5xx from request_metrics where service_env_id = $1`, se).scan(&org, &c2, &c5)
	if org != w.org.ID || c2 < 3 || c2 > 1<<41 || c5 != 1 {
		t.Fatalf("org %s, %d and %d: the organization comes from the database and counts are bounded and never negative", org, c2, c5)
	}
	if r := w.post(ingestToken, "not a report"); r != 400 {
		t.Fatalf("junk: %d", r)
	}
}

func TestWithoutAnyRegisteredRouterNoTokenIsAccepted(t *testing.T) {
	w := newWorld(t)
	if r := w.post("anything-at-all-long-enough", map[string]any{"items": []any{}}); r != 401 {
		t.Fatalf("%d", r)
	}
}

func TestTheRoutersCountsReachTheSeriesThroughTheRealEndpoint(t *testing.T) {
	w := newWorld(t, withEnv("CP_EDGE_INGEST_TOKEN", ingestToken), withEnv("CP_EDGE_DOMAIN", platformDomain))
	h := w.addHost("host-1", capacity(8, 16384))
	up, name := w.deployAPI(h, http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/boom" {
			http.Error(rw, "broken", http.StatusInternalServerError)
			return
		}
		_, _ = fmt.Fprint(rw, "hello")
	}))
	_ = up
	e := w.startEdge(func(_ *config.EdgeRole, srv *edge.Server) {
		srv.Handler.Telemetry = &edge.Telemetry{URL: w.app.URL, Token: ingestToken, Log: slogDiscard(), Every: 200 * time.Millisecond}
	})
	e.waitServes(name, 200)
	for range 9 {
		e.get(name, "/")
	}
	e.get(name, "/boom")
	e.get("no-such-service."+platformDomain, "/") // a request nobody owns is nobody's metric
	se := w.serviceEnv("api").ID
	eventually(t, 15*time.Second, "the counts to be reported", func() bool {
		return w.count(`select coalesce(sum(c2xx + c5xx), 0) from request_metrics where service_env_id = $1`, se) >= 11
	})
	got, status, body := w.metrics(w.viewer, se, fmt.Sprintf("series=requests,status_5xx,status_2xx,latency_p50,latency_p99&from=%d&to=%d&step=60", time.Now().Add(-5*time.Minute).Unix(), time.Now().Add(time.Minute).Unix()))
	if status != 200 {
		t.Fatalf("%d %s", status, body)
	}
	var reqs, five float64
	for _, v := range got.get(t, "requests").values() {
		reqs += v * 60
	}
	for _, v := range got.get(t, "status_5xx").values() {
		five += v * 60
	}
	// The ten requests made here, and perhaps one more from waiting for the route; one error is the /boom.
	if reqs < 11 || reqs > 13 || five < 1 || five > 2 {
		t.Fatalf("%v requests and %v errors, want 11 or so and 1", reqs, five)
	}
	if p50 := got.get(t, "latency_p50").values(); len(p50) == 0 || p50[0] <= 0 || p50[0] > 5 {
		t.Fatalf("p50 %v", p50)
	}
	if p99, p50 := got.get(t, "latency_p99").values(), got.get(t, "latency_p50").values(); p99[len(p99)-1] < p50[len(p50)-1] {
		t.Fatalf("p99 %v is below p50 %v", p99, p50)
	}
}

func slogDiscard() *slog.Logger { return slog.New(slog.DiscardHandler) }

var _ = httptest.NewServer

// The request log end to end: a router serves real requests, reports them, and the summary the dashboard reads adds
// them up by route.
func TestServedRequestsReachTheEdgeSummaryThroughTheRealEndpoint(t *testing.T) {
	w := newWorld(t, withEnv("CP_EDGE_INGEST_TOKEN", ingestToken), withEnv("CP_EDGE_DOMAIN", platformDomain))
	h := w.addHost("host-1", capacity(8, 16384))
	_, name := w.deployAPI(h, http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/v1/orders/") {
			http.Error(rw, "broken", http.StatusInternalServerError)
			return
		}
		_, _ = fmt.Fprint(rw, "hello")
	}))
	e := w.startEdge(func(_ *config.EdgeRole, srv *edge.Server) {
		srv.Handler.Telemetry = &edge.Telemetry{URL: w.app.URL, Token: ingestToken, Log: slogDiscard(), Every: 200 * time.Millisecond}
		srv.Handler.RequestLog = true
	})
	e.waitServes(name, 200)
	for range 5 {
		e.get(name, "/")
	}
	e.get(name, "/v1/orders/8812")
	e.get(name, "/v1/orders/9034")
	se := w.serviceEnv("api").ID
	eventually(t, 15*time.Second, "the requests to be in the log", func() bool {
		return w.count(`select count(*) from edge_requests where service_env_id = $1 and route = '/v1/orders/:id'`, se) >= 2
	})
	r := w.viewer.Do("GET", fmt.Sprintf("/api/v1/orgs/acme/service-envs/%s/edge/summary?group=route&from=%d&to=%d", se,
		time.Now().Add(-10*time.Minute).Unix(), time.Now().Add(time.Minute).Unix()), nil)
	if r.Status != 200 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	var sum struct {
		Total  int64
		Groups []struct {
			Key      string
			Requests int64
			Errors   int64
		}
	}
	r.JSON(&sum)
	byRoute := map[string][2]int64{}
	for _, g := range sum.Groups {
		byRoute[g.Key] = [2]int64{g.Requests, g.Errors}
	}
	// Five of /, perhaps more from waiting for the route; both orders under one route, both errors.
	if got := byRoute["/v1/orders/:id"]; got != [2]int64{2, 2} {
		t.Fatalf("orders: %v (%+v)", got, sum)
	}
	if got := byRoute["/"]; got[0] < 5 || got[1] != 0 {
		t.Fatalf("root: %v (%+v)", got, sum)
	}
}
