package deploy_test

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	pb "transform-deploy/control-plane/gen/deployer/v1"
	"transform-deploy/control-plane/internal/agentgw"
	"transform-deploy/control-plane/internal/store/db"
)

type instanceRow struct {
	Instance int
	App      string
	Host     string
	Port     *int
	State    string
	Draining bool
}

type instancesAnswer struct {
	InstanceType *string `json:"instance_type"`
	Deployed     int
	Desired      *int
	DeploymentID *uuid.UUID `json:"deployment_id"`
	Instances    []instanceRow
}

func (w *world) instancesOf(who *actor, service string) (instancesAnswer, int, string) {
	w.t.Helper()
	r := who.Do("GET", "/api/v1/orgs/acme/service-envs/"+w.serviceEnv(service).ID.String()+"/instances", nil)
	var out instancesAnswer
	if r.Status == 200 {
		r.JSON(&out)
	}
	return out, r.Status, r.Body
}

func (w *world) setPlan(plan string) {
	w.t.Helper()
	_, err := w.app.Store.Pool.Exec(context.Background(), `update orgs set plan_id = $1 where id = $2`, plan, w.org.ID)
	must(w.t, err)
}

// retentionDays pins how long a plan keeps logs and metrics, so a test of the retention mechanism does not depend on
// the catalogue's numbers (tests/integration/api/plans_test.go checks those).
func (w *world) retentionDays(plan string, days int) {
	w.t.Helper()
	_, err := w.app.Store.Pool.Exec(context.Background(), `update plans set limits = limits ||
		jsonb_build_object('log_retention_days', $2::int, 'metrics_retention_days', $2::int) where id = $1`, plan, days)
	must(w.t, err)
}

// changeSettings sets the api's settings as a developer and waits for the push that applies them.
func (w *world) changeSettings(set map[string]string, unset ...string) {
	w.t.Helper()
	body := map[string]any{}
	if len(set) > 0 {
		body["set"] = set
	}
	if len(unset) > 0 {
		body["unset"] = unset
	}
	r := w.dev.Do("PATCH", w.settingsPath("api"), body)
	if r.Status != 200 {
		w.t.Fatalf("%d %s", r.Status, r.Body)
	}
	var upd updateView
	r.JSON(&upd)
	if upd.PushID != nil {
		w.waitPushByID(*upd.PushID)
	}
}

// runningOn deploys the api to host and returns it with the instances the plan allows.
func (w *world) apiRunning(hosts ...*host) {
	w.t.Helper()
	_, _ = w.pushHead(zero)
	w.giveAPISecrets()
	w.finishBuild(w.lastBuild("api").ID)
	hosts[0].succeed(hosts[0].next())
	w.waitStatus(w.lastDeployment("api").ID, "succeeded")
}

func (w *world) targetsOf(dep uuid.UUID) []db.ListDeploymentTargetsRow {
	w.t.Helper()
	rows, err := w.app.Store.ListDeploymentTargets(context.Background(), dep)
	must(w.t, err)
	return rows
}

// routesOf is how many upstreams the router would send the api's requests to.
func (w *world) routesOf(service string) []string {
	w.t.Helper()
	rows, err := w.app.Store.ListRoutes(context.Background())
	must(w.t, err)
	se := w.serviceEnv(service)
	var out []string
	for _, r := range rows {
		if r.ServiceEnvID == se.ID && r.Kind == "platform" && r.UpstreamIp != nil {
			out = append(out, fmt.Sprintf("%s:%d", r.UpstreamIp, r.UpstreamPort.Int32))
		}
	}
	return out
}

