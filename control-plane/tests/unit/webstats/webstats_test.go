package webstats_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"transform-deploy/control-plane/internal/webstats"
)

// The scores are the dashboard's (web/src/lib/insights.ts scoreOf and resOf).
func TestScoresMatchTheDashboard(t *testing.T) {
	for _, tc := range []struct {
		m    string
		v    float64
		want float64
	}{
		{"lcp", 0, 100}, {"lcp", 2500, 90}, {"lcp", 3250, 70}, {"lcp", 4000, 50}, {"lcp", 6000, 25}, {"lcp", 99999, 0},
		{"cls", 0.05, 95}, {"inp", 200, 90}, {"ttfb", 1800, 50},
	} {
		if got := webstats.ScoreOf(tc.m, tc.v); got != tc.want {
			t.Errorf("%s %v: %v, want %v", tc.m, tc.v, got, tc.want)
		}
	}
	all := map[string]float64{"fcp": 1800, "lcp": 2500, "inp": 200, "cls": 0.1, "ttfb": 800}
	if got := webstats.RESOf(all); got != 90 {
		t.Fatalf("RES of thresholds: %v", got)
	}
	if webstats.Rating(90) != "good" || webstats.Rating(89) != "ni" || webstats.Rating(49) != "poor" {
		t.Fatal("ratings")
	}
}

func TestReportsAreCheckedAndSummarized(t *testing.T) {
	path, nav, vals, err := webstats.ParseBeacon([]byte(`{"p":"/blog/x?utm=1","n":"soft","lcp":2100,"cls":0.02,"inp":-1,"ttfb":999999}`))
	if err != nil || path != "/blog/x" || nav != "soft" || len(vals) != 2 {
		t.Fatalf("%q %q %v %v", path, nav, vals, err)
	}
	if _, _, _, err := webstats.ParseBeacon([]byte(`{"p":"x","lcp":1}`)); err == nil {
		t.Fatal("a path without a slash")
	}
	if _, _, _, err := webstats.ParseBeacon([]byte(`{"p":"/"}`)); err == nil {
		t.Fatal("nothing measured")
	}
	if webstats.DeviceOf("Mozilla/5.0 (iPhone; CPU iPhone OS 17_0 like Mac OS X)") != "mobile" ||
		webstats.DeviceOf("Mozilla/5.0 (Windows NT 10.0; Win64; x64) Chrome/120") != "desktop" || webstats.DeviceOf("curl/8") != "" {
		t.Fatal("devices")
	}
	from := time.Now().Add(-24 * time.Hour)
	var rs []webstats.Report
	for i := range 10 {
		rs = append(rs, webstats.Report{T: from.Add(time.Duration(i) * time.Hour), Route: "/", Path: "/", Country: "US",
			Values: map[string]float64{"lcp": float64(1000 + i*500), "cls": 0.01}})
	}
	rs = append(rs, webstats.Report{T: from.Add(time.Hour), Route: "/blog/:slug", Path: "/blog/a", Country: "DE", Values: map[string]float64{"lcp": 6000}})
	s := webstats.Summarize(rs, "lcp", 75, from, from.Add(24*time.Hour))
	if s.Samples != 11 || len(s.Metrics) != 6 || len(s.Series) != 24 || s.Series[23].Value != nil || s.Routes[0].Key != "/" || s.Routes[0].Samples != 10 {
		t.Fatalf("%+v", s)
	}
	var lcp webstats.MetricSummary
	for _, m := range s.Metrics {
		if m.ID == "lcp" {
			lcp = m
		}
	}
	if lcp.Value != 5000 || lcp.Good+lcp.NI+lcp.Poor < 0.999 {
		t.Fatalf("%+v", lcp)
	}
}

func TestTheBeaconScriptParses(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is needed")
	}
	f := filepath.Join(t.TempDir(), "insights.js")
	if err := os.WriteFile(f, []byte(webstats.Script), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.CommandContext(context.Background(), node, "--check", f).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
}
