package cli_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"transform-deploy/cli/tests/support"
)

const (
	projID  = "11111111-1111-1111-1111-111111111111"
	apiProd = "aaaaaaaa-0000-0000-0000-000000000001"
	apiStg  = "aaaaaaaa-0000-0000-0000-000000000002"
	webProd = "bbbbbbbb-0000-0000-0000-000000000001"
)

// shop is a fake control plane that knows the acme/shop project.
func shop(t *testing.T) (*support.Rig, *support.ControlPlane) {
	t.Helper()
	cp := support.NewControlPlane(t, nil)
	r := support.NewRig(t)
	r.Vars["TRANSFORM_TOKEN"] = "tr_key"
	r.Vars["TRANSFORM_SERVER"] = cp.URL
	meHandler(cp)
	cp.JSON("GET /api/v1/orgs/acme/projects", 200, map[string]any{"items": []any{
		map[string]any{"id": projID, "full_name": "acme/shop", "default_branch": "main", "config_path": "transform.yaml"},
	}})
	cp.JSON("GET /api/v1/orgs/acme/projects/"+projID+"/service-envs", 200, map[string]any{"items": []any{
		map[string]any{"id": apiProd, "service_id": "s-api", "service_name": "api", "service_type": "container", "service_status": "active",
			"environment_name": "production", "deployed_sha": "abcdef1234567890", "current_deployment_id": "d-2222", "current_build_id": "b-2"},
		map[string]any{"id": apiStg, "service_id": "s-api", "service_name": "api", "service_type": "container", "service_status": "active",
			"environment_name": "staging"},
		map[string]any{"id": webProd, "service_id": "s-web", "service_name": "web", "service_type": "static", "service_status": "active",
			"environment_name": "production", "deployed_sha": "abcdef1234567890"},
		map[string]any{"id": "old", "service_id": "s-old", "service_name": "old", "service_type": "container", "service_status": "orphaned",
			"environment_name": "production"},
	}})
	return r, cp
}

func deployment(id, build, status, sha, trigger string, age time.Duration, errText string) map[string]any {
	d := map[string]any{"id": id, "service_env_id": apiProd, "build_id": build, "trigger": trigger, "status": status, "sha": sha,
		"force": false, "cancel_requested": false, "created_at": time.Now().Add(-age).UTC().Format(time.RFC3339)}
	if errText != "" {
		d["error"] = errText
	}
	return d
}

func TestLinkFindsTheProjectFromTheRemote(t *testing.T) {
	r, cp := shop(t)
	code, out, e := r.Run("link")
	if code != 0 || !strings.Contains(out, "Linked to acme/shop (organization acme)") {
		t.Fatalf("%d %s %s", code, out, e)
	}
	// It is kept inside .git, not in the working tree.
	if st, err := os.Stat(r.Repo.Dir + "/.git/transform-link.json"); err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("%v %v", st, err)
	}
	if out := r.Repo.Git("status", "--porcelain"); out != "" {
		t.Fatalf("link left the working tree dirty: %q", out)
	}
	_, out, _ = r.Run("link", "--show")
	mustContain(t, "show", out, "acme/shop", cp.URL, "organization acme")
	_, out, _ = r.Run("link", "--remove")
	mustContain(t, "remove", out, "Unlinked from acme/shop")
	if code, out, _ := r.Run("link", "--show"); !strings.Contains(out, "not linked") {
		t.Fatalf("%d %s", code, out)
	}
	// A project that is not connected is reported, not guessed.
	if code, _, e := r.Run("link", "acme/other"); code != 1 || !strings.Contains(e, "acme/other is not connected") {
		t.Fatalf("%d %s", code, e)
	}
	// Commands that need a project say how to get one.
	if code, _, e := r.Run("status"); code != 1 || !strings.Contains(e, "run: transform link") {
		t.Fatalf("%d %s", code, e)
	}
}