func TestTheSizeAndNumberOfInstancesAreWhatThePlanAllows(t *testing.T) {
	w := newWorld(t)
	h := w.addHost("host-1", capacity(8, 16384))
	w.apiRunning(h)
	path := w.settingsPath("api")
	patch := func(set map[string]string) *support_reply {
		r := w.dev.Do("PATCH", path, map[string]any{"set": set})
		return &support_reply{r.Status, r.Body}
	}
	// Hobby: up to three instances, the nano size only.
	if r := patch(map[string]string{"run.instances": "4"}); r.status != 402 || !strings.Contains(r.body, "plan_required") || !strings.Contains(r.body, `"required_plan":"team"`) {
		t.Fatalf("four instances on hobby: %d %s", r.status, r.body)
	}
	if r := patch(map[string]string{"run.instance_type": "medium"}); r.status != 402 || !strings.Contains(r.body, "instance_type:medium") {
		t.Fatalf("a medium size on hobby: %d %s", r.status, r.body)
	}
	if r := patch(map[string]string{"run.instance_type": "gigantic"}); r.status != 422 || !strings.Contains(r.body, "nano, small, medium, large") {
		t.Fatalf("a size that does not exist: %d %s", r.status, r.body)
	}
	if r := patch(map[string]string{"run.instance_type": "nano", "run.resources.memory": "1Gi"}); r.status != 422 || !strings.Contains(r.body, "do not fit") {
		t.Fatalf("limits above the size: %d %s", r.status, r.body)
	}
	if n := w.count(`select count(*) from service_env_settings`); n != 0 {
		t.Fatalf("a refused change was kept (%d rows)", n)
	}

	// Pro (team) allows 25 instances of three sizes.
	w.setPlan("team")
	if r := patch(map[string]string{"run.instances": "26"}); r.status != 402 || !strings.Contains(r.body, `"required_plan":"scale"`) {
		t.Fatalf("26 instances on team: %d %s", r.status, r.body)
	}
	if r := patch(map[string]string{"run.instance_type": "small"}); r.status != 200 {
		t.Fatalf("%d %s", r.status, r.body)
	}
	w.settled()
	if got := getSettings(t, w, path); func() string { v, _ := got.get("run.instance_type"); return v }() != "small" {
		t.Fatal("the small size was not kept")
	}
}

type support_reply struct {
	status int
	body   string
}

func TestScalingAddsInstancesWithoutTouchingTheOnesThatRun(t *testing.T) {
	w := newWorld(t, withEnv("CP_EDGE_DOMAIN", platformDomain))
	h1 := w.addHost("host-1", capacity(8, 16384))
	w.apiRunning(h1)
	h2 := w.addHost("host-2", capacity(8, 16384), privateIP("127.0.0.2"))
	w.setPlan("team")
	first := w.lastDeployment("api")
	builds := len(w.buildsOf("api"))
	se := w.serviceEnv("api")
	if se.DeployedInstances != 1 {
		t.Fatalf("%d", se.DeployedInstances)
	}

	w.changeSettings(map[string]string{"run.instances": "2"})
	cmd := h2.next()
	dc := cmd.GetDeployContainer()
	if dc == nil || dc.App != agentgw.InstanceApp(se.ID, 1) || dc.App != agentgw.AppName(se.ID)+"-1" {
		t.Fatalf("host-2 was told %v", cmd)
	}
	h1.nothing(300 * time.Millisecond) // the instance that runs is not redeployed
	h2.succeed(cmd)
	dep := w.waitStatus(w.lastDeployment("api").ID, "succeeded")
	if dep.Trigger != "scale" || dep.ID == first.ID {
		t.Fatalf("%+v", dep)
	}
	if got := len(w.buildsOf("api")); got != builds {
		t.Fatalf("scaling built an image: %d builds, had %d", got, builds)
	}
	se = w.serviceEnv("api")
	if se.DeployedInstances != 2 || se.CurrentDeploymentID.UUID != dep.ID {
		t.Fatalf("%+v", se)
	}
	ts := w.targetsOf(dep.ID)
	if len(ts) != 2 || !ts[0].Kept || ts[0].HostName != "host-1" || ts[1].Kept || ts[1].HostName != "host-2" || ts[1].Instance != 1 {
		t.Fatalf("%+v", ts)
	}
	if ts[0].Port != w.targetsOf(first.ID)[0].Port {
		t.Fatal("the instance that kept running changed port")
	}
	if got := strings.Join(w.events(dep.ID), " | "); !strings.Contains(got, "scaling from 1 to 2 instances") || !strings.Contains(got, "instances 0 keep running") {
		t.Fatalf("%s", got)
	}
	if n := w.count(`select count(*) from port_allocations where service_env_id = $1`, se.ID); n != 2 {
		t.Fatalf("%d port allocations", n)
	}
	if len(w.routesOf("api")) != 2 {
		t.Fatalf("routes %v", w.routesOf("api"))
	}

	// Every member sees them, and where they run.
	got, status, body := w.instancesOf(w.viewer, "api")
	if status != 200 || got.Deployed != 2 || len(got.Instances) != 2 || got.Instances[0].Host != "host-1" || got.Instances[1].Host != "host-2" ||
		got.Instances[1].App != dc.App || got.Instances[0].Port == nil {
		t.Fatalf("%d %s", status, body)
	}
	if _, status, _ := w.instancesOf(w.outsider, "api"); status != 404 {
		t.Fatalf("a stranger: %d", status)
	}

	// And back to one: the highest instance goes, after the router stopped sending it requests.
	w.changeSettings(nil, "run.instances")
	cmd = h2.next()
	stop := cmd.GetStopContainer()
	if stop == nil || stop.App != dc.App || !stop.Remove {
		t.Fatalf("%v", cmd)
	}
	h1.nothing(200 * time.Millisecond)
	down := w.waitStatus(w.lastDeployment("api").ID, "succeeded")
	if down.Trigger != "scale" || down.ID == dep.ID {
		t.Fatalf("%+v", down)
	}
	if se = w.serviceEnv("api"); se.DeployedInstances != 1 {
		t.Fatalf("%d", se.DeployedInstances)
	}
	if n := w.count(`select count(*) from port_allocations where service_env_id = $1`, se.ID); n != 1 {
		t.Fatalf("the removed instance's port was kept: %d allocations", n)
	}
	if len(w.routesOf("api")) != 1 {
		t.Fatalf("routes %v", w.routesOf("api"))
	}
	// Asking again for what is there does nothing.
	before := len(w.deployments("api"))
	w.changeSettings(map[string]string{"run.instances": "1"})
	h1.nothing(300 * time.Millisecond)
	w.settled()
	if got := len(w.deployments("api")); got != before {
		t.Fatalf("%d deployments, had %d", got, before)
	}
}

