package cli_test

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"transform-deploy/cli/tests/support"
)

func seBody(id, name, env string, suspended, deleted bool) map[string]any {
	return map[string]any{"id": id, "service_id": "s-" + name, "service_name": name, "service_type": "container", "service_status": "active",
		"environment_name": env, "suspended": suspended, "deleted": deleted}
}

// lifeShop is shop() with a service list that carries the lifecycle fields and honours include_deleted:
// api and web in production, api in staging (nothing running), and billing, deleted.
func lifeShop(t *testing.T) (*support.Rig, *support.ControlPlane, *string) {
	t.Helper()
	cp := support.NewControlPlane(t, nil)
	r := support.NewRig(t)
	r.Vars["TRANSFORM_TOKEN"] = "tr_key"
	r.Vars["TRANSFORM_SERVER"] = cp.URL
	meHandler(cp)
	cp.JSON("GET /api/v1/orgs/acme/projects", 200, map[string]any{"items": []any{
		map[string]any{"id": projID, "full_name": "acme/shop", "default_branch": "main", "config_path": "transform.yaml"}}})
	query := new(string)
	cp.Mux.HandleFunc("GET /api/v1/orgs/acme/projects/"+projID+"/service-envs", func(w http.ResponseWriter, req *http.Request) {
		*query = req.URL.RawQuery
		items := []any{seBody(apiProd, "api", "production", false, false), seBody(apiStg, "api", "staging", false, false)}
		if req.URL.Query().Get("include_deleted") == "true" {
			items = append(items, seBody("cccc", "billing", "production", false, true))
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"items": items})
	})
	return r, cp, query
}

func TestSuspendAndResumeCallTheRightEndpointsAndSayWhatHappens(t *testing.T) {
	r, cp, _ := lifeShop(t)
	cp.JSON("POST /api/v1/orgs/acme/service-envs/"+apiProd+"/suspend", 200, seBody(apiProd, "api", "production", true, false))
	cp.JSON("POST /api/v1/orgs/acme/service-envs/"+apiProd+"/resume", 200, seBody(apiProd, "api", "production", false, false))
	_, _, _ = r.Run("link")

	code, out, e := r.Run("suspend", "api")
	if code != 0 || !strings.Contains(out, "Suspended api (production)") || !strings.Contains(out, "transform resume api --env production") {
		t.Fatalf("%d %s %s", code, out, e)
	}
	code, out, e = r.Run("resume", "api")
	if code != 0 || !strings.Contains(out, "Resuming api (production)") {
		t.Fatalf("%d %s %s", code, out, e)
	}
	code, out, _ = r.Run("suspend", "api", "--json")
	var se struct{ Suspended bool }
	if code != 0 || json.Unmarshal([]byte(out), &se) != nil || !se.Suspended {
		t.Fatalf("%d %s", code, out)
	}
	// The server's reason is shown as it is, and the staging service is a different one.
	cp.Problem("POST /api/v1/orgs/acme/service-envs/"+apiStg+"/suspend", 409, "nothing_running", "nothing is running in this environment, so there is nothing to suspend")
	if code, _, e := r.Run("suspend", "api", "--env", "staging"); code != 1 || !strings.Contains(e, "nothing is running") {
		t.Fatalf("%d %s", code, e)
	}
	for _, args := range [][]string{{"suspend"}, {"resume", "a", "b"}, {"delete"}} {
		if code, _, _ := r.Run(args...); code != 2 {
			t.Errorf("%v: %d", args, code)
		}
	}
}