func TestLinkUnderstandsEveryKindOfRemote(t *testing.T) {
	for _, remote := range []string{
		"https://github.com/acme/shop.git", "https://github.com/acme/shop", "git@github.com:acme/shop.git",
		"ssh://git@github.com/acme/shop.git", "https://x-access-token:SECRET@github.com/acme/shop.git",
	} {
		r, _ := shop(t)
		r.Repo.Git("remote", "set-url", "origin", remote)
		if code, out, e := r.Run("link"); code != 0 || !strings.Contains(out, "acme/shop") {
			t.Errorf("%s: %d %s %s", remote, code, out, e)
		}
	}
	r, _ := shop(t)
	r.Repo.Git("remote", "set-url", "origin", "https://github.com/acme/group/shop.git") // not owner/repo
	if code, _, e := r.Run("link"); code != 1 || !strings.Contains(e, "cannot make out a repository") {
		t.Fatalf("%d %s", code, e)
	}
	r.Repo.Git("remote", "set-url", "origin", "https://user:hunter2@example.com/just-one-part")
	code, out, e := r.Run("link")
	if code != 1 {
		t.Fatalf("%d", code)
	}
	mustNotContain(t, "output", out+e, "hunter2")
	r.Repo.Git("remote", "remove", "origin")
	if code, _, e := r.Run("link"); code != 1 || !strings.Contains(e, "no \"origin\" remote") {
		t.Fatalf("%d %s", code, e)
	}
}

func TestStatusShowsEveryServiceAndWhereItRuns(t *testing.T) {
	r, cp := shop(t)
	cp.JSON("GET /api/v1/orgs/acme/service-envs/"+apiProd+"/deployments", 200, map[string]any{"items": []any{deployment("d-2222", "b-2", "succeeded", "abcdef1234567890", "push", 3*time.Hour, "")}})
	cp.JSON("GET /api/v1/orgs/acme/service-envs/"+apiStg+"/deployments", 200, map[string]any{"items": []any{}})
	cp.JSON("GET /api/v1/orgs/acme/service-envs/"+webProd+"/deployments", 200, map[string]any{"items": []any{deployment("d-3", "b-3", "failed", "abcdef1234567890", "push", time.Minute, "")}})
	cp.JSON("GET /api/v1/orgs/acme/service-envs/"+apiProd+"/domains", 200, map[string]any{"items": []any{
		map[string]any{"id": "x", "hostname": "api-acme.apps.example.com", "kind": "platform", "verified": true, "url": "https://api-acme.apps.example.com"},
		map[string]any{"id": "y", "hostname": "api.customer.com", "kind": "custom", "verified": true, "url": "https://api.customer.com"},
	}})
	cp.JSON("GET /api/v1/orgs/acme/service-envs/"+webProd+"/domains", 200, map[string]any{"items": []any{}})
	if code, _, e := r.Run("link"); code != 0 {
		t.Fatal(e)
	}
	code, out, e := r.Run("status")
	if code != 0 {
		t.Fatalf("%d %s", code, e)
	}
	mustContain(t, "status", out, "acme/shop", "SERVICE", "api", "production", "succeeded", "abcdef1", "3h ago", "https://api.customer.com", "staging", "not deployed", "web", "failed")
	mustNotContain(t, "status", out, "old") // orphaned services are not listed
	// A custom domain is shown in preference to the platform name.
	mustNotContain(t, "status", out, "api-acme.apps.example.com")

	_, out, _ = r.Run("status", "--env", "staging", "--json")
	var rows []map[string]any
	if err := json.Unmarshal([]byte(out), &rows); err != nil || len(rows) != 1 || rows[0]["service_name"] != "api" || rows[0]["status"] != "not deployed" {
		t.Fatalf("%v %s", err, out)
	}
}

