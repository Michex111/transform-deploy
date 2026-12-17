package deploy_test

import (
	"bytes"
	"context"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/google/go-containerregistry/pkg/v1"
	"github.com/google/go-containerregistry/pkg/v1/mutate"
	"github.com/google/go-containerregistry/pkg/v1/tarball"
	"github.com/google/uuid"

	"transform-deploy/control-plane/internal/agentgw"
	"transform-deploy/control-plane/internal/hostadmin"
	"transform-deploy/control-plane/internal/registry"
	"transform-deploy/control-plane/internal/store/db"
	"transform-deploy/control-plane/tests/support"
)

type syncBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuf) Write(p []byte) (int, error) { s.mu.Lock(); defer s.mu.Unlock(); return s.b.Write(p) }
func (s *syncBuf) String() string              { s.mu.Lock(); defer s.mu.Unlock(); return s.b.String() }

func agentBinary(t *testing.T) string {
	t.Helper()
	p, err := filepath.Abs("../../../../host-agent/target/release/transform-agent")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(p); err != nil {
		t.Skipf("the real agent is not built (%s): run cargo build --release in host-agent", p)
	}
	return p
}

// startRealAgent enrolls a host and runs the real agent against the gateway; the process is stopped by pid when the test ends.
func (w *world) startRealAgent(name string, opts ...hostOpt) (db_host *host, logs *syncBuf) {
	w.t.Helper()
	h := w.enroll(name, opts...)
	e, err := hostadmin.Rotate(context.Background(), w.app.Store, w.ca, name)
	must(w.t, err)
	dir := w.t.TempDir() + "/creds"
	must(w.t, hostadmin.WriteBundle(dir, e, w.ca))
	_, port, _ := strings.Cut(w.app.AgentAddr(), ":")
	cmd := exec.CommandContext(context.Background(), agentBinary(w.t)) //nolint:gosec // the agent binary built from this repository
	cmd.Env = append(os.Environ(),
		"AGENT_CONTROL_PLANE_URL=https://localhost:"+port, "AGENT_ID="+e.Host.AgentID,
		"AGENT_TLS_CERT="+filepath.Join(dir, "agent.pem"), "AGENT_TLS_KEY="+filepath.Join(dir, "agent.key"), "AGENT_TLS_CA="+filepath.Join(dir, "ca.pem"),
		"AGENT_TLS_DOMAIN=localhost", "AGENT_STATE_DIR="+w.t.TempDir(), "AGENT_HEARTBEAT_SECS=1", "AGENT_METRICS_INTERVAL_SECS=2", "RUST_LOG=info")
	logs = &syncBuf{}
	cmd.Stdout, cmd.Stderr = logs, logs
	must(w.t, cmd.Start())
	done := make(chan struct{})
	go func() { _ = cmd.Wait(); close(done) }()
	w.t.Cleanup(func() {
		select {
		case <-done:
			return
		default:
		}
		_ = cmd.Process.Signal(syscall.SIGTERM)
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			_ = cmd.Process.Kill()
			<-done
		}
	})
	eventually(w.t, 30*time.Second, "the real agent to come online\n"+logs.String(), func() bool {
		got, _ := w.app.Store.GetHost(context.Background(), e.Host.ID)
		return got.Status == "online"
	})
	h.Host = e.Host
	return h, logs
}

