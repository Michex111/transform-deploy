package cli_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"transform-deploy/cli/tests/support"
)

const (
	depA = "abcd1111-0000-0000-0000-00000000000a"
	depB = "abcd2222-0000-0000-0000-00000000000b"
	depC = "ef012222-0000-0000-0000-00000000000c"
)

func planBody(id, name string, rank, services, instances int, sizes []string, shell bool, disk int) map[string]any {
	return map[string]any{"id": id, "name": name, "rank": rank, "limits": map[string]any{
		"max_services": services, "max_instances": instances, "instance_types": sizes, "shell": shell, "disk_max_gb": disk,
		"log_retention_days": 1, "metrics_retention_days": 7, "concurrent_builds": 2, "builds_per_day": 300, "max_domains": 50, "edge_requests_per_sec": 500, "event_retention_days": 90}}
}

func planState(id, name string, rank, services int, shell bool) map[string]any {
	return map[string]any{
		"plan":     planBody(id, name, rank, services, 1, []string{"free"}, shell, 0),
		"features": map[string]any{"shell": shell, "disk": false},
		"instance_types": []any{
			map[string]any{"id": "free", "name": "Free", "cpu": 0.1, "memory_bytes": 256 << 20},
			map[string]any{"id": "standard", "name": "Standard", "cpu": 1, "memory_bytes": 2 << 30},
		},
	}
}

func TestPlanShowsLimitsFeaturesAndSizes(t *testing.T) {
	r, cp := shop(t)
	cp.JSON("GET /api/v1/orgs/acme/plan", 200, planState("pro", "Pro", 30, -1, true))
	code, out, e := r.Run("plan")
	if code != 0 {
		t.Fatalf("%d %s", code, e)
	}
	mustContain(t, "plan", out, "Organization acme is on the Pro plan", "services", "unlimited", "instances per service", "builds per day", "300", "custom domains", "50", "requests per second", "500", "event and deploy history", "90 days", "7 days", "1 day",
		"shell", "yes", "disk", "none", "free", "0.1 CPU", "256 MiB", "standard", "1 CPU", "2 GiB")

	code, out, _ = r.Run("plan", "--json")
	var st struct {
		Plan struct{ ID string } `json:"plan"`
	}
	if code != 0 || json.Unmarshal([]byte(out), &st) != nil || st.Plan.ID != "pro" {
		t.Fatalf("%d %s", code, out)
	}
	if code, _, _ := r.Run("plan", "extra"); code != 2 {
		t.Fatalf("usage: %d", code)
	}
}

func TestPlanAllComparesThePlansAndMarksTheCurrentOne(t *testing.T) {
	r, cp := shop(t)
	cp.JSON("GET /api/v1/orgs/acme/plan", 200, planState("starter", "Starter", 20, 10, true))
	cp.JSON("GET /api/v1/plans", 200, map[string]any{"items": []any{ // out of order on purpose
		planBody("pro", "Pro", 30, -1, 10, []string{"free", "starter", "standard", "pro"}, true, 100),
		planBody("free", "Free", 10, 3, 1, []string{"free"}, false, 0),
		planBody("starter", "Starter", 20, 10, 2, []string{"free", "starter"}, true, 10),
	}})
	code, out, e := r.Run("plan", "--all")
	if code != 0 {
		t.Fatalf("%d %s", code, e)
	}
	free, starter, pro := strings.Index(out, "free"), strings.Index(out, "starter"), strings.Index(out, "pro")
	if free < 0 || free >= starter || starter >= pro {
		t.Fatalf("plans are not shown smallest first:\n%s", out)
	}
	mustContain(t, "plan --all", out, "starter*", "up to 100 GB", "unlimited", "* the plan of organization acme")
	mustNotContain(t, "plan --all", out, "free*", "pro*")
}

