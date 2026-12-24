package deploy_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func (w *world) deployPath() string {
	return "/api/v1/orgs/acme/projects/" + w.proj.ID.String() + "/deploy"
}

func TestAManualDeployCanTargetAnOlderCommitAndOneService(t *testing.T) {
	w := newWorld(t)
	h := w.addHost("host-1", capacity(8, 16384))
	first, _ := w.pushHead(zero)
	w.giveAPISecrets()
	w.finishBuild(w.lastBuild("api").ID)
	h.succeed(h.next())
	w.settled()

	// A second version of the api, built and deployed.
	w.src.Write("services/api/main.go", "package main // v2\n")
	w.src.Commit("v2")
	w.repo.Sync()
	second, _ := w.pushHead(first)
	w.finishBuild(w.lastBuild("api").ID)
	h.succeed(h.next())
	w.settled()
	if got := w.lastDeployment("api").Sha; got != second {
		t.Fatalf("deployed %s, want %s", got, second)
	}
	builds := len(w.buildsOf("api"))

	// Who may, and what is refused, before anything is recorded.
	if r := w.viewer.Do("POST", w.deployPath(), map[string]any{"environment": "production", "sha": first}); r.Status != 403 {
		t.Fatalf("viewer: %d", r.Status)
	}
	w.src.Git("checkout", "-q", "-b", "side")
	w.src.Write("services/api/main.go", "package main // side\n")
	w.src.Commit("only on a side branch")
	side := w.src.Head()
	w.src.Git("checkout", "-q", "main")
	w.repo.Sync()
	for name, tc := range map[string]struct {
		body map[string]any
		want int
		code string
	}{
		"unknown commit":  {map[string]any{"environment": "production", "sha": "deadbeefdeadbeef"}, 404, "commit_not_found"},
		"another branch":  {map[string]any{"environment": "production", "sha": side}, 422, "commit_not_on_branch"},
		"not a commit id": {map[string]any{"environment": "production", "sha": "../../x"}, 400, ""},
		"unknown service": {map[string]any{"environment": "production", "services": []string{"nope"}}, 422, "unknown_service"},
		"unknown env":     {map[string]any{"environment": "nowhere", "sha": first}, 404, "environment_not_found"},
	} {
		r := w.dev.Do("POST", w.deployPath(), tc.body)
		if r.Status != tc.want || !strings.Contains(r.Body, tc.code) {
			t.Errorf("%s: %d %s", name, r.Status, r.Body)
		}
	}
	if n := w.count(`select count(*) from pushes where source = 'manual'`); n != 0 {
		t.Fatalf("%d manual pushes were recorded for refused requests", n)
	}

	// The older commit, for one service, by its abbreviated id: the first build is still cached, so
	// nothing is built, and the other services are left alone.
	r := w.dev.Do("POST", w.deployPath(), map[string]any{"environment": "production", "sha": first[:10], "services": []string{"api"}})
	var out struct {
		PushID string `json:"push_id"`
		Sha    string
	}
	if r.Status != 202 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	r.JSON(&out)
	if out.Sha != first {
		t.Fatalf("the answer names %q, not the full id %s", out.Sha, first)
	}
	p := w.waitPushByID(uuid.MustParse(out.PushID))
	if got := w.outcomes(p); len(got) != 1 || got["api"] != "redeploy" {
		t.Fatalf("a scoped manual deploy decided %v", got)
	}
	h.succeed(h.next())
	w.settled()
	if got := w.lastDeployment("api").Sha; got != first {
		t.Fatalf("api runs %s, want the older %s", got, first)
	}
	if got := len(w.buildsOf("api")); got != builds {
		t.Fatalf("%d builds, had %d: going back rebuilt", got, builds)
	}
	if n := w.count(`select count(*) from audit_log where action = 'project.deploy' and metadata->>'sha' = $1 and metadata->'services' = '["api"]'::jsonb`, first); n != 1 {
		t.Fatalf("the audit log has %d entries for it", n)
	}
}

