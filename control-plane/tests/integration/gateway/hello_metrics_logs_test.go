package gateway_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	pb "transform-deploy/control-plane/gen/deployer/v1"
	"transform-deploy/control-plane/internal/agentgw"
)

// seedAllocation makes the control plane believe a service environment runs on the host.
func seedAllocation(t *testing.T, r *rig, h *host) uuid.UUID {
	t.Helper()
	ctx := context.Background()
	var org, inst, proj, svc, env, se uuid.UUID
	q := r.app.Store.Pool
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(q.QueryRow(ctx, `insert into orgs (slug, name) values ('acme', 'Acme') returning id`).Scan(&org))
	must(q.QueryRow(ctx, `insert into git_installations (org_id, provider, installation_id, account_login) values ($1,'github',1,'a') returning id`, org).Scan(&inst))
	must(q.QueryRow(ctx, `insert into projects (org_id, installation_id, repo_id, full_name) values ($1,$2,1,'a/b') returning id`, org, inst).Scan(&proj))
	must(q.QueryRow(ctx, `insert into environments (org_id, project_id, name, branch) values ($1,$2,'production','main') returning id`, org, proj).Scan(&env))
	must(q.QueryRow(ctx, `insert into services (org_id, project_id, name, type) values ($1,$2,'api','container') returning id`, org, proj).Scan(&svc))
	must(q.QueryRow(ctx, `insert into service_envs (org_id, project_id, service_id, environment_id) values ($1,$2,$3,$4) returning id`, org, proj, svc, env).Scan(&se))
	_, err := q.Exec(ctx, `insert into port_allocations (host_id, port, service_env_id) values ($1, 20000, $2)`, h.Host.ID, se)
	must(err)
	return se
}

func TestHelloIsReconciledAgainstWhatShouldRun(t *testing.T) {
	r := newRig(t)
	h := r.enroll("web-1")
	se := seedAllocation(t, r, h)
	want := agentgw.AppName(se)
	if !strings.HasPrefix(want, "s-") || len(want) != 14 {
		t.Fatalf("app name %q", want)
	}

	// Everything as expected: no drift.
	a := r.connect(h, &pb.ManagedApp{App: want, State: "running", Image: "x"})
	time.Sleep(200 * time.Millisecond)
	if r.obs.event(h.Host.ID, "drift") != nil {
		t.Fatal("drift reported for a host that matches")
	}
	a.Close()
	eventually(t, 10*time.Second, "offline", func() bool { return r.status(h) == "offline" })

	// A stranger container, our container stopped, and an expected one gone.
	b := r.connect(h, &pb.ManagedApp{App: "mystery", State: "running"}, &pb.ManagedApp{App: want, State: "exited"})
	_ = b
	ev := r.obs.event(h.Host.ID, "drift")
	if ev == nil {
		t.Fatal("no drift event")
	}
	asJSON, _ := json.Marshal(ev.Detail)
	for _, w := range []string{`"unknown_apps":["mystery"]`, `"not_running":["` + want + `"]`, `"missing_apps":[]`} {
		if !strings.Contains(string(asJSON), w) {
			t.Fatalf("%s lacks %s", asJSON, w)
		}
	}
	b.Close()
	eventually(t, 10*time.Second, "offline", func() bool { return r.status(h) == "offline" })

	c := r.connect(h) // nothing reported at all
	_ = c
	ev = r.obs.event(h.Host.ID, "drift")
	asJSON, _ = json.Marshal(ev.Detail)
	if !strings.Contains(string(asJSON), `"missing_apps":["`+want+`"]`) {
		t.Fatalf("%s", asJSON)
	}
	// The stored snapshot follows the latest Hello, not the history.
	if apps, _ := r.app.Store.ListHostApps(context.Background(), h.Host.ID); len(apps) != 0 {
		t.Fatalf("%+v", apps)
	}
}

