// Package observability_test keeps the dashboards and alert rules honest: a metric they
// read must still exist, and a rule must point at a runbook section that exists.
package observability_test

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

var (
	metricRef  = regexp.MustCompile(`\b((?:cp|edge)_[a-z0-9_]+)\b`)
	declared   = regexp.MustCompile(`(?:Name:\s*|NewDesc\()\s*"((?:cp|edge)_[a-z0-9_]+)"`)
	histSuffix = regexp.MustCompile(`_(bucket|sum|count)$`)
)

// declaredMetrics reads every metric name the control plane's code registers.
func declaredMetrics(t *testing.T) map[string]bool {
	t.Helper()
	have := map[string]bool{}
	err := filepath.Walk("../../../internal", func(p string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() || !strings.HasSuffix(p, ".go") {
			return err
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		for _, m := range declared.FindAllStringSubmatch(string(b), -1) {
			have[m[1]] = true
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(have) < 20 {
		t.Fatalf("found only %d metrics in the source: the pattern no longer matches how they are declared", len(have))
	}
	return have
}

func referenced(t *testing.T, file string) []string {
	t.Helper()
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, m := range metricRef.FindAllStringSubmatch(string(b), -1) {
		seen[m[1]] = true
	}
	var out []string
	for k := range seen {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func TestEveryMetricTheDashboardAndAlertsReadIsDeclaredInTheCode(t *testing.T) {
	have := declaredMetrics(t)
	for _, f := range []string{"../../../deploy/observability/alerts.yml", "../../../deploy/observability/grafana/dashboards/transform-overview.json"} {
		refs := referenced(t, f)
		if len(refs) == 0 {
			t.Errorf("%s mentions no metric at all", f)
		}
		for _, name := range refs {
			if !have[name] && !have[histSuffix.ReplaceAllString(name, "")] {
				t.Errorf("%s reads %q, which no code declares (renamed or removed?)", filepath.Base(f), name)
			}
		}
	}
}

func TestEveryAlertPointsAtARunbookSectionThatExists(t *testing.T) {
	rules, err := os.ReadFile("../../../deploy/observability/alerts.yml")
	if err != nil {
		t.Fatal(err)
	}
	book, err := os.ReadFile("../../../docs/runbook.md")
	if err != nil {
		t.Fatal(err)
	}
	// GitHub's anchors: lower case, spaces to hyphens, punctuation dropped.
	anchors := map[string]bool{}
	for _, line := range strings.Split(string(book), "\n") {
		if strings.HasPrefix(line, "#") {
			h := strings.ToLower(strings.TrimSpace(strings.TrimLeft(line, "#")))
			anchors[regexp.MustCompile(`[^a-z0-9 _-]`).ReplaceAllString(h, "")] = true
		}
	}
	alerts := regexp.MustCompile(`(?m)^\s*- alert: (\w+)`).FindAllStringSubmatch(string(rules), -1)
	if len(alerts) < 10 {
		t.Fatalf("found %d alerts", len(alerts))
	}
	links := regexp.MustCompile(`runbook: "docs/runbook\.md#(\w+)"`).FindAllStringSubmatch(string(rules), -1)
	if len(links) != len(alerts) {
		t.Errorf("%d alerts but %d runbook links: every alert needs one", len(alerts), len(links))
	}
	for i, a := range alerts {
		name := strings.ToLower(a[1])
		if i < len(links) && links[i][1] != name {
			t.Errorf("alert %s links to #%s, want #%s", a[1], links[i][1], name)
		}
		if !anchors[name] {
			t.Errorf("alert %s has no runbook section: add a heading %q to docs/runbook.md", a[1], a[1])
		}
	}
}