func TestPlanSetChangesThePlanAndExplainsARefusal(t *testing.T) {
	r, cp := shop(t)
	var body atomic.Value
	cp.Mux.HandleFunc("PUT /api/v1/orgs/acme/plan", func(w http.ResponseWriter, req *http.Request) {
		var in struct{ Plan string }
		_ = json.NewDecoder(req.Body).Decode(&in)
		body.Store(in.Plan)
		switch in.Plan {
		case "nope":
			w.Header().Set("Content-Type", "application/problem+json")
			w.WriteHeader(400)
			_, _ = fmt.Fprint(w, `{"title":"Bad Request","detail":"there is no plan with that id","code":"unknown_plan"}`)
		default:
			_ = json.NewEncoder(w).Encode(planState("starter", "Starter", 20, 10, true))
		}
	})
	code, out, e := r.Run("plan", "set", "starter")
	if code != 0 || !strings.Contains(out, "Organization acme is now on the Starter plan.") || body.Load() != "starter" {
		t.Fatalf("%d %s %s %v", code, out, e, body.Load())
	}
	if code, _, e := r.Run("plan", "set", "nope"); code != 1 || !strings.Contains(e, "there is no plan with that id") {
		t.Fatalf("%d %s", code, e)
	}
	if code, _, _ := r.Run("plan", "set"); code != 2 {
		t.Fatalf("usage: %d", code)
	}
	if code, _, _ := r.Run("plan", "set", "a", "b"); code != 2 {
		t.Fatalf("usage: %d", code)
	}

	// Only a platform administrator may; the server's 403 is put in words.
	cp2 := support.NewControlPlane(t, nil)
	r2 := support.NewRig(t)
	r2.Vars["TRANSFORM_TOKEN"], r2.Vars["TRANSFORM_SERVER"] = "tr_key", cp2.URL
	cp2.Problem("PUT /api/v1/orgs/acme/plan", 403, "forbidden", "platform administrators only")
	if code, _, e := r2.Run("plan", "set", "pro", "--org", "acme"); code != 1 || !strings.Contains(e, "only platform administrators can change a plan") {
		t.Fatalf("%d %s", code, e)
	}
}

func TestAPlanRefusalPointsToTheComparison(t *testing.T) {
	r, cp := shop(t)
	cp.Mux.HandleFunc("GET /api/v1/orgs/acme/plan", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/problem+json")
		w.WriteHeader(402)
		_, _ = fmt.Fprint(w, `{"title":"Plan upgrade required","detail":"shell is not on the free plan; the starter plan includes it","code":"plan_required","feature":"shell","required_plan":"starter"}`)
	})
	code, _, e := r.Run("plan")
	if code != 1 || !strings.Contains(e, "the starter plan includes it") || !strings.Contains(e, "transform plan --all") {
		t.Fatalf("%d %s", code, e)
	}
}

func ev(id int64, kind string, env string, age time.Duration, payload map[string]any) map[string]any {
	m := map[string]any{"id": id, "kind": kind, "actor_kind": "system", "payload": payload,
		"created_at": time.Now().Add(-age).UTC().Format(time.RFC3339)}
	if env != "" {
		m["service_env_id"] = env
		m["project_id"] = projID
	}
	return m
}

func TestEventsListsOldestFirstWithServiceNamesAndMessages(t *testing.T) {
	r, cp := shop(t)
	cp.JSON("GET /api/v1/orgs/acme/events", 200, map[string]any{"items": []any{ // the server answers newest first
		ev(9, "deploy.failed", apiProd, time.Minute, map[string]any{"deployment_id": depA, "message": "health check failed\x1b[31m!"}),
		ev(8, "deploy.succeeded", webProd, time.Hour, map[string]any{"deployment_id": depB, "message": "ok"}),
		ev(7, "org.plan_changed", "", 2*time.Hour, map[string]any{"from": "free", "to": "starter"}),
	}})
	_, _, _ = r.Run("link")
	code, out, e := r.Run("events")
	if code != 0 {
		t.Fatalf("%d %s", code, e)
	}
	plan, web, api := strings.Index(out, "free -> starter"), strings.Index(out, "web/production"), strings.Index(out, "api/production")
	if plan < 0 || plan >= web || web >= api {
		t.Fatalf("not oldest first:\n%s", out)
	}
	mustContain(t, "events", out, "(organization)", "org.plan_changed", "deploy.succeeded", "deployment abcd2222: ok", "deploy.failed", "deployment abcd1111: health check failed!")
	mustNotContain(t, "events", out, "\x1b")

	// It asked for this project's events, nothing more.
	q := cp.Requests("GET", "/api/v1/orgs/acme/events")[0].Query
	mustContain(t, "query", q, "project="+projID, "limit=30")
	mustNotContain(t, "query", q, "service_env", "after")
}

