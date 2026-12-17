package deploy_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	pb "transform-deploy/control-plane/gen/deployer/v1"
	"transform-deploy/control-plane/internal/blob"
	"transform-deploy/control-plane/internal/deploy"
	"transform-deploy/control-plane/internal/store/db"
	"transform-deploy/control-plane/tests/support"
)

func (w *world) envID() uuid.UUID {
	w.t.Helper()
	var id uuid.UUID
	w.q(`select id from environments where project_id = $1 and name = 'production'`, w.proj.ID).scan(&id)
	return id
}

func TestAnEnvironmentsHostLabelsDecideWhereItsServicesRun(t *testing.T) {
	w := newWorld(t)
	a := w.addHost("host-a", capacity(8, 16384), labels("pool", "general"))
	b := w.addHost("host-b", capacity(8, 16384), labels("pool", "prod", "zone", "eu"))
	c := w.addHost("host-c", capacity(8, 16384), labels("pool", "prod"))
	_ = a

	r := w.owner.Do("PATCH", "/api/v1/orgs/acme/projects/"+w.proj.ID.String()+"/environments/"+w.envID().String(),
		map[string]any{"host_selector": map[string]string{"pool": "prod", "zone": "eu"}})
	if r.Status != 200 || !strings.Contains(r.Body, `"zone":"eu"`) {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	_, _ = w.pushHead(zero)
	w.giveAPISecrets()
	w.finishBuild(w.lastBuild("api").ID)
	w.finishBuild(w.lastBuild("worker").ID)
	for range 2 {
		b.succeed(b.next())
	}
	a.nothing(200 * time.Millisecond)
	c.nothing(200 * time.Millisecond)
	w.settled()
	if n := w.count(`select count(*) from deployment_targets where host_id = $1`, b.Host.ID); n != 2 {
		t.Fatalf("%d targets on host-b", n)
	}

	// Only admins say where an environment runs.
	for _, who := range []*actor{w.dev, w.viewer} {
		r := who.Do("PATCH", "/api/v1/orgs/acme/projects/"+w.proj.ID.String()+"/environments/"+w.envID().String(), map[string]any{"host_selector": map[string]string{}})
		if r.Status != 403 {
			t.Fatalf("%s: %d", who.Name, r.Status)
		}
	}
	if r := w.owner.Do("PATCH", "/api/v1/orgs/acme/projects/"+w.proj.ID.String()+"/environments/"+w.envID().String(),
		map[string]any{"host_selector": map[string]string{"bad label!": "x"}}); r.Status != 422 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
}

func TestServicesSpreadAcrossHostsAndRedeploysStayPut(t *testing.T) {
	w := newWorld(t)
	a := w.addHost("host-a", capacity(8, 16384))
	b := w.addHost("host-b", capacity(8, 16384))
	_, _ = w.pushHead(zero)
	w.giveAPISecrets()
	w.finishBuild(w.lastBuild("api").ID)
	apiCmd := waitAny(t, a, b)
	first := apiCmd.h
	first.succeed(apiCmd.cmd)
	w.settled()
	w.finishBuild(w.lastBuild("worker").ID)
	workerCmd := waitAny(t, a, b)
	if workerCmd.h == first {
		t.Fatalf("both services landed on %s although the other host was idle", first.Host.Name)
	}
	workerCmd.h.succeed(workerCmd.cmd)
	w.settled()

	port := apiCmd.cmd.GetDeployContainer().Ports[0].HostPort
	if r := w.setEnv("api", w.owner, [3]string{"A", "1", ""}); r.Status != 200 {
		t.Fatal(r.Body)
	}
	cmd := first.next()
	if cmd.GetDeployContainer().Ports[0].HostPort != port {
		t.Fatalf("a redeployment moved from port %d to %d", port, cmd.GetDeployContainer().Ports[0].HostPort)
	}
	first.succeed(cmd)
	w.settled()
	if n := w.count(`select count(*) from port_allocations`); n != 2 {
		t.Fatalf("%d allocations", n)
	}
}

type anyCmd struct {
	h   *host
	cmd *pb.ControlMessage
}

// waitAny returns the first command to reach any of the hosts.
func waitAny(t *testing.T, hosts ...*host) anyCmd {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		for _, h := range hosts {
			if m, err := h.Agent.Next(30 * time.Millisecond); err == nil {
				return anyCmd{h, m}
			}
		}
	}
	t.Fatal("no host received a command")
	return anyCmd{}
}

