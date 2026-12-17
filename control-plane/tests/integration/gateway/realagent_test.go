package gateway_test

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	pb "transform-deploy/control-plane/gen/deployer/v1"
	"transform-deploy/control-plane/internal/agentgw"
	"transform-deploy/control-plane/internal/hostadmin"
)

// agentBinary is the real Rust agent, built with `cargo build --release` in host-agent.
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

type process struct {
	cmd  *exec.Cmd
	logs *syncBuf
	done chan struct{}
}

type syncBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuf) Write(p []byte) (int, error) { s.mu.Lock(); defer s.mu.Unlock(); return s.b.Write(p) }
func (s *syncBuf) String() string              { s.mu.Lock(); defer s.mu.Unlock(); return s.b.String() }

// startAgent runs the real agent against the gateway and stops it (by pid) when the test ends.
func startAgent(t *testing.T, bin, addr, dir, agentID string) *process {
	t.Helper()
	host, port, _ := strings.Cut(addr, ":")
	_ = host
	cmd := exec.CommandContext(context.Background(), bin) //nolint:gosec // the agent binary built from this repository
	cmd.Env = append(os.Environ(),
		"AGENT_CONTROL_PLANE_URL=https://localhost:"+port,
		"AGENT_ID="+agentID,
		"AGENT_TLS_CERT="+filepath.Join(dir, "agent.pem"),
		"AGENT_TLS_KEY="+filepath.Join(dir, "agent.key"),
		"AGENT_TLS_CA="+filepath.Join(dir, "ca.pem"),
		"AGENT_TLS_DOMAIN=localhost",
		"AGENT_STATE_DIR="+t.TempDir(),
		"AGENT_HEARTBEAT_SECS=1",
		"AGENT_METRICS_INTERVAL_SECS=1",
		"RUST_LOG=info",
	)
	logs := &syncBuf{}
	cmd.Stdout, cmd.Stderr = logs, logs
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	p := &process{cmd: cmd, logs: logs, done: make(chan struct{})}
	go func() { _ = cmd.Wait(); close(p.done) }()
	t.Cleanup(p.stop)
	return p
}

// stop ends the agent process we started (only that pid).
func (p *process) stop() {
	select {
	case <-p.done:
		return
	default:
	}
	_ = p.cmd.Process.Signal(syscall.SIGTERM)
	select {
	case <-p.done:
	case <-time.After(5 * time.Second):
		_ = p.cmd.Process.Kill()
		<-p.done
	}
}

func TestTheRealAgentTalksToTheGateway(t *testing.T) {
	bin := agentBinary(t)
	r := newRig(t)
	e, err := hostadmin.Enroll(context.Background(), r.app.Store, r.ca, "rust-agent-1", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir() + "/creds"
	if err := hostadmin.WriteBundle(dir, e, r.ca); err != nil {
		t.Fatal(err)
	}
	proc := startAgent(t, bin, r.app.AgentAddr(), dir, e.Host.AgentID)
	online := func() bool {
		h, _ := r.app.Store.GetHost(context.Background(), e.Host.ID)
		return h.Status == "online"
	}
	eventually(t, 20*time.Second, "the agent to come online\n"+proc.logs.String(), online)

	got, _ := r.app.Store.GetHost(context.Background(), e.Host.ID)
	if got.AgentVersion == "" || got.Hostname == "" || len(got.Capabilities) < 3 {
		t.Fatalf("hello not recorded: %+v", got)
	}

	t.Run("a status command round trips", func(t *testing.T) {
		id, err := r.gw.Submit(context.Background(), e.Host.ID, statusCmd("s-000000000000"), time.Time{})
		if err != nil {
			t.Fatal(err)
		}
		c := r.waitStatus(id, "succeeded")
		var res struct{ Status struct{ Exists bool } }
		if err := json.Unmarshal(c.Result, &res); err != nil || res.Status.Exists {
			t.Fatalf("%s %v", c.Result, err)
		}
		if c.AcceptedAt == nil {
			t.Fatal("the agent's acceptance was not recorded")
		}
	})
	t.Run("a bad command is refused by the agent, not swallowed", func(t *testing.T) {
		id, _ := r.gw.Submit(context.Background(), e.Host.ID, statusCmd("../../etc"), time.Time{})
		c := r.waitStatus(id, "failed")
		if !strings.Contains(string(c.Error), "INVALID_ARGUMENT") {
			t.Fatalf("%s", c.Error)
		}
	})
	t.Run("logs of a missing app end with the agent's error", func(t *testing.T) {
		ls, err := r.gw.OpenLogs(context.Background(), e.Host.ID, &pb.StreamLogs{App: "s-000000000000"})
		if err != nil {
			t.Fatal(err)
		}
		var done *agentgw.LogDone
		for ev := range ls.C {
			if ev.Done != nil {
				done = ev.Done
			}
		}
		if done == nil || done.OK || done.Code != "NOT_FOUND" {
			t.Fatalf("%+v", done)
		}
	})
	t.Run("metrics arrive", func(t *testing.T) {
		eventually(t, 15*time.Second, "metrics", func() bool {
			_, err := r.app.Store.LatestHostMetrics(context.Background(), e.Host.ID)
			return err == nil
		})
		row, _ := r.app.Store.LatestHostMetrics(context.Background(), e.Host.ID)
		var p struct {
			Host struct {
				MemTotal uint64 `json:"mem_total"`
			} `json:"host"`
		}
		if err := json.Unmarshal(row.Payload, &p); err != nil || p.Host.MemTotal == 0 {
			t.Fatalf("%s", row.Payload)
		}
	})
	t.Run("an agent that dies is noticed, and what was queued is delivered when it returns", func(t *testing.T) {
		proc.stop()
		eventually(t, 15*time.Second, "offline", func() bool { return !online() })
		id, _ := r.gw.Submit(context.Background(), e.Host.ID, statusCmd("s-111111111111"), time.Time{})
		if c := r.command(id); c.Status != "pending" {
			t.Fatalf("%s", c.Status)
		}
		startAgent(t, bin, r.app.AgentAddr(), dir, e.Host.AgentID)
		r.waitStatus(id, "succeeded")
	})
}

func TestTheRealAgentIsRefusedAfterRotation(t *testing.T) {
	bin := agentBinary(t)
	r := newRig(t)
	e, err := hostadmin.Enroll(context.Background(), r.app.Store, r.ca, "rust-agent-2", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir() + "/creds"
	if err := hostadmin.WriteBundle(dir, e, r.ca); err != nil {
		t.Fatal(err)
	}
	if _, err := hostadmin.Rotate(context.Background(), r.app.Store, r.ca, "rust-agent-2"); err != nil {
		t.Fatal(err)
	}
	proc := startAgent(t, bin, r.app.AgentAddr(), dir, e.Host.AgentID) // still holds the old certificate
	time.Sleep(4 * time.Second)
	if h, _ := r.app.Store.GetHost(context.Background(), e.Host.ID); h.Status == "online" {
		t.Fatalf("a revoked certificate got a session\n%s", proc.logs.String())
	}
}
