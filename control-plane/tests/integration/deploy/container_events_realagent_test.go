package deploy_test

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/google/go-containerregistry/pkg/v1/mutate"

	"transform-deploy/control-plane/internal/agentgw"
	"transform-deploy/control-plane/internal/registry"
	"transform-deploy/control-plane/tests/support"
)

// TestARealCrashAndRestartAreSeenThroughTheCommandAndAStopIsNot runs a service on the real agent whose
// process exits when told to, and watches `transform events -f` report the crash, Docker's restart,
// and nothing at all for the stop that follows.
func TestARealCrashAndRestartAreSeenThroughTheCommandAndAStopIsNot(t *testing.T) {
	support.RequireDocker(t)
	agentBinary(t)
	sessionSecret := []byte("0123456789abcdef0123456789abcdef-test")
	ticketSecret, err := registry.TicketSecret(sessionSecret)
	must(t, err)
	reg := support.RealRegistryWith(t, ticketSecret)
	w := newWorld(t, withEnv("CP_REGISTRY_ADDR", reg.Addr), withEnv("CP_REGISTRY_INSECURE", "true"),
		withEnv("CP_DEPLOY_QUEUE_TIMEOUT", "2m"), withEnv("CP_DEPLOY_TIMEOUT", "2m"), withEnv("CP_DEPLOY_POLL", "200ms"),
		withEnv("CP_AGENT_EVENT_GAP", "1s"))
	_, logs := w.startRealAgent("real-events", capacity(4, 8192))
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
	app := "transform-" + agentgw.AppName(se.ID)
	t.Cleanup(func() {
		for _, name := range []string{app, app + "-PREV"} {
			_ = exec.CommandContext(context.Background(), "docker", "rm", "-f", name).Run() //nolint:gosec // this test's own container
		}
	})

	// Serves HTTP until /tmp/crash appears, then exits with code 7. A restart removes the file first,
	// so the container does not crash again by itself.
	img := runnableImage(t, false)
	cfg, err := img.ConfigFile()
	must(t, err)
	cfg = cfg.DeepCopy()
	cfg.Config.Cmd = []string{"sh", "-c", "rm -f /tmp/crash; httpd -f -p 9000 -h / & while [ ! -e /tmp/crash ]; do sleep 0.2; done; exit 7"}
	img, err = mutate.ConfigFile(img, cfg)
	must(t, err)
	tk := reg.Ticket(t, registry.PushGrants(w.org.ID), time.Minute)
	digest, err := reg.Client().Push(context.Background(), tk, registry.RepoName(w.org.ID, w.lastBuild("worker").ServiceID), "b-1", img)
	must(t, err)
	w.finishBuildAs(w.lastBuild("worker").ID, digest)
	if d := w.waitStatusLong(w.lastDeployment("worker").ID, 120*time.Second, "succeeded", "failed"); d.Status != "succeeded" {
		t.Fatalf("%v\nagent:\n%s", d.Error, logs.String())
	}

	c := newCLIRig(t, w, w.owner.Token)
	if code, out, er := c.run("link"); code != 0 {
		t.Fatalf("%d %s %s", code, out, er)
	}
	follow := c.start("", "events", "worker", "-f")
	dockerOut(t, "exec", app, "touch", "/tmp/crash")
	eventually(t, 60*time.Second, "the crash and the restart on the followed timeline\n"+logs.String(), func() bool {
		o := follow.out.String()
		return strings.Contains(o, "instance.crashed") && strings.Contains(o, "instance.restarted")
	})
	if err := follow.cmd.Process.Signal(os.Interrupt); err != nil {
		t.Fatal(err)
	}
	code, out, er := follow.wait(t, 15*time.Second)
	if code != 0 {
		t.Fatalf("events -f: %d\n%s\n%s", code, out, er)
	}
	mustHave(t, "events -f", out, "worker/production", "the process exited with code 7", "the container was started again")
	if strings.Index(out, "instance.crashed") > strings.Index(out, "instance.restarted") {
		t.Fatalf("out of order:\n%s", out)
	}

	// Stopping it ourselves is not a crash.
	before := len(instanceKinds(w.timeline()))
	if code, out, er := c.run("suspend", "worker"); code != 0 {
		t.Fatalf("%d %s %s", code, out, er)
	}
	eventually(t, 60*time.Second, "the container to stop", func() bool {
		return dockerOut(t, "inspect", "-f", "{{.State.Running}}", app) == "false"
	})
	time.Sleep(3 * time.Second)
	if got := instanceKinds(w.timeline()); len(got) != before {
		t.Fatalf("suspending reported %v", got[before:])
	}
}
