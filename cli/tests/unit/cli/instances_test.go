package cli_test

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

const instancesPath = "/api/v1/orgs/acme/service-envs/" + apiProd + "/instances"

func inst(n int, host string, state string, mut ...func(map[string]any)) map[string]any {
	m := map[string]any{"instance": n, "app": fmt.Sprintf("s-0123456789ab-%d", n), "host": host, "host_id": "h-" + host, "port": 20000 + n,
		"state": state, "draining": state == "draining", "running_since": time.Now().Add(-5 * time.Hour).UTC().Format(time.RFC3339),
		"restarts": 0, "cpu_pct": 12.34, "memory_bytes": 100 << 20}
	for _, f := range mut {
		f(m)
	}
	return m
}

func TestInstancesShowTheSizeAndEachCopyWhereItRuns(t *testing.T) {
	r, cp := shop(t)
	cp.JSON("GET "+instancesPath, 200, map[string]any{
		"instance_type": "starter", "cpu": 0.5, "memory_bytes": 512 << 20, "deployed": 3, "desired": 4, "deployment_id": "11112222-3333-4444-5555-666677778888",
		"instances": []any{
			inst(0, "host-1", "running"),
			inst(1, "host-2", "draining", func(m map[string]any) { m["restarts"] = 2 }),
			inst(2, "host-3", "host_offline", func(m map[string]any) {
				m["running_since"] = nil
				m["cpu_pct"] = nil
				m["memory_bytes"] = nil
				m["restarts"] = nil
				m["port"] = nil
			}),
		}})
	_, _, _ = r.Run("link")
	code, out, e := r.Run("instances", "api")
	if code != 0 {
		t.Fatalf("%d %s", code, e)
	}
	mustContain(t, "instances", out, "api (production)", "3 instances, the starter size (0.5 CPU, 512 MiB)",
		"Deployment 11112222 is moving this to 4 instances.", "INSTANCE", "HOST", "UPTIME", "RESTARTS",
		"host-1", "20000", "running", "5h", "12.3%", "100.0 MiB", "draining", "host offline")
	row := func(host string) string {
		for _, l := range strings.Split(out, "\n") {
			if strings.Contains(l, host) {
				return l
			}
		}
		t.Fatalf("no row for %s in\n%s", host, out)
		return ""
	}
	if l := row("host-3"); strings.Count(l, " - ") < 1 && !strings.Contains(l, "-") {
		t.Errorf("an unknown reading is a dash: %q", l)
	}
	if l := row("host-2"); !strings.Contains(l, "2") {
		t.Errorf("restarts: %q", l)
	}

	code, out, _ = r.Run("instances", "api", "--json")
	var got struct {
		Deployed  int
		Instances []struct{ Host string }
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil || code != 0 || got.Deployed != 3 || len(got.Instances) != 3 || got.Instances[1].Host != "host-2" {
		t.Fatalf("%v %s", err, out)
	}
}

func TestInstancesSaySoWhenThereIsNothingToShow(t *testing.T) {
	r, cp := shop(t)
	cp.JSON("GET "+instancesPath, 200, map[string]any{"deployed": 1, "desired": 2, "instances": []any{}})
	cp.JSON("GET /api/v1/orgs/acme/service-envs/"+webProd+"/instances", 200, map[string]any{"deployed": 1, "instances": []any{}})
	cp.JSON("GET /api/v1/orgs/acme/service-envs/"+apiStg+"/instances", 200, map[string]any{"deployed": 1, "instances": []any{inst(0, "host-1", "unknown")},
		"cpu": 0.25, "memory_bytes": 256 << 20})
	_, _, _ = r.Run("link")
	if _, out, _ := r.Run("instances", "api"); !strings.Contains(out, "Nothing is deployed yet") || !strings.Contains(out, "first deployment will start 2 instances") {
		t.Fatal(out)
	}
	if _, out, _ := r.Run("instances", "web"); !strings.Contains(out, "static site") || strings.Contains(out, "INSTANCE") {
		t.Fatal(out)
	}
	// Limits without a named size are still said.
	if _, out, _ := r.Run("instances", "api", "--env", "staging"); !strings.Contains(out, "1 instance, limited to 0.25 CPU, 256 MiB") || !strings.Contains(out, "unknown") {
		t.Fatal(out)
	}
	for _, args := range [][]string{{"instances"}, {"instances", "api", "web"}} {
		if code, _, _ := r.Run(args...); code != 2 {
			t.Errorf("%v: %d", args, code)
		}
	}
}

func TestScaleSetsTheNumberOfInstancesAndFollowsTheChange(t *testing.T) {
	r, cp := shop(t)
	var bodies []string
	cp.JSON("GET "+instancesPath, 200, map[string]any{"deployed": 1, "instances": []any{inst(0, "host-1", "running")}})
	cp.Mux.HandleFunc("PATCH "+settingsPath, func(w http.ResponseWriter, req *http.Request) {
		b, _ := io.ReadAll(req.Body)
		bodies = append(bodies, string(b))
		_ = json.NewEncoder(w).Encode(map[string]any{"push_id": "p-1", "settings": settingsBody(1, map[string]string{"run.instances": "3"})})
	})
	cp.JSON("GET /api/v1/orgs/acme/projects/"+projID+"/pushes", 200, map[string]any{"items": []any{
		map[string]any{"id": "p-1", "seq": 1, "ref": "refs/heads/main", "before_sha": "0", "after_sha": "abc", "pusher": "settings", "message": "m",
			"status": "resolved", "source": "manual", "received_at": time.Now().UTC().Format(time.RFC3339),
			"decisions": []any{map[string]any{"service": "api", "environment": "production", "outcome": "skip", "reason": "nothing changed for this service"}}},
	}})
	_, _, _ = r.Run("link")
	code, out, e := r.Run("scale", "api", "3")
	if code != 0 {
		t.Fatalf("%d %s %s", code, out, e)
	}
	mustContain(t, "scale", out, "Scaling api (production) from 1 instance to 3 instances.", "Updated run.instances of api (production).", "Redeploying")
	if len(bodies) != 1 || bodies[0] != `{"set":{"run.instances":"3"}}` {
		t.Fatalf("%q", bodies)
	}
	if code, _, _ := r.Run("scale", "api", "2", "--wait=false"); code != 0 || bodies[1] != `{"set":{"run.instances":"2"}}` {
		t.Fatalf("%d %q", code, bodies)
	}
}

func TestScaleRefusesWhatCannotWorkBeforeAskingTheServer(t *testing.T) {
	r, cp := shop(t)
	_, _, _ = r.Run("link")
	for _, args := range [][]string{
		{"scale"}, {"scale", "api"}, {"scale", "api", "0"}, {"scale", "api", "-1"}, {"scale", "api", "101"}, {"scale", "api", "many"}, {"scale", "api", "2", "3"},
	} {
		if code, _, e := r.Run(args...); code != 2 || e == "" {
			t.Errorf("%v: %d %q", args, code, e)
		}
	}
	if n := len(cp.Requests("PATCH", settingsPath)); n != 0 {
		t.Fatalf("%d requests went out", n)
	}
	// A static site has no instances; the server is not asked.
	if code, _, e := r.Run("scale", "web", "2"); code != 1 || !strings.Contains(e, "static site") {
		t.Fatalf("%d %s", code, e)
	}
}

func TestScaleExplainsAPlanRefusal(t *testing.T) {
	r, cp := shop(t)
	cp.JSON("GET "+instancesPath, 200, map[string]any{"deployed": 1, "instances": []any{}})
	cp.Mux.HandleFunc("PATCH "+settingsPath, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/problem+json")
		w.WriteHeader(402)
		_, _ = fmt.Fprint(w, `{"title":"Plan upgrade required","detail":"the Free plan allows 1 instances, and this needs 3; the starter plan includes it","code":"plan_required","feature":"instances","required_plan":"starter"}`)
	})
	_, _, _ = r.Run("link")
	code, _, e := r.Run("scale", "api", "3")
	if code != 1 || !strings.Contains(e, "starter") || !strings.Contains(e, "allows 1 instances") {
		t.Fatalf("%d %s", code, e)
	}
}