func TestInstancesShareAHostOnlyWhenNoOtherCanTakeThem(t *testing.T) {
	w := newWorld(t)
	h := w.addHost("host-1", capacity(8, 16384))
	w.apiRunning(h)
	w.setPlan("team")
	w.changeSettings(map[string]string{"run.instances": "2"})
	cmd := h.next()
	if cmd.GetDeployContainer() == nil || cmd.GetDeployContainer().App != agentgw.InstanceApp(w.serviceEnv("api").ID, 1) {
		t.Fatalf("%v", cmd)
	}
	h.succeed(cmd)
	dep := w.waitStatus(w.lastDeployment("api").ID, "succeeded")
	ts := w.targetsOf(dep.ID)
	if len(ts) != 2 || ts[0].Port == ts[1].Port || ts[0].HostID != ts[1].HostID {
		t.Fatalf("%+v", ts)
	}
	if got := strings.Join(w.events(dep.ID), " | "); !strings.Contains(got, "several instances share host-1") {
		t.Fatalf("%s", got)
	}
	// A second host appears: the next instance to be placed goes there, but the two that run stay put.
	h2 := w.addHost("host-2", capacity(8, 16384), privateIP("127.0.0.2"))
	w.setPlan("scale")
	w.changeSettings(map[string]string{"run.instances": "3"})
	cmd = h2.next()
	if cmd.GetDeployContainer() == nil || cmd.GetDeployContainer().App != agentgw.InstanceApp(w.serviceEnv("api").ID, 2) {
		t.Fatalf("%v", cmd)
	}
	h.nothing(200 * time.Millisecond)
	h2.succeed(cmd)
	w.waitStatus(w.lastDeployment("api").ID, "succeeded")
}

func TestAHostWithNoRoomLeavesTheInstanceWaitingNotHalfPlaced(t *testing.T) {
	w := newWorld(t)
	h := w.addHost("host-1", capacity(8, 700)) // room for one 512 MiB instance, not two
	w.apiRunning(h)
	w.setPlan("team")
	w.changeSettings(map[string]string{"run.instances": "2"})
	eventually(t, 20*time.Second, "the deployment to say what it waits for", func() bool {
		return strings.Contains(strings.Join(w.events(w.lastDeployment("api").ID), " | "), "waiting for a host")
	})
	h.nothing(200 * time.Millisecond)
	if n := w.count(`select count(*) from port_allocations where service_env_id = $1`, w.serviceEnv("api").ID); n != 1 {
		t.Fatalf("%d ports held by a deployment that could not be placed", n)
	}
	if got := w.serviceEnv("api").DeployedInstances; got != 1 {
		t.Fatalf("%d", got)
	}
}

// publish serves handler where an instance's deploy command says the service will be.
func publish(t *testing.T, cmd *pb.ControlMessage, handler http.Handler) *httptest.Server {
	t.Helper()
	p := cmd.GetDeployContainer().Ports[0]
	ln, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", fmt.Sprintf("%s:%d", p.HostIp, p.HostPort))
	must(t, err)
	srv := httptest.NewUnstartedServer(handler)
	srv.Listener = ln
	srv.Start()
	t.Cleanup(srv.Close)
	return srv
}

