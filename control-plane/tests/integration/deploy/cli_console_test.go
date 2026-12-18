package deploy_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	pb "transform-deploy/control-plane/gen/deployer/v1"
)

// The commands that show an organization's plan, its timeline and its deployments, run as the real
// binary against a real control plane.

func TestTheCommandShowsAndChangesThePlan(t *testing.T) {
	w := newWorld(t, withEnv("CP_BOOTSTRAP_ADMIN_SUBS", "sub-root"))
	owner := newCLIRig(t, w, w.owner.Token)

	code, out, e := owner.run("plan")
	if code != 0 {
		t.Fatalf("%d %s %s", code, out, e)
	}
	mustHave(t, "plan", out, "Organization acme is on the Free plan", "services", "3", "instances per service", "shell", "no", "free", "256 MiB")
	mustHave(t, "plan --all", func() string { _, o, _ := owner.run("plan", "--all"); return o }(), "free*", "starter", "pro", "unlimited")

	// An organization's owner cannot give it a bigger plan; a platform administrator can.
	if code, _, e := owner.run("plan", "set", "pro"); code != 1 || !strings.Contains(e, "only platform administrators can change a plan") {
		t.Fatalf("%d %s", code, e)
	}
	root := newActor(t, w.app, "root")
	admin := newCLIRig(t, w, root.Token)
	if code, out, e := admin.run("plan", "set", "pro", "--org", "acme"); code != 0 || !strings.Contains(out, "Organization acme is now on the Pro plan") {
		t.Fatalf("%d %s %s", code, out, e)
	}
	if code, out, e := admin.run("plan", "set", "gold", "--org", "acme"); code != 1 || !strings.Contains(e, "there is no plan with that id") {
		t.Fatalf("%d %s %s", code, out, e)
	}
	code, out, _ = owner.run("plan", "--json")
	var st struct {
		Plan     struct{ ID string }
		Features map[string]bool
	}
	if code != 0 || json.Unmarshal([]byte(out), &st) != nil || st.Plan.ID != "pro" || !st.Features["shell"] {
		t.Fatalf("%d %s", code, out)
	}
}

