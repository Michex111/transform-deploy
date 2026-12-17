package cli_test

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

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