func TestDeploysListsRecentDeploymentsNewestFirst(t *testing.T) {
	r, cp := shop(t)
	cp.JSON("GET /api/v1/orgs/acme/service-envs/"+apiProd+"/deployments", 200, map[string]any{"items": []any{
		deployment("d-2222-aaaa-bbbb", "b-2", "failed", "2222222222", "push", time.Hour, "health check failed\n\x1b[31mred"),
		deployment("d-1111-aaaa-bbbb", "b-1", "succeeded", "1111111111", "rollback", 5*time.Hour, ""),
	}})
	cp.JSON("GET /api/v1/orgs/acme/service-envs/"+apiStg+"/deployments", 200, map[string]any{"items": []any{}})
	cp.JSON("GET /api/v1/orgs/acme/service-envs/"+webProd+"/deployments", 200, map[string]any{"items": []any{}})
	_, _, _ = r.Run("link")
	code, out, e := r.Run("deploys", "api", "--env", "production")
	if code != 0 {
		t.Fatalf("%d %s", code, e)
	}
	i, j := strings.Index(out, "2222222"), strings.Index(out, "1111111")
	if i < 0 || j < 0 || i > j {
		t.Fatalf("not newest first:\n%s", out)
	}
	mustContain(t, "deploys", out, "d-2222-a", "failed", "rollback", "health check failed red")
	mustNotContain(t, "deploys", out, "\x1b", "[31m")
	if got := cp.Requests("GET", "/api/v1/orgs/acme/service-envs/"+apiProd+"/deployments"); got[0].Query != "limit=20" {
		t.Fatalf("%v", got)
	}
	// A service name that does not exist lists the ones that do.
	if code, _, e := r.Run("deploys", "nope"); code != 1 || !strings.Contains(e, "services: api, web") {
		t.Fatalf("%d %s", code, e)
	}
	if code, _, _ := r.Run("deploys", "--limit", "500"); code != 2 {
		t.Fatalf("limit: %d", code)
	}
}

func TestDeployFollowsAPushThroughBuildAndRollout(t *testing.T) {
	r, cp := shop(t)
	var polls atomic.Int32
	push := func(status string) map[string]any {
		p := map[string]any{"id": "push-1", "ref": "refs/heads/main", "after_sha": "cafe0000", "status": status, "decisions": []any{}}
		if status == "resolved" {
			p["decisions"] = []any{
				map[string]any{"service": "api", "environment": "production", "outcome": "build", "reason": "services/api/main.go changed", "build_id": "b-9"},
				map[string]any{"service": "web", "environment": "production", "outcome": "skip", "reason": "nothing it watches changed"},
			}
		}
		return p
	}
	cp.Mux.HandleFunc("POST /api/v1/orgs/acme/projects/"+projID+"/deploy", func(w http.ResponseWriter, req *http.Request) {
		w.WriteHeader(202)
		_, _ = w.Write([]byte(`{"push_id":"push-1","sha":"cafe0000deadbeef"}`))
	})
	cp.Mux.HandleFunc("GET /api/v1/orgs/acme/projects/"+projID+"/pushes", func(w http.ResponseWriter, req *http.Request) {
		st := "resolving"
		if polls.Add(1) > 1 {
			st = "resolved"
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"items": []any{push(st)}})
	})
	var buildPolls, depPolls atomic.Int32
	cp.Mux.HandleFunc("GET /api/v1/orgs/acme/builds/b-9", func(w http.ResponseWriter, req *http.Request) {
		st := "running"
		if buildPolls.Add(1) > 2 {
			st = "succeeded"
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"id": "b-9", "status": st, "sha": "cafe0000", "created_at": time.Now().UTC().Format(time.RFC3339)})
	})
	cp.Mux.HandleFunc("GET /api/v1/orgs/acme/service-envs/"+apiProd+"/deployments", func(w http.ResponseWriter, req *http.Request) {
		items := []any{}
		if buildPolls.Load() > 2 {
			d := deployment("d-9", "b-9", "in_progress", "cafe0000", "push", time.Second, "")
			d["push_id"] = "push-1"
			if depPolls.Add(1) > 2 {
				d["status"] = "succeeded"
			}
			items = append(items, d)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"items": items})
	})
	cp.JSON("GET /api/v1/orgs/acme/service-envs/"+apiProd+"/domains", 200, map[string]any{"items": []any{
		map[string]any{"id": "x", "hostname": "api-acme.apps.example.com", "kind": "platform", "verified": true, "url": "https://api-acme.apps.example.com"}}})
	_, _, _ = r.Run("link")

	code, out, e := r.Run("deploy", "--env", "production", "--force")
	if code != 0 {
		t.Fatalf("%d\n%s\n%s", code, out, e)
	}
	mustContain(t, "deploy", out, "Deploying cafe000 of acme/shop to production", "api", "build", "services/api/main.go changed",
		"web", "skip", "api: building", "api: build finished, deploying", "api: deploying", "api: deployed", "api is at https://api-acme.apps.example.com")
	body := cp.Requests("POST", "/api/v1/orgs/acme/projects/"+projID+"/deploy")[0].Body
	if !strings.Contains(body, `"environment":"production"`) || !strings.Contains(body, `"force":true`) {
		t.Fatalf("%s", body)
	}

	// Naming a service shows only it.
	polls.Store(0)
	buildPolls.Store(0)
	depPolls.Store(0)
	_, out, _ = r.Run("deploy", "web")
	mustNotContain(t, "deploy web", out, "services/api/main.go")
	mustContain(t, "deploy web", out, "nothing it watches changed")

	// --no-wait returns once the decisions are known.
	polls.Store(0)
	buildPolls.Store(0)
	depPolls.Store(0)
	before := len(cp.Requests("GET", "/api/v1/orgs/acme/builds/b-9"))
	code, _, _ = r.Run("deploy", "--wait=false")
	if code != 0 || len(cp.Requests("GET", "/api/v1/orgs/acme/builds/b-9")) != before {
		t.Fatalf("%d: it waited anyway", code)
	}
}

