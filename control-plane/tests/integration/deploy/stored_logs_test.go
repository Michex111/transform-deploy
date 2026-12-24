package deploy_test

import (
	"bufio"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	pb "transform-deploy/control-plane/gen/deployer/v1"
	"transform-deploy/control-plane/internal/agentgw"
	"transform-deploy/control-plane/internal/entitlements"
	"transform-deploy/control-plane/internal/logstore"
	"transform-deploy/control-plane/tests/support"
)

// shippingCaps is what a current agent advertises, with log shipping on.
var shippingCaps = []string{"container", "logs", "static_site", "metrics", "command", "container_events", "log_ship"}

// shipper puts the api service on a host whose agent ships its logs.
func (w *world) shipper() (h *host, app, logsPath string) {
	w.t.Helper()
	h = w.addHost("host-1", capacity(8, 16384), capabilities(shippingCaps...))
	_, _ = w.pushHead(zero)
	w.giveAPISecrets()
	w.finishBuild(w.lastBuild("api").ID)
	h.succeed(h.next())
	w.waitStatus(w.lastDeployment("api").ID, "succeeded")
	se := w.serviceEnv("api")
	return h, agentgw.AppName(se.ID), "/api/v1/orgs/acme/service-envs/" + se.ID.String() + "/logs"
}

// rec builds a shipped line at a time (seconds from base).
func rec(stream pb.LogChunk_Stream, at time.Time, line string) *pb.LogRecord {
	return &pb.LogRecord{Stream: stream, TsUnixNanos: at.UnixNano(), Line: line}
}

func (w *world) storedCount(want int) {
	w.t.Helper()
	eventually(w.t, 10*time.Second, fmt.Sprintf("%d stored lines", want), func() bool {
		return w.count(`select count(*) from runtime_logs where org_id = $1`, w.org.ID) >= want
	})
}

type storedAnswer struct {
	ID       int64  `json:"id"`
	TS       string `json:"ts"`
	Stream   string `json:"stream"`
	Instance int    `json:"instance"`
	Data     string `json:"data"`
	Done     bool   `json:"done"`
	OK       bool   `json:"ok"`
	Next     string `json:"next"`
	Search   string `json:"search"`
	Message  string `json:"message"`
}

func (w *world) readStored(who *actor, path string) (lines []storedAnswer, end storedAnswer) {
	w.t.Helper()
	r := who.Do("GET", path, nil)
	if r.Status != 200 {
		w.t.Fatalf("GET %s: %d %s", path, r.Status, r.Body)
	}
	for _, l := range strings.Split(strings.TrimSpace(r.Body), "\n") {
		if l == "" {
			continue
		}
		var a storedAnswer
		if err := json.Unmarshal([]byte(l), &a); err != nil {
			w.t.Fatalf("%q: %v", l, err)
		}
		if a.Done {
			end = a
			continue
		}
		lines = append(lines, a)
	}
	return lines, end
}

func texts(lines []storedAnswer) []string {
	var out []string
	for _, l := range lines {
		out = append(out, strings.TrimSuffix(l.Data, "\n"))
	}
	return out
}

