package agentgw

import (
	"context"
	"encoding/json"
	"sort"

	"github.com/google/uuid"

	pb "transform-deploy/control-plane/gen/deployer/v1"
	"transform-deploy/control-plane/internal/store/db"
)

const maxApps = 500

type app struct {
	App         string `json:"app"`
	ContainerID string `json:"container_id"`
	Image       string `json:"image"`
	State       string `json:"state"`
}

// cleanApps bounds what a Hello claims: the agent is trusted to be that host, not to be well behaved.
func cleanApps(in []*pb.ManagedApp) []app {
	out := make([]app, 0, min(len(in), maxApps))
	seen := map[string]bool{}
	for _, a := range in {
		name := clip(a.GetApp(), 128)
		if name == "" || seen[name] || len(out) >= maxApps {
			continue
		}
		seen[name] = true
		out = append(out, app{name, clip(a.GetContainerId(), 100), clip(a.GetImage(), 500), clip(a.GetState(), 50)})
	}
	return out
}

func (g *Gateway) storeApps(ctx context.Context, hostID uuid.UUID, apps []app) error {
	raw, err := json.Marshal(apps)
	if err != nil {
		return err
	}
	// Two statements: a delete and an insert of the same keys in one statement would collide.
	return g.Store.WithTx(ctx, func(q *db.Queries) error {
		if err := q.ClearHostApps(ctx, hostID); err != nil {
			return err
		}
		return q.InsertHostApps(ctx, db.InsertHostAppsParams{HostID: hostID, Column2: raw})
	})
}

// reconcile compares what the host reports with what the control plane thinks
// it should run, and records any difference as a drift event. It never acts on
// it: deciding between redeploying and removing is the deployer's job.
func (g *Gateway) reconcile(ctx context.Context, hostID uuid.UUID, apps []app) {
	expected, err := g.Store.ExpectedApps(ctx, hostID)
	if err != nil {
		g.Log.ErrorContext(ctx, "agent gateway: expected apps", "err", err)
		return
	}
	want := map[string]bool{}
	for _, e := range expected {
		want[InstanceApp(e.ServiceEnvID, int(e.Instance))] = true
	}
	sandboxes, err := g.Store.ListRunningSandboxesOnHost(ctx, uuid.NullUUID{UUID: hostID, Valid: true})
	if err != nil {
		g.Log.ErrorContext(ctx, "agent gateway: expected sandboxes", "err", err)
		return
	}
	for _, id := range sandboxes {
		want[SandboxApp(id)] = true
	}
	have := map[string]app{}
	for _, a := range apps {
		have[a.App] = a
	}
	unknown, missing, stopped := []string{}, []string{}, []string{}
	for name, a := range have {
		if !want[name] {
			unknown = append(unknown, name)
		} else if a.State != "running" {
			stopped = append(stopped, name)
		}
	}
	for name := range want {
		if _, ok := have[name]; !ok {
			missing = append(missing, name)
		}
	}
	if len(unknown)+len(missing)+len(stopped) == 0 {
		return
	}
	sort.Strings(unknown)
	sort.Strings(missing)
	sort.Strings(stopped)
	g.event(ctx, hostID, "drift", map[string]any{"unknown_apps": unknown, "missing_apps": missing, "not_running": stopped})
}

// event records a host event and tells observers.
func (g *Gateway) event(ctx context.Context, hostID uuid.UUID, kind string, detail map[string]any) {
	raw, err := json.Marshal(detail)
	if err != nil {
		raw = []byte("{}")
	}
	if err := g.Store.InsertHostEvent(ctx, db.InsertHostEventParams{HostID: hostID, Kind: kind, Detail: raw}); err != nil {
		g.Log.ErrorContext(ctx, "agent gateway: record host event", "err", err)
	}
	g.notifyHost(ctx, hostID, kind, detail)
}

// ingestMetrics stores a sample, at most one per metricsEvery per host.
func (g *Gateway) ingestMetrics(ctx context.Context, s *session, m *pb.Metrics) {
	now := g.now()
	if now.Sub(s.lastMetrics) < metricsEvery {
		return
	}
	s.lastMetrics = now
	type cm struct {
		App      string  `json:"app"`
		CPU      float64 `json:"cpu_pct"`
		Mem      uint64  `json:"mem_bytes"`
		NetRx    uint64  `json:"net_rx"`
		NetTx    uint64  `json:"net_tx"`
		Restarts uint32  `json:"restarts"`
		MemLimit uint64  `json:"mem_limit"`
	}
	h := m.GetHost()
	out := struct {
		Host struct {
			CPU       float64 `json:"cpu_pct"`
			MemUsed   uint64  `json:"mem_used"`
			MemTotal  uint64  `json:"mem_total"`
			DiskUsed  uint64  `json:"disk_used"`
			DiskTotal uint64  `json:"disk_total"`
			Load1     float64 `json:"load1"`
		} `json:"host"`
		Containers []cm `json:"containers"`
	}{Containers: []cm{}}
	out.Host.CPU, out.Host.MemUsed, out.Host.MemTotal = h.GetCpuPct(), h.GetMemUsed(), h.GetMemTotal()
	out.Host.DiskUsed, out.Host.DiskTotal, out.Host.Load1 = h.GetDiskUsed(), h.GetDiskTotal(), h.GetLoad1()
	for _, c := range m.GetContainers() {
		if len(out.Containers) >= maxApps {
			break
		}
		out.Containers = append(out.Containers, cm{clip(c.GetApp(), 128), c.GetCpuPct(), c.GetMemBytes(), c.GetNetRx(), c.GetNetTx(), c.GetRestarts(), c.GetMemLimit()})
	}
	raw, err := json.Marshal(out)
	if err != nil {
		return
	}
	if err := g.Store.InsertHostMetrics(ctx, db.InsertHostMetricsParams{HostID: s.host.ID, CollectedAt: now, Payload: raw}); err != nil {
		g.Log.ErrorContext(ctx, "agent gateway: store metrics", "err", err)
		return
	}
	g.recordSamples(ctx, s, m, now)
	g.recordVolumes(ctx, s, m, now)
	if h.GetMemTotal() > 0 && h.GetMemTotal() < 1<<62 {
		_ = g.Store.SetHostResources(ctx, db.SetHostResourcesParams{ID: s.host.ID, MemTotal: ptr(int64(h.GetMemTotal()))}) //nolint:gosec // bounded above
	}
}

func ptr[T any](v T) *T { return &v }
