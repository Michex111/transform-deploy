package deploy_test

import (
	"context"
	"strings"
	"testing"
	"time"

	pb "transform-deploy/control-plane/gen/deployer/v1"
	"transform-deploy/control-plane/internal/agentgw"
	"transform-deploy/control-plane/internal/events"
	coresupport "transform-deploy/core/tests/support"
)

func TestWhatTheFileAsksForIsDeployedOnlyWhenThePlanAllowsIt(t *testing.T) {
	w := newWorld(t)
	h := w.addHost("host-1", capacity(8, 16384))
	// The file asks for three instances of a size Hobby does not have (by the old name of medium, which is still read).
	spec := strings.Replace(coresupport.MonorepoSpec, "port: 8000", "port: 8000\n      instances: 3\n      instance_type: standard", 1)
	spec = strings.Replace(spec, "      resources: { cpu: 0.5, memory: 512Mi }\n", "", 1)
	w.src.Write("transform.yaml", spec)
	w.src.Commit("scale up")
	w.repo.Sync()
	_, p := w.pushHead(zero)
	got := w.decisionsOf(p)
	var api string
	for _, d := range got {
		if d.ServiceName == "api" {
			api = d.Outcome + ": " + d.Reason
		}
	}
	if !strings.HasPrefix(api, "error: not deployed: ") || !strings.Contains(api, "the team plan allows it") {
		t.Fatalf("%q", api)
	}
	h.nothing(300 * time.Millisecond)
	// The worker, which asked for nothing special, is not held back by it.
	for _, d := range got {
		if d.ServiceName == "worker" && d.Outcome != "build" {
			t.Fatalf("%+v", d)
		}
	}
	// On a plan that has them, the same file is deployed as asked.
	w.setPlan("scale")
	before := w.src.Head()
	w.src.Write("services/api/main.go", "package main // go\n")
	w.src.Commit("go")
	w.repo.Sync()
	_, p = w.pushHead(before)
	for _, d := range w.decisionsOf(p) {
		if d.ServiceName == "api" && d.Outcome != "build" {
			t.Fatalf("%+v", d)
		}
	}
}

func TestARollbackChangesTheReleaseNotTheNumberOfInstances(t *testing.T) {
	w := newWorld(t, withEnv("CP_EDGE_DOMAIN", platformDomain))
	h1 := w.addHost("host-1", capacity(8, 16384))
	w.apiRunning(h1)
	v1 := w.lastDeployment("api") // one instance
	w.newRelease("v2")
	h1.succeed(h1.next())
	w.waitStatus(w.lastDeployment("api").ID, "succeeded")
	h2 := w.addHost("host-2", capacity(8, 16384), privateIP("127.0.0.2"))
	w.setPlan("team")
	w.changeSettings(map[string]string{"run.instances": "2"})
	h2.succeed(h2.next())
	w.waitStatus(w.lastDeployment("api").ID, "succeeded")

	// Back to the first build, whose own record says one instance: the two stay, each replaced in turn.
	r := w.dev.Do("POST", "/api/v1/orgs/acme/service-envs/"+w.serviceEnv("api").ID.String()+"/deployments", map[string]any{"build_id": v1.BuildID})
	if r.Status != 202 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	h1.succeed(h1.next())
	h2.succeed(h2.next())
	dep := w.waitStatus(w.lastDeployment("api").ID, "succeeded")
	if dep.Trigger != "rollback" || len(w.targetsOf(dep.ID)) != 2 || w.serviceEnv("api").DeployedInstances != 2 || dep.BuildID != v1.BuildID {
		t.Fatalf("%+v", dep)
	}
}