func TestShippedLinesAreStoredAndReadBackWithoutAskingTheHost(t *testing.T) {
	w := newWorld(t)
	h, app, path := w.shipper()
	base := time.Now().Add(-10 * time.Minute).UTC().Truncate(time.Second)
	h.Agent.Reply("", &pb.LogBatch{App: app, ContainerId: "c1", Records: []*pb.LogRecord{
		rec(pb.LogChunk_STDOUT, base, "listening on 8000"),
		rec(pb.LogChunk_STDERR, base.Add(time.Second), "warning: Slow Query took 900ms"),
		rec(pb.LogChunk_STDOUT, base.Add(2*time.Second), "GET /health 200"),
		rec(pb.LogChunk_STDOUT, base.Add(3*time.Second), "progress 100% done_with_it"),
	}})
	w.storedCount(4)

	// The default read comes from the store: the host is not asked for anything.
	lines, end := w.readStored(w.viewer, path)
	if got := strings.Join(texts(lines), "|"); got != "listening on 8000|warning: Slow Query took 900ms|GET /health 200|progress 100% done_with_it" {
		t.Fatalf("%s", got)
	}
	h.nothing(200 * time.Millisecond)
	if end.Next != "" {
		t.Errorf("everything fit in one page but there is a next page: %+v", end)
	}
	if lines[1].Stream != "stderr" || lines[0].Stream != "stdout" || lines[0].TS == "" || lines[0].ID == 0 {
		t.Errorf("%+v", lines[:2])
	}

	// Narrowing: the last two, one stream, a search that ignores case.
	got, _ := w.readStored(w.viewer, path+"?tail=2")
	if strings.Join(texts(got), "|") != "GET /health 200|progress 100% done_with_it" {
		t.Fatalf("tail=2: %v", texts(got))
	}
	got, _ = w.readStored(w.viewer, path+"?stream=stderr")
	if len(got) != 1 || got[0].Stream != "stderr" {
		t.Fatalf("stream: %v", texts(got))
	}
	got, end = w.readStored(w.viewer, path+"?q=slow+QUERY")
	if len(got) != 1 || !strings.Contains(got[0].Data, "Slow Query") || end.Search != "substring" {
		t.Fatalf("search: %v %+v", texts(got), end)
	}
	// % and _ in a search are the characters themselves.
	if got, _ = w.readStored(w.viewer, path+"?q=100%25"); len(got) != 1 {
		t.Fatalf("a literal percent sign: %v", texts(got))
	}
	if got, _ = w.readStored(w.viewer, path+"?q=done_with"); len(got) != 1 {
		t.Fatalf("a literal underscore: %v", texts(got))
	}
	if got, _ = w.readStored(w.viewer, path+"?q=done%25with"); len(got) != 0 {
		t.Fatalf("a percent sign is not a wildcard: %v", texts(got))
	}
	// A range, in seconds.
	got, _ = w.readStored(w.viewer, fmt.Sprintf("%s?since=%d&until=%d", path, base.Unix()+1, base.Unix()+3))
	if strings.Join(texts(got), "|") != "warning: Slow Query took 900ms|GET /health 200" {
		t.Fatalf("range: %v", texts(got))
	}
}

func TestAPageEndsWithAWayToAskForTheNext(t *testing.T) {
	w := newWorld(t)
	h, app, path := w.shipper()
	base := time.Now().Add(-time.Hour).UTC()
	var recs []*pb.LogRecord
	for i := range 7 {
		recs = append(recs, rec(pb.LogChunk_STDOUT, base.Add(time.Duration(i)*time.Second), fmt.Sprintf("line %d", i)))
	}
	h.Agent.Reply("", &pb.LogBatch{App: app, Records: recs})
	w.storedCount(7)

	var all []string
	cursor := ""
	for pages := 0; ; pages++ {
		if pages > 5 {
			t.Fatal("paging does not end")
		}
		q := "?limit=3&tail=0"
		if cursor != "" {
			q += "&cursor=" + cursor
		}
		lines, end := w.readStored(w.viewer, path+q)
		all = append(all, texts(lines)...)
		if end.Next == "" {
			break
		}
		cursor = end.Next
	}
	if strings.Join(all, ",") != "line 0,line 1,line 2,line 3,line 4,line 5,line 6" {
		t.Fatalf("%v", all)
	}
	if r := w.viewer.Do("GET", path+"?cursor=nonsense", nil); r.Status != 400 {
		t.Fatalf("a made-up cursor: %d %s", r.Status, r.Body)
	}
}

