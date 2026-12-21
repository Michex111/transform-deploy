package deploy_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptrace"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/go-containerregistry/pkg/v1/mutate"

	"transform-deploy/control-plane/internal/agentgw"
	"transform-deploy/control-plane/internal/config"
	"transform-deploy/control-plane/internal/edge"
	"transform-deploy/control-plane/internal/registry"
	"transform-deploy/control-plane/tests/support"
)

// TestWakeBenchmark measures what a sleeping service costs its next request, through every real part: the router
// (asking the control plane over its telemetry channel, as in production), the control plane, the agent gateway, the
// real host agent and Docker. A cycle puts the service to sleep, waits until its container is paused and the router
// holds its name, then times one request (cold) and the request after it (warm). The wake cost is cold minus warm: the
// time a visitor waits because the service was asleep.
//
// It runs with the Docker tests (10 cycles, and fails if the median passes wakeBudget). WAKE_BENCH_N sets the number
// of cycles; WAKE_BENCH_OUT writes the results as JSON to that path.
func TestWakeBenchmark(t *testing.T) {
	support.RequireDocker(t)
	agentBinary(t)
	n := 10
	if v, err := strconv.Atoi(os.Getenv("WAKE_BENCH_N")); err == nil && v > 0 {
		n = v
	}
	sessionSecret := []byte("0123456789abcdef0123456789abcdef-test")
	ticketSecret, err := registry.TicketSecret(sessionSecret)
	must(t, err)
	reg := support.RealRegistryWith(t, ticketSecret)
	w := newWorld(t, withEnv("CP_REGISTRY_ADDR", reg.Addr), withEnv("CP_REGISTRY_INSECURE", "true"), withEnv("CP_EDGE_DOMAIN", platformDomain),
		withEnv("CP_DEPLOY_QUEUE_TIMEOUT", "2m"), withEnv("CP_DEPLOY_TIMEOUT", "2m"), withEnv("CP_DEPLOY_POLL", "200ms"))
	_, logs := w.startRealAgent("bench-1", capacity(4, 8192))
	t.Cleanup(func() {
		if t.Failed() {
			t.Logf("agent log:\n%s", logs.String())
		}
	})
	_, _ = w.pushHead(zero)
	w.giveAPISecrets()
	se := w.serviceEnv("api")
	network := "transform-net-" + w.org.ID.String()
	t.Cleanup(func() { _ = exec.CommandContext(context.Background(), "docker", "network", "rm", network).Run() }) //nolint:gosec // this test's own network
	app := "transform-" + agentgw.AppName(se.ID)
	t.Cleanup(func() {
		for _, name := range []string{app, app + "-PREV"} {
			_ = exec.CommandContext(context.Background(), "docker", "rm", "-f", name).Run() //nolint:gosec // this test's own container
		}
	})

	// A tiny web server on the api's port, with its health check.
	img := runnableImage(t, false)
	cfg, err := img.ConfigFile()
	must(t, err)
	cfg = cfg.DeepCopy()
	cfg.Config.Cmd = []string{"sh", "-c", `mkdir -p /www && echo ok > /www/healthz && echo up > /www/index.html && exec httpd -f -p 8000 -h /www`}
	img, err = mutate.ConfigFile(img, cfg)
	must(t, err)
	tk := reg.Ticket(t, registry.PushGrants(w.org.ID), time.Minute)
	digest, err := reg.Client().Push(context.Background(), tk, registry.RepoName(w.org.ID, w.lastBuild("api").ServiceID), "b-1", img)
	must(t, err)
	w.finishBuildAs(w.lastBuild("api").ID, digest)
	if d := w.waitStatusLong(w.lastDeployment("api").ID, 120*time.Second, "succeeded", "failed"); d.Status != "succeeded" {
		t.Fatalf("%v\nagent:\n%s", d.Error, logs.String())
	}
	name := w.platformHostname("api")

	token := w.ownToken("edge-bench")
	e := w.startEdge(func(_ *config.EdgeRole, srv *edge.Server) {
		srv.Handler.Telemetry = &edge.Telemetry{URL: w.app.URL, Token: token, Log: slogDiscard(), Every: time.Second}
		srv.Handler.Sleep.(*edge.SleepStage).Wake = srv.Handler.Telemetry.PostWake
	})
	e.waitServes(name, 200)

	// One keep-alive connection to the router, as a browser would hold: the timings are the router's, not TCP's.
	client := &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{MaxIdleConnsPerHost: 1}}
	ttfb := func() (time.Duration, int, string) {
		req, _ := http.NewRequestWithContext(context.Background(), "GET", e.url+"/", nil)
		req.Host = name
		var first time.Time
		req = req.WithContext(httptrace.WithClientTrace(req.Context(), &httptrace.ClientTrace{GotFirstResponseByte: func() { first = time.Now() }}))
		start := time.Now()
		resp, err := client.Do(req)
		if err != nil {
			l := e.logs.String()
			t.Fatalf("%v\nrouter log tail:\n%s", err, l[max(0, len(l)-4000):])
		}
		b, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		return first.Sub(start), resp.StatusCode, strings.TrimSpace(string(b))
	}
	ctx := context.Background()
	for range 5 { // warm the connection and the service
		ttfb()
	}

	var cold, warm, extra, recorded []float64
	for i := range n {
		slept := time.Now()
		must(t, w.app.App.API.Sleep(ctx, se.ID))
		eventually(t, 10*time.Second, "the container to be paused", func() bool {
			return strings.TrimSpace(dockerOut(t, "inspect", "-f", "{{.State.Status}}", app)) == "paused"
		})
		// A table read after the sleep: as in production, where a service sleeps minutes after its last wake, never
		// before the router has read the routes again.
		eventually(t, 10*time.Second, "the router to hold the name", func() bool {
			t := e.srv.Loader.Table()
			rt, ok := t.Lookup(name)
			return ok && rt.Sleeping && t.At.After(slept)
		})
		time.Sleep(150 * time.Millisecond)
		c, status, body := ttfb()
		if status != 200 || body != "up" {
			l := e.logs.String()
			t.Fatalf("cycle %d: the woken service answered %d %q\nrouter log tail:\n%s\ncontrol plane log tail:\n%s", i, status, body, l[max(0, len(l)-3000):], tailLogs(t))
		}
		wm, _, _ := ttfb()
		var ms int
		eventually(t, 10*time.Second, "the wake to be recorded", func() bool {
			return w.count(`select count(*) from service_wakes where service_env_id = $1`, se.ID) == i+1 &&
				w.app.Store.Pool.QueryRow(ctx, `select ms from service_wakes where service_env_id = $1 order by woke_at desc limit 1`, se.ID).Scan(&ms) == nil
		})
		cold, warm = append(cold, msOf(c)), append(warm, msOf(wm))
		extra, recorded = append(extra, msOf(c-wm)), append(recorded, float64(ms))
	}

	res := map[string]stats{"cold_ttfb_ms": summarize(cold), "warm_ttfb_ms": summarize(warm), "wake_cost_ms": summarize(extra), "control_plane_wake_ms": summarize(recorded)}
	var sb strings.Builder
	fmt.Fprintf(&sb, "wake benchmark, %d cycles\n", n)
	for _, k := range []string{"wake_cost_ms", "cold_ttfb_ms", "warm_ttfb_ms", "control_plane_wake_ms"} {
		s := res[k]
		fmt.Fprintf(&sb, "  %-22s p50 %7.1f  p95 %7.1f  min %7.1f  max %7.1f\n", k, s.P50, s.P95, s.Min, s.Max)
	}
	t.Log(sb.String())
	if out := os.Getenv("WAKE_BENCH_OUT"); out != "" {
		b, _ := json.MarshalIndent(map[string]any{"cycles": n, "results": res, "wake_cost_samples_ms": extra}, "", "  ")
		must(t, os.WriteFile(out, b, 0o600))
	}
	if p := res["wake_cost_ms"].P50; p > wakeBudget {
		t.Fatalf("median wake cost %.1f ms is over the %v ms budget", p, wakeBudget)
	}
}

// wakeBudget is the median wake cost the benchmark fails over: generous, because shared CI machines are noisy; the
// figure the site quotes comes from the full benchmark (WAKE_BENCH_N=200) on a quiet host.
const wakeBudget = 100.0

type stats struct {
	P50 float64 `json:"p50"`
	P95 float64 `json:"p95"`
	Min float64 `json:"min"`
	Max float64 `json:"max"`
}

func summarize(xs []float64) stats {
	s := slices.Clone(xs)
	slices.Sort(s)
	at := func(p float64) float64 { return s[min(len(s)-1, int(p*float64(len(s))))] }
	return stats{P50: at(0.5), P95: at(0.95), Min: s[0], Max: s[len(s)-1]}
}

func msOf(d time.Duration) float64 { return float64(d.Microseconds()) / 1000 }