func named(name string) http.Handler {
	return http.HandlerFunc(func(rw http.ResponseWriter, _ *http.Request) { _, _ = fmt.Fprint(rw, name) })
}

// twoInstances runs the api as two instances on two hosts, each answering with its own name.
func (w *world) twoInstances() (h1, h2 *host, s1, s2 *httptest.Server) {
	w.t.Helper()
	h1 = w.addHost("host-1", capacity(8, 16384))
	_, _ = w.pushHead(zero)
	w.giveAPISecrets()
	w.finishBuild(w.lastBuild("api").ID)
	cmd := h1.next()
	s1 = publish(w.t, cmd, named("one"))
	h1.succeed(cmd)
	w.waitStatus(w.lastDeployment("api").ID, "succeeded")
	h2 = w.addHost("host-2", capacity(8, 16384), privateIP("127.0.0.2"))
	w.setPlan("team")
	w.changeSettings(map[string]string{"run.instances": "2"})
	cmd = h2.next()
	s2 = publish(w.t, cmd, named("two"))
	h2.succeed(cmd)
	w.waitStatus(w.lastDeployment("api").ID, "succeeded")
	if got := w.routesOf("api"); len(got) != 2 {
		w.t.Fatalf("routes %v", got)
	}
	return h1, h2, s1, s2
}

// newRelease commits a change to the api and builds it.
func (w *world) newRelease(label string) {
	w.t.Helper()
	before, builds := w.src.Head(), len(w.buildsOf("api"))
	w.src.Write("services/api/main.go", "package main // "+label+"\n")
	w.src.Commit(label)
	w.repo.Sync()
	_, _ = w.pushHead(before)
	eventually(w.t, 60*time.Second, "the new api build", func() bool { return len(w.buildsOf("api")) == builds+1 })
	w.finishBuild(w.lastBuild("api").ID)
}

func TestARollingDeployReplacesOneInstanceAtATimeAndKeepsTheOthersServing(t *testing.T) {
	w := newWorld(t, withEnv("CP_EDGE_DOMAIN", platformDomain))
	h1, h2, _, _ := w.twoInstances()
	old := w.lastDeployment("api")
	w.newRelease("v2")

	// Instance 0 first, and out of the router's rotation while it is replaced.
	cmd0 := h1.next()
	if cmd0.GetDeployContainer() == nil || cmd0.GetDeployContainer().App != agentgw.AppName(w.serviceEnv("api").ID) {
		t.Fatalf("%v", cmd0)
	}
	h2.nothing(300 * time.Millisecond) // the second one waits for the first
	eventually(t, 5*time.Second, "instance 0 to leave the rotation", func() bool { return len(w.routesOf("api")) == 1 })
	left := w.routesOf("api")[0]
	if want := fmt.Sprintf("%s:%d", cmd0.GetDeployContainer().Ports[0].HostIp, cmd0.GetDeployContainer().Ports[0].HostPort); left == want {
		t.Fatalf("the instance being replaced is still routed: %s", left)
	}
	if got, _, _ := w.instancesOf(w.viewer, "api"); got.Instances[0].State != "draining" || !got.Instances[0].Draining || got.Desired == nil || *got.Desired != 2 || got.DeploymentID == nil {
		t.Fatalf("%+v", got)
	}
	h1.succeed(cmd0)

	// Back in, and now the second, which leaves the rotation in its turn: the only one routed is instance 0.
	cmd1 := h2.next()
	if cmd1.GetDeployContainer() == nil || cmd1.GetDeployContainer().App != agentgw.InstanceApp(w.serviceEnv("api").ID, 1) {
		t.Fatalf("%v", cmd1)
	}
	first := fmt.Sprintf("%s:%d", cmd0.GetDeployContainer().Ports[0].HostIp, cmd0.GetDeployContainer().Ports[0].HostPort)
	eventually(t, 5*time.Second, "instance 0 alone to be routed", func() bool {
		r := w.routesOf("api")
		return len(r) == 1 && r[0] == first
	})
	h2.succeed(cmd1)
	dep := w.waitStatus(w.lastDeployment("api").ID, "succeeded")
	if dep.ID == old.ID || w.serviceEnv("api").CurrentDeploymentID.UUID != dep.ID {
		t.Fatalf("%+v", dep)
	}
	if len(w.routesOf("api")) != 2 {
		t.Fatalf("routes %v", w.routesOf("api"))
	}
	for _, tg := range w.targetsOf(dep.ID) {
		if tg.Kept || tg.Status != "succeeded" {
			t.Fatalf("%+v", tg)
		}
	}
	// Each instance kept its port: nothing was reallocated.
	was, now := w.targetsOf(old.ID), w.targetsOf(dep.ID)
	for i := range now {
		if was[i].Port != now[i].Port || was[i].HostID != now[i].HostID {
			t.Fatalf("instance %d moved: %+v -> %+v", i, was[i], now[i])
		}
	}
	if got := strings.Join(w.events(dep.ID), " | "); !strings.Contains(got, "instance 0: taken out of rotation") || !strings.Contains(got, "instance 1: sent to the host") {
		t.Fatalf("%s", got)
	}
}