func TestSizeListsWhatThePlanOffersAndSetsIt(t *testing.T) {
	r, cp := shop(t)
	var bodies []string
	cp.JSON("GET "+instancesPath, 200, map[string]any{"instance_type": "starter", "cpu": 0.5, "memory_bytes": 512 << 20, "deployed": 1, "instances": []any{inst(0, "host-1", "running")}})
	cp.JSON("GET /api/v1/orgs/acme/plan", 200, map[string]any{
		"plan": map[string]any{"id": "starter", "name": "Starter", "rank": 20, "limits": map[string]any{}}, "features": map[string]bool{},
		"instance_types": []any{
			map[string]any{"id": "free", "name": "Free", "cpu": 0.1, "memory_bytes": 256 << 20},
			map[string]any{"id": "starter", "name": "Starter", "cpu": 0.5, "memory_bytes": 512 << 20},
		}})
	cp.Mux.HandleFunc("PATCH "+settingsPath, func(w http.ResponseWriter, req *http.Request) {
		b, _ := io.ReadAll(req.Body)
		bodies = append(bodies, string(b))
		_ = json.NewEncoder(w).Encode(map[string]any{"push_id": nil, "settings": settingsBody(1, map[string]string{})})
	})
	_, _, _ = r.Run("link")
	code, out, e := r.Run("size", "api")
	if code != 0 {
		t.Fatalf("%d %s", code, e)
	}
	mustContain(t, "size", out, "api (production) runs at the starter size. The Starter plan offers:", "starter*", "free", "0.1 CPU", "512 MiB", "transform size api TYPE")
	if strings.Contains(out, "free*") {
		t.Fatalf("the wrong size is marked:\n%s", out)
	}
	if code, out, e := r.Run("size", "api", "free"); code != 0 || bodies[0] != `{"set":{"run.instance_type":"free"}}` {
		t.Fatalf("%d %s %s %q", code, out, e, bodies)
	}
	code, out, _ = r.Run("size", "api", "--json")
	var got struct {
		Current   string
		Available []struct{ ID string }
		Plan      string
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil || code != 0 || got.Current != "starter" || len(got.Available) != 2 || got.Plan != "starter" {
		t.Fatalf("%v %s", err, out)
	}
	for _, args := range [][]string{{"size"}, {"size", "api", "free", "extra"}} {
		if code, _, _ := r.Run(args...); code != 2 {
			t.Errorf("%v: %d", args, code)
		}
	}
	if code, _, e := r.Run("size", "web", "starter"); code != 1 || !strings.Contains(e, "static site") {
		t.Fatalf("%d %s", code, e)
	}
}

func TestInstancesPrintOnlyPrintableText(t *testing.T) {
	r, cp := shop(t)
	cp.JSON("GET "+instancesPath, 200, map[string]any{"instance_type": "evil\x1b[31m", "deployed": 1, "instances": []any{inst(0, "host\x1b[2J", "running\x1b]0;x\x07")}})
	_, _, _ = r.Run("link")
	_, out, _ := r.Run("instances", "api")
	mustNotContain(t, "instances", out, "\x1b", "\x07")
}

func TestADeploymentOfSeveralInstancesSaysWhichIsWhich(t *testing.T) {
	r, cp := shop(t)
	const dep = "11111111-2222-3333-4444-555555555555"
	cp.JSON("GET /api/v1/orgs/acme/deployments/"+dep, 200, map[string]any{
		"deployment": deployment(dep, "b-2", "failed", "abcdef1234567890", "scale", 5*time.Minute, "instance 1 failed (no answer)"),
		"targets": []any{
			map[string]any{"instance": 0, "kept": true, "host_id": "h1", "host_name": "host-1", "status": "succeeded", "port": 20000},
			map[string]any{"instance": 1, "kept": false, "host_id": "h2", "host_name": "host-2", "status": "failed", "port": 20001, "error_code": "HEALTH_CHECK_FAILED",
				"detail": "no answer", "log_tail": "listening on :3000\nerror: cannot connect to db"},
		},
		"events": []any{},
	})
	_, _, _ = r.Run("link")
	code, out, e := r.Run("deployment", dep)
	if code != 0 {
		t.Fatalf("%d %s", code, e)
	}
	mustContain(t, "deployment", out, "INSTANCE", "kept", "already running this release; left as it was", "HEALTH_CHECK_FAILED",
		"Last output of the container of instance 1 on host-2:", "  | error: cannot connect to db")
}
