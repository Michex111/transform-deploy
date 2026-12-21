package deploy_test

import (
	"strconv"
	"strings"
	"testing"
	"time"

	pb "transform-deploy/control-plane/gen/deployer/v1"
	"transform-deploy/control-plane/internal/agentgw"
)

// Drives lists every disk of the organization as its service's page shows it, with the totals and the plan's cap; Daemons
// lists a project's container services with their instances, last deployment and the restarts in a window.
func TestDrivesAndDaemonsAreWhatTheServicePagesSay(t *testing.T) {
	w := newWorld(t)
	h := w.addHost("host-1", capacity(8, 16384))
	if r := w.viewer.Do("GET", "/api/v1/orgs/acme/disks", nil); r.Status != 200 || !strings.Contains(r.Body, `"items":[]`) {
		t.Fatalf("no disks: %d %s", r.Status, r.Body)
	}
	w.withDisk(h)
	r := w.viewer.Do("GET", "/api/v1/orgs/acme/disks", nil)
	for _, want := range []string{`"service_name":"api"`, `"environment_name":"production"`, `"project_name":"acme/shop"`, `"mount_path":"/data"`,
		`"status":"active"`, `"host":"host-1"`, `"provisioned_bytes":5368709120`, `"limit_gb":`} {
		if r.Status != 200 || !strings.Contains(r.Body, want) {
			t.Fatalf("disks: missing %s in %d %s", want, r.Status, r.Body)
		}
	}
	if r := w.outsider.Do("GET", "/api/v1/orgs/acme/disks", nil); r.Status != 404 {
		t.Fatalf("a stranger: %d", r.Status)
	}

	se := w.serviceEnv("api")
	app := agentgw.InstanceApp(se.ID, 0)
	path := "/api/v1/orgs/acme/projects/" + w.proj.ID.String() + "/daemons"
	// The host's readings say it runs; it restarted once.
	h.Agent.Reply("", &pb.Metrics{Containers: []*pb.ContainerMetrics{{App: app, CpuPct: 1, MemBytes: 1 << 20}}})
	h.Agent.Reply("", &pb.ContainerEvent{App: app, Kind: pb.ContainerEvent_RESTARTED})
	eventually(t, 10*time.Second, "the restart and the reading", func() bool {
		r := w.viewer.Do("GET", path, nil)
		return strings.Contains(r.Body, `"restarts":1`) && strings.Contains(r.Body, `"state":"running"`)
	})
	r = w.viewer.Do("GET", path+"?environment=production", nil)
	for _, want := range []string{`"service_name":"api"`, `"instances_running":1`, `"instances_desired":1`, `"last_deploy_sha":"`} {
		if !strings.Contains(r.Body, want) {
			t.Fatalf("daemons: missing %s in %s", want, r.Body)
		}
	}
	daemons := decode[struct {
		Items []struct {
			ServiceName  string     `json:"service_name"`
			RunningSince *time.Time `json:"running_since"`
		} `json:"items"`
	}](t, r.Body)
	if daemons.Items[0].ServiceName != "api" || daemons.Items[0].RunningSince == nil {
		t.Fatalf("running since: %s", r.Body)
	}
	// The restart is outside an earlier window; another environment has none of these services.
	old := strconv.FormatInt(time.Now().Add(-48*time.Hour).Unix(), 10)
	if r := w.viewer.Do("GET", path+"?to="+old, nil); !strings.Contains(r.Body, `"restarts":0`) {
		t.Fatalf("an earlier window: %s", r.Body)
	}
	if r := w.viewer.Do("GET", path+"?environment=staging", nil); strings.TrimSpace(r.Body) != `{"items":[]}` {
		t.Fatalf("another environment: %s", r.Body)
	}
	if r := w.viewer.Do("GET", path+"?from=20&to=10", nil); r.Status != 400 {
		t.Fatalf("backwards: %d", r.Status)
	}
	if r := w.outsider.Do("GET", path, nil); r.Status != 404 {
		t.Fatalf("a stranger: %d", r.Status)
	}
	// Suspended, it is stopped.
	if r := w.dev.Do("POST", "/api/v1/orgs/acme/service-envs/"+se.ID.String()+"/suspend", nil); r.Status != 200 {
		t.Fatalf("suspend: %d %s", r.Status, r.Body)
	}
	if r := w.viewer.Do("GET", path, nil); !strings.Contains(r.Body, `"state":"stopped"`) || !strings.Contains(r.Body, `"instances_desired":0`) {
		t.Fatalf("suspended: %s", r.Body)
	}
}