func TestEventsOfOneServiceAndKindsAreFilteredByTheServer(t *testing.T) {
	r, cp := shop(t)
	cp.JSON("GET /api/v1/orgs/acme/events", 200, map[string]any{"items": []any{}})
	_, _, _ = r.Run("link")
	code, out, e := r.Run("events", "api", "--env", "staging", "--kind", "deploy.failed", "--kind", "deploy.canceled", "--limit", "5")
	if code != 0 || !strings.Contains(out, "No events.") {
		t.Fatalf("%d %s %s", code, out, e)
	}
	q := cp.Requests("GET", "/api/v1/orgs/acme/events")[0].Query
	mustContain(t, "query", q, "service_env="+apiStg, "kind=deploy.failed", "kind=deploy.canceled", "limit=5")
	mustNotContain(t, "query", q, "project=")

	for _, bad := range [][]string{{"events", "a", "b"}, {"events", "--env", "staging"}, {"events", "--limit", "5000"}, {"events", "api", "--all-projects"}} {
		if code, _, _ := r.Run(bad...); code != 2 {
			t.Errorf("%v: %d", bad, code)
		}
	}
	if code, _, e := r.Run("events", "--since", "yesterday-ish"); code != 1 || !strings.Contains(e, "is not a time") {
		t.Fatalf("%d %s", code, e)
	}
}

func TestEventsPagesBackAndStopsAtTheCutoff(t *testing.T) {
	r, cp := shop(t)
	cp.Mux.HandleFunc("GET /api/v1/orgs/acme/events", func(w http.ResponseWriter, req *http.Request) {
		switch req.URL.Query().Get("cursor") {
		case "":
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []any{
				ev(30, "deploy.succeeded", apiProd, 10*time.Minute, map[string]any{"message": "new"}),
				ev(29, "deploy.succeeded", apiProd, 30*time.Minute, map[string]any{"message": "middle"}),
			}, "next_cursor": "c2"})
		case "c2":
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []any{
				ev(28, "deploy.failed", apiProd, 90*time.Minute, map[string]any{"message": "inside"}),
				ev(27, "deploy.failed", apiProd, 5*time.Hour, map[string]any{"message": "too old"}),
				ev(26, "deploy.failed", apiProd, 6*time.Hour, map[string]any{"message": "older still"}),
			}, "next_cursor": "c3"})
		default:
			t.Error("kept paging past the cutoff")
		}
	})
	_, _, _ = r.Run("link")
	code, out, e := r.Run("events", "--since", "2h")
	if code != 0 {
		t.Fatalf("%d %s", code, e)
	}
	mustContain(t, "events", out, "new", "middle", "inside")
	mustNotContain(t, "events", out, "too old", "older still")
	// The cutoff raised the default count, so the server was asked for a whole page.
	if q := cp.Requests("GET", "/api/v1/orgs/acme/events")[0].Query; !strings.Contains(q, "limit=100") {
		t.Fatalf("%s", q)
	}
}

func TestEventsOfTheWholeOrganizationNameTheProject(t *testing.T) {
	r, cp := shop(t)
	cp.JSON("GET /api/v1/orgs/acme/events", 200, map[string]any{"items": []any{
		ev(2, "deploy.succeeded", webProd, time.Minute, map[string]any{"message": "ok"}),
	}})
	code, out, e := r.Run("events", "--all-projects") // no link needed
	if code != 0 || !strings.Contains(out, "acme/shop web/production") {
		t.Fatalf("%d %s %s", code, out, e)
	}
	mustNotContain(t, "query", cp.Requests("GET", "/api/v1/orgs/acme/events")[0].Query, "project=")
}