func TestARolloutThatFailsStopsThereAndLeavesTheRestServing(t *testing.T) {
	w := newWorld(t, withEnv("CP_EDGE_DOMAIN", platformDomain))
	h1, h2, _, _ := w.twoInstances()
	old := w.lastDeployment("api")
	w.newRelease("v2")

	h1.succeed(h1.next())
	cmd := h2.next()
	h2.fail(cmd, pb.ErrorCode_HEALTH_CHECK_FAILED, "the new container never answered", "boom")
	dep := w.waitStatus(w.lastDeployment("api").ID, "failed")
	msg := ""
	if dep.Error != nil {
		msg = *dep.Error
	}
	if !strings.Contains(msg, "instance 1 failed") || !strings.Contains(msg, "the 1 before it already run the new release") || !strings.Contains(msg, "never answered") {
		t.Fatalf("%q", msg)
	}
	if se := w.serviceEnv("api"); se.CurrentDeploymentID.UUID != old.ID || se.DeployedInstances != 2 {
		t.Fatalf("a failed rollout moved what is deployed: %+v", se)
	}
	if got := w.routesOf("api"); len(got) != 2 {
		t.Fatalf("instances left out of rotation after a failure: %v", got)
	}
	if n := w.count(`select count(*) from port_allocations where service_env_id = $1`, w.serviceEnv("api").ID); n != 2 {
		t.Fatalf("%d port allocations", n)
	}
	ts := w.targetsOf(dep.ID)
	if len(ts) != 2 || ts[0].Status != "succeeded" || ts[1].Status != "failed" || ts[1].ErrorCode == nil || *ts[1].ErrorCode != "HEALTH_CHECK_FAILED" {
		t.Fatalf("%+v", ts)
	}
	h1.nothing(200 * time.Millisecond)
}

func TestAnInstanceThatFailsFirstLeavesTheOthersOnTheOldReleaseAndUntried(t *testing.T) {
	w := newWorld(t, withEnv("CP_EDGE_DOMAIN", platformDomain))
	h1, h2, _, _ := w.twoInstances()
	w.newRelease("v2")
	h1.fail(h1.next(), pb.ErrorCode_HEALTH_CHECK_FAILED, "no answer", "")
	dep := w.waitStatus(w.lastDeployment("api").ID, "failed")
	h2.nothing(300 * time.Millisecond)
	if dep.Error == nil || !strings.Contains(*dep.Error, "instance 0 failed") || !strings.Contains(*dep.Error, "the others still run the old release") {
		t.Fatalf("%v", dep.Error)
	}
	ts := w.targetsOf(dep.ID)
	if ts[0].Status != "failed" || ts[1].Status != "canceled" || ts[1].Detail == nil || *ts[1].Detail != "not attempted" {
		t.Fatalf("%+v", ts)
	}
	if len(w.routesOf("api")) != 2 {
		t.Fatalf("routes %v", w.routesOf("api"))
	}
}

// load sends requests through the router until stopped and counts what came back.
type load struct {
	// posts makes every other request a POST, which cannot be sent again to another instance once it was
	// tried on one that is gone: only keeping requests away from an instance protects those.
	posts    atomic.Bool
	ok, bad  atomic.Int64
	bodies   sync.Map
	stop     chan struct{}
	done     sync.WaitGroup
	lastFail atomic.Value
}