func TestLogsOfOneOrganizationAreNotReadableThroughAnother(t *testing.T) {
	w := newWorld(t)
	h, app, path := w.shipper()
	h.Agent.Reply("", &pb.LogBatch{App: app, Records: []*pb.LogRecord{rec(pb.LogChunk_STDOUT, time.Now(), "private line")}})
	w.storedCount(1)

	// Another organization asks for the same service environment id under its own name.
	if r := w.outsider.Do("POST", "/api/v1/orgs", map[string]string{"slug": "other", "name": "Other"}); r.Status != 201 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	if r := w.outsider.Do("GET", strings.Replace(path, "/orgs/acme/", "/orgs/other/", 1), nil); r.Status != 404 {
		t.Fatalf("another organization read the logs: %d %s", r.Status, r.Body)
	}
	if r := w.outsider.Do("GET", path, nil); r.Status != 404 {
		t.Fatalf("a stranger read the logs: %d %s", r.Status, r.Body)
	}
	// And the store itself never crosses: the same service environment under another organization id finds nothing.
	se := w.serviceEnv("api")
	rows, err := w.app.App.Logs.Query(context.Background(), logstore.Query{OrgID: w.dev.ID, ServiceEnvID: se.ID, Limit: 10})
	must(t, err)
	if len(rows) != 0 {
		t.Fatalf("%v", rows)
	}
}

func TestOnlyWhatARealServiceOnTheSendingHostIsStored(t *testing.T) {
	w := newWorld(t)
	h1, app, _ := w.shipper()
	h2 := w.addHost("host-2", capacity(8, 16384), capabilities(shippingCaps...))
	now := time.Now()
	// The second host names the first one's service; and none of these is a service.
	h2.Agent.Reply("", &pb.LogBatch{App: app, Records: []*pb.LogRecord{rec(pb.LogChunk_STDOUT, now, "from the wrong host")}})
	for _, name := range []string{"", "nginx", "s-zzzzzzzzzzzz", "s-0123456789abcdef", "S-" + app[2:]} {
		h1.Agent.Reply("", &pb.LogBatch{App: name, Records: []*pb.LogRecord{rec(pb.LogChunk_STDOUT, now, "not a service")}})
	}
	h1.Agent.Reply("", &pb.LogBatch{App: app, Records: []*pb.LogRecord{rec(pb.LogChunk_STDOUT, now, "the real line")}})
	w.storedCount(1)
	time.Sleep(200 * time.Millisecond)
	var got []string
	rows, err := w.app.Store.Pool.Query(context.Background(), `select line from runtime_logs where org_id = $1 order by id`, w.org.ID)
	must(t, err)
	for rows.Next() {
		var l string
		must(t, rows.Scan(&l))
		got = append(got, l)
	}
	if strings.Join(got, "|") != "the real line" {
		t.Fatalf("%v", got)
	}
	if err, closed := h1.Agent.Closed(100 * time.Millisecond); closed {
		t.Fatalf("junk cost host-1 its connection: %v", err)
	}
}

func TestLinesAreCutAndCleanedAndAFloodIsCountedInTheLog(t *testing.T) {
	w := newWorld(t, support.WithEnv("CP_AGENT_LOG_LINES_PER_SEC", "50"))
	h, app, path := w.shipper()
	now := time.Now().Add(-time.Minute)
	// 200 lines at once to a host that takes 50 a second, with the agent also reporting 7 of its own drops.
	var recs []*pb.LogRecord
	recs = append(recs, rec(pb.LogChunk_STDOUT, now, strings.Repeat("x", 10_000)+"\x00 tail"))
	for i := 1; i < 200; i++ {
		recs = append(recs, rec(pb.LogChunk_STDOUT, now.Add(time.Duration(i)*time.Millisecond), fmt.Sprintf("flood %d", i)))
	}
	h.Agent.Reply("", &pb.LogBatch{App: app, Records: recs, Dropped: 7})
	w.storedCount(51)
	time.Sleep(300 * time.Millisecond)

	if n := w.count(`select count(*) from runtime_logs where org_id = $1 and stream <> 2`, w.org.ID); n != 50 {
		t.Fatalf("%d lines kept, the host's rate is 50 a second", n)
	}
	if n := w.count(`select count(*) from runtime_logs where org_id = $1 and char_length(line) > 4096 or line like '%'||chr(1)||'%'`, w.org.ID); n != 0 {
		t.Fatalf("%d overlong lines", n)
	}
	lines, _ := w.readStored(w.viewer, path+"?stream=stdout&tail=0&limit=5000")
	if len(lines[0].Data) != 4097 || strings.Trim(lines[0].Data, "x\n") != "" {
		t.Fatalf("the first line is %d bytes", len(lines[0].Data))
	}
	var note string
	w.q(`select line from runtime_logs where org_id = $1 and stream = 2`, w.org.ID).scan(&note)
	// 200 sent and 50 allowed: 150 refused here, plus the 7 the agent said it lost.
	if !strings.Contains(note, "157 log lines were dropped") {
		t.Fatalf("the platform's note says %q", note)
	}
	// A reader asking for system lines only gets them as such.
	all, _ := w.readStored(w.viewer, path+"?tail=0&limit=5000&q=were+dropped")
	if len(all) != 1 || all[0].Stream != "system" {
		t.Fatalf("%+v", all)
	}
}