func TestEventsJSONIsOneEventPerLine(t *testing.T) {
	r, cp := shop(t)
	cp.JSON("GET /api/v1/orgs/acme/events", 200, map[string]any{"items": []any{
		ev(2, "deploy.failed", apiProd, time.Minute, map[string]any{"message": "b"}),
		ev(1, "deploy.succeeded", apiProd, time.Hour, map[string]any{"message": "a"}),
	}})
	_, _, _ = r.Run("link")
	code, out, _ := r.Run("events", "--json")
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if code != 0 || len(lines) != 2 {
		t.Fatalf("%d %q", code, out)
	}
	var first, second struct{ ID int64 }
	if json.Unmarshal([]byte(lines[0]), &first) != nil || json.Unmarshal([]byte(lines[1]), &second) != nil || first.ID != 1 || second.ID != 2 {
		t.Fatalf("%q", out)
	}
}

// followRig serves the first page as JSON and the stream as server-sent events.
func TestEventsFollowContinuesAfterTheLastShownEventAndSurvivesADrop(t *testing.T) {
	r, cp := shop(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r.Env.Context = ctx
	var conns atomic.Int32
	var lastIDs, afters []string
	cp.Mux.HandleFunc("GET /api/v1/orgs/acme/events", func(w http.ResponseWriter, req *http.Request) {
		if !strings.Contains(req.Header.Get("Accept"), "text/event-stream") {
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []any{
				ev(5, "deploy.succeeded", apiProd, time.Minute, map[string]any{"message": "shown first"}),
			}})
			return
		}
		lastIDs = append(lastIDs, req.Header.Get("Last-Event-ID"))
		afters = append(afters, req.URL.Query().Get("after"))
		w.Header().Set("Content-Type", "text/event-stream")
		send := func(id int64, kind, msg string) {
			b, _ := json.Marshal(ev(id, kind, apiProd, 0, map[string]any{"message": msg}))
			_, _ = fmt.Fprintf(w, "id: %d\nevent: event\ndata: %s\n\n", id, b)
		}
		switch conns.Add(1) {
		case 1:
			_, _ = fmt.Fprint(w, ": open after 5\n\n")
			send(5, "deploy.succeeded", "repeat of the last shown, must not print again")
			send(6, "deploy.started", "live one")
			// the connection drops here
		default:
			send(7, "deploy.failed", "after the reconnect")
			w.(http.Flusher).Flush()
			time.Sleep(100 * time.Millisecond)
			cancel() // the user's Ctrl-C
		}
	})
	_, _, _ = r.Run("link")
	code, out, e := r.Run("events", "api", "-f")
	if code != 0 {
		t.Fatalf("%d %s %s", code, out, e)
	}
	mustContain(t, "events -f", out, "shown first", "live one", "after the reconnect")
	mustNotContain(t, "events -f", out, "must not print again")
	if strings.Count(out, "shown first") != 1 {
		t.Fatalf("%s", out)
	}
	if strings.Join(afters, ",") != "5,5" || strings.Join(lastIDs, ",") != ",6" {
		t.Fatalf("after=%v Last-Event-ID=%v", afters, lastIDs)
	}
	if e != "" { // a stream that ends cleanly is resumed without a word
		t.Fatalf("stderr: %q", e)
	}
}

func TestEventsFollowWithNothingYetStartsFromTheBeginning(t *testing.T) {
	r, cp := shop(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r.Env.Context = ctx
	cp.Mux.HandleFunc("GET /api/v1/orgs/acme/events", func(w http.ResponseWriter, req *http.Request) {
		if !strings.Contains(req.Header.Get("Accept"), "text/event-stream") {
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []any{}})
			return
		}
		if req.URL.Query().Get("after") != "0" {
			t.Errorf("after=%q", req.URL.Query().Get("after"))
		}
		w.Header().Set("Content-Type", "text/event-stream")
		b, _ := json.Marshal(ev(1, "deploy.started", apiProd, 0, map[string]any{"message": "first ever"}))
		_, _ = fmt.Fprintf(w, "id: 1\nevent: event\ndata: %s\n\n", b)
		w.(http.Flusher).Flush()
		time.Sleep(100 * time.Millisecond)
		cancel()
	})
	_, _, _ = r.Run("link")
	code, out, e := r.Run("events", "-f")
	if code != 0 || !strings.Contains(out, "first ever") || strings.Contains(out, "No events.") {
		t.Fatalf("%d %s %s", code, out, e)
	}
}