func TestAHostWithoutRoomIsNotUsedAndTheReasonIsRecorded(t *testing.T) {
	w := newWorld(t, withEnv("CP_DEPLOY_QUEUE_TIMEOUT", "2s"))
	// api reserves 512 MiB and 0.5 CPU; the worker defaults to 256 MiB and 0.25 CPU. 90% of 700 MiB is 630.
	h := w.addHost("small", capacity(2, 700))
	_, _ = w.pushHead(zero)
	w.giveAPISecrets()
	w.finishBuild(w.lastBuild("api").ID)
	h.succeed(h.next())
	w.settled()
	w.finishBuild(w.lastBuild("worker").ID)

	d := w.waitStatus(w.lastDeployment("worker").ID, "failed")
	if d.Error == nil || !strings.Contains(*d.Error, "small has no memory left") {
		t.Fatalf("%v", d.Error)
	}
	h.nothing(200 * time.Millisecond)
	if n := w.count(`select count(*) from port_allocations`); n != 1 {
		t.Fatalf("%d ports held", n)
	}
	// Room appears: a retry works.
	big := w.addHost("big", capacity(8, 16384))
	r := w.owner.Do("POST", "/api/v1/orgs/acme/service-envs/"+w.serviceEnv("worker").ID.String()+"/deployments", map[string]any{"build_id": w.lastBuild("worker").ID})
	if r.Status != 202 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	big.succeed(big.next())
	w.settled()
}

func withEnv(k, v string) support.AppOption { return support.WithEnv(k, v) }

func TestADeploymentWaitsForAHostThatIsNotThereYet(t *testing.T) {
	w := newWorld(t)
	_, _ = w.pushHead(zero)
	w.giveAPISecrets()
	w.finishBuild(w.lastBuild("api").ID)
	d := w.lastDeployment("api")
	time.Sleep(700 * time.Millisecond)
	if cur := w.waitStatus(d.ID, "pending"); cur.Status != "pending" {
		t.Fatal(cur.Status)
	}
	h := w.addHost("late", capacity(4, 8192))
	h.succeed(h.next())
	w.waitStatus(d.ID, "succeeded")
}

func TestAServiceMovesWhenItsHostIsGone(t *testing.T) {
	w := newWorld(t)
	a := w.addHost("host-a", capacity(8, 16384))
	_, _ = w.pushHead(zero)
	w.giveAPISecrets()
	w.finishBuild(w.lastBuild("api").ID)
	first := a.next()
	a.succeed(first)
	w.settled()

	b := w.addHost("host-b", capacity(8, 16384))
	a.disconnect()
	if r := w.setEnv("api", w.owner, [3]string{"A", "1", ""}); r.Status != 200 {
		t.Fatal(r.Body)
	}
	cmd := b.next()
	if cmd.GetDeployContainer() == nil {
		t.Fatalf("%v", cmd)
	}
	b.succeed(cmd)
	w.settled()

	se := w.serviceEnv("api")
	var hostName string
	w.q(`select h.name from deployment_targets t join hosts h on h.id = t.host_id where t.deployment_id = $1`, se.CurrentDeploymentID.UUID).scan(&hostName)
	if hostName != "host-b" {
		t.Fatalf("runs on %s", hostName)
	}
	if n := w.count(`select count(*) from port_allocations where host_id = $1`, a.Host.ID); n != 0 {
		t.Fatalf("host-a still holds a port")
	}
	if n := w.count(`select count(*) from port_allocations where host_id = $1`, b.Host.ID); n != 1 {
		t.Fatalf("host-b holds %d ports", n)
	}

	// When the old host returns, it is told to remove what it still has.
	a.connect()
	stop := a.next().GetStopContainer()
	if stop == nil || !stop.Remove || stop.App != appName(se.ID) {
		t.Fatalf("%v", stop)
	}
}

func appName(id uuid.UUID) string { return "s-" + strings.ReplaceAll(id.String(), "-", "")[:12] }