func TestDeleteAsksFirstAndRefusesToGuess(t *testing.T) {
	r, cp, _ := lifeShop(t)
	var calls []string
	cp.Mux.HandleFunc("DELETE /api/v1/orgs/acme/service-envs/"+apiProd, func(w http.ResponseWriter, req *http.Request) {
		calls = append(calls, req.Method)
		_ = json.NewEncoder(w).Encode(seBody(apiProd, "api", "production", false, true))
	})
	_, _, _ = r.Run("link")

	// Not a terminal and no --yes: nothing is sent.
	if code, _, e := r.Run("delete", "api"); code != 1 || !strings.Contains(e, "add --yes to confirm") || len(calls) != 0 {
		t.Fatalf("%d %s %v", code, e, calls)
	}
	// A terminal that says no.
	r.Env.IsTerminal = func() bool { return true }
	r.Stdin("n\n")
	if code, _, e := r.Run("delete", "api"); code != 1 || !strings.Contains(e, "Delete api (production)?") || !strings.Contains(e, "not confirmed") || len(calls) != 0 {
		t.Fatalf("%d %s %v", code, e, calls)
	}
	// A terminal that says yes.
	r.Stdin("yes\n")
	code, out, e := r.Run("delete", "api")
	if code != 0 || len(calls) != 1 || !strings.Contains(out, "Deleted api (production)") || !strings.Contains(out, "transform restore api --env production") {
		t.Fatalf("%d %s %s %v", code, out, e, calls)
	}
	// --yes needs no terminal at all.
	r.Env.IsTerminal = nil
	if code, _, e := r.Run("delete", "api", "--yes"); code != 0 || len(calls) != 2 {
		t.Fatalf("%d %s %v", code, e, calls)
	}
}

func TestRestoreFindsTheDeletedOnesAndSaysWhenThereAreNone(t *testing.T) {
	r, cp, asked := lifeShop(t)
	cp.JSON("POST /api/v1/orgs/acme/service-envs/cccc/restore", 200, seBody("cccc", "billing", "production", false, false))
	_, _, _ = r.Run("link")

	code, out, e := r.Run("restore", "billing")
	if code != 0 || !strings.Contains(out, "Restoring billing (production)") || *asked != "include_deleted=true" {
		t.Fatalf("%d %s %s %q", code, out, e, *asked)
	}
	// A service that is not deleted is not a restore target, even though it exists.
	if code, _, e := r.Run("restore", "api"); code != 1 || !strings.Contains(e, "api") {
		t.Fatalf("%d %s", code, e)
	}
}

func TestEnvironmentsAreListedAddedChangedAndRemoved(t *testing.T) {
	r, cp, _ := lifeShop(t)
	cp.JSON("GET /api/v1/orgs/acme/projects/"+projID, 200, map[string]any{"project": map[string]any{"id": projID}, "services": []any{},
		"environments": []any{
			map[string]any{"id": "e1", "name": "production", "branch": "main", "auto_deploy": true},
			map[string]any{"id": "e2", "name": "staging", "branch": "develop", "auto_deploy": false}}})
	var bodies []string
	record := func(w http.ResponseWriter, req *http.Request) {
		b, _ := io.ReadAll(req.Body)
		bodies = append(bodies, req.Method+" "+req.URL.Path+" "+string(b))
		if req.Method == "DELETE" {
			w.WriteHeader(204)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"id": "e2", "name": "stage", "branch": "release", "auto_deploy": true})
	}
	cp.Mux.HandleFunc("POST /api/v1/orgs/acme/projects/"+projID+"/environments", record)
	cp.Mux.HandleFunc("PATCH /api/v1/orgs/acme/projects/"+projID+"/environments/e2", record)
	cp.Mux.HandleFunc("DELETE /api/v1/orgs/acme/projects/"+projID+"/environments/e2", record)
	_, _, _ = r.Run("link")

	code, out, e := r.Run("environments")
	if code != 0 {
		t.Fatalf("%d %s %s", code, out, e)
	}
	mustContain(t, "environments", out, "ENVIRONMENT", "production", "main", "on", "staging", "develop", "off (deploy by hand)")

	if code, out, _ := r.Run("environments", "add", "preview", "--branch", "preview"); code != 0 || !strings.Contains(out, "Added environment") {
		t.Fatalf("%d %s", code, out)
	}
	code, out, e = r.Run("environments", "set", "staging", "--rename", "stage", "--branch", "release", "--auto-deploy", "on")
	if code != 0 || !strings.Contains(out, "Environment stage deploys branch release; auto-deploy is on.") {
		t.Fatalf("%d %s %s", code, out, e)
	}
	if !strings.HasSuffix(bodies[0], `/environments {"branch":"preview","name":"preview"}`) || !strings.Contains(bodies[1], `{"auto_deploy":true,"branch":"release","name":"stage"}`) {
		t.Fatalf("%q", bodies)
	}
	if code, _, e := r.Run("environments", "remove", "staging"); code != 1 || !strings.Contains(e, "add --yes to confirm") || len(bodies) != 2 {
		t.Fatalf("%d %s %v", code, e, bodies)
	}
	if code, out, _ := r.Run("environments", "remove", "staging", "--yes"); code != 0 || !strings.Contains(out, "Removed environment staging") || !strings.HasPrefix(bodies[2], "DELETE") {
		t.Fatalf("%d %s %q", code, out, bodies)
	}
	if code, _, e := r.Run("environments", "set", "nope", "--branch", "x"); code != 1 || !strings.Contains(e, `no environment "nope"`) {
		t.Fatalf("%d %s", code, e)
	}
	for _, args := range [][]string{{"environments", "add", "x"}, {"environments", "set", "staging"}, {"environments", "set", "staging", "--auto-deploy", "maybe"}, {"environments", "frob", "x"}, {"environments", "remove"}} {
		if code, _, _ := r.Run(args...); code != 2 {
			t.Errorf("%v: %d", args, code)
		}
	}
}

