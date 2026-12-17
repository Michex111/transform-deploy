package cli_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

const metricsPath = "/api/v1/orgs/acme/service-envs/" + apiProd + "/metrics"

// pts builds [[ts, value|null]...] one minute apart.
func pts(vals ...any) [][]any {
	var out [][]any
	for i, v := range vals {
		out = append(out, []any{1_800_000_000 + i*60, v})
	}
	return out
}

func serveMetrics(cp interface {
	JSON(string, int, any)
}, series ...map[string]any) {
	cp.JSON("GET "+metricsPath, 200, map[string]any{"from": 1_800_000_000, "to": 1_800_000_600, "step_seconds": 60, "resolution_seconds": 0, "series": series})
}

func s(name, unit string, points [][]any) map[string]any {
	return map[string]any{"name": name, "unit": unit, "points": points}
}

func TestMetricsShowWhereEachSeriesIsAndAChartOfIt(t *testing.T) {
	r, cp := shop(t)
	serveMetrics(cp,
		s("cpu", "percent", pts(10.0, 20.0, 30.0, 40.0)),
		s("memory", "bytes", pts(100<<20, 100<<20, 100<<20)),
		s("network_rx", "bytes_per_second", pts(2048.0, nil, 4096.0)),
		s("requests", "per_second", pts(0.0, 0.0, 0.0)),
		s("latency_p95", "seconds", pts(0.0123, 0.25, 1.5)),
		s("restarts", "count", pts(nil, nil, nil)),
	)
	_, _, _ = r.Run("link")
	code, out, e := r.Run("metrics", "api", "--series", "all")
	if code != 0 {
		t.Fatalf("%d %s", code, e)
	}
	mustContain(t, "metrics", out, "api (production)", "one point per 1m0s", "as measured", "SERIES", "OVER THE WINDOW")
	row := func(name string) string {
		for _, l := range strings.Split(out, "\n") {
			if strings.HasPrefix(l, name+" ") {
				return l
			}
		}
		t.Fatalf("no row %s in\n%s", name, out)
		return ""
	}
	// now, average and peak, with units a person reads.
	if l := row("cpu"); !strings.Contains(l, "40.0%") || !strings.Contains(l, "25.0%") || !strings.Contains(l, "▁") || !strings.Contains(l, "█") {
		t.Errorf("cpu: %q", l)
	}
	if l := row("memory"); !strings.Contains(l, "100.0 MiB") || !strings.Contains(l, "▄▄▄") {
		t.Errorf("a flat series is drawn level: %q", l)
	}
	if l := row("network_rx"); !strings.Contains(l, "4.0 KiB/s") || !strings.Contains(l, "3.0 KiB/s") {
		t.Errorf("network_rx: %q", l)
	}
	if l := row("requests"); !strings.Contains(l, "0.00/s") || !strings.Contains(l, "▁▁▁") {
		t.Errorf("a series of zeros sits at the bottom: %q", l)
	}
	if l := row("latency_p95"); !strings.Contains(l, "1.50s") || !strings.Contains(l, "587ms") {
		t.Errorf("latency: %q", l)
	}
	if l := row("restarts"); !strings.Contains(l, "no data") {
		t.Errorf("a series with nothing measured says so: %q", l)
	}
	// A gap in the middle of a series stays a gap: three points, the middle one not measured.
	if l := row("network_rx"); !strings.Contains(l, "▁ █") {
		t.Errorf("the missing point is not a gap: %q", l)
	}
}

func TestMetricsAsksForTheWindowTheSeriesAndTheInstance(t *testing.T) {
	r, cp := shop(t)
	serveMetrics(cp, s("cpu", "percent", pts(1.0)))
	_, _, _ = r.Run("link")
	if code, _, e := r.Run("metrics", "api", "--since", "6h", "--until", "1h", "--series", "cpu, memory", "--instance", "2", "--step", "5m"); code != 0 {
		t.Fatalf("%d %s", code, e)
	}
	q, err := url.ParseQuery(cp.Requests("GET", metricsPath)[0].Query)
	if err != nil {
		t.Fatal(err)
	}
	if q.Get("series") != "cpu,memory" || q.Get("instance") != "2" || q.Get("step") != "300" {
		t.Errorf("%v", q)
	}
	var from, to int64
	_, _ = fmt.Sscan(q.Get("from"), &from)
	_, _ = fmt.Sscan(q.Get("to"), &to)
	if d := to - from; d != 5*3600 {
		t.Errorf("the window is %ds, want 5 hours", d)
	}
	// Without a series, the useful ones; and without a step, about fifty points.
	_, _, _ = r.Run("metrics", "api")
	q, _ = url.ParseQuery(cp.Requests("GET", metricsPath)[1].Query)
	if !strings.Contains(q.Get("series"), "cpu") || strings.Contains(q.Get("series"), "status_2xx") || q.Get("step") != "72" {
		t.Errorf("%v", q)
	}
	if _, _, _ = r.Run("metrics", "api", "--series", "all"); cp.Requests("GET", metricsPath)[2].Query == "" || strings.Contains(cp.Requests("GET", metricsPath)[2].Query, "series=") {
		t.Errorf("'all' asks for no filter: %q", cp.Requests("GET", metricsPath)[2].Query)
	}
}