func TestDeployReportsAFailedBuildAndAFailedRollout(t *testing.T) {
	for _, tc := range []struct {
		name  string
		build string
		dep   string
		want  string
	}{
		{"build", "failed", "", "build failed: the Dockerfile has no CMD"},
		{"rollout", "succeeded", "failed", "deploy failed: health check failed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, cp := shop(t)
			cp.Mux.HandleFunc("POST /api/v1/orgs/acme/projects/"+projID+"/deploy", func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(202)
				_, _ = w.Write([]byte(`{"push_id":"push-1","sha":"cafe0000"}`))
			})
			cp.JSON("GET /api/v1/orgs/acme/projects/"+projID+"/pushes", 200, map[string]any{"items": []any{map[string]any{
				"id": "push-1", "status": "resolved", "decisions": []any{map[string]any{"service": "api", "environment": "production", "outcome": "build", "reason": "changed", "build_id": "b-9"}}}}})
			cp.JSON("GET /api/v1/orgs/acme/builds/b-9", 200, map[string]any{"id": "b-9", "status": tc.build, "error": "the Dockerfile has no CMD"})
			items := []any{}
			if tc.dep != "" {
				d := deployment("d-9", "b-9", tc.dep, "cafe0000", "push", time.Second, "health check failed")
				d["push_id"] = "push-1"
				items = append(items, d)
			}
			cp.JSON("GET /api/v1/orgs/acme/service-envs/"+apiProd+"/deployments", 200, map[string]any{"items": items})
			_, _, _ = r.Run("link")
			code, out, _ := r.Run("deploy")
			if code != 1 || !strings.Contains(out, tc.want) {
				t.Fatalf("%d\n%s", code, out)
			}
		})
	}
}

func TestDeployExplainsAPushThatWasIgnoredAndOneThatFailed(t *testing.T) {
	for status, want := range map[string]string{"ignored": "Nothing to do: branch is not deployed", "failed": "the push could not be resolved: transform.yaml is invalid"} {
		r, cp := shop(t)
		cp.Mux.HandleFunc("POST /api/v1/orgs/acme/projects/"+projID+"/deploy", func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(202)
			_, _ = w.Write([]byte(`{"push_id":"push-1","sha":"cafe0000"}`))
		})
		cp.JSON("GET /api/v1/orgs/acme/projects/"+projID+"/pushes", 200, map[string]any{"items": []any{map[string]any{
			"id": "push-1", "status": status, "note": "branch is not deployed", "error": "transform.yaml is invalid", "decisions": []any{}}}})
		_, _, _ = r.Run("link")
		code, out, e := r.Run("deploy")
		wantCode := 0
		if status == "failed" {
			wantCode = 1
		}
		if code != wantCode || !strings.Contains(out+e, want) {
			t.Errorf("%s: %d %s %s", status, code, out, e)
		}
	}
}

