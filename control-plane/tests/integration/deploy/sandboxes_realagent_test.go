package deploy_test

import (
	"context"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"transform-deploy/control-plane/internal/agentgw"
	"transform-deploy/control-plane/internal/config"
	"transform-deploy/control-plane/internal/edge"
	"transform-deploy/control-plane/internal/registry"
	"transform-deploy/control-plane/tests/support"
)

// TestARealSandboxRunsHardenedAndKeepsItsFilesInASnapshot drives the CLI against the real agent, a real registry
// and the router: a sandbox is a hardened container, commands run in /workspace with its variables, its port is
// served at its name, a snapshot keeps its files for the next sandbox, and stopping removes the container.
func TestARealSandboxRunsHardenedAndKeepsItsFilesInASnapshot(t *testing.T) {
	support.RequireDocker(t)
	agentBinary(t)
	sessionSecret := []byte("0123456789abcdef0123456789abcdef-test")
	ticketSecret, err := registry.TicketSecret(sessionSecret)
	must(t, err)
	reg := support.RealRegistryWith(t, ticketSecret)
	w := newWorld(t, withEnv("CP_REGISTRY_ADDR", reg.Addr), withEnv("CP_REGISTRY_INSECURE", "true"), withEnv("CP_EDGE_DOMAIN", platformDomain),
		// The image comes through the same mirror as the tests' other images: Docker Hub limits anonymous pulls.
		withEnv("CP_SANDBOX_RUNTIMES", "node22=mirror.gcr.io/library/busybox:latest,python312=mirror.gcr.io/library/busybox:latest,ubuntu=mirror.gcr.io/library/busybox:latest"))
	_, logs := w.startRealAgent("real-sandbox", capacity(8, 16384))
	t.Cleanup(func() {
		if t.Failed() {
			t.Logf("agent log:\n%s", logs.String())
		}
	})
	w.setPlan("team")
	network := "transform-net-sbx-" + w.org.ID.String()
	var containers []string
	t.Cleanup(func() {
		for _, c := range containers {
			_ = exec.CommandContext(context.Background(), "docker", "rm", "-f", c).Run() //nolint:gosec // this test's own containers
		}
		_ = exec.CommandContext(context.Background(), "docker", "network", "rm", network).Run() //nolint:gosec // this test's own network
	})
	c := newCLIRig(t, w, w.owner.Token)
	create := func(args ...string) string {
		t.Helper()
		code, out, er := c.run(append([]string{"sandbox", "create"}, args...)...)
		if code != 0 {
			t.Fatalf("create %v: %d %s %s", args, code, out, er)
		}
		id := strings.TrimSpace(out)
		containers = append(containers, "transform-"+agentgw.SandboxApp(uuid.MustParse(id)))
		return id
	}

	id := create("--name", "real-box", "--runtime", "ubuntu", "--vcpu", "1", "--memory", "1", "--timeout", "15m", "--port", "8080",
		"--env", "GREETING=hello", "--secret", "TOKEN=s3cret")
	name := "transform-" + agentgw.SandboxApp(uuid.MustParse(id))
	inspect := dockerOut(t, "inspect", "-f", "{{json .HostConfig.CapDrop}} {{.HostConfig.Init}} {{.HostConfig.NanoCpus}} {{.HostConfig.Memory}} {{range $k, $v := .NetworkSettings.Networks}}{{$k}}{{end}}", name)
	if inspect != `["ALL"] true 1000000000 1073741824 `+network {
		t.Fatalf("the container: %s", inspect)
	}

	// A command runs in /workspace with the sandbox's variables, secrets included; its status is its own.
	code, out, er := c.run("sandbox", "exec", "real-box", "--", "sh", "-c", "echo $GREETING $TOKEN; pwd; exit 4")
	if code != 4 || out != "hello s3cret\n/workspace\n" {
		t.Fatalf("exec: %d %q %q", code, out, er)
	}
	// Only the eight kept capabilities (chown, dac_override, fowner, fsetid, kill, setgid, setuid, net_bind_service): no raw sockets.
	if code, out, er = c.run("sandbox", "exec", id, "--", "sh", "-c", "grep CapEff /proc/self/status"); code != 0 || !strings.Contains(out, "00000000000004fb") {
		t.Fatalf("capabilities: %d %q %q", code, out, er)
	}

	// A file, served on the sandbox's port through the router.
	if code, out, er = c.run("sandbox", "exec", id, "--", "sh", "-c", "echo kept > /workspace/note && httpd -p 8080 -h /workspace"); code != 0 {
		t.Fatalf("serve: %d %q %q", code, out, er)
	}
	e := w.startEdge(func(_ *config.EdgeRole, s *edge.Server) { s.Loader.SandboxDomain = "sandbox." + platformDomain })
	host := strings.ReplaceAll(id, "-", "") + "-8080.sandbox." + platformDomain
	eventually(t, 20*time.Second, "the sandbox's port through the router", func() bool {
		resp, body := e.get(host, "/note")
		return resp.StatusCode == 200 && body == "kept\n"
	})

	// A snapshot keeps the files for a sandbox started from it.
	code, out, er = c.run("sandbox", "snapshot", id, "--name", "kept-files")
	if code != 0 {
		t.Fatalf("snapshot: %d %q %q", code, out, er)
	}
	snap := strings.TrimSpace(out)
	if code, out, _ = c.run("sandbox", "snapshots"); code != 0 || !strings.Contains(out, "kept-files") || !strings.Contains(out, "real-box") {
		t.Fatalf("snapshots: %d %s", code, out)
	}
	second := create("--name", "from-snap", "--snapshot", snap)
	if code, out, er = c.run("sandbox", "exec", second, "--", "cat", "/workspace/note"); code != 0 || out != "kept\n" {
		t.Fatalf("from the snapshot: %d %q %q", code, out, er)
	}

	// Stopping removes the container; the record and its log stay.
	if code, out, er = c.run("sandbox", "stop", "real-box"); code != 0 {
		t.Fatalf("stop: %d %q %q", code, out, er)
	}
	eventually(t, 30*time.Second, "the container to be removed", func() bool {
		return exec.CommandContext(context.Background(), "docker", "inspect", name).Run() != nil //nolint:gosec // this test's own container
	})
	if code, out, _ = c.run("sandbox", "list"); code != 0 || !strings.Contains(out, "stopped") || !strings.Contains(out, "1 of 10 running.") {
		t.Fatalf("list: %d %s", code, out)
	}
	if code, out, _ = c.run("sandbox", "logs", id); code != 0 || !strings.Contains(out, "Sandbox ready.") {
		t.Fatalf("logs: %d %s", code, out)
	}
	if code, _, er = c.run("sandbox", "exec", id, "--", "true"); code != 1 || !strings.Contains(er, "Start a new sandbox") {
		t.Fatalf("exec in a stopped one: %d %s", code, er)
	}
	if code, _, er = c.run("sandbox", "delete", "from-snap"); code != 0 {
		t.Fatalf("delete: %d %s", code, er)
	}
}
