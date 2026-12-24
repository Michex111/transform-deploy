package deploy_test

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"transform-deploy/control-plane/internal/api"
	"transform-deploy/control-plane/internal/config"
	"transform-deploy/control-plane/internal/edge"
	"transform-deploy/control-plane/internal/store/db"
)

// ownToken registers a router and returns the token it reports with.
func (w *world) ownToken(name string) string {
	w.t.Helper()
	token, err := api.NewEdgeToken()
	must(w.t, err)
	_, err = w.app.Store.InsertEdge(context.Background(), db.InsertEdgeParams{Name: name, TokenHash: api.HashEdgeToken(token), TokenHint: token[len(token)-4:]})
	must(w.t, err)
	return token
}

func TestAnOrganizationPastItsPlansRequestRateGets429AtTheRouterAndSeesItInItsMetrics(t *testing.T) {
	w := newWorld(t, withEnv("CP_EDGE_DOMAIN", platformDomain))
	h := w.addHost("host-1", capacity(8, 16384))
	_, name := w.deployAPI(h, http.HandlerFunc(func(rw http.ResponseWriter, _ *http.Request) { _, _ = rw.Write([]byte("hello")) }))
	ctx := context.Background()
	if _, err := w.app.Store.Pool.Exec(ctx, `update plans set limits = jsonb_set(limits, '{edge_requests_per_sec}', '5') where id = 'hobby'`); err != nil {
		t.Fatal(err)
	}
	token := w.ownToken("edge-1")
	e := w.startEdge(func(_ *config.EdgeRole, srv *edge.Server) {
		srv.Loader.Every = 300 * time.Millisecond
		srv.Handler.Telemetry = &edge.Telemetry{URL: w.app.URL, Token: token, Log: slogDiscard(), Every: 500 * time.Millisecond}
		srv.Handler.Limits.Live = srv.Handler.Telemetry.Live
	})
	// The route table must have read the plan's rate: wait for a reload after the update.
	e.waitReloaded(time.Now())

	ok, limited := 0, 0
	var retry string
	for range 60 {
		resp, _ := e.get(name, "/")
		switch resp.StatusCode {
		case 200:
			ok++
		case 429:
			limited++
			retry = resp.Header.Get("Retry-After")
		default:
			t.Fatalf("status %d", resp.StatusCode)
		}
	}
	if ok < 10 || ok > 20 || limited == 0 || retry == "" {
		t.Fatalf("ok=%d limited=%d retry-after=%q: 5 a second with a burst of 10 should let about ten through at once", ok, limited, retry)
	}
	// The tenant sees the refusals as 4xx in its own metrics, and the router says so too.
	se := w.serviceEnv("api").ID
	eventually(t, 15*time.Second, "the refusals to be reported", func() bool {
		return w.count(`select coalesce(sum(c4xx), 0) from request_metrics where service_env_id = $1`, se) >= int(limited)
	})
	mreq, _ := http.NewRequestWithContext(context.Background(), "GET", e.admin+"/metrics", nil)
	resp, err := http.DefaultClient.Do(mreq)
	must(t, err)
	defer func() { _ = resp.Body.Close() }()
	metrics, _ := io.ReadAll(resp.Body)
	if !strings.Contains(string(metrics), `edge_requests_total{class="4xx",kind="limited"}`) {
		t.Errorf("the router's own metrics must count refusals as kind=limited")
	}

	// A bigger plan lifts it once the router has read the routes again.
	if _, err := w.app.Store.Pool.Exec(ctx, `update orgs set plan_id = 'scale'`); err != nil {
		t.Fatal(err)
	}
	before := time.Now()
	e.waitReloaded(before)
	e.waitReloaded(time.Now())
	for i := range 60 {
		if resp, _ := e.get(name, "/"); resp.StatusCode != 200 {
			t.Fatalf("request %d on the pro plan: %d", i, resp.StatusCode)
		}
	}
}

func TestRoutersLearnHowManyOthersAreAliveAndShareThePlansRate(t *testing.T) {
	w := newWorld(t, withEnv("CP_EDGE_DOMAIN", platformDomain))
	t1, t2 := w.ownToken("edge-1"), w.ownToken("edge-2")
	tel := func(tok string) func(*config.EdgeRole, *edge.Server) {
		return func(_ *config.EdgeRole, srv *edge.Server) {
			srv.Handler.Telemetry = &edge.Telemetry{URL: w.app.URL, Token: tok, Log: slogDiscard(), Every: 500 * time.Millisecond}
			srv.Handler.Limits.Live = srv.Handler.Telemetry.Live
		}
	}
	a := w.startEdge(tel(t1))
	b := w.startEdge(tel(t2))
	eventually(t, 15*time.Second, "both routers to know there are two", func() bool {
		return a.srv.Handler.Telemetry.Live() == 2 && b.srv.Handler.Telemetry.Live() == 2
	})
	// A router that stops (its last report on the way out included) stops counting once 90 seconds have passed;
	// here that time is moved forward instead of waited for.
	b.cancel()
	<-b.done
	if _, err := w.app.Store.Pool.Exec(context.Background(), `update edges set last_seen_at = now() - interval '5 minutes' where name = 'edge-2'`); err != nil {
		t.Fatal(err)
	}
	eventually(t, 15*time.Second, "the survivor to learn it is alone", func() bool { return a.srv.Handler.Telemetry.Live() == 1 })
}