func TestANewerPushReplacesDeploymentsStillWaiting(t *testing.T) {
	w := newWorld(t)
	h := w.addHost("host-1", capacity(8, 16384))
	_, _ = w.pushHead(zero)
	w.giveAPISecrets()
	w.finishBuild(w.lastBuild("api").ID)
	cmd1 := h.next() // the host holds it: nothing answers yet
	d1 := w.lastDeployment("api")
	w.waitStatus(d1.ID, "in_progress")

	var shas []string
	for _, v := range []string{"two", "three"} {
		prev := w.src.Head()
		w.src.Write("services/api/main.go", "package main // "+v+"\n")
		sha := w.src.Commit("api " + v)
		_, p := w.pushHead(prev)
		if got := w.outcomes(p); got["api"] != "build" {
			t.Fatalf("%v", got)
		}
		w.finishBuild(w.lastBuild("api").ID)
		shas = append(shas, sha)
		w.waitCount("api", len(shas)+1)
	}
	ds := w.deployments("api")
	if len(ds) != 3 || ds[1].Status != "superseded" || ds[2].Status != "pending" {
		var sts []string
		for _, d := range ds {
			sts = append(sts, d.Status)
		}
		t.Fatalf("%v", sts)
	}
	if ds[1].Error == nil || !strings.Contains(*ds[1].Error, "replaced") {
		t.Fatalf("%v", ds[1].Error)
	}

	// The running one is never interrupted; when it ends, the newest goes, not the one in between.
	h.nothing(300 * time.Millisecond)
	h.succeed(cmd1)
	cmd3 := h.next()
	if got := cmd3.GetDeployContainer().Env["TRANSFORM_COMMIT"]; got != shas[1] {
		t.Fatalf("deployed %s, want the newest %s", got, shas[1])
	}
	h.succeed(cmd3)
	w.settled()
	if se := w.serviceEnv("api"); *se.LastDeployedSha != shas[1] {
		t.Fatalf("%s", *se.LastDeployedSha)
	}
	h.nothing(300 * time.Millisecond)
}

func (w *world) waitCount(service string, n int) {
	w.t.Helper()
	eventually(w.t, 15*time.Second, "deployments of "+service, func() bool { return len(w.deployments(service)) >= n })
}

func TestABuildThatFinishesLateDoesNotUndoANewerPush(t *testing.T) {
	w := newWorld(t)
	h := w.addHost("host-1", capacity(8, 16384))
	_, _ = w.pushHead(zero)
	w.giveAPISecrets()
	w.finishBuild(w.lastBuild("api").ID)
	h.succeed(h.next())
	w.settled()

	prev := w.src.Head()
	w.src.Write("services/api/main.go", "package main // slow\n")
	w.src.Commit("slow build")
	_, _ = w.pushHead(prev)
	slow := w.lastBuild("api")
	// A worker has it: a build that is already running is not dropped when a newer push arrives.
	_, err := w.app.Store.Pool.Exec(context.Background(), `update builds set status = 'running', worker = 'w1', heartbeat_at = now() where id = $1`, slow.ID)
	must(t, err)

	prev = w.src.Head()
	w.src.Write("services/api/main.go", "package main // fast\n")
	fastSha := w.src.Commit("fast build")
	_, _ = w.pushHead(prev)
	fast := w.lastBuild("api")
	if fast.ID == slow.ID {
		t.Fatal("expected two builds")
	}
	w.finishBuild(fast.ID)
	cmd := h.next()
	if cmd.GetDeployContainer().Env["TRANSFORM_COMMIT"] != fastSha {
		t.Fatal("the newer push did not deploy")
	}
	h.succeed(cmd)
	w.settled()

	// The older build finishes after the newer one was deployed.
	if got := w.build(slow.ID); got.Status != "running" {
		t.Fatalf("the slow build is %s: the scenario needs it to be still running", got.Status)
	}
	w.finishBuild(slow.ID)
	if got := w.build(slow.ID); got.Status != "succeeded" {
		t.Fatalf("the slow build is %s", got.Status)
	}
	time.Sleep(500 * time.Millisecond)
	h.nothing(300 * time.Millisecond)
	if se := w.serviceEnv("api"); *se.LastDeployedSha != fastSha {
		t.Fatalf("the late build replaced the newer one: %s", *se.LastDeployedSha)
	}
	if n := w.count(`select count(*) from deployments d join service_envs se on se.id = d.service_env_id join services s on s.id = se.service_id where s.name = 'api'`); n != 2 {
		t.Fatalf("%d deployments", n)
	}
	// Its sweep finds nothing to do either.
	if _, err := w.app.App.Deploys.PlanForBuild(context.Background(), uuid.Nil, 100); err != nil {
		t.Fatal(err)
	}
	h.nothing(200 * time.Millisecond)
}