func TestMetricsJSONIsTheAnswerAsItCame(t *testing.T) {
	r, cp := shop(t)
	serveMetrics(cp, s("cpu", "percent", pts(1.5, nil)))
	_, _, _ = r.Run("link")
	code, out, _ := r.Run("metrics", "api", "--json")
	if code != 0 {
		t.Fatal(out)
	}
	var got Metrics
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if len(got.Series) != 1 || got.Series[0].Points[0][1] == nil || *got.Series[0].Points[0][1] != 1.5 || got.Series[0].Points[1][1] != nil {
		t.Fatalf("%s", out)
	}
	mustNotContain(t, "json", out, "SERIES", "▁")
}

// Metrics is the shape of the answer for the JSON test.
type Metrics struct {
	Series []struct {
		Points [][]*float64 `json:"points"`
	} `json:"series"`
}

func TestMetricsWatchRefreshesUntilStoppedAndEachRefreshAsksAgain(t *testing.T) {
	r, cp := shop(t)
	var n int
	cp.Mux.HandleFunc("GET "+metricsPath, func(w http.ResponseWriter, _ *http.Request) {
		n++
		_ = json.NewEncoder(w).Encode(map[string]any{"from": 1, "to": 2, "step_seconds": 1, "resolution_seconds": 0,
			"series": []any{s("cpu", "percent", pts(float64(n)))}})
	})
	_, _, _ = r.Run("link")
	ctx, cancel := context.WithCancel(context.Background())
	r.Env.Context = ctx
	go func() {
		for {
			if len(cp.Requests("GET", metricsPath)) >= 3 {
				cancel()
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
	}()
	code, out, e := r.Run("metrics", "api", "--watch", "--every", "1s")
	if code != 0 {
		t.Fatalf("%d %s", code, e)
	}
	if got := strings.Count(out, "SERIES"); got < 3 {
		t.Fatalf("%d refreshes:\n%s", got, out)
	}
	mustContain(t, "watch", out, "1.0%", "2.0%", "3.0%")
}

func TestMetricsRefusesWhatCannotWorkBeforeAskingTheServer(t *testing.T) {
	r, cp := shop(t)
	_, _, _ = r.Run("link")
	for _, args := range [][]string{
		{"metrics"},
		{"metrics", "api", "extra"},
		{"metrics", "api", "--since", "whenever"},
		{"metrics", "api", "--until", "never"},
		{"metrics", "api", "--since", "1h", "--until", "2h"},
		{"metrics", "api", "--series", ",,"},
		{"metrics", "api", "--width", "2"},
		{"metrics", "api", "--step", "-5s"},
		{"metrics", "api", "--watch", "--every", "100ms"},
	} {
		if code, _, e := r.Run(args...); code != 2 || e == "" {
			t.Errorf("%v: %d %q", args, code, e)
		}
	}
	if n := len(cp.Requests("GET", metricsPath)); n != 0 {
		t.Fatalf("%d requests went out", n)
	}
}

func TestMetricsExplainsAServerThatRefuses(t *testing.T) {
	r, cp := shop(t)
	cp.Problem("GET "+metricsPath, 400, "beyond_retention", "that range is older than the plan keeps metrics for")
	_, _, _ = r.Run("link")
	code, _, e := r.Run("metrics", "api", "--since", "30d")
	if code != 1 || !strings.Contains(e, "older than the plan keeps") {
		t.Fatalf("%d %s", code, e)
	}
}

func TestMetricsPrintsOnlyPrintableText(t *testing.T) {
	r, cp := shop(t)
	serveMetrics(cp, s("cpu\x1b[31m", "percent", pts(1.0)))
	_, _, _ = r.Run("link")
	_, out, _ := r.Run("metrics", "api")
	mustNotContain(t, "metrics", out, "\x1b")
}
