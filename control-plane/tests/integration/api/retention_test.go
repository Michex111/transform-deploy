package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"

	"transform-deploy/control-plane/internal/blob"
	"transform-deploy/control-plane/internal/cpadmin"
	"transform-deploy/control-plane/internal/entitlements"
	"transform-deploy/control-plane/internal/retention"
)

type retRig struct {
	t      *testing.T
	w      *world
	run    *retention.Runner
	blobs  blob.Store
	dir    string
	reg    *prometheus.Registry
	alpha  uuid.UUID
	bravo  uuid.UUID
	ctx    context.Context
	events map[string][]int64 // "alpha/40" -> ids
}

func newRetRig(t *testing.T) *retRig {
	t.Helper()
	w := newWorld(t)
	dir := t.TempDir()
	bs, err := blob.NewFS(dir)
	if err != nil {
		t.Fatal(err)
	}
	reg := prometheus.NewRegistry()
	r := &retRig{t: t, w: w, blobs: bs, dir: dir, reg: reg, ctx: context.Background(), events: map[string][]int64{}}
	r.run = &retention.Runner{
		Pool: w.app.Store.Pool, Queries: w.app.Store.Queries, Archive: bs, Plans: entitlements.StoreSource{Q: w.app.Store.Queries},
		Log: w.app.App.Log, Metrics: retention.NewMetrics(reg, time.Now()), AuditRetention: 400 * 24 * time.Hour, HostEventRetention: 90 * 24 * time.Hour,
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(w.app.Store.Pool.QueryRow(r.ctx, `select id from orgs where slug = 'alpha'`).Scan(&r.alpha))
	must(w.app.Store.Pool.QueryRow(r.ctx, `select id from orgs where slug = 'bravo'`).Scan(&r.bravo))
	// alpha stays on the free plan (30 days), bravo is on starter (90 days).
	_, err = w.app.Store.Pool.Exec(r.ctx, `update orgs set plan_id = 'starter' where id = $1`, r.bravo)
	must(err)
	return r
}

// event adds a timeline event of the given age.
func (r *retRig) event(org uuid.UUID, name string, ageDays int) int64 {
	r.t.Helper()
	var id int64
	err := r.w.app.Store.Pool.QueryRow(r.ctx, `insert into service_events (org_id, kind, actor_kind, payload, created_at)
		values ($1, 'settings.changed', 'system', jsonb_build_object('n', $2::text), now() - make_interval(days => $3)) returning id`, org, name, ageDays).Scan(&id)
	if err != nil {
		r.t.Fatal(err)
	}
	return id
}

func (r *retRig) exists(table string, id int64) bool {
	r.t.Helper()
	var n int
	if err := r.w.app.Store.Pool.QueryRow(r.ctx, `select count(*) from `+table+` where id = $1`, id).Scan(&n); err != nil {
		r.t.Fatal(err)
	}
	return n == 1
}

func (r *retRig) fetch(scope, table string) []map[string]any {
	r.t.Helper()
	var out []map[string]any
	_, err := retention.Fetch(r.ctx, r.w.app.Store.Queries, r.blobs, scope, table, time.Unix(0, 0), time.Now().Add(time.Hour), func(line []byte) error {
		var m map[string]any
		if err := json.Unmarshal(line, &m); err != nil {
			return err
		}
		out = append(out, m)
		return nil
	})
	if err != nil {
		r.t.Fatal(err)
	}
	return out
}

func (r *retRig) lastOK() float64 {
	r.t.Helper()
	fams, _ := r.reg.Gather()
	for _, f := range fams {
		if f.GetName() == "cp_retention_last_success_timestamp_seconds" {
			return f.GetMetric()[0].GetGauge().GetValue()
		}
	}
	return 0
}

func counter(r *retRig, name string, labels map[string]string) float64 {
	fams, _ := r.reg.Gather()
	for _, f := range fams {
		if f.GetName() != name {
			continue
		}
		for _, m := range f.GetMetric() {
			if matches(m, labels) {
				return m.GetCounter().GetValue()
			}
		}
	}
	return 0
}

func matches(m *dto.Metric, want map[string]string) bool {
	got := map[string]string{}
	for _, l := range m.GetLabel() {
		got[l.GetName()] = l.GetValue()
	}
	for k, v := range want {
		if got[k] != v {
			return false
		}
	}
	return true
}

func TestEachOrganizationKeepsItsTimelineForAsLongAsItsPlanSaysAndTheRestIsArchivedFirst(t *testing.T) {
	r := newRetRig(t)
	a10, a40, a100 := r.event(r.alpha, "a10", 10), r.event(r.alpha, "a40", 40), r.event(r.alpha, "a100", 100)
	b40, b100 := r.event(r.bravo, "b40", 40), r.event(r.bravo, "b100", 100)

	rep, err := r.run.Run(r.ctx)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Deleted != 3 || rep.Archived != 3 {
		t.Fatalf("%+v", rep)
	}
	for name, c := range map[string]struct {
		id   int64
		keep bool
	}{"alpha 10 days (free keeps 30)": {a10, true}, "alpha 40 days": {a40, false}, "alpha 100 days": {a100, false},
		"bravo 40 days (starter keeps 90)": {b40, true}, "bravo 100 days": {b100, false}} {
		if r.exists("service_events", c.id) != c.keep {
			t.Errorf("%s: kept=%v, want %v", name, !c.keep, c.keep)
		}
	}
	// What was deleted is in the archive, whole, under the organization it belonged to, and only that.
	got := map[int64]string{}
	for _, row := range r.fetch(r.alpha.String(), "service_events") {
		got[int64(row["id"].(float64))] = row["payload"].(map[string]any)["n"].(string)
	}
	if len(got) != 2 || got[a40] != "a40" || got[a100] != "a100" {
		t.Fatalf("alpha's archive: %v", got)
	}
	if rows := r.fetch(r.bravo.String(), "service_events"); len(rows) != 1 || rows[0]["payload"].(map[string]any)["n"] != "b100" || rows[0]["org_id"] != r.bravo.String() {
		t.Fatalf("bravo's archive: %v", rows)
	}
	if rows := r.fetch(retention.Platform, "service_events"); len(rows) != 0 {
		t.Fatalf("the platform scope holds %d rows of an organization", len(rows))
	}
	// Only the old rows' time range is read back.
	var n int
	_, err = retention.Fetch(r.ctx, r.w.app.Store.Queries, r.blobs, r.alpha.String(), "service_events", time.Now().AddDate(0, 0, -50), time.Now(), func([]byte) error { n++; return nil })
	if err != nil || n != 1 {
		t.Fatalf("a time range: %d rows, %v", n, err)
	}
	if counter(r, "cp_retention_rows_total", map[string]string{"table": "service_events", "result": "deleted"}) != 3 {
		t.Error("the metric does not count what was deleted")
	}
	// A second run finds nothing to do.
	if rep, err := r.run.Run(r.ctx); err != nil || rep.Deleted != 0 {
		t.Fatalf("%+v %v", rep, err)
	}
}

func TestAPlanThatSaysNothingKeepsEverything(t *testing.T) {
	r := newRetRig(t)
	for _, v := range []string{"0", "-1"} {
		if _, err := r.w.app.Store.Pool.Exec(r.ctx, `update plans set limits = jsonb_set(limits, '{event_retention_days}', $1::jsonb) where id = 'free'`, v); err != nil {
			t.Fatal(err)
		}
		id := r.event(r.alpha, "ancient", 3000)
		if rep, err := r.run.Run(r.ctx); err != nil || rep.Deleted != 0 || !r.exists("service_events", id) {
			t.Fatalf("a plan with %s days lost history: %+v %v", v, rep, err)
		}
	}
	if _, err := r.w.app.Store.Pool.Exec(r.ctx, `update plans set limits = limits - 'event_retention_days' where id = 'free'`); err != nil {
		t.Fatal(err)
	}
	if rep, err := r.run.Run(r.ctx); err != nil || rep.Deleted != 0 {
		t.Fatalf("a plan with no key lost history: %+v %v", rep, err)
	}
}

func TestTheAuditLogAndHostEventsFollowThePlatformSettingsAndBelongToTheirOwnScope(t *testing.T) {
	r := newRetRig(t)
	ctx := r.ctx
	audit := func(org any, age int) int64 {
		var id int64
		if err := r.w.app.Store.Pool.QueryRow(ctx, `insert into audit_log (org_id, actor_kind, action, metadata, created_at) values ($1, 'system', 'x.y', '{"k":"v"}', now() - make_interval(days => $2)) returning id`, org, age).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	oldA, newA, oldP, newP := audit(r.alpha, 500), audit(r.alpha, 100), audit(nil, 500), audit(nil, 100)
	var host uuid.UUID
	if err := r.w.app.Store.Pool.QueryRow(ctx, `insert into hosts (agent_id, name) values ('h1', 'h1') returning id`).Scan(&host); err != nil {
		t.Fatal(err)
	}
	hostEv := func(age int) int64 {
		var id int64
		if err := r.w.app.Store.Pool.QueryRow(ctx, `insert into host_events (host_id, kind, created_at) values ($1, 'connected', now() - make_interval(days => $2)) returning id`, host, age).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	oldH, newH := hostEv(120), hostEv(30)

	if _, err := r.run.Run(ctx); err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct {
		table string
		id    int64
		keep  bool
	}{"old audit entry of an organization": {"audit_log", oldA, false}, "recent audit entry": {"audit_log", newA, true},
		"old platform audit entry": {"audit_log", oldP, false}, "recent platform audit entry": {"audit_log", newP, true},
		"old host event": {"host_events", oldH, false}, "recent host event": {"host_events", newH, true}} {
		if r.exists(c.table, c.id) != c.keep {
			t.Errorf("%s: kept=%v", name, !c.keep)
		}
	}
	if rows := r.fetch(r.alpha.String(), "audit_log"); len(rows) != 1 || int64(rows[0]["id"].(float64)) != oldA {
		t.Errorf("alpha's audit archive: %v", rows)
	}
	if rows := r.fetch(retention.Platform, "audit_log"); len(rows) != 1 || int64(rows[0]["id"].(float64)) != oldP {
		t.Errorf("the platform's audit archive: %v", rows)
	}
	if rows := r.fetch(retention.Platform, "host_events"); len(rows) != 1 || int64(rows[0]["id"].(float64)) != oldH {
		t.Errorf("host events archive: %v", rows)
	}

	// Zero keeps a table for ever.
	old := audit(r.alpha, 5000)
	r.run.AuditRetention, r.run.HostEventRetention = 0, 0
	oldH2 := hostEv(5000)
	if _, err := r.run.Run(ctx); err != nil || !r.exists("audit_log", old) || !r.exists("host_events", oldH2) {
		t.Fatalf("a zero retention deleted rows: %v", err)
	}
}

func TestNothingIsDeletedWithoutAPlaceToKeepACopyUnlessTheOperatorAllowsIt(t *testing.T) {
	r := newRetRig(t)
	id := r.event(r.alpha, "old", 100)
	r.run.Archive = nil
	rep, err := r.run.Run(r.ctx)
	if err != nil || !rep.Skipped || !r.exists("service_events", id) {
		t.Fatalf("%+v %v exists=%v", rep, err, r.exists("service_events", id))
	}
	if counter(r, "cp_retention_runs_total", map[string]string{"result": "skipped"}) != 1 {
		t.Error("a skipped run is not counted")
	}
	before := r.lastOK()
	time.Sleep(1100 * time.Millisecond)
	if _, err := r.run.Run(r.ctx); err != nil || r.lastOK() != before {
		t.Fatalf("a run that did nothing counted as a success")
	}
	r.run.WithoutArchive = true
	if rep, err := r.run.Run(r.ctx); err != nil || rep.Deleted != 1 || rep.Archived != 0 || r.exists("service_events", id) {
		t.Fatalf("%+v %v", rep, err)
	}
	if r.lastOK() == before {
		t.Error("a successful run did not move the last-success time")
	}
}

// putThen fails or interrupts the copy at the chosen point.
type flaky struct {
	blob.Store
	failPuts     atomic.Int32 // the next this-many Puts fail without storing
	onPut        func()       // called after a Put stores, before it returns
	puts, stored atomic.Int32
}

func (f *flaky) Put(ctx context.Context, key string, rd io.Reader, max int64) error {
	f.puts.Add(1)
	if f.failPuts.Add(-1) >= 0 {
		return errors.New("object storage is down")
	}
	if err := f.Store.Put(ctx, key, rd, max); err != nil {
		return err
	}
	f.stored.Add(1)
	if f.onPut != nil {
		f.onPut()
	}
	return nil
}

func TestARunThatStopsAnywhereLosesNothingAndStoresNoRowTwiceInTheReadBack(t *testing.T) {
	r := newRetRig(t)
	fl := &flaky{Store: r.blobs}
	r.run.Archive = fl
	r.run.Batch = 2
	ids := []int64{r.event(r.alpha, "e1", 100), r.event(r.alpha, "e2", 101), r.event(r.alpha, "e3", 102), r.event(r.alpha, "e4", 103), r.event(r.alpha, "e5", 104)}

	// The object store is down: nothing is deleted that was not saved.
	fl.failPuts.Store(1)
	if _, err := r.run.Run(r.ctx); err == nil {
		t.Fatal("a failed copy was not an error")
	}
	for _, id := range ids {
		if !r.exists("service_events", id) {
			t.Fatalf("row %d was deleted although the copy failed", id)
		}
	}
	// The copy succeeds, then the run dies before it can delete (its context ends right after the Put).
	ctx, cancel := context.WithCancel(r.ctx)
	fl.onPut = cancel
	if _, err := r.run.Run(ctx); err == nil {
		t.Fatal("an interrupted run was not an error")
	}
	fl.onPut = nil
	left := 0
	for _, id := range ids {
		if r.exists("service_events", id) {
			left++
		}
	}
	if left < 3 {
		t.Fatalf("an interrupted run deleted more than it had finished (%d of 5 left)", left)
	}
	// The next run finishes the job, and each row is read back once.
	if rep, err := r.run.Run(r.ctx); err != nil || rep.Deleted != left {
		t.Fatalf("%+v %v", rep, err)
	}
	for _, id := range ids {
		if r.exists("service_events", id) {
			t.Fatalf("row %d is still there", id)
		}
	}
	seen := map[int64]int{}
	for _, row := range r.fetch(r.alpha.String(), "service_events") {
		seen[int64(row["id"].(float64))]++
	}
	if len(seen) != 5 {
		t.Fatalf("the archive holds %d of 5 rows: %v", len(seen), seen)
	}
	for id, n := range seen {
		if n != 1 {
			t.Errorf("row %d read back %d times", id, n)
		}
	}
	// Batches of two: three objects at least, each indexed.
	var batches int
	if err := r.w.app.Store.Pool.QueryRow(r.ctx, `select count(*) from archive_batches where table_name = 'service_events'`).Scan(&batches); err != nil || batches < 3 {
		t.Fatalf("%d archive batches (%v)", batches, err)
	}
}

func TestOnlyOneReplicaExpiresRowsAtATime(t *testing.T) {
	r := newRetRig(t)
	conn, err := r.w.app.Store.Pool.Acquire(r.ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Release()
	if _, err := conn.Exec(r.ctx, `select pg_advisory_lock(hashtext('retention'))`); err != nil {
		t.Fatal(err)
	}
	id := r.event(r.alpha, "old", 100)
	if rep, err := r.run.Run(r.ctx); err != nil || !rep.Busy || !r.exists("service_events", id) {
		t.Fatalf("%+v %v", rep, err)
	}
	if _, err := conn.Exec(r.ctx, `select pg_advisory_unlock(hashtext('retention'))`); err != nil {
		t.Fatal(err)
	}
	if rep, err := r.run.Run(r.ctx); err != nil || rep.Busy || rep.Deleted != 1 {
		t.Fatalf("%+v %v", rep, err)
	}
}

func TestTheArchiveCommandPrintsWhatRetentionRemoved(t *testing.T) {
	r := newRetRig(t)
	r.event(r.alpha, "kept", 5)
	r.event(r.alpha, "gone", 60)
	if _, err := r.run.Run(r.ctx); err != nil {
		t.Fatal(err)
	}
	env := func(k string) string {
		switch k {
		case "CP_DATABASE_URL":
			return r.w.app.DSN
		case "CP_BLOB_DIR":
			return r.dir
		}
		return ""
	}
	run := func(args ...string) (int, string, string) {
		var so, se bytes.Buffer
		code := cpadmin.Archive(r.ctx, args, env, &so, &se)
		return code, so.String(), se.String()
	}
	code, out, e := run("get", "--table", "service_events", "--org", "alpha")
	if code != 0 || strings.Count(out, "\n") != 1 || !strings.Contains(out, `"n": "gone"`) && !strings.Contains(out, `"n":"gone"`) || !strings.Contains(e, "1 rows") {
		t.Fatalf("%d %q %q", code, out, e)
	}
	if code, out, _ := run("get", "--table", "service_events", "--org", "alpha", "--from", time.Now().Format("2006-01-02")); code != 0 || out != "" {
		t.Fatalf("a range after the row: %d %q", code, out)
	}
	if code, out, _ := run("get", "--table", "service_events", "--org", "bravo"); code != 0 || out != "" {
		t.Fatalf("another organization's rows: %d %q", code, out)
	}
	for name, args := range map[string][]string{"no table": {"get"}, "unknown table": {"get", "--table", "users"}, "bad date": {"get", "--table", "audit_log", "--from", "yesterday"}, "unknown org": {"get", "--table", "audit_log", "--org", "nosuch"}} {
		if code, _, _ := run(args...); code == 0 {
			t.Errorf("%s: accepted", name)
		}
	}
}