func TestAPlanReadsOnlyAsFarBackAsItKeepsAndUpgradingBringsTheRestBack(t *testing.T) {
	w := newWorld(t)
	w.retentionDays("hobby", 1)
	w.retentionDays("team", 7)
	w.retentionDays("scale", 30)
	h, app, path := w.shipper()
	old := time.Now().Add(-72 * time.Hour)
	h.Agent.Reply("", &pb.LogBatch{App: app, Records: []*pb.LogRecord{
		rec(pb.LogChunk_STDOUT, old, "three days ago"),
		rec(pb.LogChunk_STDOUT, time.Now().Add(-time.Minute), "a minute ago"),
		rec(pb.LogChunk_STDOUT, time.Now().Add(-10*24*time.Hour), "ten days ago"),
	}})
	w.storedCount(2)
	// Hobby keeps one day here: the three-day-old line is stored but not readable.
	lines, _ := w.readStored(w.viewer, path+"?tail=0")
	if strings.Join(texts(lines), "|") != "a minute ago" {
		t.Fatalf("free: %v", texts(lines))
	}
	if n := w.count(`select count(*) from runtime_logs where line = 'ten days ago'`); n != 0 {
		t.Fatalf("a line from before the oldest partition we make was kept")
	}
	if _, err := w.app.Store.Pool.Exec(context.Background(), `update orgs set plan_id = 'team' where id = $1`, w.org.ID); err != nil {
		t.Fatal(err)
	}
	lines, _ = w.readStored(w.viewer, path+"?tail=0")
	if strings.Join(texts(lines), "|") != "three days ago|a minute ago" {
		t.Fatalf("starter: %v", texts(lines))
	}
}

