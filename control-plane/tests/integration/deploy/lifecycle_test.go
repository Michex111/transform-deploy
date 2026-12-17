package deploy_test

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	pb "transform-deploy/control-plane/gen/deployer/v1"
	"transform-deploy/control-plane/internal/store/db"
	"transform-deploy/control-plane/tests/support/fakegithub"
)

func (w *world) lifecyclePath(service, action string) string {
	return "/api/v1/orgs/acme/service-envs/" + w.serviceEnv(service).ID.String() + action
}

// stopped waits for the host to be told to remove the service's container.
func stopped(t *testing.T, h *host) {
	t.Helper()
	cmd := h.next()
	if sc := cmd.GetStopContainer(); sc == nil || !sc.Remove {
		t.Fatalf("expected the container to be removed, got %v", cmd)
	}
	h.succeed(cmd)
}

func TestASuspendedServiceStopsAnswers503AndTakesNoDeploymentsUntilResumed(t *testing.T) {
	w := newWorld(t, withEnv("CP_EDGE_DOMAIN", platformDomain))
	h := w.addHost("host-1", capacity(8, 16384))
	_, name := w.deployAPI(h, http.HandlerFunc(func(rw http.ResponseWriter, _ *http.Request) { _, _ = fmt.Fprint(rw, "hello") }))
	e := w.startEdge()
	e.waitServes(name, 200)

	// Who may.
	if r := w.viewer.Do("POST", w.lifecyclePath("api", "/suspend"), nil); r.Status != 403 {
		t.Fatalf("viewer: %d", r.Status)
	}
	if r := w.outsider.Do("POST", w.lifecyclePath("api", "/suspend"), nil); r.Status != 404 {
		t.Fatalf("outsider: %d", r.Status)
	}
	// Nothing to suspend in a service that has never run.
	if r := w.dev.Do("POST", w.lifecyclePath("worker", "/suspend"), nil); r.Status != 409 || !strings.Contains(r.Body, "nothing_running") {
		t.Fatalf("%d %s", r.Status, r.Body)
	}

	r := w.dev.Do("POST", w.lifecyclePath("api", "/suspend"), nil)
	if r.Status != 200 || !strings.Contains(r.Body, `"suspended":true`) {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	stopped(t, h)
	body := e.waitServes(name, 503)
	if !strings.Contains(body, "suspended") {
		t.Fatalf("%q", body)
	}
	if r := w.dev.Do("POST", w.lifecyclePath("api", "/suspend"), nil); r.Status != 409 || !strings.Contains(r.Body, "already_suspended") {
		t.Fatalf("%d %s", r.Status, r.Body)
	}

	// While suspended nothing starts it, however it is asked: an environment change is skipped, with the reason.
	if r := w.setEnv("api", w.owner, [3]string{"A", "1", ""}); r.Status != 200 {
		t.Fatal(r.Body)
	}
	dep := w.lastDeployment("api")
	w.waitStatus(dep.ID, "skipped")
	if msg := strings.Join(w.events(dep.ID), "\n"); !strings.Contains(msg, "suspended") {
		t.Fatalf("the skipped deployment does not say why:\n%s", msg)
	}
	h.nothing(500 * time.Millisecond)

	// Resume starts the release that was running, and the name answers again.
	r = w.dev.Do("POST", w.lifecyclePath("api", "/resume"), nil)
	if r.Status != 200 || strings.Contains(r.Body, `"suspended":true`) {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	cmd := h.next()
	if cmd.GetDeployContainer() == nil {
		t.Fatalf("resume did not redeploy: %v", cmd)
	}
	h.succeed(cmd)
	w.settled()
	e.waitServes(name, 200)
	if r := w.dev.Do("POST", w.lifecyclePath("api", "/resume"), nil); r.Status != 409 || !strings.Contains(r.Body, "not_suspended") {
		t.Fatalf("%d %s", r.Status, r.Body)
	}

	// All of it is on the timeline, attributed to the person.
	r = w.viewer.Do("GET", "/api/v1/orgs/acme/events?kind=service.suspended&kind=service.resumed", nil)
	if !strings.Contains(r.Body, "service.suspended") || !strings.Contains(r.Body, "service.resumed") || !strings.Contains(r.Body, w.dev.ID.String()) {
		t.Fatalf("%s", r.Body)
	}
}

func TestSuspendingCancelsWhatWasWaitingToStartIt(t *testing.T) {
	w := newWorld(t)
	h := w.addHost("host-1", capacity(8, 16384))
	_, _ = w.pushHead(zero)
	w.giveAPISecrets()
	w.finishBuild(w.lastBuild("api").ID)
	h.succeed(h.next())
	w.settled()
	// A deployment is on its way (the host has it but has not answered), and another waits behind it.
	if r := w.setEnv("api", w.owner, [3]string{"A", "1", ""}); r.Status != 200 {
		t.Fatal(r.Body)
	}
	running := h.next()
	h.accept(running)
	w.waitStatus(w.lastDeployment("api").ID, "in_progress")
	if r := w.setEnv("api", w.owner, [3]string{"B", "2", ""}); r.Status != 200 {
		t.Fatal(r.Body)
	}
	w.waitCount("api", 3)
	waiting := w.lastDeployment("api")

	if r := w.dev.Do("POST", w.lifecyclePath("api", "/suspend"), nil); r.Status != 200 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	w.waitStatus(waiting.ID, "canceled")
	// The host hears two things, in whichever order: stop the running deployment, and remove the container.
	var sawCancel, sawStop bool
	for i := 0; i < 2; i++ {
		got := h.next()
		switch {
		case got.GetCancel().GetTargetRequestId() == running.RequestId:
			sawCancel = true
			h.Agent.Reply(running.RequestId, &pb.CommandError{Code: pb.ErrorCode_CANCELLED, Message: "canceled"})
		case got.GetStopContainer() != nil && got.GetStopContainer().Remove:
			sawStop = true
			h.succeed(got)
		default:
			t.Fatalf("unexpected command: %v", got)
		}
	}
	if !sawCancel || !sawStop {
		t.Fatalf("cancel=%v stop=%v", sawCancel, sawStop)
	}
}

func TestADeletedServiceIsGoneUntilRestoredAndAPushDoesNotBringItBack(t *testing.T) {
	w := newWorld(t, withEnv("CP_EDGE_DOMAIN", platformDomain))
	h := w.addHost("host-1", capacity(8, 16384))
	_, name := w.deployAPI(h, http.HandlerFunc(func(rw http.ResponseWriter, _ *http.Request) { _, _ = fmt.Fprint(rw, "hello") }))
	e := w.startEdge()
	e.waitServes(name, 200)
	path := w.lifecyclePath("api", "")
	list := "/api/v1/orgs/acme/projects/" + w.proj.ID.String() + "/service-envs"

	// Deleting is for administrators.
	if r := w.dev.Do("DELETE", path, nil); r.Status != 403 {
		t.Fatalf("developer: %d", r.Status)
	}
	r := w.owner.Do("DELETE", path, nil)
	if r.Status != 200 || !strings.Contains(r.Body, `"deleted":true`) {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	stopped(t, h)
	e.waitServes(name, 404) // not suspended: it is gone

	if r := w.viewer.Do("GET", list, nil); strings.Contains(r.Body, `"service_name":"api"`) {
		t.Fatalf("a deleted service is still listed: %s", r.Body)
	}
	if r := w.viewer.Do("GET", list+"?include_deleted=true", nil); !strings.Contains(r.Body, `"service_name":"api"`) || !strings.Contains(r.Body, `"deleted":true`) {
		t.Fatalf("%s", r.Body)
	}
	if r := w.owner.Do("DELETE", path, nil); r.Status != 409 || !strings.Contains(r.Body, "already_deleted") {
		t.Fatalf("%d %s", r.Status, r.Body)
	}

	// A push that touches the service, with the service still in transform.yaml, leaves it deleted.
	first := w.src.Head()
	w.src.Write("services/api/main.go", "package main // v2\n")
	w.src.Commit("v2")
	w.repo.Sync()
	_, p := w.pushHead(first)
	if got := w.outcomes(p)["api"]; got != "skip" {
		t.Fatalf("a push decided %q for a deleted service", got)
	}
	for _, d := range w.decisionsOf(p) {
		if d.ServiceName == "api" && !strings.Contains(d.Reason, "deleted") {
			t.Fatalf("the reason does not say why: %q", d.Reason)
		}
	}
	if n := len(w.buildsOf("api")); n != 1 {
		t.Fatalf("a deleted service was built again: %d builds", n)
	}
	h.nothing(300 * time.Millisecond)

	// Restoring brings back the release that ran, and its name.
	if r := w.dev.Do("POST", w.lifecyclePath("api", "/restore"), nil); r.Status != 403 {
		t.Fatalf("developer restoring: %d", r.Status)
	}
	if r := w.owner.Do("POST", w.lifecyclePath("api", "/restore"), nil); r.Status != 200 || strings.Contains(r.Body, `"deleted":true`) {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	cmd := h.next()
	if cmd.GetDeployContainer() == nil {
		t.Fatalf("restoring did not redeploy: %v", cmd)
	}
	h.succeed(cmd)
	w.settled()
	e.waitServes(name, 200)
	if r := w.owner.Do("POST", w.lifecyclePath("api", "/restore"), nil); r.Status != 409 || !strings.Contains(r.Body, "not_deleted") {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
}

func TestEnvironmentsAreRenamedHeldBackAndRemovedOnlyWhenEmpty(t *testing.T) {
	w := newWorld(t)
	h := w.addHost("host-1", capacity(8, 16384))
	_, _ = w.pushHead(zero)
	w.giveAPISecrets()
	w.finishBuild(w.lastBuild("api").ID)
	h.succeed(h.next())
	w.settled()
	base := "/api/v1/orgs/acme/projects/" + w.proj.ID.String() + "/environments"

	r := w.owner.Do("POST", base, map[string]any{"name": "staging", "branch": "staging"})
	if r.Status != 201 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	var env struct {
		ID         string
		AutoDeploy bool `json:"auto_deploy"`
	}
	r.JSON(&env)
	one := base + "/" + env.ID

	// Only administrators change environments.
	if r := w.dev.Do("PATCH", one, map[string]any{"auto_deploy": false}); r.Status != 403 {
		t.Fatalf("developer: %d", r.Status)
	}
	if r := w.owner.Do("PATCH", one, map[string]any{}); r.Status != 422 {
		t.Fatalf("an empty change: %d", r.Status)
	}
	for name, body := range map[string]map[string]any{
		"a bad name":   {"name": "Not Valid"},
		"a bad branch": {"branch": "a..b"},
		"taken name":   {"name": "production"},
		"taken branch": {"branch": "main"},
	} {
		if r := w.owner.Do("PATCH", one, body); r.Status < 400 || r.Status >= 500 {
			t.Errorf("%s: %d %s", name, r.Status, r.Body)
		}
	}
	r = w.owner.Do("PATCH", one, map[string]any{"name": "stage", "branch": "release/next", "auto_deploy": false})
	if r.Status != 200 || !strings.Contains(r.Body, `"name":"stage"`) || !strings.Contains(r.Body, `"branch":"release/next"`) || !strings.Contains(r.Body, `"auto_deploy":false`) {
		t.Fatalf("%d %s", r.Status, r.Body)
	}

	// A push to a branch whose environment holds back is not deployed; a manual deploy still is.
	w.gh.SendPush(w.app.URL, fakegithub.PushEvent{Installation: w.inst, Repo: w.repo, Ref: "refs/heads/release/next", Before: zero, After: w.src.Head(), Message: "held", Pusher: "dev"})
	eventually(t, 30*time.Second, "the held push to be ignored", func() bool {
		rows, _ := w.app.Store.ListPushes(context.Background(), db.ListPushesParams{OrgID: w.org.ID, ProjectID: w.proj.ID, Limit: 100})
		for _, p := range rows {
			if p.Ref == "refs/heads/release/next" {
				return p.Status == "ignored" && p.Note != nil && strings.Contains(*p.Note, "auto-deploy is off for stage")
			}
		}
		return false
	})
	if n := w.count(`select count(*) from decisions d join environments e on e.id = d.environment_id where e.name = 'stage'`); n != 0 {
		t.Fatalf("a held push was decided: %d decisions", n)
	}

	// Removing: an environment that runs something is refused, an empty one goes.
	if r := w.owner.Do("DELETE", base+"/"+w.envID().String(), nil); r.Status != 409 || !strings.Contains(r.Body, "environment_in_use") {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	if r := w.dev.Do("DELETE", one, nil); r.Status != 403 {
		t.Fatalf("developer deleting: %d", r.Status)
	}
	if r := w.owner.Do("DELETE", one, nil); r.Status != 204 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	if r := w.owner.Do("DELETE", one, nil); r.Status != 404 {
		t.Fatalf("deleting twice: %d", r.Status)
	}
	if r := w.outsider.Do("PATCH", base+"/"+w.envID().String(), map[string]any{"auto_deploy": false}); r.Status != 404 {
		t.Fatalf("outsider: %d", r.Status)
	}
}
