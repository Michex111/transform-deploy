package deploy_test

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"transform-deploy/control-plane/internal/agentgw"
	"transform-deploy/control-plane/internal/registry"
	"transform-deploy/control-plane/tests/support"
)

// TestARealAgentGivesAShellInARealContainerThroughTheCommand runs the real command against the real agent and
// a real container: a command with its output and status, piped input, a terminal session, another instance,
// the plan's refusal, and a command that is interrupted.
func TestARealAgentGivesAShellInARealContainerThroughTheCommand(t *testing.T) {
	support.RequireDocker(t)
	agentBinary(t)
	sessionSecret := []byte("0123456789abcdef0123456789abcdef-test")
	ticketSecret, err := registry.TicketSecret(sessionSecret)
	must(t, err)
	reg := support.RealRegistryWith(t, ticketSecret)
	w := newWorld(t, withEnv("CP_REGISTRY_ADDR", reg.Addr), withEnv("CP_REGISTRY_INSECURE", "true"),
		withEnv("CP_DEPLOY_QUEUE_TIMEOUT", "2m"), withEnv("CP_DEPLOY_TIMEOUT", "2m"), withEnv("CP_DEPLOY_POLL", "200ms"))
	_, logs := w.startRealAgent("real-shell", capacity(4, 8192))
	t.Cleanup(func() {
		if t.Failed() {
			t.Logf("agent log:\n%s", logs.String())
		}
	})
	_, _ = w.pushHead(zero)
	w.giveAPISecrets()
	se := w.serviceEnv("worker")
	network := "transform-net-" + w.org.ID.String()
	t.Cleanup(func() { _ = exec.CommandContext(context.Background(), "docker", "network", "rm", network).Run() }) //nolint:gosec // this test's own network
	first, second := "transform-"+agentgw.InstanceApp(se.ID, 0), "transform-"+agentgw.InstanceApp(se.ID, 1)
	t.Cleanup(func() {
		for _, name := range []string{first, first + "-PREV", second, second + "-PREV"} {
			_ = exec.CommandContext(context.Background(), "docker", "rm", "-f", name).Run() //nolint:gosec // this test's own containers
		}
	})
	tk := reg.Ticket(t, registry.PushGrants(w.org.ID), time.Minute)
	digest, err := reg.Client().Push(context.Background(), tk, registry.RepoName(w.org.ID, w.lastBuild("worker").ServiceID), "b-1", runnableImage(t, false))
	must(t, err)
	w.finishBuildAs(w.lastBuild("worker").ID, digest)
	if d := w.waitStatusLong(w.lastDeployment("worker").ID, 120*time.Second, "succeeded", "failed"); d.Status != "succeeded" {
		t.Fatalf("%v\nagent:\n%s", d.Error, logs.String())
	}
	c := newCLIRig(t, w, w.owner.Token)
	if code, out, er := c.run("link"); code != 0 {
		t.Fatalf("%d %s %s", code, out, er)
	}

	// The free plan has no shell, and says which has.
	code, _, er := c.run("shell", "worker", "--", "echo", "no")
	if code != 1 || !strings.Contains(er, "starter plan includes it") {
		t.Fatalf("%d %s", code, er)
	}
	w.setPlan("starter")

	// A command, its output on both streams, and its own exit status.
	code, out, er := c.run("shell", "worker", "--", "sh", "-c", "echo to-stdout; echo to-stderr >&2; exit 7")
	if code != 7 || out != "to-stdout\n" || !strings.Contains(er, "to-stderr") {
		t.Fatalf("%d %q %q\nagent:\n%s", code, out, er, logs.String())
	}
	if code, out, er = c.run("shell", "worker", "--", "echo", "hello from inside"); code != 0 || out != "hello from inside\n" {
		t.Fatalf("%d %q %q", code, out, er)
	}

	// Standard input is carried, and its end ends the command.
	if code, out, er = c.runIn("one\ntwo\n", "shell", "worker", "--", "cat"); code != 0 || out != "one\ntwo\n" {
		t.Fatalf("%d %q %q", code, out, er)
	}

	// A terminal session: the container's own shell, driven by what is piped in.
	code, out, er = c.runIn("echo $((6*7))\nexit 3\n", "shell", "worker", "-t")
	if code != 3 || !strings.Contains(out, "42") {
		t.Fatalf("%d %q %q\nagent:\n%s", code, out, er, logs.String())
	}

	// A command that is not there, and an instance that is not there.
	// (Docker answers a program that is not there with the status 127, as a shell does.)
	if code, _, er = c.run("shell", "worker", "--", "no-such-program-here"); code != 127 {
		t.Fatalf("%d %q", code, er)
	}
	if code, _, er = c.run("shell", "worker", "--instance", "3", "--", "true"); code != 1 || !strings.Contains(er, "no such instance") {
		t.Fatalf("%d %s", code, er)
	}

	// Each instance has its own container, and the command picks it.
	if code, out, er = c.run("scale", "worker", "2"); code != 0 {
		t.Fatalf("%d %s %s", code, out, er)
	}
	_, h0, _ := c.run("shell", "worker", "--instance", "0", "--", "hostname")
	code, h1, er := c.run("shell", "worker", "--instance", "1", "--", "hostname")
	if code != 0 || strings.TrimSpace(h0) == "" || strings.TrimSpace(h1) == "" || h0 == h1 {
		t.Fatalf("%q %q %q", h0, h1, er)
	}

	// Interrupting the command on this end kills it in the container.
	running := func(what string) bool {
		o, _ := exec.CommandContext(context.Background(), "docker", "exec", first, "ps").Output() //nolint:gosec // this test's own container
		return strings.Contains(string(o), what)
	}
	p := c.start("", "shell", "worker", "--", "sleep", "311")
	eventually(t, 30*time.Second, "the command to run in the container", func() bool { return running("sleep 311") })
	must(t, p.cmd.Process.Signal(os.Interrupt))
	if code, _, _ := p.wait(t, 30*time.Second); code != 130 {
		t.Fatalf("interrupted: %d", code)
	}
	eventually(t, 30*time.Second, "the command to be killed", func() bool { return !running("sleep 311") })

	// The service's history says who opened shells and for how long, and not what was run in them.
	eventually(t, 20*time.Second, "the closing events", func() bool {
		return w.count(`select count(*) from service_events where kind = 'shell.closed' and service_env_id = $1`, se.ID) >= 8
	})
	if n := w.count(`select count(*) from service_events where service_env_id = $1 and kind like 'shell.%' and payload::text like '%to-stdout%'`, se.ID); n != 0 {
		t.Fatal("output reached an event")
	}
	if code, out, _ := c.run("events", "worker", "--kind", "shell.closed"); code != 0 || !strings.Contains(out, "shell.closed") {
		t.Fatalf("%d %s", code, out)
	}
}