func TestRollbackGoesToTheLastGoodBuildBeforeTheCurrentOne(t *testing.T) {
	r, cp := shop(t)
	cp.JSON("GET /api/v1/orgs/acme/service-envs/"+apiProd+"/deployments", 200, map[string]any{"items": []any{
		deployment("d-3333", "b-3", "failed", "3333333333", "push", time.Minute, "boom"),
		deployment("d-2222", "b-2", "succeeded", "2222222222", "push", time.Hour, ""), // the current one
		deployment("d-2200", "b-2", "succeeded", "2222222222", "manual", 2*time.Hour, ""),
		deployment("d-1111", "b-1", "succeeded", "1111111111", "push", 3*time.Hour, ""),
	}})
	var polled atomic.Int32
	cp.Mux.HandleFunc("POST /api/v1/orgs/acme/service-envs/"+apiProd+"/deployments", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(202)
		_ = json.NewEncoder(w).Encode(deployment("d-4444", "b-1", "pending", "1111111111", "rollback", 0, ""))
	})
	cp.Mux.HandleFunc("GET /api/v1/orgs/acme/deployments/d-4444", func(w http.ResponseWriter, _ *http.Request) {
		st := "in_progress"
		if polled.Add(1) > 1 {
			st = "succeeded"
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"deployment": deployment("d-4444", "b-1", st, "1111111111", "rollback", 0, ""), "targets": []any{}, "events": []any{}})
	})
	_, _, _ = r.Run("link")
	code, out, e := r.Run("rollback", "api")
	if code != 0 {
		t.Fatalf("%d %s %s", code, out, e)
	}
	mustContain(t, "rollback", out, "Rolling api (production) back to 1111111", "Rollback succeeded")
	if body := cp.Requests("POST", "/api/v1/orgs/acme/service-envs/"+apiProd+"/deployments")[0].Body; !strings.Contains(body, `"build_id":"b-1"`) {
		t.Fatalf("%s", body)
	}

	// An explicit target; one that never succeeded is refused.
	if code, _, _ := r.Run("rollback", "api", "--to", "d-1111", "--wait=false"); code != 0 {
		t.Fatalf("%d", code)
	}
	if code, _, e := r.Run("rollback", "api", "--to", "d-3333"); code != 1 || !strings.Contains(e, "did not succeed") {
		t.Fatalf("%d %s", code, e)
	}
	if code, _, e := r.Run("rollback", "api", "--to", "d-"); code != 1 || !strings.Contains(e, "matches several") {
		t.Fatalf("%d %s", code, e)
	}
	if code, _, _ := r.Run("rollback"); code != 2 {
		t.Fatalf("usage: %d", code)
	}
}

func TestRollbackWithNothingToGoBackTo(t *testing.T) {
	r, cp := shop(t)
	cp.JSON("GET /api/v1/orgs/acme/service-envs/"+apiProd+"/deployments", 200, map[string]any{"items": []any{
		deployment("d-2222", "b-2", "succeeded", "2222222222", "push", time.Hour, "")}})
	_, _, _ = r.Run("link")
	if code, _, e := r.Run("rollback", "api"); code != 1 || !strings.Contains(e, "no earlier successful deployment") {
		t.Fatalf("%d %s", code, e)
	}
	cp.JSON("GET /api/v1/orgs/acme/service-envs/"+apiStg+"/deployments", 200, map[string]any{"items": []any{}})
	if code, _, e := r.Run("rollback", "api", "--env", "staging"); code != 1 || !strings.Contains(e, "not running anything") {
		t.Fatalf("%d %s", code, e)
	}
}

func TestServiceNamesNeedAnEnvironmentOnlyWhenTheyAreAmbiguous(t *testing.T) {
	r, cp := shop(t)
	// Remove "production" ambiguity: api exists in production and staging, so production wins by default.
	cp.JSON("GET /api/v1/orgs/acme/service-envs/"+apiProd+"/env", 200, map[string]any{"version": 1, "vars": []any{}})
	cp.JSON("GET /api/v1/orgs/acme/service-envs/"+apiStg+"/env", 200, map[string]any{"version": 1, "vars": []any{}})
	_, _, _ = r.Run("link")
	if code, out, e := r.Run("env", "list", "api"); code != 0 || !strings.Contains(out, "(production) has no variables") {
		t.Fatalf("%d %s %s", code, out, e)
	}
	if code, out, _ := r.Run("env", "list", "api", "--env", "staging"); code != 0 || !strings.Contains(out, "(staging)") {
		t.Fatalf("%d %s", code, out)
	}
}