func TestDeployHooksStartADeployFromASecretAddress(t *testing.T) {
	w := newWorld(t)
	h := w.addHost("host-1", capacity(8, 16384))
	_, _ = w.pushHead(zero)
	w.giveAPISecrets()
	w.finishBuild(w.lastBuild("api").ID)
	h.succeed(h.next())
	w.settled()
	base := "/api/v1/orgs/acme/projects/" + w.proj.ID.String() + "/deploy-hooks"

	// Making and revoking are for administrators; listing is for those who may deploy.
	if r := w.dev.Do("POST", base, map[string]any{"name": "ci", "environment": "production"}); r.Status != 403 {
		t.Fatalf("developer: %d", r.Status)
	}
	if r := w.viewer.Do("GET", base, nil); r.Status != 403 {
		t.Fatalf("viewer listing: %d", r.Status)
	}
	if r := w.owner.Do("POST", base, map[string]any{"name": "ci", "environment": "nowhere"}); r.Status != 404 {
		t.Fatalf("unknown environment: %d", r.Status)
	}
	r := w.owner.Do("POST", base, map[string]any{"name": "ci", "environment": "production"})
	if r.Status != 201 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	var made struct {
		Hook struct{ ID, Name, Environment, Hint string }
		URL  string
	}
	r.JSON(&made)
	_, token, ok := strings.Cut(made.URL, "/hooks/deploy/")
	if !ok || !strings.HasPrefix(token, "dh_") || made.Hook.Hint != token[len(token)-4:] || made.Hook.Environment != "production" {
		t.Fatalf("%+v", made)
	}

	// The list never shows the address, and the database holds only a hash of it.
	if r := w.dev.Do("GET", base, nil); r.Status != 200 || strings.Contains(r.Body, token) || !strings.Contains(r.Body, `"name":"ci"`) {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	if n := w.count(`select count(*) from deploy_hooks where token_hash = sha256($1::bytea)`, []byte(token)); n != 1 {
		t.Fatalf("the stored hash does not match the token: %d", n)
	}
	if n := w.count(`select count(*) from audit_log where metadata::text like '%' || $1 || '%'`, token); n != 0 {
		t.Fatal("the token reached the audit log")
	}

	// Anyone with the address can call it, with no other credentials.
	call := func(token string) (int, string, http.Header) {
		req, _ := http.NewRequestWithContext(context.Background(), "POST", w.app.URL+"/hooks/deploy/"+token, nil)
		resp, err := http.DefaultClient.Do(req)
		must(t, err)
		defer func() { _ = resp.Body.Close() }()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b), resp.Header
	}
	for name, bad := range map[string]string{"made up": "dh_" + strings.Repeat("A", 43), "wrong shape": "nope", "truncated": token[:20]} {
		if code, _, _ := call(bad); code != 404 {
			t.Errorf("%s: %d", name, code)
		}
	}
	code, body, _ := call(token)
	if code != 202 {
		t.Fatalf("%d %s", code, body)
	}
	var started struct {
		PushID      string `json:"push_id"`
		Sha         string
		Environment string
	}
	_ = json.Unmarshal([]byte(body), &started)
	if started.Sha != w.src.Head() || started.Environment != "production" {
		t.Fatalf("%s", body)
	}
	w.waitPush(started.Sha)
	if n := w.count(`select count(*) from pushes where pusher = 'deploy hook ci' and source = 'manual'`); n != 1 {
		t.Fatalf("%d pushes from the hook", n)
	}
	if n := w.count(`select count(*) from audit_log where action = 'project.deploy_by_hook'`); n != 1 {
		t.Fatalf("%d audit entries", n)
	}

	// A second call straight away is held back, not queued.
	code, _, hdr := call(token)
	if code != 429 || hdr.Get("Retry-After") == "" {
		t.Fatalf("%d %v", code, hdr)
	}
	if n := w.count(`select count(*) from pushes where source = 'manual'`); n != 1 {
		t.Fatalf("a limited call recorded a push: %d", n)
	}
	if r := w.dev.Do("GET", base, nil); !strings.Contains(r.Body, `"last_used_at":"`) {
		t.Fatalf("last use is not shown: %s", r.Body)
	}

	// Revoked, it is as if it never existed.
	if r := w.dev.Do("DELETE", base+"/"+made.Hook.ID, nil); r.Status != 403 {
		t.Fatalf("developer revoking: %d", r.Status)
	}
	if r := w.owner.Do("DELETE", base+"/"+made.Hook.ID, nil); r.Status != 204 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	if code, _, _ := call(token); code != 404 {
		t.Fatalf("a revoked hook answered %d", code)
	}
	if r := w.owner.Do("DELETE", base+"/"+made.Hook.ID, nil); r.Status != 404 {
		t.Fatalf("revoking twice: %d", r.Status)
	}
	if r := w.dev.Do("GET", base, nil); strings.Contains(r.Body, `"name":"ci"`) {
		t.Fatalf("a revoked hook is listed: %s", r.Body)
	}
}

func TestAPlanThatHasNoRoomForAnotherServiceSaysSoAndKeepsTheRest(t *testing.T) {
	w := newWorld(t)
	if _, err := w.app.Store.Pool.Exec(context.Background(), `update plans set limits = jsonb_set(limits, '{max_services}', '1') where id = 'hobby'`); err != nil {
		t.Fatal(err)
	}
	_, p := w.pushHead(zero)
	if n := w.count(`select count(*) from services where status = 'active'`); n != 1 {
		t.Fatalf("%d services were created on a plan of 1", n)
	}
	var summary string
	eventually(t, 30*time.Second, "the check run to say why", func() bool {
		for _, c := range w.gh.CheckRuns("acme/shop") {
			if c.HeadSHA == p.AfterSha && strings.Contains(c.Summary, "not created") {
				summary = c.Summary
				return true
			}
		}
		return false
	})
	if !strings.Contains(summary, "Hobby plan allows 1 services") || !strings.Contains(summary, "team plan has room") {
		t.Fatalf("%s", summary)
	}

	// A service that already exists is never counted against the plan again, and a bigger plan lets the rest in.
	_, p = w.pushHead(p.AfterSha)
	if n := w.count(`select count(*) from services where status = 'active'`); n != 1 {
		t.Fatalf("%d services after another push", n)
	}
	if _, err := w.app.Store.Pool.Exec(context.Background(), `update orgs set plan_id = 'scale'`); err != nil {
		t.Fatal(err)
	}
	r := w.dev.Do("POST", w.deployPath(), map[string]any{"environment": "production"})
	if r.Status != 202 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	eventually(t, 30*time.Second, "the other services to be created", func() bool {
		return w.count(`select count(*) from services where status = 'active'`) > 1
	})
}
