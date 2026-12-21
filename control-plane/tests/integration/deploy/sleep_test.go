package deploy_test

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	pb "transform-deploy/control-plane/gen/deployer/v1"
	"transform-deploy/control-plane/internal/config"
	"transform-deploy/control-plane/internal/edge"
)

// An idle service sleeps: its host pauses it and the router keeps its name. Its next request wakes it: the router asks,
// the host resumes it, and the request is answered by the service. wakeServiceEnv refuses a service that is awake.
func TestAnIdleServiceSleepsAndItsNextRequestWakesIt(t *testing.T) {
	w := newWorld(t, withEnv("CP_EDGE_DOMAIN", platformDomain))
	h := w.addHost("host-1", capacity(8, 16384))
	_, name := w.deployAPI(h, http.HandlerFunc(func(rw http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(rw, "up") }))
	ctx := context.Background()
	e := w.startEdge(func(_ *config.EdgeRole, srv *edge.Server) {
		srv.Handler.Sleep.(*edge.SleepStage).Wake = func(c context.Context, se uuid.UUID) (bool, error) {
			_, err := w.app.App.API.Wake(c, se, "request")
			return err == nil, err
		}
	})
	e.waitServes(name, 200)
	var se uuid.UUID
	must(t, w.app.Store.Pool.QueryRow(ctx, `select service_env_id from domains where hostname = $1`, name).Scan(&se))

	// Busy a moment ago: it stays awake.
	must(t, w.app.App.Background.RunOnce(ctx, "sleep"))
	h.nothing(300 * time.Millisecond)
	// Idle past its fifteen minutes.
	_, err := w.app.Store.Pool.Exec(ctx, `update deployments set finished_at = now() - interval '1 hour', created_at = now() - interval '1 hour' where service_env_id = $1`, se)
	must(t, err)
	must(t, w.app.App.Background.RunOnce(ctx, "sleep"))
	cmd := h.next()
	if cmd.GetSleepContainer() == nil {
		t.Fatalf("expected a sleep command, got %v", cmd)
	}
	h.accept(cmd)
	h.Agent.Reply(cmd.RequestId, &pb.CommandResult{Summary: "paused"})
	if r := w.dev.Do("GET", "/api/v1/orgs/acme/service-envs/"+se.String()+"/instances", nil); r.Status != 200 ||
		!strings.Contains(r.Body, `"sleeping":true`) || !strings.Contains(r.Body, `"state":"sleeping"`) || !strings.Contains(r.Body, `"after_min":15`) {
		t.Fatalf("instances: %d %s", r.Status, r.Body)
	}
	eventually(t, 10*time.Second, "the router to see it asleep", func() bool {
		rt, ok := e.srv.Loader.Table().Lookup(name)
		return ok && rt.Sleeping
	})

	// The next request waits while the host resumes the service.
	type result struct {
		status int
		body   string
	}
	done := make(chan result, 1)
	go func() {
		resp, body := e.get(name, "/")
		done <- result{resp.StatusCode, body}
	}()
	wake := h.next()
	if wake.GetWakeContainer() == nil {
		t.Fatalf("expected a wake command, got %v", wake)
	}
	h.accept(wake)
	h.Agent.Reply(wake.RequestId, &pb.CommandResult{Summary: "resumed", Detail: &pb.CommandResult_Wake{Wake: &pb.WakeResult{WakeMs: 40}}})
	select {
	case r := <-done:
		if r.status != 200 || r.body != "up" {
			t.Fatalf("the held request: %d %q", r.status, r.body)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("the held request never finished")
	}
	var wakes int
	must(t, w.app.Store.Pool.QueryRow(ctx, `select count(*) from service_wakes where service_env_id = $1 and trigger = 'request'`, se).Scan(&wakes))
	var hooks int
	must(t, w.app.Store.Pool.QueryRow(ctx, `select count(*) from webhook_outbox where kind in ('service.sleeping', 'service.woke')`).Scan(&hooks))
	if wakes != 1 || hooks != 2 {
		t.Fatalf("%d wakes, %d webhook events", wakes, hooks)
	}
	if r := w.dev.Do("POST", "/api/v1/orgs/acme/service-envs/"+se.String()+"/wake", nil); r.Status != 409 || !strings.Contains(r.Body, "This service is awake.") {
		t.Fatalf("wake an awake service: %d %s", r.Status, r.Body)
	}
	if r := w.dev.Do("GET", "/api/v1/orgs/acme/service-envs/"+se.String()+"/instances", nil); !strings.Contains(r.Body, `"wakes_24h":1`) || !strings.Contains(r.Body, `"sleeping":false`) {
		t.Fatalf("after: %s", r.Body)
	}

	// Asleep again, woken through the API this time.
	_, err = w.app.Store.Pool.Exec(ctx, `update service_wakes set woke_at = now() - interval '1 hour' where service_env_id = $1`, se)
	must(t, err)
	must(t, w.app.App.Background.RunOnce(ctx, "sleep"))
	cmd = h.next()
	h.accept(cmd)
	h.Agent.Reply(cmd.RequestId, &pb.CommandResult{Summary: "paused"})
	type reply struct {
		status int
		body   string
	}
	api := make(chan reply, 1)
	go func() {
		r := w.dev.Do("POST", "/api/v1/orgs/acme/service-envs/"+se.String()+"/wake", nil)
		api <- reply{r.Status, r.Body}
	}()
	wake = h.next()
	h.accept(wake)
	h.Agent.Reply(wake.RequestId, &pb.CommandResult{Summary: "resumed", Detail: &pb.CommandResult_Wake{Wake: &pb.WakeResult{WakeMs: 40}}})
	if r := <-api; r.status != 200 || !strings.Contains(r.body, `"woke_in_ms":`) {
		t.Fatalf("wake through the API: %d %s", r.status, r.body)
	}
	if r := w.viewer.Do("POST", "/api/v1/orgs/acme/service-envs/"+se.String()+"/wake", nil); r.Status != 403 {
		t.Fatalf("viewer: %d", r.Status)
	}

	// The wakes are a metric series.
	r := w.dev.Do("GET", "/api/v1/orgs/acme/service-envs/"+se.String()+"/metrics?series=wakes,wake_p50", nil)
	if r.Status != 200 || !strings.Contains(r.Body, `"wakes"`) || !strings.Contains(r.Body, `"wake_p50"`) {
		t.Fatalf("metrics: %d %s", r.Status, r.Body)
	}
	var m struct {
		Series []struct {
			Name   string
			Points [][2]*float64
		}
	}
	r.JSON(&m)
	total := 0.0
	for _, s := range m.Series {
		for _, p := range s.Points {
			if s.Name == "wakes" && p[1] != nil {
				total += *p[1]
			}
		}
	}
	if total < 1 { // the first wake was moved an hour back, so the default range may or may not hold it

		t.Fatalf("no wakes in the series: %s", r.Body)
	}
}