func TestEnvironmentVariablesAreListedSetAndRemoved(t *testing.T) {
	r, cp := shop(t)
	state := map[string]any{"version": 3, "vars": []any{
		map[string]any{"key": "LOG_LEVEL", "secret": false, "value": "debug", "updated_at": time.Now().Add(-time.Hour).UTC().Format(time.RFC3339)},
		map[string]any{"key": "DATABASE_URL", "secret": true, "value": nil, "updated_at": time.Now().UTC().Format(time.RFC3339)},
	}}
	cp.JSON("GET /api/v1/orgs/acme/service-envs/"+apiProd+"/env", 200, state)
	cp.JSON("PATCH /api/v1/orgs/acme/service-envs/"+apiProd+"/env", 200, state)
	_, _, _ = r.Run("link")

	_, out, _ := r.Run("env", "list", "api")
	mustContain(t, "list", out, "LOG_LEVEL", "debug", "DATABASE_URL", "(secret)")
	// Values given on the command line.
	if code, out, e := r.Run("env", "set", "api", "A=1", "B=two words"); code != 0 || !strings.Contains(out, "Set 2 variable(s)") {
		t.Fatalf("%d %s %s", code, out, e)
	}
	body := cp.Requests("PATCH", "/api/v1/orgs/acme/service-envs/"+apiProd+"/env")[0].Body
	if !strings.Contains(body, `"key":"A","secret":false,"value":"1"`) || !strings.Contains(body, `two words`) {
		t.Fatalf("%s", body)
	}
	// A secret's value comes from standard input, never from the command line or the output.
	r.Stdin("s3cr3t-value\n")
	code, out, e := r.Run("env", "set", "api", "TOKEN", "--secret")
	if code != 0 {
		t.Fatalf("%d %s", code, e)
	}
	mustNotContain(t, "output", out+e, "s3cr3t-value")
	body = cp.Requests("PATCH", "/api/v1/orgs/acme/service-envs/"+apiProd+"/env")[1].Body
	if !strings.Contains(body, `"secret":true`) || !strings.Contains(body, "s3cr3t-value") {
		t.Fatalf("%s", body)
	}
	// Without a value and without --secret there is nothing to send; bad names are refused before any request.
	if code, _, e := r.Run("env", "set", "api", "NOVALUE"); code != 1 || !strings.Contains(e, "has no value") {
		t.Fatalf("%d %s", code, e)
	}
	n := len(cp.Requests("PATCH", "/api/v1/orgs/acme/service-envs/"+apiProd+"/env"))
	if code, _, e := r.Run("env", "set", "api", "1BAD=x"); code != 1 || !strings.Contains(e, "not a valid variable name") {
		t.Fatalf("%d %s", code, e)
	}
	if len(cp.Requests("PATCH", "/api/v1/orgs/acme/service-envs/"+apiProd+"/env")) != n {
		t.Fatal("a bad name reached the server")
	}
	if code, out, _ := r.Run("env", "unset", "api", "A", "B"); code != 0 || !strings.Contains(out, "Removed 2 variable(s)") {
		t.Fatalf("%d %s", code, out)
	}
	if body := cp.Requests("PATCH", "/api/v1/orgs/acme/service-envs/"+apiProd+"/env")[2].Body; !strings.Contains(body, `"unset":["A","B"]`) {
		t.Fatalf("%s", body)
	}
	if code, _, _ := r.Run("env"); code != 2 {
		t.Fatalf("usage: %d", code)
	}
}