func (e *edgeRig) load(host string) *load {
	l := &load{stop: make(chan struct{})}
	client := &http.Client{Timeout: 3 * time.Second}
	l.done.Add(1)
	go func() {
		defer l.done.Done()
		for {
			select {
			case <-l.stop:
				return
			default:
			}
			method, body := "GET", io.Reader(nil)
			if l.posts.Load() && (l.ok.Load()+l.bad.Load())%2 == 0 {
				method, body = "POST", strings.NewReader("payload")
			}
			req, _ := http.NewRequestWithContext(context.Background(), method, e.url+"/", body)
			req.Host = host
			resp, err := client.Do(req)
			if err != nil {
				l.bad.Add(1)
				l.lastFail.Store(err.Error())
				continue
			}
			buf := make([]byte, 16)
			n, _ := resp.Body.Read(buf)
			_ = resp.Body.Close()
			if resp.StatusCode != 200 {
				l.bad.Add(1)
				l.lastFail.Store(fmt.Sprintf("%d", resp.StatusCode))
				continue
			}
			l.ok.Add(1)
			v, _ := l.bodies.LoadOrStore(string(buf[:n]), new(atomic.Int64))
			v.(*atomic.Int64).Add(1)
			time.Sleep(2 * time.Millisecond)
		}
	}()
	return l
}

func (l *load) finish() { close(l.stop); l.done.Wait() }

func (l *load) served(name string) int64 {
	if v, ok := l.bodies.Load(name); ok {
		return v.(*atomic.Int64).Load()
	}
	return 0
}

func TestRequestsSeeNoErrorsWhileInstancesAreReplacedOrLost(t *testing.T) {
	w := newWorld(t, withEnv("CP_EDGE_DOMAIN", platformDomain))
	h1, h2, s1, s2 := w.twoInstances()
	w.setPlan("scale") // the load below is more than a smaller plan's requests a second
	e := w.startEdge()
	name := w.platformHostname("api")
	e.waitServes(name, 200)

	// Requests are shared between the instances.
	l := e.load(name)
	l.posts.Store(true)
	eventually(t, 10*time.Second, "both instances to answer", func() bool { return l.served("one") > 5 && l.served("two") > 5 })

	// A rolling deploy: while an instance is replaced it is not sent requests, so even though nothing
	// answers on its port for a while, no request fails.
	w.newRelease("v2")
	cmd0 := h1.next()
	eventually(t, 5*time.Second, "instance 0 to leave the rotation", func() bool { return len(w.routesOf("api")) == 1 })
	// The router's own table, not a guess at how long its reload takes: each reload also reads every platform area.
	routed := func() []string {
		rt, ok := e.srv.Loader.Table().Lookup(name)
		if !ok {
			return nil
		}
		return rt.Upstreams
	}
	eventually(t, 5*time.Second, "the router to stop sending instance 0 requests", func() bool { return len(routed()) == 1 })
	time.Sleep(100 * time.Millisecond) // requests already on their way to it finish
	s1.Close()                         // the old container is gone; the new one is not up yet
	time.Sleep(400 * time.Millisecond)
	s1 = publish(t, cmd0, named("one-v2"))
	h1.succeed(cmd0)
	cmd1 := h2.next()
	first := fmt.Sprintf("%s:%d", cmd0.GetDeployContainer().Ports[0].HostIp, cmd0.GetDeployContainer().Ports[0].HostPort)
	eventually(t, 5*time.Second, "instance 0 alone to be routed", func() bool {
		r := w.routesOf("api")
		return len(r) == 1 && r[0] == first
	})
	eventually(t, 5*time.Second, "the router to send everything to instance 0", func() bool {
		r := routed()
		return len(r) == 1 && r[0] == first
	})
	time.Sleep(100 * time.Millisecond)
	s2.Close()
	time.Sleep(400 * time.Millisecond)
	s2 = publish(t, cmd1, named("two-v2"))
	h2.succeed(cmd1)
	w.waitStatus(w.lastDeployment("api").ID, "succeeded")
	eventually(t, 10*time.Second, "the new release to answer from both", func() bool { return l.served("one-v2") > 5 && l.served("two-v2") > 5 })

	// An instance that dies without warning: requests that cannot reach it go to the other (those that can be sent again).
	l.posts.Store(false)
	// The load sends one request at a time: two more answers mean the POST that may have been on its way is answered
	// (a POST that reached a dying instance cannot be sent again, and its 502 is right).
	sent := l.ok.Load() + l.bad.Load()
	eventually(t, 5*time.Second, "the requests on their way to be answered", func() bool { return l.ok.Load()+l.bad.Load() >= sent+2 })
	s1.Close()
	time.Sleep(800 * time.Millisecond)
	l.finish()
	if bad := l.bad.Load(); bad != 0 {
		t.Fatalf("%d of %d requests failed (last: %v)", bad, l.ok.Load()+bad, l.lastFail.Load())
	}
	_ = s2
}