func dockerOut(t *testing.T, args ...string) string {
	t.Helper()
	out, err := exec.CommandContext(context.Background(), "docker", args...).CombinedOutput() //nolint:gosec // fixed docker subcommands
	if err != nil {
		t.Fatalf("docker %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// runnableImage is busybox serving HTTP on port 9000 (or exiting at once).
func runnableImage(t *testing.T, crash bool) v1.Image {
	t.Helper()
	tar := filepath.Join(t.TempDir(), "busybox.tar")
	dockerOut(t, "save", "busybox:latest", "-o", tar)
	img, err := tarball.ImageFromPath(tar, nil)
	must(t, err)
	cmd := []string{"httpd", "-f", "-p", "9000", "-h", "/"}
	if crash {
		cmd = []string{"sh", "-c", `echo starting; echo "boom token=$WORKER_TOKEN" >&2; exit 3`}
	}
	cfg, err := img.ConfigFile()
	must(t, err)
	cfg = cfg.DeepCopy()
	cfg.Config.Cmd, cfg.Config.Entrypoint = cmd, nil
	img, err = mutate.ConfigFile(img, cfg)
	must(t, err)
	return img
}

func TestARealAgentRunsWhatTheControlPlaneDeploys(t *testing.T) {
	support.RequireDocker(t)
	agentBinary(t)
	sessionSecret := []byte("0123456789abcdef0123456789abcdef-test")
	ticketSecret, err := registry.TicketSecret(sessionSecret)
	must(t, err)
	reg := support.RealRegistryWith(t, ticketSecret)
	w := newWorld(t, withEnv("CP_REGISTRY_ADDR", reg.Addr), withEnv("CP_REGISTRY_INSECURE", "true"),
		withEnv("CP_DEPLOY_QUEUE_TIMEOUT", "2m"), withEnv("CP_DEPLOY_TIMEOUT", "2m"), withEnv("CP_DEPLOY_POLL", "200ms"))
	h, logs := w.startRealAgent("real-1", capacity(4, 8192))
	t.Cleanup(func() {
		if t.Failed() {
			t.Logf("agent log:\n%s", logs.String())
		}
	})

	_, _ = w.pushHead(zero)
	w.giveAPISecrets()
	se := w.serviceEnv("worker")
	// The organization's network is made by the agent; it is this test's own (named after its org id).
	network := "transform-net-" + w.org.ID.String()
	t.Cleanup(func() { _ = exec.CommandContext(context.Background(), "docker", "network", "rm", network).Run() }) //nolint:gosec // this test's own network
	// The agent names the container "transform-<app>" (and keeps the previous one as "-PREV" during a replacement).
	// These names derive from this test's own service environment, so they belong to no one else.
	app := "transform-" + agentgw.AppName(se.ID)
	t.Cleanup(func() {
		for _, name := range []string{app, app + "-PREV"} {
			_ = exec.CommandContext(context.Background(), "docker", "rm", "-f", name).Run() //nolint:gosec // this test's own container
		}
	})

	// "Build" the worker: push a runnable image to the registry the way a worker would.
	svcID := w.lastBuild("worker").ServiceID
	push := func(img v1.Image, tag string) string {
		t.Helper()
		tk := reg.Ticket(t, registry.PushGrants(w.org.ID), time.Minute)
		digest, err := reg.Client().Push(context.Background(), tk, registry.RepoName(w.org.ID, svcID), tag, img)
		must(t, err)
		return digest
	}
	good := push(runnableImage(t, false), "b-1")
	w.finishBuildAs(w.lastBuild("worker").ID, good)

	d := w.waitStatusLong(w.lastDeployment("worker").ID, 120*time.Second, "succeeded", "failed")
	if d.Status != "succeeded" {
		t.Fatalf("%v\n%s\nagent:\n%s", d.Error, strings.Join(w.events(d.ID), "\n"), logs.String())
	}
	if got := dockerOut(t, "inspect", "-f", "{{.State.Running}} {{.Config.Image}}", app); !strings.HasPrefix(got, "true ") || !strings.HasSuffix(got, good) {
		t.Fatalf("%s", got)
	}
	env := dockerOut(t, "inspect", "-f", "{{range .Config.Env}}{{println .}}{{end}}", app)
	for _, want := range []string{"PORT=9000", "TRANSFORM_SERVICE=worker", "TRANSFORM_ENVIRONMENT=production"} {
		if !strings.Contains(env, want) {
			t.Errorf("the container lacks %s:\n%s", want, env)
		}
	}
	var port int
	w.q(`select port from deployment_targets where deployment_id = $1`, d.ID).scan(&port)
	// The port is published on the host's own address (what the agent reported), not on every interface.
	var addr string
	w.q(`select coalesce(host(private_ip), '127.0.0.1') from hosts where id = $1`, h.Host.ID).scan(&addr)
	if got := dockerOut(t, "port", app, "9000/tcp"); strings.TrimSpace(got) != addr+":"+strconv.Itoa(port) {
		t.Fatalf("published on %q, want %s:%d", got, addr, port)
	}
	if addr != "127.0.0.1" {
		if c, err := dial("127.0.0.1", port); err == nil {
			_ = c.Close()
			t.Fatalf("the service also answers on 127.0.0.1:%d although it is published on %s", port, addr)
		}
	}
	// Limits, hardening and the organization's network, as the agent applied them.
	for format, want := range map[string]string{
		"{{.HostConfig.Memory}}":      strconv.FormatInt(256<<20, 10),
		"{{.HostConfig.NanoCpus}}":    "250000000",
		"{{.HostConfig.PidsLimit}}":   "1024",
		"{{.HostConfig.SecurityOpt}}": "[no-new-privileges]",
	} {
		if got := dockerOut(t, "inspect", "-f", format, app); got != want {
			t.Errorf("%s = %s, want %s", format, got, want)
		}
	}
	if got := dockerOut(t, "inspect", "-f", "{{json .NetworkSettings.Networks}}", app); !strings.Contains(got, network) {
		t.Errorf("the container is not on %s: %s", network, got)
	}
	conn, err := dial(addr, port)
	if err != nil {
		t.Fatalf("the service does not listen on its host port %d: %v", port, err)
	}
	_ = conn.Close()
	id1 := dockerOut(t, "inspect", "-f", "{{.Id}}", app)

	// A variable change replaces the container, on the same port, from the same image.
	if r := w.setEnv("worker", w.owner, [3]string{"GREETING", "hello", ""}, [3]string{"WORKER_TOKEN", "tok-s3cr3t-value", "secret"}); r.Status != 200 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	w.waitCount("worker", 2)
	d2 := w.waitStatusLong(w.lastDeployment("worker").ID, 120*time.Second, "succeeded", "failed")
	if d2.Status != "succeeded" {
		t.Fatalf("%v\n%s", d2.Error, logs.String())
	}
	if id2 := dockerOut(t, "inspect", "-f", "{{.Id}}", app); id2 == id1 {
		t.Fatal("the container was not replaced")
	}
	if got := dockerOut(t, "inspect", "-f", "{{range .Config.Env}}{{println .}}{{end}}", app); !strings.Contains(got, "GREETING=hello") {
		t.Fatalf("%s", got)
	}
	var port2 int
	w.q(`select port from deployment_targets where deployment_id = $1`, d2.ID).scan(&port2)
	if port2 != port {
		t.Fatalf("port %d -> %d", port, port2)
	}

	// A version that crashes is rolled back by the host: the old one keeps serving, and the control plane says why.
	prev := w.src.Head()
	w.src.Write("services/worker/main.go", "package main // crashes\n")
	_ = w.src.Commit("crashing worker")
	_, _ = w.pushHead(prev)
	bad := push(runnableImage(t, true), "b-2")
	w.finishBuildAs(w.lastBuild("worker").ID, bad)
	w.waitCount("worker", 3)
	d3 := w.waitStatusLong(w.lastDeployment("worker").ID, 120*time.Second, "succeeded", "failed")
	if d3.Status != "failed" || d3.Error == nil {
		t.Fatalf("%+v", d3)
	}
	detail := w.viewer.Do("GET", "/api/v1/orgs/acme/deployments/"+d3.ID.String(), nil)
	if strings.Contains(detail.Body, "tok-s3cr3t-value") {
		t.Fatalf("a secret printed by the crashing container reached the API: %s", detail.Body)
	}
	if !strings.Contains(detail.Body, "boom") || !strings.Contains(detail.Body, "HEALTH_CHECK_FAILED") {
		t.Fatalf("the failure does not say what the container printed: %s", detail.Body)
	}
	after := w.serviceEnv("worker")
	if after.CurrentDeploymentID.UUID != d2.ID {
		t.Fatalf("a failed deployment moved the pointer")
	}
	if got := dockerOut(t, "inspect", "-f", "{{.State.Running}} {{.Config.Image}}", app); !strings.HasPrefix(got, "true ") || !strings.HasSuffix(got, good) {
		t.Fatalf("the previous version is not running any more: %s", got)
	}
	conn, err = dial(addr, port)
	if err != nil {
		t.Fatalf("the previous version stopped listening: %v", err)
	}
	_ = conn.Close()
	_ = h
}

func (w *world) waitStatusLong(id uuid.UUID, d time.Duration, want ...string) (out db.Deployment) {
	w.t.Helper()
	eventually(w.t, d, "deployment "+id.String()+" to end", func() bool {
		var err error
		out, err = w.app.Store.GetDeployment(context.Background(), id)
		must(w.t, err)
		for _, s := range want {
			if out.Status == s {
				return true
			}
		}
		return false
	})
	return out
}

func dial(addr string, port int) (net.Conn, error) {
	return (&net.Dialer{Timeout: 3 * time.Second}).DialContext(context.Background(), "tcp", net.JoinHostPort(addr, strconv.Itoa(port)))
}
