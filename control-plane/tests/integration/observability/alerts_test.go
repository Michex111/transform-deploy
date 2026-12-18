// Package observability_test runs the alert rules' own tests with promtool.
package observability_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

const promImage = "prom/prometheus:v3.5.0"

func TestAlertRulesPassTheirOwnTests(t *testing.T) {
	if os.Getenv("DOCKER_TESTS") != "1" {
		t.Skip("set DOCKER_TESTS=1 to run promtool in a container")
	}
	dir, err := filepath.Abs("../../../deploy/observability")
	if err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"check", "rules", "/o/alerts.yml"}, {"test", "rules", "/o/alerts_test.yml"}, {"check", "config", "/o/prometheus.yml"}} {
		cmd := exec.CommandContext(context.Background(), "docker", append([]string{"run", "--rm", "--entrypoint", "promtool", "-v", dir + ":/o:ro", promImage}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Errorf("promtool %v: %v\n%s", args, err, out)
		}
	}
}
