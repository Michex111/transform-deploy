package deploy_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	pb "transform-deploy/control-plane/gen/deployer/v1"
	"transform-deploy/control-plane/internal/agentgw"
	"transform-deploy/control-plane/internal/config"
	"transform-deploy/control-plane/internal/edge"
)

type sbx struct {
	ID            string  `json:"id"`
	Name          string  `json:"name"`
	Runtime       string  `json:"runtime"`
	Vcpu          int     `json:"vcpu"`
	MemoryGb      int     `json:"memory_gb"`
	TimeoutMin    int     `json:"timeout_min"`
	Status        string  `json:"status"`
	StoppedReason *string `json:"stopped_reason"`
	ExpiresAt     time.Time
	SnapshotID    *string `json:"snapshot_id"`
	Ports         []struct {
		Port int    `json:"port"`
		URL  string `json:"url"`
	} `json:"ports"`
	Env []struct {
		Key    string  `json:"key"`
		Value  *string `json:"value"`
		Secret bool    `json:"secret"`
	} `json:"env"`
}

func decode[T any](t *testing.T, body string) T {
	t.Helper()
	var v T
	if err := json.Unmarshal([]byte(body), &v); err != nil {
		t.Fatalf("%v: %s", err, body)
	}
	return v
}

func (w *world) sandboxLogs(id string) string {
	w.t.Helper()
	r := w.dev.Do("GET", "/api/v1/orgs/acme/sandboxes/"+id+"/logs", nil)
	if r.Status != 200 {
		w.t.Fatalf("logs: %d %s", r.Status, r.Body)
	}
	var out struct {
		Items []struct{ Stream, Text string } `json:"items"`
	}
	must(w.t, json.Unmarshal([]byte(r.Body), &out))
	var b strings.Builder
	for _, l := range out.Items {
		fmt.Fprintf(&b, "%s: %s\n", l.Stream, l.Text)
	}
	return b.String()
}

// answerExec answers a command the control plane runs in a sandbox (the clone): what it printed and its status.
func answerExec(h *host, want []string, printed string, code int32) *pb.ExecStart {
	h.w.t.Helper()
	cmd := h.next()
	ex := cmd.GetExecStart()
	if ex == nil || !slices.Equal(ex.Command, want) {
		h.w.t.Fatalf("expected the command %q, got %v", want, cmd)
	}
	if printed != "" {
		h.Agent.Reply(cmd.RequestId, &pb.ExecOutput{Stream: pb.LogChunk_STDERR, Data: []byte(printed)})
	}
	h.Agent.Reply(cmd.RequestId, &pb.CommandResult{Summary: "exited", Detail: &pb.CommandResult_Exec{Exec: &pb.ExecResult{ExitCode: code}}})
	return ex
}