func TestHelloClaimsAreBounded(t *testing.T) {
	r := newRig(t)
	h := r.enroll("web-1")
	var apps []*pb.ManagedApp
	for i := range 2000 {
		apps = append(apps, &pb.ManagedApp{App: fmt.Sprintf("app-%d-%s", i, strings.Repeat("x", i%100)), Image: strings.Repeat("i", 1000), State: "running"})
	}
	hello := &pb.Hello{AgentId: h.Host.AgentID, AgentVersion: strings.Repeat("v", 500), Hostname: strings.Repeat("h", 1000), Apps: apps}
	for i := range 100 {
		hello.Capabilities = append(hello.Capabilities, strings.Repeat("c", 100)+string(rune('a'+i%26)))
	}
	a := dial(t, r, h, hello)
	if err := a.WaitAck(); err != nil {
		t.Fatal(err)
	}
	got, _ := r.app.Store.GetHost(context.Background(), h.Host.ID)
	if len(got.AgentVersion) > 64 || len(got.Hostname) > 253 || len(got.Capabilities) > 16 {
		t.Fatalf("unbounded: %d %d %d", len(got.AgentVersion), len(got.Hostname), len(got.Capabilities))
	}
	stored, _ := r.app.Store.ListHostApps(context.Background(), h.Host.ID)
	if len(stored) != 500 {
		t.Fatalf("%d apps stored", len(stored))
	}
	for _, s := range stored {
		if len(s.App) > 128 || len(s.Image) > 500 {
			t.Fatalf("unbounded app %d %d", len(s.App), len(s.Image))
		}
	}
}

func TestMetricsAreStoredAndRateLimited(t *testing.T) {
	r := newRig(t)
	h := r.enroll("web-1")
	a := r.connect(h)
	m := &pb.Metrics{
		Host:       &pb.HostMetrics{CpuPct: 12.5, MemUsed: 100, MemTotal: 8 << 30, DiskUsed: 1, DiskTotal: 2, Load1: 0.5},
		Containers: []*pb.ContainerMetrics{{App: "s-abc", CpuPct: 1.5, MemBytes: 1 << 20, Restarts: 2}},
	}
	for range 5 { // a flood: only the first counts
		a.Reply("", m)
	}
	eventually(t, 5*time.Second, "metrics", func() bool {
		_, err := r.app.Store.LatestHostMetrics(context.Background(), h.Host.ID)
		return err == nil
	})
	time.Sleep(300 * time.Millisecond)
	var n int
	_ = r.app.Store.Pool.QueryRow(context.Background(), `select count(*) from host_metrics where host_id=$1`, h.Host.ID).Scan(&n)
	if n != 1 {
		t.Fatalf("%d samples from a burst, want 1", n)
	}
	row, _ := r.app.Store.LatestHostMetrics(context.Background(), h.Host.ID)
	var p struct {
		Host struct {
			CPU float64 `json:"cpu_pct"`
		} `json:"host"`
		Containers []struct {
			App      string
			Restarts int
		} `json:"containers"`
	}
	if err := json.Unmarshal(row.Payload, &p); err != nil || p.Host.CPU != 12.5 || len(p.Containers) != 1 || p.Containers[0].Restarts != 2 {
		t.Fatalf("%s %v", row.Payload, err)
	}
	got, _ := r.app.Store.GetHost(context.Background(), h.Host.ID)
	if got.MemTotal == nil || *got.MemTotal != 8<<30 {
		t.Fatalf("mem_total %v", got.MemTotal)
	}

	// Samples older than a day are pruned by the janitor.
	_, _ = r.app.Store.Pool.Exec(context.Background(), `update host_metrics set collected_at = now() - interval '25 hours'`)
	pruned, _ := r.app.Store.PruneHostMetrics(context.Background(), time.Now().Add(-24*time.Hour))
	if pruned != 1 {
		t.Fatalf("pruned %d", pruned)
	}
}

func TestMetricsCannotBloatTheDatabase(t *testing.T) {
	r := newRig(t)
	h := r.enroll("web-1")
	a := r.connect(h)
	m := &pb.Metrics{Host: &pb.HostMetrics{}}
	for i := range 3000 {
		m.Containers = append(m.Containers, &pb.ContainerMetrics{App: strings.Repeat("a", 300) + string(rune('a'+i%26))})
	}
	a.Reply("", m)
	eventually(t, 5*time.Second, "metrics", func() bool {
		_, err := r.app.Store.LatestHostMetrics(context.Background(), h.Host.ID)
		return err == nil
	})
	row, _ := r.app.Store.LatestHostMetrics(context.Background(), h.Host.ID)
	var p struct{ Containers []struct{ App string } }
	_ = json.Unmarshal(row.Payload, &p)
	if len(p.Containers) > 500 || len(row.Payload) > 200<<10 {
		t.Fatalf("%d containers, %d bytes stored", len(p.Containers), len(row.Payload))
	}
}

