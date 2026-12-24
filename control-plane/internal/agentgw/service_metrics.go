package agentgw

import (
	"context"
	"time"

	"github.com/google/uuid"

	pb "transform-deploy/control-plane/gen/deployer/v1"
	"transform-deploy/control-plane/internal/metricstore"
	"transform-deploy/control-plane/internal/store/db"
)

// recordSamples stores the per-container readings of a metrics report against the service environments
// they belong to: the app must be one that holds a port on the reporting host, so a host cannot
// write another's metrics. It runs at the rate the report itself is accepted at.
func (g *Gateway) recordSamples(ctx context.Context, s *session, m *pb.Metrics, now time.Time) {
	g.recordSandboxUsage(ctx, s, m)
	if g.Metrics == nil || len(m.GetContainers()) == 0 {
		return
	}
	rows, err := g.Store.ListHostServiceEnvs(ctx, s.host.ID)
	if err != nil {
		g.Log.ErrorContext(ctx, "agent gateway: list service environments for metrics", "err", err)
		return
	}
	type owner struct {
		id, org  uuid.UUID
		instance int32
	}
	byApp := make(map[string]owner, len(rows))
	for _, r := range rows {
		byApp[InstanceApp(r.ID, int(r.Instance))] = owner{r.ID, r.OrgID, r.Instance}
	}
	var samples []metricstore.Sample
	for _, c := range m.GetContainers() {
		o, ok := byApp[c.GetApp()]
		if !ok {
			continue
		}
		samples = append(samples, metricstore.Sample{
			ServiceEnvID: o.id, OrgID: o.org, Instance: o.instance, TS: now, CPU: c.GetCpuPct(), Mem: c.GetMemBytes(), MemLimit: c.GetMemLimit(),
			NetRx: c.GetNetRx(), NetTx: c.GetNetTx(), Restarts: c.GetRestarts(),
		})
	}
	if err := g.Metrics.AppendSamples(ctx, samples); err != nil {
		g.Log.ErrorContext(ctx, "agent gateway: store service metrics", "err", err)
	}
}

// recordSandboxUsage adds a report's readings of sandbox containers to what each sandbox used. The query only
// touches a sandbox that runs on the reporting host.
func (g *Gateway) recordSandboxUsage(ctx context.Context, s *session, m *pb.Metrics) {
	for _, c := range m.GetContainers() {
		hex, ok := ParseSandboxApp(c.GetApp())
		if !ok {
			continue
		}
		cpu := max(0, min(c.GetCpuPct(), 100*1024)) // a container cannot use more than the host's cores
		err := g.Store.RecordSandboxMetrics(ctx, db.RecordSandboxMetricsParams{
			HostID: uuid.NullUUID{UUID: s.host.ID, Valid: true}, CpuPct: cpu, Rx: clampCounter(c.GetNetRx()), Tx: clampCounter(c.GetNetTx()), Hex: hex,
		})
		if err != nil {
			g.Log.ErrorContext(ctx, "agent gateway: record sandbox usage", "err", err)
		}
	}
}

func clampCounter(v uint64) int64 { return int64(min(v, 1<<62)) } //nolint:gosec // bounded