func TestLogsPrintTheServicesOutputAndTheEndOfTheStream(t *testing.T) {
	r, cp := shop(t)
	cp.Mux.HandleFunc("GET /api/v1/orgs/acme/service-envs/"+apiProd+"/logs", func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("Content-Type", "application/x-ndjson")
		for _, l := range []string{
			`{"stream":"stdout","data":"listening on 8000\n"}`,
			`{"stream":"stderr","data":"warning: slow query\n"}`,
			`{"stream":"stdout","data":"\u001b[2Jevil clear\n"}`,
			`{"done":true,"ok":true}`,
		} {
			_, _ = fmt.Fprintln(w, l)
		}
	})
	_, _, _ = r.Run("link")
	code, out, e := r.Run("logs", "api", "-f", "--tail", "50", "--since", "10m")
	if code != 0 {
		t.Fatalf("%d %s", code, e)
	}
	mustContain(t, "stdout", out, "listening on 8000", "evil clear")
	mustContain(t, "stderr", e, "warning: slow query")
	mustNotContain(t, "stdout", out, "\x1b")
	got := cp.Requests("GET", "/api/v1/orgs/acme/service-envs/"+apiProd+"/logs")[0].Query
	if !strings.Contains(got, "follow=true") || !strings.Contains(got, "tail=50") || !strings.Contains(got, "since=") {
		t.Fatalf("%s", got)
	}
	// --raw leaves the output alone.
	_, out, _ = r.Run("logs", "api", "--raw")
	mustContain(t, "raw", out, "\x1b[2J")
}

func TestLogsSaysWhyItCannotShowAnything(t *testing.T) {
	r, cp := shop(t)
	cp.Problem("GET /api/v1/orgs/acme/service-envs/"+apiProd+"/logs", 409, "host_offline", "the host this service runs on is not connected right now")
	_, _, _ = r.Run("link")
	code, _, e := r.Run("logs", "api")
	if code != 1 || !strings.Contains(e, "the host this service runs on is not connected right now") {
		t.Fatalf("%d %s", code, e)
	}
}

func TestBuildLogsShowTheLatestBuild(t *testing.T) {
	r, cp := shop(t)
	cp.JSON("GET /api/v1/orgs/acme/services/s-api/builds", 200, map[string]any{"items": []any{map[string]any{"id": "b-77777777", "status": "failed", "sha": "cafe0000dead"}}})
	cp.Mux.HandleFunc("GET /api/v1/orgs/acme/builds/b-77777777/logs", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprintln(w, `{"seq":1,"stream":"stdout","line":"Step 1/3 : FROM node"}`)
		_, _ = fmt.Fprintln(w, `{"seq":2,"stream":"stderr","line":"error: \u001b]0;title\u0007no such file"}`)
	})
	_, _, _ = r.Run("link")
	code, out, e := r.Run("logs", "api", "--build")
	if code != 0 {
		t.Fatalf("%d %s", code, e)
	}
	mustContain(t, "build log", out, "Step 1/3 : FROM node")
	mustContain(t, "build log", e, "build b-777777 (failed, cafe000)", "no such file")
	mustNotContain(t, "build log", out+e, "\x1b", "\a")
	if q := cp.Requests("GET", "/api/v1/orgs/acme/builds/b-77777777/logs")[0].Query; q != "" {
		t.Fatalf("%s", q)
	}
	r.Run("logs", "api", "--build-id", "b-77777777", "-f")
	if q := cp.Requests("GET", "/api/v1/orgs/acme/builds/b-77777777/logs")[1].Query; q != "follow=true" {
		t.Fatalf("%s", q)
	}
}

func TestHostsAreListedAndSwitched(t *testing.T) {
	r, cp := shop(t)
	cp.JSON("GET /api/v1/hosts", 200, map[string]any{"items": []any{
		map[string]any{"id": "h-1", "name": "node-1", "status": "online", "agent_version": "0.7.0", "cpus": 8, "mem_total": int64(16) << 30, "private_ip": "10.0.0.4", "last_seen_at": time.Now().Add(-5 * time.Second).UTC().Format(time.RFC3339)},
		map[string]any{"id": "h-2", "name": "node-2", "status": "pending", "agent_version": "0.7.0"},
	}})
	cp.Mux.HandleFunc("POST /api/v1/hosts/h-2/enable", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(204) })
	cp.Mux.HandleFunc("POST /api/v1/hosts/h-1/disable", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(204) })
	code, out, e := r.Run("hosts")
	if code != 0 {
		t.Fatalf("%d %s", code, e)
	}
	mustContain(t, "hosts", out, "node-1", "online", "16 GiB", "10.0.0.4", "node-2", "pending")
	if code, out, _ := r.Run("hosts", "disable", "node-1"); code != 0 || !strings.Contains(out, "Host node-1 disabled") {
		t.Fatalf("%d %s", code, out)
	}
	if code, out, _ := r.Run("hosts", "enable", "node-2"); code != 0 || !strings.Contains(out, "Host node-2 enabled") {
		t.Fatalf("%d %s", code, out)
	}
	if code, _, e := r.Run("hosts", "disable", "nope"); code != 1 || !strings.Contains(e, `no host called "nope"`) {
		t.Fatalf("%d %s", code, e)
	}
	// Not an administrator: the server's answer is passed on.
	cp2 := support.NewControlPlane(t, nil)
	cp2.Problem("GET /api/v1/hosts", 403, "forbidden", "platform administrators only")
	r.Vars["TRANSFORM_SERVER"] = cp2.URL
	if code, _, e := r.Run("hosts"); code != 1 || !strings.Contains(e, "platform administrators only") {
		t.Fatalf("%d %s", code, e)
	}
}