func TestTheCommandFollowsTheTimelineOfARealDeployment(t *testing.T) {
	w := newWorld(t, withEnv("CP_BOOTSTRAP_ADMIN_SUBS", "sub-root"))
	h := w.addHost("host-1", capacity(8, 16384))
	c := newCLIRig(t, w, w.owner.Token)
	if code, out, e := c.run("link"); code != 0 {
		t.Fatalf("%d %s %s", code, out, e)
	}
	if code, out, _ := c.run("events"); code != 0 || !strings.Contains(out, "No events.") {
		t.Fatalf("%d %s", code, out)
	}

	// Follow from the very start, then let a deployment happen.
	follow := c.start("", "events", "-f")
	_, _ = w.pushHead(zero)
	w.giveAPISecrets()
	w.finishBuild(w.lastBuild("api").ID)
	h.succeed(h.next())
	w.settled()
	eventually(t, 30*time.Second, "the followed timeline to show the deployment", func() bool {
		return strings.Contains(follow.out.String(), "deploy.succeeded")
	})
	if err := follow.cmd.Process.Signal(os.Interrupt); err != nil {
		t.Fatal(err)
	}
	code, out, e := follow.wait(t, 15*time.Second)
	if code != 0 {
		t.Fatalf("events -f: %d\n%s\n%s", code, out, e)
	}
	mustHave(t, "events -f", out, "api/production", "deploy.started", "deploy.succeeded", "deployment ")
	if strings.Index(out, "deploy.started") > strings.Index(out, "deploy.succeeded") {
		t.Fatalf("out of order:\n%s", out)
	}

	// The same history, listed afterwards, narrowed to one kind of event.
	code, out, e = c.run("events", "api", "--kind", "deploy.succeeded", "--json")
	var ev struct {
		Kind    string
		Payload map[string]any
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if code != 0 || len(lines) != 1 || json.Unmarshal([]byte(lines[0]), &ev) != nil || ev.Kind != "deploy.succeeded" || ev.Payload["deployment_id"] == nil {
		t.Fatalf("%d %s %s", code, out, e)
	}

	// A plan change belongs to the organization, not to a project: only the whole-organization view has it.
	root := newCLIRig(t, w, newActor(t, w.app, "root").Token)
	if code, out, e := root.run("plan", "set", "starter", "--org", "acme"); code != 0 {
		t.Fatalf("%d %s %s", code, out, e)
	}
	if _, out, _ := c.run("events"); strings.Contains(out, "org.plan_changed") {
		t.Fatalf("the project's timeline shows the plan change:\n%s", out)
	}
	code, out, e = c.run("events", "--all-projects")
	if code != 0 {
		t.Fatalf("%d %s %s", code, out, e)
	}
	mustHave(t, "events --all-projects", out, "(organization)", "org.plan_changed", "free -> starter", "acme/shop api/production")
}

func TestTheCommandShowsDeploymentsPushesAndCancelsOne(t *testing.T) {
	w := newWorld(t)
	h := w.addHost("host-1", capacity(8, 16384))
	c := newCLIRig(t, w, w.owner.Token)
	if code, out, e := c.run("link"); code != 0 {
		t.Fatalf("%d %s %s", code, out, e)
	}
	_, _ = w.pushHead(zero)
	w.giveAPISecrets()
	w.finishBuild(w.lastBuild("api").ID)
	cmd := h.next()
	h.accept(cmd)
	running := w.lastDeployment("api")
	w.waitStatus(running.ID, "in_progress")
	// A second deployment waits behind the running one.
	if r := w.setEnv("api", w.owner, [3]string{"A", "1", ""}); r.Status != 200 {
		t.Fatal(r.Body)
	}
	w.waitCount("api", 2)
	waiting := w.lastDeployment("api")

	code, out, e := c.run("pushes")
	if code != 0 {
		t.Fatalf("%d %s %s", code, out, e)
	}
	mustHave(t, "pushes", out, "main", "resolved", "api/production", "build", "web/production")

	code, out, e = c.run("deployment", waiting.ID.String()[:8])
	if code != 0 {
		t.Fatalf("%d %s %s", code, out, e)
	}
	mustHave(t, "deployment", out, "Deployment "+waiting.ID.String(), "api (production)", "pending", "env_change")

	// Cancel the waiting one by the short id; it is finished at once.
	code, out, e = c.run("cancel", waiting.ID.String()[:8])
	if code != 0 || !strings.Contains(out, "is now canceled") {
		t.Fatalf("%d %s %s", code, out, e)
	}
	// The running one is stopped through the host, which answers it.
	code, out, e = c.run("cancel", running.ID.String())
	if code != 0 || !strings.Contains(out, "Cancel requested") {
		t.Fatalf("%d %s %s", code, out, e)
	}
	if got := h.next(); got.GetCancel().GetTargetRequestId() != cmd.RequestId {
		t.Fatalf("the host was not told to cancel: %v", got)
	}
	h.Agent.Reply(cmd.RequestId, &pb.CommandError{Code: pb.ErrorCode_CANCELLED, Message: "canceled"})
	w.waitStatus(running.ID, "canceled")

	code, out, e = c.run("deployment", running.ID.String())
	if code != 0 || !strings.Contains(out, "canceled") || !strings.Contains(out, "host-1") {
		t.Fatalf("%d %s %s", code, out, e)
	}
	// A deployment that has finished cannot be canceled, and the command says why.
	if code, _, e := c.run("cancel", running.ID.String()); code != 1 || !strings.Contains(e, "cannot be canceled") {
		t.Fatalf("%d %s", code, e)
	}
	// What a person without the right to deploy may do: read, not cancel.
	viewer := newCLIRig(t, w, w.viewer.Token)
	if code, _, e := viewer.run("cancel", waiting.ID.String()); code != 1 || e == "" {
		t.Fatalf("a viewer canceled: %d %s", code, e)
	}
	if code, out, _ := viewer.run("deployment", waiting.ID.String(), "--org", "acme"); code != 0 || !strings.Contains(out, "canceled") {
		t.Fatalf("%d %s", code, out)
	}
	// Somebody in no organization sees nothing, not even that the deployment exists.
	outsider := newCLIRig(t, w, w.outsider.Token)
	if code, out, e := outsider.run("deployment", running.ID.String(), "--org", "acme"); code != 1 || strings.Contains(out+e, "host-1") {
		t.Fatalf("%d %s %s", code, out, e)
	}
}

func TestTheCommandOverridesSettingsAndRedeploysWithoutBuilding(t *testing.T) {
	w := newWorld(t)
	h := w.addHost("host-1", capacity(8, 16384))
	c := newCLIRig(t, w, w.owner.Token)
	if code, out, e := c.run("link"); code != 0 {
		t.Fatalf("%d %s %s", code, out, e)
	}
	_, _ = w.pushHead(zero)
	w.giveAPISecrets()
	w.finishBuild(w.lastBuild("api").ID)
	h.succeed(h.next())
	w.settled()
	builds := len(w.buildsOf("api"))

	code, out, e := c.run("settings", "api")
	if code != 0 {
		t.Fatalf("%d %s %s", code, out, e)
	}
	mustHave(t, "settings", out, "api (production)", "run.port", "8000", "transform.yaml", "run.command", "default", "Nothing is overridden")

	// The command waits for the redeploy, which this test plays out as the host.
	set := c.start("", "settings", "api", "set", "run.command=node dist/server.js --token=tok-9d1e")
	cmd := h.next()
	if got := cmd.GetDeployContainer().GetCommand(); strings.Join(got, "|") != "node|dist/server.js|--token=tok-9d1e" {
		t.Fatalf("the host was told to run %q", got)
	}
	h.succeed(cmd)
	code, out, e = set.wait(t, 60*time.Second)
	if code != 0 {
		t.Fatalf("settings set: %d\n%s\n%s", code, out, e)
	}
	mustHave(t, "settings set", out, "Updated run.command of api (production).", "Redeploying with the new settings.", "redeploy", "api: deployed")
	if got := len(w.buildsOf("api")); got != builds {
		t.Fatalf("%d builds, had %d: a start command rebuilt the image", got, builds)
	}

	_, out, _ = c.run("settings", "api")
	mustHave(t, "settings", out, "override (transform.yaml: -)", "node dist/server.js --token=tok-9d1e")
	_, out, _ = c.run("events", "api", "--kind", "settings.changed")
	mustHave(t, "events", out, "settings.changed", "changed run.command")
	if strings.Contains(out, "tok-9d1e") {
		t.Fatalf("a value reached the timeline:\n%s", out)
	}

	// Restore, and a refused value says why.
	restore := c.start("", "settings", "api", "unset", "run.command")
	cmd = h.next()
	if got := cmd.GetDeployContainer().GetCommand(); len(got) != 0 {
		t.Fatalf("%q", got)
	}
	h.succeed(cmd)
	if code, out, e := restore.wait(t, 60*time.Second); code != 0 {
		t.Fatalf("%d\n%s\n%s", code, out, e)
	}
	if code, _, e := c.run("settings", "api", "set", "run.port=70000"); code != 1 || !strings.Contains(e, "out of range") {
		t.Fatalf("%d %s", code, e)
	}
	if code, _, e := c.run("settings", "api", "unset", "run.port"); code != 1 || !strings.Contains(e, "not overridden") {
		t.Fatalf("%d %s", code, e)
	}
	viewer := newCLIRig(t, w, w.viewer.Token)
	if code, out, _ := viewer.run("settings", "api", "--org", "acme", "--project", "acme/shop"); code != 0 || !strings.Contains(out, "run.port") {
		t.Fatalf("%d %s", code, out)
	}
	if code, _, e := viewer.run("settings", "api", "set", "run.port=9000", "--org", "acme", "--project", "acme/shop"); code != 1 || e == "" {
		t.Fatalf("a viewer changed settings: %d %s", code, e)
	}
}

func TestTheCommandSuspendsResumesDeletesAndRestoresAService(t *testing.T) {
	w := newWorld(t, withEnv("CP_EDGE_DOMAIN", platformDomain))
	h := w.addHost("host-1", capacity(8, 16384))
	_, name := w.deployAPI(h, http.HandlerFunc(func(rw http.ResponseWriter, _ *http.Request) { _, _ = fmt.Fprint(rw, "hello") }))
	e := w.startEdge()
	e.waitServes(name, 200)
	c := newCLIRig(t, w, w.owner.Token)
	if code, out, er := c.run("link"); code != 0 {
		t.Fatalf("%d %s %s", code, out, er)
	}

	code, out, er := c.run("suspend", "api")
	if code != 0 {
		t.Fatalf("%d %s %s", code, out, er)
	}
	mustHave(t, "suspend", out, "Suspended api (production)", "transform resume api")
	stopped(t, h)
	e.waitServes(name, 503)
	if _, out, _ := c.run("status"); !strings.Contains(out, "suspended") {
		t.Fatalf("status does not show it:\n%s", out)
	}
	if code, _, er := c.run("suspend", "api"); code != 1 || !strings.Contains(er, "already suspended") {
		t.Fatalf("%d %s", code, er)
	}
	code, out, er = c.run("resume", "api")
	if code != 0 || !strings.Contains(out, "Resuming api (production)") {
		t.Fatalf("%d %s %s", code, out, er)
	}
	h.succeed(h.next())
	w.settled()
	e.waitServes(name, 200)

	// Deleting asks; a script says --yes.
	if code, _, er := c.run("delete", "api"); code != 1 || !strings.Contains(er, "add --yes to confirm") {
		t.Fatalf("%d %s", code, er)
	}
	if code, out, er := c.run("delete", "api", "--yes"); code != 0 || !strings.Contains(out, "Deleted api (production)") {
		t.Fatalf("%d %s %s", code, out, er)
	}
	stopped(t, h)
	e.waitServes(name, 404)
	if _, out, _ := c.run("status"); strings.Contains(out, "api") {
		t.Fatalf("a deleted service is still in status:\n%s", out)
	}
	viewer := newCLIRig(t, w, w.viewer.Token)
	if code, _, er := viewer.run("restore", "api", "--org", "acme", "--project", "acme/shop"); code != 1 || er == "" {
		t.Fatalf("a viewer restored a service: %d %s", code, er)
	}
	if code, out, er := c.run("restore", "api"); code != 0 || !strings.Contains(out, "Restoring api (production)") {
		t.Fatalf("%d %s %s", code, out, er)
	}
	h.succeed(h.next())
	w.settled()
	e.waitServes(name, 200)
	_, out, _ = c.run("events", "api", "--kind", "service.suspended", "--kind", "service.resumed", "--kind", "service.deleted", "--kind", "service.restored")
	mustHave(t, "events", out, "service.suspended", "service.resumed", "service.deleted", "service.restored")

	// Environments, through the same binary.
	if code, out, er := c.run("environments", "add", "staging", "--branch", "develop"); code != 0 || !strings.Contains(out, "Added environment staging") {
		t.Fatalf("%d %s %s", code, out, er)
	}
	if code, out, er := c.run("environments", "set", "staging", "--auto-deploy", "off"); code != 0 || !strings.Contains(out, "auto-deploy is off") {
		t.Fatalf("%d %s %s", code, out, er)
	}
	_, out, _ = c.run("environments")
	mustHave(t, "environments", out, "production", "main", "staging", "develop", "off (deploy by hand)")
	if code, _, er := c.run("environments", "remove", "production", "--yes"); code != 1 || !strings.Contains(er, "still run in production") {
		t.Fatalf("%d %s", code, er)
	}
	if code, out, er := c.run("environments", "remove", "staging", "--yes"); code != 0 || !strings.Contains(out, "Removed environment staging") {
		t.Fatalf("%d %s %s", code, out, er)
	}
}

func TestTheCommandDeploysAnOlderCommitAndManagesDeployHooks(t *testing.T) {
	w := newWorld(t)
	h := w.addHost("host-1", capacity(8, 16384))
	c := newCLIRig(t, w, w.owner.Token)
	if code, out, e := c.run("link"); code != 0 {
		t.Fatalf("%d %s %s", code, out, e)
	}
	first, _ := w.pushHead(zero)
	w.giveAPISecrets()
	w.finishBuild(w.lastBuild("api").ID)
	h.succeed(h.next())
	w.settled()
	w.src.Write("services/api/main.go", "package main // v2\n")
	w.src.Commit("v2")
	w.repo.Sync()
	second, _ := w.pushHead(first)
	w.finishBuild(w.lastBuild("api").ID)
	h.succeed(h.next())
	w.settled()

	// Back to the first commit, for the api only, through the binary.
	run := c.start("", "deploy", "api", "--sha", first[:8])
	cmd := h.next()
	if cmd.GetDeployContainer() == nil {
		t.Fatalf("%v", cmd)
	}
	h.succeed(cmd)
	code, out, e := run.wait(t, 60*time.Second)
	if code != 0 {
		t.Fatalf("deploy --sha: %d\n%s\n%s", code, out, e)
	}
	mustHave(t, "deploy --sha", out, "Deploying "+first[:7]+" of acme/shop to production", "api: deployed")
	if got := w.lastDeployment("api").Sha; got != first || got == second {
		t.Fatalf("api runs %s", got)
	}
	if code, _, e := c.run("deploy", "--sha", "deadbeefdeadbeef"); code != 1 || !strings.Contains(e, "no commit deadbeefdeadbeef") {
		t.Fatalf("%d %s", code, e)
	}

	// A hook: made, called with curl-like request, rate limited, revoked.
	code, out, e = c.run("deploy-hooks", "create", "ci")
	if code != 0 {
		t.Fatalf("%d %s %s", code, out, e)
	}
	_, rest, _ := strings.Cut(out, "/hooks/deploy/")
	token := strings.Fields(rest)[0]
	call := func() int {
		req, _ := http.NewRequestWithContext(context.Background(), "POST", w.app.URL+"/hooks/deploy/"+strings.TrimSuffix(token, "'")+"?sha="+second[:10], nil)
		resp, err := http.DefaultClient.Do(req)
		must(t, err)
		_ = resp.Body.Close()
		return resp.StatusCode
	}
	if got := call(); got != 202 {
		t.Fatalf("the hook answered %d", got)
	}
	if got := call(); got != 429 {
		t.Fatalf("a second call answered %d", got)
	}
	_, out, _ = c.run("deploy-hooks")
	mustHave(t, "deploy-hooks", out, "ci", "production", "…"+token[len(token)-4:])
	if strings.Contains(out, token) {
		t.Fatalf("the list shows the address:\n%s", out)
	}
	if code, out, e := c.run("deploy-hooks", "revoke", "ci", "--yes"); code != 0 || !strings.Contains(out, "Revoked deploy hook ci.") {
		t.Fatalf("%d %s %s", code, out, e)
	}
	if got := call(); got != 404 {
		t.Fatalf("a revoked hook answered %d", got)
	}
}

func TestTheCommandSuspendsAndResumesAnOrganization(t *testing.T) {
	w := newWorld(t, withEnv("CP_BOOTSTRAP_ADMIN_SUBS", "sub-root"))
	_, _ = w.pushHead(zero) // the services exist
	owner := newCLIRig(t, w, w.owner.Token)
	root := newCLIRig(t, w, newActor(t, w.app, "root").Token)

	code, out, e := owner.run("org")
	mustHave(t, "org", out, "Organization acme", "your role: owner", "Running")
	if code != 0 {
		t.Fatalf("%d %s", code, e)
	}
	// Not for organizations' own owners, and a reason is required.
	if code, _, e := owner.run("org", "suspend", "acme", "--reason", "x", "--yes"); code != 1 || !strings.Contains(e, "only platform administrators") {
		t.Fatalf("%d %s", code, e)
	}
	if code, _, e := root.run("org", "suspend", "acme", "--yes"); code != 2 || !strings.Contains(e, "--reason") {
		t.Fatalf("%d %s", code, e)
	}
	// Without --yes there is nothing to ask on, so nothing happens.
	if code, _, e := root.run("org", "suspend", "acme", "--reason", "abuse"); code == 0 || !strings.Contains(e, "--yes") {
		t.Fatalf("%d %s", code, e)
	}
	if code, out, e := root.run("org", "suspend", "acme", "--reason", "abuse report 42", "--yes"); code != 0 || !strings.Contains(out, "Organization acme is suspended") {
		t.Fatalf("%d %s %s", code, out, e)
	}
	code, out, _ = owner.run("org")
	mustHave(t, "org while suspended", out, "SUSPENDED since", "abuse report 42", "503")
	if code != 0 {
		t.Fatalf("%d", code)
	}
	// What the owner tries meanwhile says why it is refused.
	if code, _, e := owner.run("suspend", "api", "--yes", "--org", "acme", "--project", "acme/shop"); code != 1 || !strings.Contains(e, "organization is suspended") || !strings.Contains(e, "abuse report 42") {
		t.Fatalf("%d %s", code, e)
	}
	if code, out, e := root.run("org", "resume", "acme"); code != 0 || !strings.Contains(out, "running again") {
		t.Fatalf("%d %s %s", code, out, e)
	}
	if code, out, _ := owner.run("org"); code != 0 || !strings.Contains(out, "Running") {
		t.Fatalf("%d %s", code, out)
	}
	if code, _, e := root.run("org", "resume", "acme"); code != 1 || !strings.Contains(e, "not suspended") {
		t.Fatalf("%d %s", code, e)
	}
}