// deployShop is lifeShop with a deploy endpoint that answers an ignored push, so the command ends at once.
func deployShop(t *testing.T) (*support.Rig, *support.ControlPlane) {
	t.Helper()
	r, cp, _ := lifeShop(t)
	cp.JSON("POST /api/v1/orgs/acme/projects/"+projID+"/deploy", 202, map[string]any{"push_id": "push-1", "sha": "abcdef0123456789abcdef0123456789abcdef01"})
	cp.JSON("GET /api/v1/orgs/acme/projects/"+projID+"/pushes", 200, map[string]any{"items": []any{
		map[string]any{"id": "push-1", "status": "ignored", "ref": "refs/heads/main", "after_sha": "abcdef0123456789abcdef0123456789abcdef01",
			"pusher": "manual", "message": "x", "source": "manual", "created_at": time.Now().UTC().Format(time.RFC3339), "note": "nothing to do", "decisions": []any{}}}})
	return r, cp
}

func TestDeployCanNameACommitAndServices(t *testing.T) {
	r, cp := deployShop(t)
	_, _, _ = r.Run("link")
	path := "/api/v1/orgs/acme/projects/" + projID + "/deploy"

	if code, out, e := r.Run("deploy", "api", "web", "--sha", "ABCDEF0", "--wait=false"); code != 0 {
		t.Fatalf("%d %s %s", code, out, e)
	}
	body := cp.Requests("POST", path)[0].Body
	for _, want := range []string{`"sha":"abcdef0"`, `"services":["api","web"]`, `"environment":"production"`} {
		if !strings.Contains(body, want) {
			t.Errorf("the request %s lacks %s", body, want)
		}
	}
	// Without them the request names neither, so the server deploys everything at the head.
	_, _, _ = r.Run("deploy", "--wait=false")
	body = cp.Requests("POST", path)[1].Body
	if strings.Contains(body, "sha") || strings.Contains(body, "services") {
		t.Fatalf("%s", body)
	}
	// A value that is not a commit id is refused before anything is sent.
	for _, sha := range []string{"main", "abc", "../x", "xyz1234", strings.Repeat("a", 65)} {
		if code, _, e := r.Run("deploy", "--sha", sha); code != 2 || !strings.Contains(e, "hexadecimal") {
			t.Errorf("%q: %d %s", sha, code, e)
		}
	}
	if n := len(cp.Requests("POST", path)); n != 2 {
		t.Fatalf("%d deploy requests", n)
	}
}

