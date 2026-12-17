package deploy_test

import (
	"context"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/google/go-containerregistry/pkg/v1/mutate"

	"transform-deploy/control-plane/internal/agentgw"
	"transform-deploy/control-plane/internal/registry"
	"transform-deploy/control-plane/tests/support"
)

// TestARealAgentShipsMaskedLogsThatTheCommandCanSearch runs a service that prints a secret, and reads
// what the real agent shipped back through the real command: masked, searchable, by stream.
func TestARealAgentShipsMaskedLogsThatTheCommandCanSearch(t *testing.T) {
	support.RequireDocker(t)
	agentBinary(t)
	sessionSecret := []byte("0123456789abcdef0123456789abcdef-test")
	ticketSecret, err := registry.TicketSecret(sessionSecret)
	must(t, err)
	reg := support.RealRegistryWith(t, ticketSecret)
	w := newWorld(t, withEnv("CP_REGISTRY_ADDR", reg.Addr), withEnv("CP_REGISTRY_INSECURE", "true"),
		withEnv("CP_DEPLOY_QUEUE_TIMEOUT", "2m"), withEnv("CP_DEPLOY_TIMEOUT", "2m"), withEnv("CP_DEPLOY_POLL", "200ms"))
	_, logs := w.startRealAgent("real-logs", capacity(4, 8192))
	t.Cleanup(func() {
		if t.Failed() {
			t.Logf("agent log:\n%s", logs.String())
		}
	})
	_, _ = w.pushHead(zero)
	w.giveAPISecrets()
	if r := w.setEnv("worker", w.owner, [3]string{"WORKER_TOKEN", "tok-s3cr3t-value", "secret"}); r.Status != 200 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	se := w.serviceEnv("worker")
	network := "transform-net-" + w.org.ID.String()
	t.Cleanup(func() { _ = exec.CommandContext(context.Background(), "docker", "network", "rm", network).Run() }) //nolint:gosec // this test's own network
	app := "transform-" + agentgw.AppName(se.ID)
	t.Cleanup(func() {
		for _, name := range []string{app, app + "-PREV"} {
			_ = exec.CommandContext(context.Background(), "docker", "rm", "-f", name).Run() //nolint:gosec // this test's own container
		}
	})

	img := runnableImage(t, false)
	cfg, err := img.ConfigFile()
	must(t, err)
	cfg = cfg.DeepCopy()
	cfg.Config.Cmd = []string{"sh", "-c", `httpd -f -p 9000 -h / & i=0; while true; do i=$((i+1)); echo "tick $i token=$WORKER_TOKEN"; if [ $((i % 2)) = 0 ]; then echo "Even Number $i" >&2; fi; sleep 0.3; done`}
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
	eventually(t, 60*time.Second, "shipped lines to be stored\n"+logs.String(), func() bool {
		return w.count(`select count(*) from runtime_logs where org_id = $1 and line like 'tick %'`, w.org.ID) >= 5
	})

	// The command finds them by text, with the secret masked.
	code, out, er := c.run("logs", "worker", "--grep", "tick 3")
	if code != 0 || !strings.Contains(out, "tick 3 token=****") {
		t.Fatalf("%d out=%q err=%q", code, out, er)
	}
	// Nothing, anywhere, holds the value.
	if n := w.count(`select count(*) from runtime_logs where line like '%tok-s3cr3t%'`); n != 0 {
		t.Fatalf("%d stored lines hold the secret", n)
	}
	// stderr only, ignoring case: the command prints the program's stderr on its own stderr.
	code, out, er = c.run("logs", "worker", "--stream", "stderr", "--grep", "even number")
	if code != 0 || !strings.Contains(er, "Even Number 2") || out != "" {
		t.Fatalf("%d out=%q err=%q", code, out, er)
	}
	// What one deployment wrote.
	d := w.lastDeployment("worker")
	if code, out, er = c.run("logs", "worker", "--deploy", d.ID.String(), "--grep", "tick 2"); code != 0 || !strings.Contains(out, "tick 2 token=****") {
		t.Fatalf("%d out=%q err=%q", code, out, er)
	}
}