func detail(id, status string) map[string]any {
	return map[string]any{
		"deployment": map[string]any{"id": id, "service_env_id": apiProd, "build_id": "b2222222-0000-0000-0000-000000000000", "trigger": "push", "status": status,
			"sha": "abcdef1234567890abcdef", "force": false, "cancel_requested": false, "error": "health check failed",
			"created_at": time.Now().Add(-5 * time.Minute).UTC().Format(time.RFC3339),
			"started_at": time.Now().Add(-4 * time.Minute).UTC().Format(time.RFC3339), "finished_at": time.Now().Add(-3 * time.Minute).UTC().Format(time.RFC3339)},
		"targets": []any{map[string]any{"host_id": "h1", "host_name": "host-a", "status": "failed", "port": 20001, "error_code": "unhealthy",
			"detail": "no answer on /healthz", "log_tail": "starting\nlistening on :3000\n\x1b[2Jerror: cannot connect to db\n"}},
		"events": []any{
			map[string]any{"id": 1, "kind": "placed", "message": "placed on host-a", "created_at": time.Now().Add(-4 * time.Minute).UTC().Format(time.RFC3339)},
			map[string]any{"id": 2, "kind": "failed", "message": "health check failed", "created_at": time.Now().Add(-3 * time.Minute).UTC().Format(time.RFC3339)},
		},
	}
}

func TestDeploymentShowsWhereItRanAndWhatHappened(t *testing.T) {
	r, cp := shop(t)
	cp.JSON("GET /api/v1/orgs/acme/service-envs/"+apiProd+"/deployments", 200, map[string]any{"items": []any{
		deployment(depA, "b-3", "failed", "3333333333", "push", time.Minute, "x"),
		deployment(depB, "b-2", "succeeded", "2222222222", "push", time.Hour, ""),
		deployment(depC, "b-1", "succeeded", "1111111111", "push", 2*time.Hour, ""),
	}})
	cp.JSON("GET /api/v1/orgs/acme/service-envs/"+apiStg+"/deployments", 200, map[string]any{"items": []any{}})
	cp.JSON("GET /api/v1/orgs/acme/service-envs/"+webProd+"/deployments", 200, map[string]any{"items": []any{}})
	cp.JSON("GET /api/v1/orgs/acme/deployments/"+depA, 200, detail(depA, "failed"))
	_, _, _ = r.Run("link")

	// By the short id that "deploys" prints.
	code, out, e := r.Run("deployment", "abcd1")
	if code != 0 {
		t.Fatalf("%d %s %s", code, out, e)
	}
	mustContain(t, "deployment", out, "Deployment "+depA, "api (production)", "failed", "push", "abcdef123456", "took", "1m0s", "health check failed",
		"host-a", "20001", "unhealthy", "no answer on /healthz",
		"Last output of the container on host-a:", "  | listening on :3000", "  | error: cannot connect to db",
		"Events:", "placed", "placed on host-a")
	mustNotContain(t, "deployment", out, "\x1b")

	// --raw keeps what the container wrote, for a terminal the user trusts.
	_, out, _ = r.Run("deployment", "abcd1", "--raw")
	mustContain(t, "raw", out, "\x1b[2J")

	// An ambiguous or unknown prefix is said so, never guessed.
	if code, _, e := r.Run("deployment", "abcd"); code != 1 || !strings.Contains(e, "matches several deployments") {
		t.Fatalf("%d %s", code, e)
	}
	if code, _, e := r.Run("deployment", "0123abcd"); code != 1 || !strings.Contains(e, "no deployment") {
		t.Fatalf("%d %s", code, e)
	}
	if code, _, e := r.Run("deployment", "x!"); code != 1 || !strings.Contains(e, "is not a deployment id") {
		t.Fatalf("%d %s", code, e)
	}
	if code, _, _ := r.Run("deployment"); code != 2 {
		t.Fatalf("usage: %d", code)
	}

	// A whole id needs no link and no listing.
	cp2 := support.NewControlPlane(t, nil)
	r2 := support.NewRig(t)
	r2.Vars["TRANSFORM_TOKEN"], r2.Vars["TRANSFORM_SERVER"] = "tr_key", cp2.URL
	meHandler(cp2)
	cp2.JSON("GET /api/v1/orgs/acme/deployments/"+depA, 200, detail(depA, "failed"))
	code, out, e = r2.Run("deployment", depA)
	if code != 0 || !strings.Contains(out, "Deployment "+depA) || !strings.Contains(out, "host-a") {
		t.Fatalf("%d %s %s", code, out, e)
	}
	code, out, _ = r2.Run("deployment", depA, "--json")
	var d struct{ Deployment struct{ ID string } }
	if code != 0 || json.Unmarshal([]byte(out), &d) != nil || d.Deployment.ID != depA {
		t.Fatalf("%d %s", code, out)
	}
}