func TestDeployHooksAreListedMadeOnceAndRevoked(t *testing.T) {
	r, cp, _ := lifeShop(t)
	base := "/api/v1/orgs/acme/projects/" + projID + "/deploy-hooks"
	created := time.Now().Add(-2 * time.Hour).UTC().Format(time.RFC3339)
	cp.JSON("GET "+base, 200, map[string]any{"items": []any{
		map[string]any{"id": "11112222-aaaa", "name": "ci", "environment": "production", "hint": "Zq3x", "created_at": created, "last_used_at": nil},
		map[string]any{"id": "33334444-bbbb", "name": "nightly", "environment": "staging", "hint": "k9Pw", "created_at": created, "last_used_at": created}}})
	url := "https://deploy.example.com/hooks/deploy/dh_" + strings.Repeat("S", 43)
	cp.JSON("POST "+base, 201, map[string]any{"hook": map[string]any{"id": "5555", "name": "ci2", "environment": "staging", "hint": "SSSS", "created_at": created}, "url": url})
	var revoked []string
	cp.Mux.HandleFunc("DELETE "+base+"/{id}", func(w http.ResponseWriter, req *http.Request) {
		revoked = append(revoked, req.PathValue("id"))
		w.WriteHeader(204)
	})
	_, _, _ = r.Run("link")

	code, out, e := r.Run("deploy-hooks")
	if code != 0 {
		t.Fatalf("%d %s %s", code, out, e)
	}
	mustContain(t, "list", out, "NAME", "ci", "production", "…Zq3x", "never", "nightly", "staging", "…k9Pw", "2h ago")

	// The address is printed when it is made, with a way to use it, and is in the JSON too.
	code, out, e = r.Run("deploy-hooks", "create", "ci2", "--env", "staging")
	if code != 0 {
		t.Fatalf("%d %s %s", code, out, e)
	}
	mustContain(t, "create", out, "Made deploy hook ci2 for staging", url, "shown only now", "curl -X POST '"+url+"'", "?sha=COMMIT")
	if body := cp.Requests("POST", base)[0].Body; !strings.Contains(body, `"environment":"staging"`) || !strings.Contains(body, `"name":"ci2"`) {
		t.Fatalf("%s", body)
	}
	if _, out, _ = r.Run("deploy-hooks", "create", "ci2", "--json"); !strings.Contains(out, url) {
		t.Fatalf("%s", out)
	}
	// Listing never has an address in it.
	if _, out, _ = r.Run("deploy-hooks", "list", "--json"); strings.Contains(out, "/hooks/deploy/") {
		t.Fatalf("%s", out)
	}

	// Revoking asks first; a name or the start of an id finds the hook.
	if code, _, e := r.Run("deploy-hooks", "revoke", "ci"); code != 1 || !strings.Contains(e, "add --yes to confirm") || len(revoked) != 0 {
		t.Fatalf("%d %s %v", code, e, revoked)
	}
	if code, out, _ := r.Run("deploy-hooks", "revoke", "ci", "--yes"); code != 0 || !strings.Contains(out, "Revoked deploy hook ci.") || revoked[0] != "11112222-aaaa" {
		t.Fatalf("%d %s %v", code, out, revoked)
	}
	if code, _, _ := r.Run("deploy-hooks", "revoke", "3333", "--yes"); code != 0 || revoked[1] != "33334444-bbbb" {
		t.Fatalf("%d %v", code, revoked)
	}
	if code, _, e := r.Run("deploy-hooks", "revoke", "nope", "--yes"); code != 1 || !strings.Contains(e, `no deploy hook "nope"`) {
		t.Fatalf("%d %s", code, e)
	}
	for _, args := range [][]string{{"deploy-hooks", "create"}, {"deploy-hooks", "frob"}, {"deploy-hooks", "revoke"}, {"deploy-hooks", "list", "x"}} {
		if code, _, _ := r.Run(args...); code != 2 {
			t.Errorf("%v: %d", args, code)
		}
	}
}