func TestDomainsAreAddedVerifiedAndRemoved(t *testing.T) {
	r, cp := shop(t)
	pending := map[string]any{"id": "dom-1", "hostname": "app.customer.com", "kind": "custom", "verified": false,
		"dns": map[string]any{"txt_name": "_transform-challenge.app.customer.com", "txt_value": "transform-verify=abc", "cname_target": "edge.apps.example.com"}}
	verified := map[string]any{"id": "dom-1", "hostname": "app.customer.com", "kind": "custom", "verified": true, "url": "https://app.customer.com"}
	var dnsReady atomic.Bool
	current := func() map[string]any {
		if dnsReady.Load() {
			return verified
		}
		return pending
	}
	cp.JSON("POST /api/v1/orgs/acme/service-envs/"+apiProd+"/domains", 201, pending)
	cp.Mux.HandleFunc("GET /api/v1/orgs/acme/service-envs/"+apiProd+"/domains", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"items": []any{current()}})
	})
	cp.Mux.HandleFunc("POST /api/v1/orgs/acme/domains/dom-1/verify", func(w http.ResponseWriter, _ *http.Request) {
		if !dnsReady.Load() {
			w.Header().Set("Content-Type", "application/problem+json")
			w.WriteHeader(409)
			_, _ = w.Write([]byte(`{"title":"Conflict","status":409,"code":"verification_failed","detail":"there is no TXT record yet"}`))
			return
		}
		_ = json.NewEncoder(w).Encode(verified)
	})
	cp.Mux.HandleFunc("DELETE /api/v1/orgs/acme/domains/dom-1", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(204) })
	_, _, _ = r.Run("link")

	code, out, e := r.Run("domains", "add", "api", "app.customer.com")
	if code != 0 {
		t.Fatalf("%d %s", code, e)
	}
	mustContain(t, "add", out, "not verified yet", "TXT", "_transform-challenge.app.customer.com", "transform-verify=abc", "CNAME", "edge.apps.example.com", "transform domains verify api app.customer.com")
	if code, _, e = r.Run("domains", "verify", "api", "app.customer.com"); code != 1 || !strings.Contains(e, "there is no TXT record yet") {
		t.Fatalf("%d %s", code, e)
	}
	if code, out, _ := r.Run("domains", "list", "api"); code != 0 || !strings.Contains(out, "pending DNS check") {
		t.Fatalf("%d %s", code, out)
	}
	dnsReady.Store(true)
	if code, out, _ := r.Run("domains", "verify", "api", "App.Customer.com."); code != 0 || !strings.Contains(out, "is verified and serves api at https://app.customer.com") {
		t.Fatalf("%d %s", code, out)
	}
	if code, out, _ := r.Run("domains", "api"); code != 0 || !strings.Contains(out, "verified") {
		t.Fatalf("%d %s", code, out)
	}
	if code, out, _ := r.Run("domains", "remove", "api", "app.customer.com"); code != 0 || !strings.Contains(out, "Removed app.customer.com") {
		t.Fatalf("%d %s", code, out)
	}
	if code, _, e := r.Run("domains", "remove", "api", "other.customer.com"); code != 1 || !strings.Contains(e, `no custom domain "other.customer.com"`) {
		t.Fatalf("%d %s", code, e)
	}
	if code, _, _ := r.Run("domains", "add", "api"); code != 2 {
		t.Fatalf("usage: %d", code)
	}
}