// A sandbox from start to deletion against a scripted host: the hardened container it asks for, the clone with its
// variables, its ports through the router, the plan's limits, extending, snapshots and starting from one, what it
// used, stopping on request and at its timeout, and deletion.
func TestASandboxRunsOnAHostUntilItIsStoppedOrItsTimeIsUp(t *testing.T) {
	w := newWorld(t, withEnv("CP_EDGE_DOMAIN", platformDomain), withEnv("CP_SANDBOX_RUNTIMES", "node22=node:22-bookworm,python312=python:3.12-bookworm,ubuntu=buildpack-deps:noble"))
	h := w.addHost("host-1", capacity(16, 65536))
	ctx := context.Background()
	base := "/api/v1/orgs/acme/sandboxes"

	// Nothing yet, and the plan's limit.
	if r := w.viewer.Do("GET", base, nil); r.Status != 200 || strings.TrimSpace(r.Body) != `{"items":[],"limit":1,"running":0}` {
		t.Fatalf("empty: %d %s", r.Status, r.Body)
	}
	if r := w.viewer.Do("POST", base, map[string]any{}); r.Status != 403 {
		t.Fatalf("a viewer created one: %d %s", r.Status, r.Body)
	}
	// What the dashboard refuses, refused in its words.
	for _, c := range []struct {
		body map[string]any
		want string
	}{
		{map[string]any{"name": "-bad"}, "Use up to 32 letters"},
		{map[string]any{"runtime": "cobol"}, "Pick one of the runtimes offered."},
		{map[string]any{"vcpu": 3}, "vCPUs can be 1, 2, 4, 8."},
		{map[string]any{"vcpu": 4, "memory_gb": 2}, "Give each vCPU at least 1 GB of memory."},
		{map[string]any{"timeout_min": 7}, "Pick one of the timeouts offered."},
		{map[string]any{"timeout_min": 180}, "Your plan allows sandboxes of up to 60 minutes."},
		{map[string]any{"env": []map[string]any{{"key": "TRANSFORM_X", "value": "1"}}}, "Names starting with TRANSFORM_ are reserved."},
		{map[string]any{"repo_url": "http://example.com/x"}, "Use an https address"},
		{map[string]any{"ref": "--upload-pack=x"}, "Use a branch, tag or commit"},
	} {
		if r := w.dev.Do("POST", base, c.body); r.Status != 400 || !strings.Contains(r.Body, c.want) {
			t.Fatalf("%v: %d %s", c.body, r.Status, r.Body)
		}
	}

	// A sandbox with a repository, a variable, a secret and a port.
	r := w.dev.Do("POST", base, map[string]any{
		"name": "agent-box", "repo_url": "https://user:tok3n@git.example.test/acme/app", "ref": "v1.2",
		"ports": []int{3000}, "env": []map[string]any{{"key": "MODE", "value": "dev"}, {"key": "API_KEY", "value": "s3cret", "secret": true}},
	})
	if r.Status != 201 {
		t.Fatalf("create: %d %s", r.Status, r.Body)
	}
	sb := decode[sbx](t, r.Body)
	hex := strings.ReplaceAll(sb.ID, "-", "")
	wantURL := "https://" + hex + "-3000.sandbox." + platformDomain
	if sb.Status != "running" || sb.Runtime != "node22" || sb.Vcpu != 2 || sb.MemoryGb != 4 || sb.TimeoutMin != 30 ||
		len(sb.Ports) != 1 || sb.Ports[0].URL != wantURL || len(sb.Env) != 2 || sb.Env[1].Value != nil || *sb.Env[0].Value != "dev" {
		t.Fatalf("created: %s", r.Body)
	}
	if strings.Contains(r.Body, "s3cret") {
		t.Fatal("a secret's value was returned")
	}
	// The host is asked for a hardened sandbox container: its own app name, size, network and the port.
	start := h.next()
	dc := start.GetDeployContainer()
	if dc == nil || dc.App != agentgw.SandboxApp(uuid.MustParse(sb.ID)) || dc.Image != "node:22-bookworm" || dc.Network != "sbx-"+w.org.ID.String() ||
		dc.Resources.GetNanoCpus() != 2e9 || dc.Resources.GetMemoryBytes() != 4<<30 || len(dc.Ports) != 1 || dc.Ports[0].ContainerPort != 3000 || len(dc.Command) == 0 {
		t.Fatalf("start: %v", start)
	}
	if _, ok := dc.Env["API_KEY"]; ok {
		t.Fatal("the variables were put in the container's own environment")
	}
	hostPort := int(dc.Ports[0].HostPort)
	// Before the host says it runs: no shell yet.
	if r := w.dev.Do("POST", base+"/"+sb.ID+"/shell-tickets", nil); r.Status != 409 || !strings.Contains(r.Body, "still starting") {
		t.Fatalf("a shell while starting: %d %s", r.Status, r.Body)
	}
	h.succeed(start)
	// Then the repository is cloned with the sandbox's variables, and the ref checked out.
	clone := answerExec(h, []string{"git", "clone", "--", "https://user:tok3n@git.example.test/acme/app", "/workspace"},
		"Cloning into '/workspace'...\nfatal-ish: https://user:tok3n@git.example.test said hello\n", 0)
	if clone.Workdir != "/workspace" || !slices.Contains(clone.Env, "API_KEY=s3cret") || !slices.Contains(clone.Env, "MODE=dev") {
		t.Fatalf("clone: %v", clone)
	}
	answerExec(h, []string{"git", "-C", "/workspace", "checkout", "v1.2"}, "", 0)
	eventually(t, 10*time.Second, "the sandbox to be ready", func() bool { return strings.Contains(w.sandboxLogs(sb.ID), "Sandbox ready.") })
	logs := w.sandboxLogs(sb.ID)
	for _, want := range []string{"Sandbox agent-box created: 2 vCPU, 4 GB, node22", "Port 3000 is exposed at " + wantURL,
		"Cloning https://***@git.example.test/acme/app into /workspace", "stderr: Cloning into '/workspace'...", "said hello", "Checked out v1.2"} {
		if !strings.Contains(logs, want) {
			t.Fatalf("missing %q in:\n%s", want, logs)
		}
	}
	if strings.Contains(logs, "tok3n") {
		t.Fatalf("the repository's credentials reached the log:\n%s", logs)
	}

	// The port is served by the router at the sandbox's name.
	ln, err := (&net.ListenConfig{}).Listen(ctx, "tcp", "127.0.0.1:"+strconv.Itoa(hostPort))
	must(t, err)
	srv := &http.Server{Handler: http.HandlerFunc(func(rw http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(rw, "from the sandbox") }), ReadHeaderTimeout: time.Second}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })
	e := w.startEdge(func(_ *config.EdgeRole, s *edge.Server) { s.Loader.SandboxDomain = "sandbox." + platformDomain })
	sandboxHost := hex + "-3000.sandbox." + platformDomain
	if body := e.waitServes(sandboxHost, 200); body != "from the sandbox" {
		t.Fatalf("through the router: %q", body)
	}

	// One running sandbox on this plan; the name is taken while it runs.
	if r := w.dev.Do("POST", base, map[string]any{}); r.Status != 409 || !strings.Contains(r.Body, "Your plan allows 1 running sandbox. Stop one first.") {
		t.Fatalf("over the limit: %d %s", r.Status, r.Body)
	}
	w.setPlan("team")
	if r := w.dev.Do("POST", base, map[string]any{"name": "AGENT-box"}); r.Status != 409 || !strings.Contains(r.Body, "A running sandbox called AGENT-box already exists.") {
		t.Fatalf("name taken: %d %s", r.Status, r.Body)
	}

	// Variables: a secret sent without a value keeps it; one left out is gone.
	r = w.dev.Do("PUT", base+"/"+sb.ID+"/env", map[string]any{"env": []map[string]any{{"key": "API_KEY", "secret": true}, {"key": "NEW", "value": "1"}}})
	if r.Status != 200 || strings.Contains(r.Body, "MODE") || !strings.Contains(r.Body, `{"key":"API_KEY","secret":true}`) {
		t.Fatalf("env: %d %s", r.Status, r.Body)
	}
	if r := w.dev.Do("PUT", base+"/"+sb.ID+"/env", map[string]any{"env": []map[string]any{{"key": "A"}, {"key": "A"}}}); r.Status != 400 || !strings.Contains(r.Body, "A is listed twice.") {
		t.Fatalf("duplicate: %d %s", r.Status, r.Body)
	}

	// Extending, up to the plan's longest.
	r = w.dev.Do("POST", base+"/"+sb.ID+"/extend", map[string]any{"minutes": 60})
	if got := decode[sbx](t, r.Body); r.Status != 200 || got.TimeoutMin != 90 {
		t.Fatalf("extend: %d %s", r.Status, r.Body)
	}
	if r := w.dev.Do("POST", base+"/"+sb.ID+"/extend", map[string]any{"minutes": 45}); r.Status != 400 {
		t.Fatalf("45 minutes: %d %s", r.Status, r.Body)
	}
	_, err = w.app.Store.Pool.Exec(ctx, `update sandboxes set expires_at = now() + interval '290 minutes' where id = $1`, sb.ID)
	must(t, err)
	if r := w.dev.Do("POST", base+"/"+sb.ID+"/extend", map[string]any{"minutes": 15}); r.Status != 409 || !strings.Contains(r.Body, "at most 300 minutes") {
		t.Fatalf("past the plan: %d %s", r.Status, r.Body)
	}

	// A snapshot: the host saves the filesystem to the registry.
	r0 := make(chan struct {
		status int
		body   string
	}, 1)
	go func() {
		r := w.dev.Do("POST", base+"/"+sb.ID+"/snapshots", map[string]any{"name": "with-deps"})
		r0 <- struct {
			status int
			body   string
		}{r.Status, r.Body}
	}()
	snapCmd := h.next()
	sc := snapCmd.GetSnapshotContainer()
	if sc == nil || sc.App != dc.App || !strings.HasPrefix(sc.Image, "registry.test:5000/"+w.org.ID.String()+"/sandbox-snapshots:") || sc.RegistryAuth == "" {
		t.Fatalf("snapshot: %v", snapCmd)
	}
	h.accept(snapCmd)
	h.Agent.Reply(snapCmd.RequestId, &pb.CommandResult{Summary: "pushed", Detail: &pb.CommandResult_Snapshot{Snapshot: &pb.SnapshotResult{SizeBytes: 123456789, Digest: "sha256:abc"}}})
	res := <-r0
	if res.status != 201 || !strings.Contains(res.body, `"size_bytes":123456789`) || !strings.Contains(res.body, `"sandbox_name":"agent-box"`) {
		t.Fatalf("snapshot: %d %s", res.status, res.body)
	}
	snap := decode[struct{ ID string }](t, res.body)
	if r := w.viewer.Do("GET", "/api/v1/orgs/acme/snapshots", nil); r.Status != 200 || !strings.Contains(r.Body, `"name":"with-deps"`) {
		t.Fatalf("list snapshots: %d %s", r.Status, r.Body)
	}

	// A sandbox from the snapshot starts from its image, pulled with a ticket, at its size.
	r = w.dev.Do("POST", base, map[string]any{"name": "from-snap", "snapshot_id": snap.ID})
	if r.Status != 201 {
		t.Fatalf("from a snapshot: %d %s", r.Status, r.Body)
	}
	second := decode[sbx](t, r.Body)
	if second.SnapshotID == nil || *second.SnapshotID != snap.ID {
		t.Fatalf("from a snapshot: %s", r.Body)
	}
	start2 := h.next()
	if d := start2.GetDeployContainer(); d == nil || d.Image != sc.Image || d.RegistryAuth == "" {
		t.Fatalf("start from a snapshot: %v", start2)
	}
	h.succeed(start2)
	eventually(t, 10*time.Second, "the second sandbox to be ready", func() bool { return strings.Contains(w.sandboxLogs(second.ID), "Sandbox ready.") })
	if !strings.Contains(w.sandboxLogs(second.ID), "Restored filesystem from with-deps") {
		t.Fatal(w.sandboxLogs(second.ID))
	}

	// What it used: the host's readings (the gateway keeps one report per host every five seconds).
	for i, rx := range []uint64{1000, 5000} {
		if i > 0 {
			time.Sleep(5100 * time.Millisecond)
		}
		h.Agent.Reply("", &pb.Metrics{Containers: []*pb.ContainerMetrics{{App: dc.App, CpuPct: 50, NetRx: rx, NetTx: rx * 2}}})
	}
	eventually(t, 10*time.Second, "the usage to be recorded", func() bool {
		r := w.viewer.Do("GET", "/api/v1/orgs/acme/sandbox-usage", nil)
		return r.Status == 200 && strings.Contains(r.Body, `"transfer_in":5000,"transfer_out":10000`)
	})
	if n := w.count(`select count(*) from sandboxes where id = $1 and cpu_seconds > 1`, sb.ID); n != 1 {
		t.Fatal("cpu seconds were not counted")
	}
	r = w.viewer.Do("GET", "/api/v1/orgs/acme/sandbox-usage", nil)
	usage := decode[struct {
		Series []struct{ Created, Running int } `json:"series"`
	}](t, r.Body)
	if len(usage.Series) != 24 || usage.Series[23].Created != 2 || usage.Series[23].Running != 2 {
		t.Fatalf("usage: %s", r.Body)
	}

	// Stopping on request: the container goes and so does the name.
	r = w.dev.Do("POST", base+"/"+sb.ID+"/stop", nil)
	if got := decode[sbx](t, r.Body); r.Status != 200 || got.Status != "stopped" || got.StoppedReason == nil || *got.StoppedReason != "requested" {
		t.Fatalf("stop: %d %s", r.Status, r.Body)
	}
	if stop := h.next(); stop.GetStopContainer().GetApp() != dc.App || !stop.GetStopContainer().GetRemove() {
		t.Fatalf("stop: %v", stop)
	}
	if n := w.count(`select count(*) from sandbox_ports where sandbox_id = $1`, sb.ID); n != 0 {
		t.Fatalf("%d ports kept", n)
	}
	e.waitServes(sandboxHost, 404)
	if r := w.dev.Do("POST", base+"/"+sb.ID+"/stop", nil); r.Status != 409 || !strings.Contains(r.Body, "agent-box is not running.") {
		t.Fatalf("stop again: %d %s", r.Status, r.Body)
	}
	if r := w.dev.Do("POST", base+"/"+sb.ID+"/shell-tickets", nil); r.Status != 409 {
		t.Fatalf("a shell in a stopped one: %d %s", r.Status, r.Body)
	}

	// The second one's time runs out: it reads as stopped at once, and the task removes it.
	_, err = w.app.Store.Pool.Exec(ctx, `update sandboxes set expires_at = now() - interval '1 second' where id = $1`, second.ID)
	must(t, err)
	if got := decode[sbx](t, w.viewer.Do("GET", base+"/"+second.ID, nil).Body); got.Status != "stopped" || *got.StoppedReason != "timeout" {
		t.Fatalf("past its time: %+v", got)
	}
	must(t, w.app.App.Background.RunOnce(ctx, "sandboxes"))
	if stop := h.next(); stop.GetStopContainer() == nil {
		t.Fatalf("expected a stop, got %v", stop)
	}
	if !strings.Contains(w.sandboxLogs(second.ID), "Stopped: the 30 minute timeout passed.") {
		t.Fatal(w.sandboxLogs(second.ID))
	}

	// A start the host refuses stops the sandbox, with why.
	r = w.dev.Do("POST", base, map[string]any{"name": "doomed", "runtime": "python312", "vcpu": 1, "memory_gb": 1, "timeout_min": 5})
	if r.Status != 201 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	doomed := decode[sbx](t, r.Body)
	bad := h.next()
	h.accept(bad)
	h.Agent.Reply(bad.RequestId, &pb.CommandError{Code: pb.ErrorCode_INTERNAL, Message: "pull access denied"})
	eventually(t, 10*time.Second, "the failed start to be recorded", func() bool { return strings.Contains(w.sandboxLogs(doomed.ID), "Could not start: pull access denied") })
	if got := decode[sbx](t, w.viewer.Do("GET", base+"/"+doomed.ID, nil).Body); got.Status != "stopped" || got.StoppedReason != nil {
		t.Fatalf("failed start: %+v", got)
	}

	// Deleting: the record and its log go; the snapshot stays.
	if r := w.dev.Do("DELETE", base+"/"+sb.ID, nil); r.Status != 204 {
		t.Fatalf("delete: %d %s", r.Status, r.Body)
	}
	if r := w.viewer.Do("GET", base+"/"+sb.ID, nil); r.Status != 404 {
		t.Fatalf("deleted: %d %s", r.Status, r.Body)
	}
	if n := w.count(`select count(*) from sandbox_logs where sandbox_id = $1`, sb.ID); n != 0 {
		t.Fatalf("%d log lines kept", n)
	}
	if r := w.dev.Do("DELETE", "/api/v1/orgs/acme/snapshots/"+snap.ID, nil); r.Status != 204 {
		t.Fatalf("delete snapshot: %d %s", r.Status, r.Body)
	}
	if r := w.viewer.Do("GET", "/api/v1/orgs/acme/snapshots", nil); strings.TrimSpace(r.Body) != `{"items":[]}` {
		t.Fatalf("snapshots: %s", r.Body)
	}
	if n := w.count(`select count(*) from audit_log where action like 'sandbox.%'`); n < 8 {
		t.Fatalf("%d audit entries", n)
	}
}
