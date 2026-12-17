package deploy_test

import (
	"context"
	"encoding/json"
	"os/exec"
	"strings"
	"testing"
	"time"

	"transform-deploy/control-plane/internal/agentgw"
	"transform-deploy/control-plane/internal/registry"
	"transform-deploy/control-plane/tests/support"
)

// TestARealAgentsMeasurementsReachTheCommand runs a service on the real agent and reads its CPU, memory and
// memory limit back through the real command.
func TestARealAgentsMeasurementsReachTheCommand(t *testing.T) {
	support.RequireDocker(t)
	agentBinary(t)
	sessionSecret := []byte("0123456789abcdef0123456789abcdef-test")
	ticketSecret, err := registry.TicketSecret(sessionSecret)
	must(t, err)
	reg := support.RealRegistryWith(t, ticketSecret)
	w := newWorld(t, withEnv("CP_REGISTRY_ADDR", reg.Addr), withEnv("CP_REGISTRY_INSECURE", "true"),
		withEnv("CP_DEPLOY_QUEUE_TIMEOUT", "2m"), withEnv("CP_DEPLOY_TIMEOUT", "2m"), withEnv("CP_DEPLOY_POLL", "200ms"))
	_, logs := w.startRealAgent("real-metrics", capacity(4, 8192))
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
	tk := reg.Ticket(t, registry.PushGrants(w.org.ID), time.Minute)
	digest, err := reg.Client().Push(context.Background(), tk, registry.RepoName(w.org.ID, w.lastBuild("worker").ServiceID), "b-1", runnableImage(t, false))
	must(t, err)
	w.finishBuildAs(w.lastBuild("worker").ID, digest)
	if d := w.waitStatusLong(w.lastDeployment("worker").ID, 120*time.Second, "succeeded", "failed"); d.Status != "succeeded" {
		t.Fatalf("%v\nagent:\n%s", d.Error, logs.String())
	}

	eventually(t, 60*time.Second, "the first measurements\n"+logs.String(), func() bool {
		return w.count(`select count(*) from service_metrics where service_env_id = $1 and mem_avg > 0`, se.ID) >= 2
	})
	c := newCLIRig(t, w, w.owner.Token)
	if code, out, er := c.run("link"); code != 0 {
		t.Fatalf("%d %s %s", code, out, er)
	}
	code, out, er := c.run("metrics", "worker", "--since", "10m", "--series", "cpu,memory,memory_limit,restarts", "--json")
	if code != 0 {
		t.Fatalf("%d %s %s", code, out, er)
	}
	var got metricAnswer
	must(t, json.Unmarshal([]byte(strings.TrimSpace(out)), &got))
	mem, lim, cpu := got.get(t, "memory").values(), got.get(t, "memory_limit").values(), got.get(t, "cpu").values()
	if len(mem) == 0 || mem[len(mem)-1] <= 0 {
		t.Fatalf("memory %v", mem)
	}
	// The deploy gave the container 256 MiB.
	if len(lim) == 0 || lim[len(lim)-1] != 256<<20 {
		t.Fatalf("memory limit %v, want %d", lim, 256<<20)
	}
	if len(cpu) == 0 || cpu[len(cpu)-1] < 0 {
		t.Fatalf("cpu %v", cpu)
	}
	if code, out, er := c.run("metrics", "worker", "--since", "10m", "--series", "cpu,memory"); code != 0 || !strings.Contains(out, "KiB") {
		t.Fatalf("%d out=%q err=%q", code, out, er)
	}
}