func TestCancelStopsAnUnfinishedDeploymentAndSaysWhenItCannot(t *testing.T) {
	r, cp := shop(t)
	cp.JSON("GET /api/v1/orgs/acme/service-envs/"+apiProd+"/deployments", 200, map[string]any{"items": []any{
		deployment(depA, "b-3", "in_progress", "3333333333", "push", time.Minute, ""),
		deployment(depC, "b-1", "succeeded", "1111111111", "push", 2*time.Hour, ""),
	}})
	cp.JSON("GET /api/v1/orgs/acme/service-envs/"+apiStg+"/deployments", 200, map[string]any{"items": []any{}})
	cp.JSON("GET /api/v1/orgs/acme/service-envs/"+webProd+"/deployments", 200, map[string]any{"items": []any{}})
	cp.JSON("POST /api/v1/orgs/acme/deployments/"+depA+"/cancel", 200, deployment(depA, "b-3", "in_progress", "3333333333", "push", time.Minute, ""))
	cp.Problem("POST /api/v1/orgs/acme/deployments/"+depC+"/cancel", 409, "deployment_finished", "the deployment has already finished")
	_, _, _ = r.Run("link")

	code, out, e := r.Run("cancel", "abcd1")
	if code != 0 || !strings.Contains(out, "Cancel requested for deployment abcd1111") {
		t.Fatalf("%d %s %s", code, out, e)
	}
	code, _, e = r.Run("cancel", "ef01")
	if code != 1 || !strings.Contains(e, "already finished") || !strings.Contains(e, "cannot be canceled") {
		t.Fatalf("%d %s", code, e)
	}
	if code, _, _ := r.Run("cancel"); code != 2 {
		t.Fatalf("usage: %d", code)
	}
}

