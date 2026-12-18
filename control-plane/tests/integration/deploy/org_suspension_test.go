package deploy_test

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"transform-deploy/control-plane/internal/deploy"
	"transform-deploy/control-plane/internal/store/db"
	"transform-deploy/control-plane/tests/support/fakegithub"
)

func TestASuspendedOrganizationGoesDarkAtTheEdgeClosesItsShellsAndRefusesPushesAndHooksUntilResumed(t *testing.T) {
	w := newWorld(t, withEnv("CP_EDGE_DOMAIN", platformDomain), withEnv("CP_BOOTSTRAP_ADMIN_SUBS", "sub-root"))
	h := w.addHost("host-1", capacity(8, 16384))
	_, name := w.deployAPI(h, http.HandlerFunc(func(rw http.ResponseWriter, _ *http.Request) { _, _ = rw.Write([]byte("hello")) }))
	w.setPlan("starter")
	e := w.startEdge()
	e.waitServes(name, 200)
	se := w.serviceEnv("api").ID.String()

	// A deploy hook (made before: nothing can be made afterwards), and an open shell.
	r := w.owner.Do("POST", "/api/v1/orgs/acme/projects/"+w.proj.ID.String()+"/deploy-hooks", map[string]any{"name": "ci", "environment": "production"})
	if r.Status != 201 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	var made struct{ URL string }
	r.JSON(&made)
	_, token, _ := strings.Cut(made.URL, "/hooks/deploy/")
	callHook := func() (int, string) {
		req, _ := http.NewRequestWithContext(context.Background(), "POST", w.app.URL+"/hooks/deploy/"+token, nil)
		resp, err := http.DefaultClient.Do(req)
		must(t, err)
		defer func() { _ = resp.Body.Close() }()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}
	tk, _, _ := w.shellTicket(w.dev, se, 0)
	c, status, err := w.dialShell(w.dev.Token, tk.Path, tk.Ticket)
	if err != nil {
		t.Fatalf("%v %d", err, status)
	}
	wsSend(t, c, map[string]any{"type": "start", "tty": false, "command": []string{"sleep", "600"}})
	req := h.next()
	if m := wsText(t, c); m["type"] != "started" {
		t.Fatalf("%v", m)
	}
	pushesBefore := w.count(`select count(*) from pushes`)
	spare, _, _ := w.shellTicket(w.dev, se, 0) // a ticket made while it was running

	root := newActor(t, w.app, "root")
	if r := root.Do("POST", "/api/v1/orgs/acme/suspend", map[string]string{"reason": "terms of service"}); r.Status != 200 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}

	// The site goes dark at once (the routers are told), and says it is not the owner's doing.
	body := e.waitServes(name, 503)
	if strings.Contains(body, "service is suspended") || !strings.Contains(body, "unavailable") {
		t.Fatalf("%q", body)
	}
	// Nothing is torn down: the container keeps running, so resuming is instant.
	h.nothing(500 * time.Millisecond)

	// The open shell is ended, and the host is told to stop the command.
	if m := wsText(t, c); m["type"] != "error" || m["code"] != "org_suspended" {
		t.Fatalf("%v", m)
	}
	if m := h.next(); m.GetCancel().GetTargetRequestId() != req.RequestId {
		t.Fatalf("the command was not canceled: %v", m)
	}
	eventually(t, 5*time.Second, "the closing event", func() bool {
		return w.count(`select count(*) from service_events where kind = 'shell.closed' and payload->>'reason' = 'org_suspended'`) == 1
	})
	// A ticket made before is no use either: the terminal connection itself refuses.
	if _, st, _ := w.dialShell(w.dev.Token, spare.Path, spare.Ticket); st != 403 {
		t.Fatalf("a ticket from before the suspension opened a shell: %d", st)
	}
	// A new ticket is refused, and so is the deploy hook; neither starts anything.
	if _, st, b := w.shellTicket(w.dev, se, 0); st != 403 || !strings.Contains(b, "org_suspended") {
		t.Fatalf("ticket: %d %s", st, b)
	}
	if code, b := callHook(); code != 403 || !strings.Contains(b, "org_suspended") {
		t.Fatalf("hook: %d %s", code, b)
	}
	if n := w.count(`select count(*) from pushes`); n != pushesBefore {
		t.Fatalf("a refused hook made %d push(es)", n-pushesBefore)
	}

	// A push is received and decided as "ignored", with the reason, and builds nothing.
	prev := w.src.Head()
	w.src.Write("services/api/main.go", "package main // while suspended\n")
	sha := w.src.Commit("while suspended")
	w.gh.SendPush(w.app.URL, fakegithub.PushEvent{Installation: w.inst, Repo: w.repo, Ref: "refs/heads/main", Before: prev, After: sha, Message: "x", Pusher: "dev"})
	var note string
	eventually(t, 30*time.Second, "the push to be ignored", func() bool {
		var st string
		var n *string
		if err := w.app.Store.Pool.QueryRow(context.Background(), `select status, note from pushes where after_sha = $1`, sha).Scan(&st, &n); err != nil {
			return false
		}
		if st == "ignored" && n != nil {
			note = *n
			return true
		}
		return false
	})
	if !strings.Contains(note, "suspended") {
		t.Fatalf("the push says: %q", note)
	}
	if n := w.count(`select count(*) from builds where sha = $1`, sha); n != 0 {
		t.Fatalf("%d build(s) for a suspended organization", n)
	}

	// A deployment that was planned before the suspension but not yet started is skipped, with the reason.
	first := w.lastDeployment("api")
	var dep db.Deployment
	err = w.app.Store.WithPgxTx(context.Background(), func(tx pgx.Tx, q *db.Queries) error {
		var err error
		dep, err = w.app.App.Deploys.PlanTx(context.Background(), tx, q, w.org.ID, deploy.PlanInput{
			ServiceEnvID: w.serviceEnv("api").ID, BuildID: first.BuildID, Trigger: deploy.TriggerPush, Sha: first.Sha, Artifact: first.Artifact,
			RuntimeSpec: first.RuntimeSpec, ServiceType: "container", Force: true})
		return err
	})
	must(t, err)
	w.waitStatus(dep.ID, "skipped")
	if msg := strings.Join(w.events(dep.ID), "\n"); !strings.Contains(msg, "organization is suspended") {
		t.Fatalf("the skipped deployment does not say why:\n%s", msg)
	}
	h.nothing(300 * time.Millisecond)

	// Resuming brings the site back without redeploying anything.
	if r := root.Do("POST", "/api/v1/orgs/acme/resume", nil); r.Status != 200 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	e.waitServes(name, 200)
	if code, _ := callHook(); code != 202 && code != 200 {
		t.Fatalf("the hook after resuming: %d", code)
	}
	if _, st, b := w.shellTicket(w.dev, se, 0); st != 201 {
		t.Fatalf("a ticket after resuming: %d %s", st, b)
	}
}