func TestTheSweepPlansDeploymentsOfBuildsNobodyAnnounced(t *testing.T) {
	w := newWorld(t)
	h := w.addHost("host-1", capacity(8, 16384))
	_, _ = w.pushHead(zero)
	w.giveAPISecrets()
	// A worker died between finishing the build and saying so: nothing was enqueued.
	b := w.lastBuild("api")
	_, err := w.app.Store.Pool.Exec(context.Background(), `update builds set status='succeeded', image_digest=$2, finished_at=now() where id=$1`, b.ID, fakeDigest(b.ID))
	must(t, err)
	h.nothing(300 * time.Millisecond)
	if err := w.app.App.Deploys.Sweep(context.Background()); err != nil {
		t.Fatal(err)
	}
	cmd := h.next()
	if !strings.HasSuffix(cmd.GetDeployContainer().Image, fakeDigest(b.ID)) {
		t.Fatalf("%v", cmd.GetDeployContainer().Image)
	}
	h.succeed(cmd)
	w.settled()
	// Sweeping again plans nothing twice.
	if err := w.app.App.Deploys.Sweep(context.Background()); err != nil {
		t.Fatal(err)
	}
	h.nothing(300 * time.Millisecond)
	if n := len(w.deployments("api")); n != 1 {
		t.Fatalf("%d deployments", n)
	}
}

func TestCancelingDeployments(t *testing.T) {
	w := newWorld(t)
	h := w.addHost("host-1", capacity(8, 16384))
	_, _ = w.pushHead(zero)
	w.giveAPISecrets()
	w.finishBuild(w.lastBuild("api").ID)
	cmd := h.next()
	h.accept(cmd)
	running := w.lastDeployment("api")
	w.waitStatus(running.ID, "in_progress")

	// A second one waits behind it.
	if r := w.setEnv("api", w.owner, [3]string{"A", "1", ""}); r.Status != 200 {
		t.Fatal(r.Body)
	}
	w.waitCount("api", 2)
	waiting := w.lastDeployment("api")
	path := func(d db.Deployment) string { return "/api/v1/orgs/acme/deployments/" + d.ID.String() + "/cancel" }

	if r := w.viewer.Do("POST", path(waiting), nil); r.Status != 403 {
		t.Fatalf("viewer: %d", r.Status)
	}
	if r := w.outsider.Do("POST", path(waiting), nil); r.Status != 404 {
		t.Fatalf("outsider: %d", r.Status)
	}
	r := w.dev.Do("POST", path(waiting), nil)
	if r.Status != 200 || !strings.Contains(r.Body, `"canceled"`) {
		t.Fatalf("%d %s", r.Status, r.Body)
	}

	// The running one is stopped through the host.
	if r := w.dev.Do("POST", path(running), nil); r.Status != 200 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	got := h.next()
	if got.GetCancel().GetTargetRequestId() != cmd.RequestId {
		t.Fatalf("the host was not told to cancel: %v", got)
	}
	h.Agent.Reply(cmd.RequestId, &pb.CommandError{Code: pb.ErrorCode_CANCELLED, Message: "canceled"})
	w.waitStatus(running.ID, "canceled")
	if se := w.serviceEnv("api"); se.DeployedReleaseKey != nil {
		t.Fatal("a canceled deployment moved the pointer")
	}
	if n := w.count(`select count(*) from port_allocations`); n != 0 {
		t.Fatalf("%d ports held after the only deployment was canceled", n)
	}
	// Finished ones cannot be canceled.
	for _, d := range []db.Deployment{running, waiting} {
		if r := w.owner.Do("POST", path(d), nil); r.Status != 409 || !strings.Contains(r.Body, "deployment_finished") {
			t.Fatalf("%d %s", r.Status, r.Body)
		}
	}
	if r := w.owner.Do("GET", "/api/v1/orgs/acme/audit", nil); !strings.Contains(r.Body, "deployment.cancel") {
		t.Fatal("not audited")
	}
}