func TestPushesShowWhatWasDecidedForEveryService(t *testing.T) {
	r, cp := shop(t)
	cp.JSON("GET /api/v1/orgs/acme/projects/"+projID+"/pushes", 200, map[string]any{"items": []any{
		map[string]any{"id": "aaaa1111-0000-0000-0000-000000000000", "seq": 3, "ref": "refs/heads/main", "before_sha": "1111111111", "after_sha": "2222222222",
			"pusher": "alice", "message": "fix the api\n\nlong body", "status": "resolved", "source": "webhook",
			"received_at": time.Now().Add(-2 * time.Minute).UTC().Format(time.RFC3339),
			"decisions": []any{
				map[string]any{"service": "api", "environment": "production", "outcome": "build", "reason": "files it watches changed: src/api/main.go"},
				map[string]any{"service": "web", "environment": "production", "outcome": "skip", "reason": "nothing it watches changed"},
			}},
		map[string]any{"id": "bbbb2222-0000-0000-0000-000000000000", "seq": 2, "ref": "refs/heads/feature", "before_sha": "0", "after_sha": "3333333333",
			"pusher": "bob", "message": "wip", "status": "ignored", "source": "webhook", "note": "no environment deploys the branch feature",
			"received_at": time.Now().Add(-time.Hour).UTC().Format(time.RFC3339), "decisions": []any{}},
		map[string]any{"id": "cccc3333-0000-0000-0000-000000000000", "seq": 1, "ref": "refs/heads/main", "before_sha": "0", "after_sha": "4444444444",
			"pusher": "alice", "message": "broken yaml", "status": "failed", "source": "webhook", "error": "transform.yaml: line 3: unknown key",
			"received_at": time.Now().Add(-2 * time.Hour).UTC().Format(time.RFC3339), "decisions": []any{}},
	}})
	_, _, _ = r.Run("link")
	code, out, e := r.Run("pushes", "--limit", "3")
	if code != 0 {
		t.Fatalf("%d %s %s", code, out, e)
	}
	mustContain(t, "pushes", out, "aaaa1111  main  1111111..2222222  alice", "resolved", "fix the api",
		"api/production", "build", "files it watches changed: src/api/main.go", "web/production", "skip", "nothing it watches changed",
		"bbbb2222  feature", "ignored: no environment deploys the branch feature", "failed: transform.yaml: line 3: unknown key")
	mustNotContain(t, "pushes", out, "long body")
	if q := cp.Requests("GET", "/api/v1/orgs/acme/projects/"+projID+"/pushes")[0].Query; q != "limit=3" {
		t.Fatalf("%s", q)
	}
	code, out, _ = r.Run("pushes", "--json")
	var ps []struct{ ID string }
	if code != 0 || json.Unmarshal([]byte(out), &ps) != nil || len(ps) != 3 {
		t.Fatalf("%d %s", code, out)
	}
	if code, _, _ := r.Run("pushes", "--limit", "0"); code != 2 {
		t.Fatalf("usage: %d", code)
	}
}

func TestResolveDurationAcceptsSpansTimesAndUnixTimes(t *testing.T) {
	// Exercised through events --since, the command that uses it: a bad value must be refused and a
	// good one must not ask the server for anything older than it.
	for _, ok := range []string{"90s", "30m", "2h", "3d", "1.5d", "2026-12-01T10:00:00Z", "1764583200"} {
		r, cp := shop(t)
		cp.JSON("GET /api/v1/orgs/acme/events", 200, map[string]any{"items": []any{}})
		_, _, _ = r.Run("link")
		if code, _, e := r.Run("events", "--since", ok); code != 0 {
			t.Errorf("--since %s: %d %s", ok, code, e)
		}
	}
	for _, bad := range []string{"soon", "-2h", "2x", "d", "12"} {
		r, _ := shop(t)
		_, _, _ = r.Run("link")
		if code, _, e := r.Run("events", "--since", bad); code != 1 || !strings.Contains(e, "is not a time") {
			t.Errorf("--since %q: %d %s", bad, code, e)
		}
	}
}