func TestAnInstanceLeftOutOfRotationByADeadRolloutIsPutBack(t *testing.T) {
	w := newWorld(t, withEnv("CP_EDGE_DOMAIN", platformDomain))
	_, _, _, _ = w.twoInstances()
	live := w.targetsOf(w.serviceEnv("api").CurrentDeploymentID.UUID)
	_, err := w.app.Store.Pool.Exec(context.Background(), `update deployment_targets set draining_at = now() - interval '5 minutes' where id = $1`, live[0].ID)
	must(t, err)
	if len(w.routesOf("api")) != 1 {
		t.Fatalf("routes %v", w.routesOf("api"))
	}
	// No deployment is in progress, so nothing has a reason to keep it out.
	must(t, w.app.App.Deploys.Sweep(context.Background()))
	if len(w.routesOf("api")) != 2 {
		t.Fatalf("routes %v", w.routesOf("api"))
	}
	// One that is draining for a rollout in progress is left alone.
	w.newRelease("v2")
	_ = w.lastDeployment("api")
	eventually(t, 10*time.Second, "the rollout to take an instance out", func() bool { return len(w.routesOf("api")) == 1 })
	_, err = w.app.Store.Pool.Exec(context.Background(), `update deployment_targets set draining_at = now() - interval '5 minutes' where draining_at is not null`)
	must(t, err)
	_ = w.app.App.Deploys.Sweep(context.Background())
	if len(w.routesOf("api")) != 1 {
		t.Fatalf("an instance a rollout is replacing was put back: %v", w.routesOf("api"))
	}
}

func TestEachInstancesReadingsAndEventsAreItsOwn(t *testing.T) {
	w := newWorld(t, withEnv("CP_EDGE_DOMAIN", platformDomain))
	h1, h2, _, _ := w.twoInstances()
	_ = h2
	se := w.serviceEnv("api")
	tgts := w.targetsOf(se.CurrentDeploymentID.UUID)
	if len(tgts) != 2 {
		t.Fatalf("%+v", tgts)
	}
	second := agentgw.InstanceApp(se.ID, 1)
	// Each host reports the instance it runs; a host that names an instance it does not hold is not believed.
	h1.Agent.Reply("", &pb.Metrics{Host: &pb.HostMetrics{}, Containers: []*pb.ContainerMetrics{
		{App: agentgw.AppName(se.ID), CpuPct: 10, MemBytes: 1 << 20},
		{App: second, CpuPct: 99, MemBytes: 1 << 20}, // instance 1 runs on host-2
	}})
	h2.Agent.Reply("", &pb.Metrics{Host: &pb.HostMetrics{}, Containers: []*pb.ContainerMetrics{{App: second, CpuPct: 30, MemBytes: 2 << 20}}})
	eventually(t, 10*time.Second, "both readings", func() bool {
		return w.count(`select count(distinct instance) from service_metrics where service_env_id = $1`, se.ID) == 2
	})
	var c0, c1 float64
	w.q(`select cpu_avg from service_metrics where service_env_id = $1 and instance = 0`, se.ID).scan(&c0)
	w.q(`select cpu_avg from service_metrics where service_env_id = $1 and instance = 1`, se.ID).scan(&c1)
	if c0 != 10 || c1 != 30 {
		t.Fatalf("instance 0 read %v and instance 1 read %v", c0, c1)
	}

	// A crash of instance 1 is the timeline's, with the instance said.
	h2.Agent.Reply("", &pb.ContainerEvent{App: second, Kind: pb.ContainerEvent_CRASHED, ExitCode: 3, ContainerId: "abc"})
	eventually(t, 10*time.Second, "the crash event", func() bool {
		return w.count(`select count(*) from service_events where service_env_id = $1 and kind = $2 and payload->>'instance' = '1'`, se.ID, string(events.InstanceCrashed)) == 1
	})
	// And one for an instance the host does not have is dropped.
	h1.Agent.Reply("", &pb.ContainerEvent{App: second, Kind: pb.ContainerEvent_OOM, ContainerId: "abc"})
	time.Sleep(300 * time.Millisecond)
	if n := w.count(`select count(*) from service_events where service_env_id = $1 and kind = $2`, se.ID, string(events.InstanceOOM)); n != 0 {
		t.Fatalf("%d events from a host that does not run the instance", n)
	}
}