func TestAHostThatNeverAnswersEndsTheDeployment(t *testing.T) {
	w := newWorld(t, withEnv("CP_DEPLOY_QUEUE_TIMEOUT", "1s"), withEnv("CP_DEPLOY_TIMEOUT", "1s"))
	h := w.addHost("host-1", capacity(8, 16384))
	_, _ = w.pushHead(zero)
	w.giveAPISecrets()
	w.finishBuild(w.lastBuild("api").ID)
	cmd := h.next()
	d := w.waitStatus(w.lastDeployment("api").ID, "failed")
	if d.Error == nil || !strings.Contains(*d.Error, "did not finish within 2s") {
		t.Fatalf("%v", d.Error)
	}
	if got := h.next(); got.GetCancel().GetTargetRequestId() != cmd.RequestId {
		t.Fatalf("the host was not told to give up: %v", got)
	}
}

func TestALostConnectionMidDeploymentIsReportedHonestly(t *testing.T) {
	w := newWorld(t)
	h := w.addHost("host-1", capacity(8, 16384))
	_, _ = w.pushHead(zero)
	w.giveAPISecrets()
	w.finishBuild(w.lastBuild("api").ID)
	cmd := h.next()
	h.accept(cmd)
	w.waitStatus(w.lastDeployment("api").ID, "in_progress")
	// "in progress" only says the command was sent. A command is interrupted only once the control plane has
	// seen the host accept it (one that was sent and never answered is delivered again on reconnect), so
	// wait for that before the connection drops.
	eventually(t, 10*time.Second, "the host's acceptance to be recorded", func() bool {
		return w.count(`select count(*) from agent_commands where status = 'accepted'`) == 1
	})
	h.disconnect()
	d := w.waitStatus(w.lastDeployment("api").ID, "failed")
	if d.Error == nil || !strings.Contains(*d.Error, "connection to the host was lost") {
		t.Fatalf("%v", d.Error)
	}
	if se := w.serviceEnv("api"); se.DeployedReleaseKey != nil {
		t.Fatal("the pointer moved")
	}
}