func TestExpiredDaysAreArchivedThenRemovedAndKeptDaysAreNot(t *testing.T) {
	w := newWorld(t)
	w.retentionDays("hobby", 1)
	w.retentionDays("team", 7)
	w.retentionDays("scale", 30)
	h, app, _ := w.shipper()
	h.Agent.Reply("", &pb.LogBatch{App: app, Records: []*pb.LogRecord{
		rec(pb.LogChunk_STDOUT, time.Now().Add(-72*time.Hour), "old news"),
		rec(pb.LogChunk_STDERR, time.Now().Add(-72*time.Hour+time.Second), "old trouble"),
		rec(pb.LogChunk_STDOUT, time.Now().Add(-time.Minute), "fresh"),
	}})
	w.storedCount(3)
	se := w.serviceEnv("api")
	ctx := context.Background()
	retention := logstore.PlanRetention(entitlementsSource(w))

	rep, err := w.app.App.Logs.Maintain(ctx, retention)
	must(t, err)
	if rep.Archived != 1 || rep.Deleted != 1 || rep.Dropped != 1 {
		t.Fatalf("a free organization keeps one day, so the old day is archived, deleted and its partition dropped: %+v", rep)
	}
	if n := w.count(`select count(*) from runtime_logs where org_id = $1`, w.org.ID); n != 1 {
		t.Fatalf("%d lines left, want only the fresh one", n)
	}
	// The archive holds the old lines, in order, as newline-delimited JSON.
	day := time.Now().Add(-72 * time.Hour).UTC().Format("2006-01-02")
	rc, err := w.app.App.Blob.Get(ctx, fmt.Sprintf("logs/%s/runtime/%s/%s.ndjson.gz", w.org.ID, se.ID, day))
	must(t, err)
	defer func() { _ = rc.Close() }()
	zr, err := gzip.NewReader(rc)
	must(t, err)
	body, err := io.ReadAll(zr)
	must(t, err)
	var got []string
	for _, l := range strings.Split(strings.TrimSpace(string(body)), "\n") {
		var a struct{ Stream, Line string }
		must(t, json.Unmarshal([]byte(l), &a))
		got = append(got, a.Stream+":"+a.Line)
	}
	if strings.Join(got, "|") != "stdout:old news|stderr:old trouble" {
		t.Fatalf("%v", got)
	}
	// Running it again finds nothing to do.
	if rep, err := w.app.App.Logs.Maintain(ctx, retention); err != nil || rep.Deleted+rep.Dropped+rep.Archived != 0 {
		t.Fatalf("%+v %v", rep, err)
	}

	// A longer plan keeps its old days: nothing is touched.
	h.Agent.Reply("", &pb.LogBatch{App: app, Records: []*pb.LogRecord{rec(pb.LogChunk_STDOUT, time.Now().Add(-72*time.Hour), "kept for a week")}})
	w.storedCount(2)
	if _, err := w.app.Store.Pool.Exec(ctx, `update orgs set plan_id = 'team' where id = $1`, w.org.ID); err != nil {
		t.Fatal(err)
	}
	if rep, err := w.app.App.Logs.Maintain(ctx, retention); err != nil || rep.Deleted != 0 || rep.Dropped != 0 {
		t.Fatalf("starter keeps a week: %+v %v", rep, err)
	}
	if n := w.count(`select count(*) from runtime_logs where line = 'kept for a week'`); n != 1 {
		t.Fatal("a line inside its plan's retention was removed")
	}
}

func TestFollowingStoredLogsSeesNewLinesAsTheyArrive(t *testing.T) {
	w := newWorld(t)
	h, app, path := w.shipper()
	h.Agent.Reply("", &pb.LogBatch{App: app, Records: []*pb.LogRecord{rec(pb.LogChunk_STDOUT, time.Now().Add(-time.Minute), "before")}})
	w.storedCount(1)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", w.app.URL+path+"?follow=true&tail=10", nil)
	must(t, err)
	req.Header.Set("Authorization", "Bearer "+w.viewer.Token)
	resp, err := http.DefaultClient.Do(req) //nolint:bodyclose // closed by the deferred func below
	must(t, err)
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != 200 {
		t.Fatalf("%d", resp.StatusCode)
	}
	seen := make(chan string, 16)
	go func() {
		sc := bufio.NewScanner(resp.Body)
		for sc.Scan() {
			var a storedAnswer
			if json.Unmarshal(sc.Bytes(), &a) == nil && a.Data != "" {
				seen <- strings.TrimSuffix(a.Data, "\n")
			}
		}
		close(seen)
	}()
	next := func() string {
		select {
		case l := <-seen:
			return l
		case <-time.After(10 * time.Second):
			t.Fatal("no line arrived")
			return ""
		}
	}
	if got := next(); got != "before" {
		t.Fatalf("the history first: %q", got)
	}
	h.Agent.Reply("", &pb.LogBatch{App: app, Records: []*pb.LogRecord{
		rec(pb.LogChunk_STDOUT, time.Now(), "live one"), rec(pb.LogChunk_STDOUT, time.Now(), "live two")}})
	if a, b := next(), next(); a != "live one" || b != "live two" {
		t.Fatalf("%q %q", a, b)
	}
	h.nothing(100 * time.Millisecond) // following stored logs never asks the host
}

