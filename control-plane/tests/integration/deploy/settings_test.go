package deploy_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"transform-deploy/control-plane/internal/store/db"
)

func (w *world) settingsPath(service string) string {
	return "/api/v1/orgs/acme/service-envs/" + w.serviceEnv(service).ID.String() + "/settings"
}

type settingsView struct {
	Version   int64
	Settings  []struct{ Key, Value, From, File string }
	Overrides map[string]string
}

// updateView is the answer to a change: the new settings and the push that applies them.
type updateView struct {
	Settings settingsView
	PushID   *uuid.UUID `json:"push_id"`
}

func (s settingsView) get(key string) (value, from string) {
	for _, v := range s.Settings {
		if v.Key == key {
			return v.Value, v.From
		}
	}
	return "?", "?"
}

// waitPushByID waits for one push, whatever commit it names.
func (w *world) waitPushByID(id uuid.UUID) db.Push {
	w.t.Helper()
	var out db.Push
	eventually(w.t, 60*time.Second, "the settings push to be resolved", func() bool {
		p, err := w.app.Store.GetPush(context.Background(), id)
		must(w.t, err)
		out = p
		return p.Status != "received" && p.Status != "resolving"
	})
	if out.Status != "resolved" {
		w.t.Fatalf("push ended %s: %v", out.Status, out.Error)
	}
	return out
}

func (w *world) decisionsOf(p db.Push) []db.ListDecisionsForPushesRow {
	rows, err := w.app.Store.ListDecisionsForPushes(context.Background(), db.ListDecisionsForPushesParams{OrgID: w.org.ID, Column2: []uuid.UUID{p.ID}})
	must(w.t, err)
	return rows
}

func TestSettingsOverrideTheFileAndRedeployWithoutABuild(t *testing.T) {
	w := newWorld(t)
	h := w.addHost("host-1", capacity(8, 16384))
	_, _ = w.pushHead(zero)
	w.giveAPISecrets()
	w.finishBuild(w.lastBuild("api").ID)
	h.succeed(h.next())
	w.settled()
	builds := len(w.buildsOf("api"))
	path := w.settingsPath("api")

	// What is in force, and where it comes from.
	var st settingsView
	if r := w.viewer.Do("GET", path, nil); r.Status != 200 {
		t.Fatalf("%d %s", r.Status, r.Body)
	} else {
		r.JSON(&st)
	}
	if v, from := st.get("run.port"); v != "8000" || from != "transform.yaml" {
		t.Fatalf("port: %q from %q", v, from)
	}
	if v, from := st.get("run.command"); v != "" || from != "default" {
		t.Fatalf("command: %q from %q", v, from)
	}
	if _, from := st.get("build.command"); from != "?" {
		t.Fatal("a container service was offered a build command")
	}

	// Overriding the start command redeploys what is running: no build, one service looked at.
	const secretish = "node dist/server.js --token=tok-4f9a2c7e"
	r := w.dev.Do("PATCH", path, map[string]any{"set": map[string]string{"run.command": secretish}})
	if r.Status != 200 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	var upd updateView
	r.JSON(&upd)
	if upd.PushID == nil {
		t.Fatalf("a deployed service was not re-resolved: %s", r.Body)
	}
	push := w.waitPushByID(*upd.PushID)
	dec := w.decisionsOf(push)
	if len(dec) != 1 || dec[0].ServiceName != "api" || dec[0].Outcome != "redeploy" {
		t.Fatalf("the settings push should decide the api alone and redeploy it: %+v", dec)
	}
	if got := len(w.buildsOf("api")); got != builds {
		t.Fatalf("a start command rebuilt the image: %d builds, had %d", got, builds)
	}
	cmd := h.next()
	if got := cmd.GetDeployContainer().GetCommand(); strings.Join(got, "|") != "node|dist/server.js|--token=tok-4f9a2c7e" {
		t.Fatalf("the host was told to run %q", got)
	}
	h.succeed(cmd)
	w.settled()
	if v, from := getSettings(t, w, path).get("run.command"); v != secretish || from != "override" {
		t.Fatalf("%q from %q", v, from)
	}

	// The change is on the timeline and in the audit log by name, and the value is in neither.
	if r := w.viewer.Do("GET", "/api/v1/orgs/acme/events?kind=settings.changed", nil); r.Status != 200 || !strings.Contains(r.Body, `"run.command"`) || strings.Contains(r.Body, "tok-4f9a2c7e") {
		t.Fatalf("timeline: %d %s", r.Status, r.Body)
	}
	if r := w.owner.Do("GET", "/api/v1/orgs/acme/audit", nil); !strings.Contains(r.Body, "service.settings") || strings.Contains(r.Body, "tok-4f9a2c7e") {
		t.Fatalf("audit: %s", r.Body)
	}

	// An ordinary push that does not touch the api keeps the override and leaves the api alone.
	first := w.src.Head()
	w.src.Write("apps/web/index.html", "<p>new</p>\n")
	w.src.Commit("web only")
	w.repo.Sync()
	if _, p := w.pushHead(first); w.outcomes(p)["api"] != "skip" {
		t.Fatalf("a push that does not touch the api decided %q for it: the override was lost", w.outcomes(p)["api"])
	}

	// Restoring the file's value deploys again, without the command.
	r = w.dev.Do("PATCH", path, map[string]any{"unset": []string{"run.command"}})
	if r.Status != 200 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	r.JSON(&upd)
	w.waitPushByID(*upd.PushID)
	cmd = h.next()
	if got := cmd.GetDeployContainer().GetCommand(); len(got) != 0 {
		t.Fatalf("the restored service still got %q", got)
	}
	h.succeed(cmd)
	w.settled()
	if v, from := getSettings(t, w, path).get("run.command"); v != "" || from != "default" {
		t.Fatalf("%q from %q", v, from)
	}
}