func TestManualDeploysAndRollbacks(t *testing.T) {
	w := newWorld(t)
	h := w.addHost("host-1", capacity(8, 16384))
	api := func() string {
		return "/api/v1/orgs/acme/service-envs/" + w.serviceEnv("api").ID.String() + "/deployments"
	}

	_, _ = w.pushHead(zero)
	w.giveAPISecrets()
	if r := w.owner.Do("POST", api(), map[string]any{}); r.Status != 409 || !strings.Contains(r.Body, "nothing_deployed") {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	w.finishBuild(w.lastBuild("api").ID)
	v1 := w.lastBuild("api")
	h.succeed(h.next())
	w.settled()

	prev := w.src.Head()
	w.src.Write("services/api/main.go", "package main // v2\n")
	_ = w.src.Commit("v2")
	_, _ = w.pushHead(prev)
	w.finishBuild(w.lastBuild("api").ID)
	v2 := w.lastBuild("api")
	cmd2 := h.next()
	if !strings.HasSuffix(cmd2.GetDeployContainer().Image, *v2.ImageDigest) {
		t.Fatal("v2 not deployed")
	}
	h.succeed(cmd2)
	w.settled()
	if se := w.serviceEnv("api"); se.CurrentBuildID.UUID != v2.ID {
		t.Fatal("v2 is not current")
	}

	// Roll back to v1: no build, its own image, its own recorded configuration.
	builds := w.count(`select count(*) from builds`)
	if r := w.viewer.Do("POST", api(), map[string]any{"build_id": v1.ID}); r.Status != 403 {
		t.Fatalf("viewer: %d", r.Status)
	}
	r := w.dev.Do("POST", api(), map[string]any{"build_id": v1.ID})
	if r.Status != 202 || !strings.Contains(r.Body, `"rollback"`) {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	cmd := h.next()
	if !strings.HasSuffix(cmd.GetDeployContainer().Image, *v1.ImageDigest) || cmd.GetDeployContainer().Env["TRANSFORM_COMMIT"] != v1.Sha {
		t.Fatalf("%v", cmd.GetDeployContainer())
	}
	h.succeed(cmd)
	w.settled()
	se := w.serviceEnv("api")
	if se.CurrentBuildID.UUID != v1.ID || *se.LastDeployedSha != v1.Sha {
		t.Fatalf("%+v", se)
	}
	if w.count(`select count(*) from builds`) != builds {
		t.Fatal("a rollback built something")
	}

	// With no build id: run what is current again (a restart).
	r = w.dev.Do("POST", api(), map[string]any{})
	if r.Status != 202 || !strings.Contains(r.Body, `"manual"`) || !strings.Contains(r.Body, `"force":true`) {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	cmd = h.next()
	if !strings.HasSuffix(cmd.GetDeployContainer().Image, *v1.ImageDigest) {
		t.Fatalf("%v", cmd.GetDeployContainer().Image)
	}
	h.succeed(cmd)
	w.settled()

	// Builds that cannot be deployed: one still building, one of another service, one that does not exist.
	prev = w.src.Head()
	w.src.Write("services/api/main.go", "package main // v3\n")
	_ = w.src.Commit("v3")
	_, _ = w.pushHead(prev)
	building := w.lastBuild("api")
	if building.Status == "succeeded" {
		t.Fatal("the test needs an unfinished build")
	}
	for name, tc := range map[string]struct {
		build uuid.UUID
		want  int
	}{
		"a build that has not succeeded": {building.ID, 409},
		"a build of another service":     {w.lastBuild("web").ID, 404},
		"a build that does not exist":    {uuid.New(), 404},
	} {
		if got := w.owner.Do("POST", api(), map[string]any{"build_id": tc.build}); got.Status != tc.want {
			t.Errorf("%s: %d %s", name, got.Status, got.Body)
		}
	}
	// Someone outside the organization cannot even tell the service environment exists.
	if got := w.outsider.Do("POST", api(), map[string]any{"build_id": v1.ID}); got.Status != 404 {
		t.Errorf("outsider: %d", got.Status)
	}
	h.nothing(200 * time.Millisecond)
}

func TestDeployingAProjectAgainResolvesItsBranchHead(t *testing.T) {
	w := newWorld(t)
	h := w.addHost("host-1", capacity(8, 16384))
	_, _ = w.deployFirstPush(h)
	h.succeed(h.next())
	h.succeed(h.next())
	w.settled()
	path := "/api/v1/orgs/acme/projects/" + w.proj.ID.String() + "/deploy"

	// Without force the same commit changes nothing.
	r := w.dev.Do("POST", path, map[string]any{"environment": "production"})
	if r.Status != 202 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	p := w.waitPush(w.src.Head())
	_ = p
	eventually(t, 15*time.Second, "the manual push to be resolved", func() bool {
		return w.count(`select count(*) from pushes where source = 'manual' and status = 'resolved'`) == 1
	})
	h.nothing(300 * time.Millisecond)

	// With force, services with a build are deployed again, and nothing is rebuilt.
	builds := w.count(`select count(*) from builds`)
	r = w.dev.Do("POST", path, map[string]any{"environment": "production", "force": true})
	if r.Status != 202 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	got := map[string]bool{}
	for range 2 {
		cmd := h.next()
		got[cmd.GetDeployContainer().Env["TRANSFORM_SERVICE"]] = true
		h.succeed(cmd)
	}
	if !got["api"] || !got["worker"] {
		t.Fatalf("%v", got)
	}
	w.settled()
	if n := w.count(`select count(*) from builds`); n != builds {
		t.Fatalf("forcing a deploy built something: %d -> %d", builds, n)
	}

	if r := w.dev.Do("POST", path, map[string]any{"environment": "nope"}); r.Status != 404 {
		t.Fatalf("%d", r.Status)
	}
	if r := w.viewer.Do("POST", path, map[string]any{"environment": "production"}); r.Status != 403 {
		t.Fatalf("%d", r.Status)
	}
}

func TestStaticSitesAreDeployedFromAPresignedArchive(t *testing.T) {
	w := newWorld(t, withEnv("CP_SITES_BUCKET", "site-bucket"), withEnv("CP_SITES_REGION", "eu-west-1"), withEnv("CP_SITES_ENDPOINT", "http://s3.test:9000"))
	w.app.App.Deploys.Blob = presigner{}
	h := w.addHost("host-1", capacity(8, 16384))
	_, _ = w.pushHead(zero)
	w.finishBuild(w.lastBuild("web").ID)
	web := w.lastBuild("web")
	cmd := h.next()
	ds := cmd.GetDeployStaticSite()
	if ds == nil {
		t.Fatalf("%v", cmd)
	}
	se := w.serviceEnv("web")
	if ds.Site != appName(se.ID) || ds.Sha256 != *web.ArtifactSha256 || !strings.HasPrefix(ds.ArtifactUrl, "https://signed.test/artifacts/"+w.org.ID.String()+"/"+web.ServiceID.String()+"/"+*web.ArtifactSha256) {
		t.Fatalf("%v", ds)
	}
	if ds.Target.Bucket != "site-bucket" || ds.Target.Region != "eu-west-1" || ds.Target.Endpoint != "http://s3.test:9000" ||
		ds.Target.Prefix != "sites/"+w.org.ID.String()+"/"+se.ID.String() {
		t.Fatalf("%v", ds.Target)
	}
	h.succeed(cmd)
	d := w.waitStatus(w.lastDeployment("web").ID, "succeeded")
	if d.ServiceType != "static" {
		t.Fatal(d.ServiceType)
	}
	// Static sites hold no port, and a redeploy may go to any host.
	if n := w.count(`select count(*) from port_allocations`); n != 0 {
		t.Fatalf("%d ports", n)
	}
}

type presigner struct{ blob.Store }

func (presigner) PresignGet(_ context.Context, key string, _ time.Duration) (string, error) {
	return "https://signed.test/" + key + "?sig=1", nil
}

func TestStaticSitesNeedObjectStorageThatCanSign(t *testing.T) {
	w := newWorld(t) // a directory store cannot presign
	h := w.addHost("host-1", capacity(8, 16384))
	_, _ = w.pushHead(zero)
	w.finishBuild(w.lastBuild("web").ID)
	d := w.waitStatus(w.lastDeployment("web").ID, "failed")
	if d.Error == nil || !strings.Contains(*d.Error, "cannot be handed to the host") {
		t.Fatalf("%v", d.Error)
	}
	h.nothing(200 * time.Millisecond)
}

func TestAnOlderPushCannotBeDeployedOverANewerOne(t *testing.T) {
	w := newWorld(t)
	h := w.addHost("host-1", capacity(8, 16384))
	_, p1 := w.pushHead(zero)
	w.giveAPISecrets()
	w.finishBuild(w.lastBuild("api").ID)
	h.succeed(h.next())
	w.settled()
	first := w.lastDeployment("api")

	prev := w.src.Head()
	w.src.Write("services/api/main.go", "package main // newer\n")
	w.src.Commit("newer")
	_, p2 := w.pushHead(prev)
	w.finishBuild(w.lastBuild("api").ID)
	h.succeed(h.next())
	w.settled()
	if p2.Seq <= p1.Seq {
		t.Fatal("pushes are not ordered")
	}

	// Planning a deployment for the older push now (a retried job, a slow replica) records it as superseded and sends nothing.
	se := w.serviceEnv("api")
	var dep db.Deployment
	err := w.app.Store.WithPgxTx(context.Background(), func(tx pgx.Tx, q *db.Queries) error {
		var err error
		seq := p1.Seq
		dep, err = w.app.App.Deploys.PlanTx(context.Background(), tx, q, w.org.ID, deploy.PlanInput{
			ServiceEnvID: se.ID, BuildID: first.BuildID, Trigger: deploy.TriggerPush, Sha: first.Sha, Artifact: first.Artifact,
			RuntimeSpec: first.RuntimeSpec, ServiceType: "container", PushSeq: &seq})
		return err
	})
	must(t, err)
	if dep.Status != "superseded" || dep.Error == nil || !strings.Contains(*dep.Error, "newer push") {
		t.Fatalf("%+v", dep)
	}
	h.nothing(300 * time.Millisecond)
}

func TestARedeploymentStaysOnItsHostEvenWhenAnotherIsEmptier(t *testing.T) {
	w := newWorld(t)
	a := w.addHost("host-a", capacity(8, 16384))
	_, _ = w.pushHead(zero)
	w.giveAPISecrets()
	w.finishBuild(w.lastBuild("api").ID)
	first := a.next()
	a.succeed(first)
	w.settled()
	b := w.addHost("host-b", capacity(8, 16384)) // idle, and it could have the service for free

	if r := w.setEnv("api", w.owner, [3]string{"A", "1", ""}); r.Status != 200 {
		t.Fatal(r.Body)
	}
	cmd := a.next()
	if cmd.GetDeployContainer().Ports[0].HostPort != first.GetDeployContainer().Ports[0].HostPort {
		t.Fatal("the port changed")
	}
	a.succeed(cmd)
	w.settled()
	b.nothing(200 * time.Millisecond)
}