func TestAStoredReadCanBeNarrowedToOneDeployment(t *testing.T) {
	w := newWorld(t)
	h, app, path := w.shipper()
	d := w.lastDeployment("api")
	before, after := d.CreatedAt.Add(-time.Hour), d.CreatedAt.Add(time.Minute)
	h.Agent.Reply("", &pb.LogBatch{App: app, Records: []*pb.LogRecord{
		rec(pb.LogChunk_STDOUT, before, "from before it"), rec(pb.LogChunk_STDOUT, after, "while it ran")}})
	w.storedCount(2)
	lines, _ := w.readStored(w.viewer, path+"?deployment_id="+d.ID.String())
	if strings.Join(texts(lines), "|") != "while it ran" {
		t.Fatalf("%v", texts(lines))
	}
	if r := w.viewer.Do("GET", path+"?deployment_id=00000000-0000-4000-8000-000000000001", nil); r.Status != 404 {
		t.Fatalf("an unknown deployment: %d %s", r.Status, r.Body)
	}
}

func TestLiveLogsStayAvailableAndStoredOnlyOptionsAreRefusedWithThem(t *testing.T) {
	w := newWorld(t)
	h, _, path := w.shipper()
	if r := w.viewer.Do("GET", path+"?source=live&q=x", nil); r.Status != 400 {
		t.Fatalf("live logs cannot search: %d %s", r.Status, r.Body)
	}
	if r := w.viewer.Do("GET", path+"?q="+strings.Repeat("a", 201), nil); r.Status != 400 {
		t.Fatalf("a long search: %d %s", r.Status, r.Body)
	}
	done := make(chan *support.Reply, 1)
	go func() { done <- w.viewer.Do("GET", path+"?source=live&tail=5", nil) }()
	cmd := h.next()
	if cmd.GetStreamLogs() == nil {
		t.Fatalf("%v", cmd)
	}
	h.Agent.Reply(cmd.RequestId, &pb.CommandResult{Summary: "log stream ended"})
	if r := <-done; r.Status != 200 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
}

func entitlementsSource(w *world) entitlements.Source {
	return entitlements.StoreSource{Q: w.app.Store.Queries}
}

// brokenBlob is object storage that refuses everything.
type brokenBlob struct{}

func (brokenBlob) Put(context.Context, string, io.Reader, int64) error {
	return fmt.Errorf("storage is down")
}
func (brokenBlob) Get(context.Context, string) (io.ReadCloser, error) {
	return nil, fmt.Errorf("storage is down")
}
func (brokenBlob) PresignGet(context.Context, string, time.Duration) (string, error) {
	return "", fmt.Errorf("storage is down")
}
func (brokenBlob) Delete(context.Context, string) error { return fmt.Errorf("storage is down") }

func TestNothingIsDeletedThatCouldNotBeArchived(t *testing.T) {
	w := newWorld(t)
	w.retentionDays("hobby", 1)
	h, app, _ := w.shipper()
	h.Agent.Reply("", &pb.LogBatch{App: app, Records: []*pb.LogRecord{rec(pb.LogChunk_STDOUT, time.Now().Add(-72*time.Hour), "only copy")}})
	w.storedCount(1)
	logs := w.app.App.Logs
	good := logs.Archive
	logs.Archive = brokenBlob{}
	defer func() { logs.Archive = good }()
	retention := logstore.PlanRetention(entitlementsSource(w))

	rep, err := logs.Maintain(context.Background(), retention)
	if err == nil || !strings.Contains(err.Error(), "storage is down") {
		t.Fatalf("the failure should be reported: %v", err)
	}
	if rep.Deleted != 0 || rep.Dropped != 0 || w.count(`select count(*) from runtime_logs where line = 'only copy'`) != 1 {
		t.Fatalf("the only copy was removed anyway: %+v", rep)
	}
	// Once storage is back, the next run archives and removes it.
	logs.Archive = good
	if rep, err := logs.Maintain(context.Background(), retention); err != nil || rep.Archived != 1 || rep.Deleted != 1 {
		t.Fatalf("%+v %v", rep, err)
	}
}