func TestLogStreaming(t *testing.T) {
	r := newRig(t)
	h := r.enroll("web-1")

	if _, err := r.gw.OpenLogs(context.Background(), h.Host.ID, &pb.StreamLogs{App: "s-abc"}); !errors.Is(err, agentgw.ErrHostOffline) {
		t.Fatalf("logs from an offline host: %v", err)
	}
	a := r.connect(h)
	ls, err := r.gw.OpenLogs(context.Background(), h.Host.ID, &pb.StreamLogs{App: "s-abc", Follow: true, Tail: 10})
	if err != nil {
		t.Fatal(err)
	}
	req := a.Command(5 * time.Second)
	if req.GetStreamLogs().GetApp() != "s-abc" || !req.GetStreamLogs().GetFollow() || req.RequestId == "" {
		t.Fatalf("%v", req)
	}
	a.Reply(req.RequestId, &pb.LogChunk{Stream: pb.LogChunk_STDOUT, Data: []byte("hello\n"), TsUnixNanos: 1})
	a.Reply(req.RequestId, &pb.LogChunk{Stream: pb.LogChunk_STDERR, Data: []byte("oops\n"), TsUnixNanos: 2})
	a.Reply(req.RequestId, &pb.CommandResult{Summary: "log stream ended"})

	var chunks []string
	var done *agentgw.LogDone
	for ev := range ls.C {
		if ev.Chunk != nil {
			chunks = append(chunks, string(ev.Chunk.Data))
		}
		if ev.Done != nil {
			done = ev.Done
		}
	}
	if strings.Join(chunks, "") != "hello\noops\n" || done == nil || !done.OK {
		t.Fatalf("%q %+v", chunks, done)
	}
	// Log requests are not commands: nothing was stored in the outbox.
	var n int
	_ = r.app.Store.Pool.QueryRow(context.Background(), `select count(*) from agent_commands`).Scan(&n)
	if n != 0 {
		t.Fatalf("%d outbox rows for a log stream", n)
	}

	// Closing early cancels it on the agent; the host disconnecting ends it with an error.
	ls2, err := r.gw.OpenLogs(context.Background(), h.Host.ID, &pb.StreamLogs{App: "s-abc", Follow: true})
	if err != nil {
		t.Fatal(err)
	}
	req2 := a.Command(5 * time.Second)
	ls2.Close()
	cancel := a.Command(5 * time.Second)
	if cancel.GetCancel().GetTargetRequestId() != req2.RequestId {
		t.Fatalf("%v", cancel)
	}
	ls3, _ := r.gw.OpenLogs(context.Background(), h.Host.ID, &pb.StreamLogs{App: "s-abc", Follow: true})
	a.Command(5 * time.Second)
	a.Close()
	var end *agentgw.LogDone
	for ev := range ls3.C {
		if ev.Done != nil {
			end = ev.Done
		}
	}
	if end == nil || end.OK || end.Code != "DISCONNECTED" {
		t.Fatalf("%+v", end)
	}
}

func TestAnErrorFromTheAgentEndsTheLogStream(t *testing.T) {
	r := newRig(t)
	h := r.enroll("web-1")
	a := r.connect(h)
	ls, err := r.gw.OpenLogs(context.Background(), h.Host.ID, &pb.StreamLogs{App: "nope"})
	if err != nil {
		t.Fatal(err)
	}
	req := a.Command(5 * time.Second)
	a.Reply(req.RequestId, &pb.CommandError{Code: pb.ErrorCode_NOT_FOUND, Message: "no such app"})
	ev := <-ls.C
	if ev.Done == nil || ev.Done.OK || ev.Done.Code != "NOT_FOUND" {
		t.Fatalf("%+v", ev)
	}
}

func TestASlowLogReaderLosesItsStreamNotTheHost(t *testing.T) {
	r := newRig(t)
	h := r.enroll("web-1")
	a := r.connect(h)
	ls, err := r.gw.OpenLogs(context.Background(), h.Host.ID, &pb.StreamLogs{App: "s-abc", Follow: true})
	if err != nil {
		t.Fatal(err)
	}
	req := a.Command(5 * time.Second)
	for range 1000 { // far more than the buffer, with nobody reading
		a.Reply(req.RequestId, &pb.LogChunk{Data: []byte("x")})
	}
	cancel := a.Command(10 * time.Second)
	if cancel.GetCancel().GetTargetRequestId() != req.RequestId {
		t.Fatalf("expected a cancel for the stream, got %v", cancel)
	}
	_ = ls
	if r.status(h) != "online" {
		t.Fatal("a slow reader took the host down")
	}
}
