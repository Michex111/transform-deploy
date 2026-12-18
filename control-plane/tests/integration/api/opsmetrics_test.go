package api_test

import (
	"context"
	"strings"
	"testing"

	dto "github.com/prometheus/client_model/go"
)

// gauge returns the value of the metric with the given labels ("k=v,k=v"), and whether it exists.
func gauge(t *testing.T, families []*dto.MetricFamily, name, labels string) (float64, bool) {
	t.Helper()
	for _, f := range families {
		if f.GetName() != name {
			continue
		}
	next:
		for _, m := range f.GetMetric() {
			have := map[string]string{}
			for _, l := range m.GetLabel() {
				have[l.GetName()] = l.GetValue()
			}
			for _, want := range strings.Split(labels, ",") {
				if want == "" {
					continue
				}
				k, v, _ := strings.Cut(want, "=")
				if have[k] != v {
					continue next
				}
			}
			if m.GetGauge() != nil {
				return m.GetGauge().GetValue(), true
			}
			return m.GetCounter().GetValue(), true
		}
	}
	return 0, false
}

func TestQueueGaugesShowWhatIsWaitingAndForHowLong(t *testing.T) {
	w := newWorld(t)
	// The world has one queued build; make it old.
	if _, err := w.app.Store.Pool.Exec(context.Background(), `update builds set created_at = now() - interval '2 hours' where id = $1`, w.alphaBuild); err != nil {
		t.Fatal(err)
	}
	fams, err := w.app.App.Metrics.Registry.Gather()
	if err != nil {
		t.Fatal(err)
	}
	if v, ok := gauge(t, fams, "cp_ops_metrics_up", ""); !ok || v != 1 {
		t.Fatalf("cp_ops_metrics_up = %v (present %v)", v, ok)
	}
	if v, _ := gauge(t, fams, "cp_builds", "status=queued"); v != 1 {
		t.Errorf("queued builds: %v", v)
	}
	if v, _ := gauge(t, fams, "cp_builds", "status=running"); v != 0 {
		t.Errorf("a status with nothing in it is reported as zero, not left out: %v", v)
	}
	if v, _ := gauge(t, fams, "cp_oldest_queued_build_age_seconds", ""); v < 7000 || v > 7400 {
		t.Errorf("the oldest queued build is two hours old: %v seconds", v)
	}
	for _, s := range []string{"pending", "online", "offline", "disabled"} {
		if _, ok := gauge(t, fams, "cp_hosts", "status="+s); !ok {
			t.Errorf("hosts in status %s are not reported", s)
		}
	}
	if v, _ := gauge(t, fams, "cp_db_pool_connections", "state=max"); v < 1 {
		t.Errorf("pool size: %v", v)
	}
	// River's tables exist in the test database, and its queues are reported by name.
	if _, ok := gauge(t, fams, "cp_deployments", "status=pending"); !ok {
		t.Error("deployments are not reported")
	}
}