func TestEventsFollowNamesAServiceThatAppearsWhileFollowing(t *testing.T) {
	const newEnv = "cccccccc-0000-0000-0000-000000000001"
	cp := support.NewControlPlane(t, nil)
	r := support.NewRig(t)
	r.Vars["TRANSFORM_TOKEN"], r.Vars["TRANSFORM_SERVER"] = "tr_key", cp.URL
	meHandler(cp)
	cp.JSON("GET /api/v1/orgs/acme/projects", 200, map[string]any{"items": []any{
		map[string]any{"id": projID, "full_name": "acme/shop", "default_branch": "main", "config_path": "transform.yaml"}}})
	var created atomic.Bool
	cp.Mux.HandleFunc("GET /api/v1/orgs/acme/projects/"+projID+"/service-envs", func(w http.ResponseWriter, _ *http.Request) {
		items := []any{}
		if created.Load() { // the first push creates the service, after the command started
			items = append(items, map[string]any{"id": newEnv, "service_id": "s-new", "service_name": "billing", "service_type": "container",
				"service_status": "active", "environment_name": "production"})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"items": items})
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r.Env.Context = ctx
	cp.Mux.HandleFunc("GET /api/v1/orgs/acme/events", func(w http.ResponseWriter, req *http.Request) {
		if !strings.Contains(req.Header.Get("Accept"), "text/event-stream") {
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []any{}})
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		created.Store(true)
		b, _ := json.Marshal(ev(1, "deploy.succeeded", newEnv, 0, map[string]any{"message": "ok"}))
		_, _ = fmt.Fprintf(w, "id: 1\nevent: event\ndata: %s\n\n", b)
		w.(http.Flusher).Flush()
		time.Sleep(100 * time.Millisecond)
		cancel()
	})
	_, _, _ = r.Run("link")
	code, out, e := r.Run("events", "-f")
	if code != 0 || !strings.Contains(out, "billing/production") || strings.Contains(out, "cccccccc") {
		t.Fatalf("%d %s %s", code, out, e)
	}
}

func TestEventsDescribeSettingChangesByNameOnly(t *testing.T) {
	r, cp := shop(t)
	cp.JSON("GET /api/v1/orgs/acme/events", 200, map[string]any{"items": []any{
		ev(3, "settings.changed", apiProd, time.Minute, map[string]any{"set": []any{"run.command", "run.port"}, "unset": []any{"run.health.http"}}),
		ev(2, "settings.changed", apiProd, time.Hour, map[string]any{"set": []any{}, "unset": []any{"run.command"}}),
	}})
	_, _, _ = r.Run("link")
	code, out, _ := r.Run("events")
	if code != 0 {
		t.Fatal(out)
	}
	mustContain(t, "events", out, "changed run.command, run.port; restored run.health.http", "restored run.command")
}

func TestEventsDescribeWhatHappenedToTheRunningContainer(t *testing.T) {
	r, cp := shop(t)
	cp.JSON("GET /api/v1/orgs/acme/events", 200, map[string]any{"items": []any{
		ev(4, "instance.unhealthy", apiProd, time.Minute, map[string]any{"message": "the health check is failing", "container_id": "0123456789ab"}),
		ev(3, "instance.restarted", apiProd, 2*time.Minute, map[string]any{"message": "the container was started again"}),
		ev(2, "instance.oom", apiProd, 3*time.Minute, map[string]any{"message": "killed for using more memory than its limit", "suppressed": float64(2)}),
		ev(1, "instance.crashed", apiProd, time.Hour, map[string]any{"message": "the process exited with code 3\x1b[31m", "exit_code": float64(3)}),
	}})
	_, _, _ = r.Run("link")
	code, out, _ := r.Run("events")
	if code != 0 {
		t.Fatal(out)
	}
	mustContain(t, "events", out,
		"instance.crashed", "the process exited with code 3",
		"instance.oom", "killed for using more memory than its limit (and 2 more left out)",
		"instance.restarted", "the container was started again",
		"instance.unhealthy", "the health check is failing")
	if strings.Contains(out, "\x1b") || strings.Contains(out, "container_id") {
		t.Fatalf("raw payload or control sequence leaked: %q", out)
	}
}

func TestAThrottledRequestSaysHowLongToWait(t *testing.T) {
	r, cp := shop(t)
	cp.Mux.HandleFunc("GET /api/v1/orgs/acme/plan", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/problem+json")
		w.Header().Set("Retry-After", "10")
		w.WriteHeader(429)
		_, _ = fmt.Fprint(w, `{"title":"Too many requests","status":429,"detail":"too many requests; try again in 10 seconds","code":"rate_limited"}`)
	})
	code, out, e := r.Run("plan")
	if code != 1 || out != "" || !strings.Contains(e, "try again in 10 seconds") {
		t.Fatalf("%d %q %q", code, out, e)
	}
}
