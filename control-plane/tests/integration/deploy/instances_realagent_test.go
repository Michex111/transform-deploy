package deploy_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os/exec"
	"strings"
	"testing"
	"time"

	"transform-deploy/control-plane/internal/agentgw"
	"transform-deploy/control-plane/internal/registry"
	"transform-deploy/control-plane/tests/support"
)

// TestARealAgentRunsTwoInstancesOfAServiceOnOneHost scales a service to two and back through the real
// command: two containers with their own names and ports, both answering, then one.
func TestARealAgentRunsTwoInstancesOfAServiceOnOneHost(t *testing.T) {
	support.RequireDocker(t)
	agentBinary(t)
	sessionSecret := []byte("0123456789abcdef0123456789abcdef-test")
	ticketSecret, err := registry.TicketSecret(sessionSecret)
	must(t, err)
	reg := support.RealRegistryWith(t, ticketSecret)
	w := newWorld(t, withEnv("CP_REGISTRY_ADDR", reg.Addr), withEnv("CP_REGISTRY_INSECURE", "true"),
		withEnv("CP_DEPLOY_QUEUE_TIMEOUT", "2m"), withEnv("CP_DEPLOY_TIMEOUT", "2m"), withEnv("CP_DEPLOY_POLL", "200ms"))
	_, logs := w.startRealAgent("real-instances", capacity(4, 8192))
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
	containers := func() string {
		out, _ := exec.CommandContext(context.Background(), "docker", "ps", "--format", "{{.Names}}", "--filter", "name=transform-"+agentgw.AppName(se.ID)).Output() //nolint:gosec // this test's own containers
		return strings.Join(strings.Fields(string(out)), ",")
	}
	if got := containers(); got != first {
		t.Fatalf("containers %q", got)
	}

	w.setPlan("starter")
	c := newCLIRig(t, w, w.owner.Token)
	if code, out, er := c.run("link"); code != 0 {
		t.Fatalf("%d %s %s", code, out, er)
	}
	code, out, er := c.run("scale", "worker", "2")
	if code != 0 || !strings.Contains(out, "Scaling worker (production) from 1 instance to 2 instances.") {
		t.Fatalf("%d\n%s\n%s\nagent:\n%s", code, out, er, logs.String())
	}
	got := containers()
	if got != first+","+second && got != second+","+first {
		t.Fatalf("containers %q\nagent:\n%s", got, logs.String())
	}
	if d := w.lastDeployment("worker"); d.Trigger != "scale" || d.Status != "succeeded" {
		t.Fatalf("%+v", d)
	}

	// The command shows both, on different ports, and both answer.
	var st instancesAnswer
	eventually(t, 60*time.Second, "both instances to be reported running", func() bool {
		code, out, _ := c.run("instances", "worker", "--json")
		st = instancesAnswer{}
		if code != 0 || json.Unmarshal([]byte(out), &st) != nil || len(st.Instances) != 2 {
			return false
		}
		return st.Instances[0].State == "running" && st.Instances[1].State == "running"
	})
	if st.Deployed != 2 || st.Instances[0].Port == nil || st.Instances[1].Port == nil || *st.Instances[0].Port == *st.Instances[1].Port {
		t.Fatalf("%+v", st)
	}
	targets := w.targetsOf(w.lastDeployment("worker").ID)
	for n, i := range st.Instances {
		var resp *http.Response
		eventually(t, 20*time.Second, fmt.Sprintf("instance %d to answer", i.Instance), func() bool {
			req, _ := http.NewRequestWithContext(context.Background(), "GET", fmt.Sprintf("http://%s:%d/", targets[n].HostIp, *i.Port), nil)
			r, err := http.DefaultClient.Do(req)
			if err != nil {
				return false
			}
			resp = r
			_ = r.Body.Close()
			return true
		})
		if resp.StatusCode == 0 {
			t.Fatalf("%+v", i)
		}
	}
	if code, out, er := c.run("instances", "worker"); code != 0 || !strings.Contains(out, "2 instances") || !strings.Contains(out, "real-instances") {
		t.Fatalf("%d\n%s\n%s", code, out, er)
	}

	// Metrics tell the instances apart.
	eventually(t, 60*time.Second, "a reading from each instance", func() bool {
		return w.count(`select count(distinct instance) from service_metrics where service_env_id = $1 and res = 0`, se.ID) == 2
	})

	// And back to one: the second container is removed, the first is left alone.
	code, out, er = c.run("scale", "worker", "1")
	if code != 0 {
		t.Fatalf("%d\n%s\n%s", code, out, er)
	}
	eventually(t, 60*time.Second, "the second container to be removed", func() bool { return containers() == first })
	if n := w.count(`select count(*) from port_allocations where service_env_id = $1`, se.ID); n != 1 {
		t.Fatalf("%d port allocations", n)
	}
}