func getSettings(t *testing.T, w *world, path string) settingsView {
	t.Helper()
	var st settingsView
	r := w.viewer.Do("GET", path, nil)
	if r.Status != 200 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	r.JSON(&st)
	return st
}

func TestSettingsEditsAreCheckedAndTheirPermissionsHold(t *testing.T) {
	w := newWorld(t)
	h := w.addHost("host-1", capacity(8, 16384))
	_, _ = w.pushHead(zero)
	w.giveAPISecrets()
	w.finishBuild(w.lastBuild("api").ID)
	h.succeed(h.next())
	w.settled()
	path := w.settingsPath("api")
	set := func(who *actor, body map[string]any) (int, string) {
		r := who.Do("PATCH", path, body)
		return r.Status, r.Body
	}

	// Who may: reading is for members; changing is for developers.
	if st, _ := set(w.viewer, map[string]any{"set": map[string]string{"run.port": "9000"}}); st != 403 {
		t.Fatalf("viewer: %d", st)
	}
	if r := w.outsider.Do("GET", path, nil); r.Status != 404 {
		t.Fatalf("an outsider reading: %d", r.Status)
	}
	if st, _ := set(w.outsider, map[string]any{"set": map[string]string{"run.port": "9000"}}); st != 404 {
		t.Fatalf("an outsider writing: %d", st)
	}

	// What is refused, with a reason.
	for name, tc := range map[string]struct {
		body map[string]any
		msg  string
	}{
		"nothing":            {map[string]any{}, "nothing to set"},
		"unknown key":        {map[string]any{"set": map[string]string{"run.nope": "1"}}, "not a setting that can be changed"},
		"a build setting":    {map[string]any{"set": map[string]string{"build.command": "make"}}, "does not apply to a container service"},
		"not a number":       {map[string]any{"set": map[string]string{"run.port": "eighty"}}, "not a whole number"},
		"out of range":       {map[string]any{"set": map[string]string{"run.port": "70000"}}, "out of range"},
		"unclosed quote":     {map[string]any{"set": map[string]string{"run.command": `node "x`}}, "unclosed quote"},
		"set and unset":      {map[string]any{"set": map[string]string{"run.port": "9000"}, "unset": []string{"run.port"}}, "both set and unset"},
		"not overridden":     {map[string]any{"unset": []string{"run.port"}}, "not overridden"},
		"an empty value":     {map[string]any{"set": map[string]string{"run.command": " "}}, "needs a value"},
		"unknown json field": {map[string]any{"set": map[string]string{"run.port": "9000"}, "nope": 1}, ""},
	} {
		st, body := set(w.dev, tc.body)
		if st < 400 || st >= 500 || (tc.msg != "" && !strings.Contains(body, tc.msg)) {
			t.Errorf("%s: %d %s", name, st, body)
		}
	}
	if v := getSettings(t, w, path); v.Version != 0 || len(v.Overrides) != 0 {
		t.Fatalf("a refused edit left something behind: %+v", v)
	}

	// A service that has never been deployed takes the setting without anything to redeploy.
	var st updateView
	r := w.dev.Do("PATCH", w.settingsPath("worker"), map[string]any{"set": map[string]string{"run.command": "worker --queue high"}})
	if r.Status != 200 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	r.JSON(&st)
	if st.PushID != nil || st.Settings.Version != 1 {
		t.Fatalf("%+v", st)
	}
	// A static site has a build command and nothing to run.
	r = w.dev.Do("PATCH", w.settingsPath("web"), map[string]any{"set": map[string]string{"run.port": "80"}})
	if r.Status != 422 || !strings.Contains(r.Body, "does not apply to a static service") {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	r = w.dev.Do("PATCH", w.settingsPath("web"), map[string]any{"set": map[string]string{"build.command": "pnpm build --prod"}})
	if r.Status != 200 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	// Another organization's id is the same "not found" as one that does not exist.
	if r := w.outsider.Do("PATCH", "/api/v1/orgs/acme/service-envs/"+uuid.NewString()+"/settings", map[string]any{"set": map[string]string{"run.port": "1"}}); r.Status != 404 {
		t.Fatalf("%d", r.Status)
	}
}

func TestAHostThatCannotRunACommandIsNotGivenOne(t *testing.T) {
	w := newWorld(t)
	old := w.addHost("old-agent", capacity(8, 16384), capabilities("container"))
	_, _ = w.pushHead(zero)
	w.giveAPISecrets()
	w.finishBuild(w.lastBuild("api").ID)
	old.succeed(old.next())
	w.settled()
	running := w.lastDeployment("api")

	r := w.dev.Do("PATCH", w.settingsPath("api"), map[string]any{"set": map[string]string{"run.command": "node other.js"}})
	if r.Status != 200 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	var upd updateView
	r.JSON(&upd)
	w.waitPushByID(*upd.PushID)

	// The only host would start the image's own command and say nothing, so the deployment waits for a
	// host that can, and says why.
	eventually(t, 30*time.Second, "the deployment to say it is waiting for a capable host", func() bool {
		return strings.Contains(strings.Join(w.events(w.lastDeployment("api").ID), "\n"), "capabilities")
	})
	waiting := w.lastDeployment("api")
	if waiting.ID == running.ID || waiting.Status != "pending" {
		t.Fatalf("%s %s", waiting.ID, waiting.Status)
	}
	if ev := strings.Join(w.events(waiting.ID), "\n"); !strings.Contains(ev, "command") {
		t.Fatalf("the reason does not name the capability:\n%s", ev)
	}
	old.nothing(time.Second)
	if se := w.serviceEnv("api"); !se.CurrentDeploymentID.Valid || se.CurrentDeploymentID.UUID != running.ID {
		t.Fatal("the release that was running stopped being current")
	}

	// A host that can run it picks the deployment up.
	capable := w.addHost("new-agent", capacity(8, 16384))
	cmd := capable.next()
	if got := cmd.GetDeployContainer().GetCommand(); strings.Join(got, " ") != "node other.js" {
		t.Fatalf("%q", got)
	}
	capable.succeed(cmd)
	w.waitStatus(waiting.ID, "succeeded")
}

// Sleep settings are read by the edge and the control plane, so changing them deploys nothing; what a plan does not
// include is refused with the dashboard's words.
func TestSleepSettingsApplyWithoutADeploymentWithinThePlan(t *testing.T) {
	w := newWorld(t)
	h := w.addHost("host-1", capacity(8, 16384))
	w.apiRunning(h)
	path := w.settingsPath("api")
	st := getSettings(t, w, path)
	if v, from := st.get("run.sleep.enabled"); v != "true" || from != "default" {
		t.Fatalf("enabled: %q %q", v, from)
	}
	if v, from := st.get("run.sleep.after"); v != "15" || from != "default" {
		t.Fatalf("after: %q %q", v, from)
	}
	pushes := w.count(`select count(*) from pushes`)
	deployments := w.count(`select count(*) from deployments`)
	patch := func(set map[string]string) (int, string) {
		r := w.dev.Do("PATCH", path, map[string]any{"set": set})
		return r.Status, r.Body
	}
	// Hobby: always asleep when idle, and at most 15 minutes.
	if st, body := patch(map[string]string{"run.sleep.enabled": "false"}); st != 402 || !strings.Contains(body, "Always-on is part of Pro.") || !strings.Contains(body, `"required_plan":"team"`) {
		t.Fatalf("off on hobby: %d %s", st, body)
	}
	if st, body := patch(map[string]string{"run.sleep.after": "30"}); st != 402 || !strings.Contains(body, "at most 15 minutes") {
		t.Fatalf("30 on hobby: %d %s", st, body)
	}
	if st, body := patch(map[string]string{"run.sleep.after": "20"}); st != 422 {
		t.Fatalf("a wait that is not a choice: %d %s", st, body)
	}
	st2, body := patch(map[string]string{"run.sleep.after": "5"})
	if st2 != 200 || !strings.Contains(body, `"push_id":null`) {
		t.Fatalf("5 on hobby: %d %s", st2, body)
	}
	// Pro may keep it awake.
	w.setPlan("team")
	if st, body := patch(map[string]string{"run.sleep.enabled": "false", "run.sleep.after": "60"}); st != 200 {
		t.Fatalf("off on team: %d %s", st, body)
	}
	if n := w.count(`select count(*) from pushes`); n != pushes {
		t.Fatalf("a sleep setting made a push (%d, was %d)", n, pushes)
	}
	if n := w.count(`select count(*) from deployments`); n != deployments {
		t.Fatalf("a sleep setting made a deployment (%d, was %d)", n, deployments)
	}
	if v, from := getSettings(t, w, path).get("run.sleep.enabled"); v != "false" || from != "override" {
		t.Fatalf("enabled after: %q %q", v, from)
	}
	// Anything else still deploys.
	if st, body := patch(map[string]string{"run.sleep.after": "10", "run.command": "serve --fast"}); st != 200 || strings.Contains(body, `"push_id":null`) {
		t.Fatalf("a mixed change: %d %s", st, body)
	}
}
