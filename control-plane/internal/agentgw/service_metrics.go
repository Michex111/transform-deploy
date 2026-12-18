package agentgw

import (
	"context"
	"time"

	"github.com/google/uuid"

	pb "transform-deploy/control-plane/gen/deployer/v1"
	"transform-deploy/control-plane/internal/metricstore"
)

// recordSamples stores the per-container readings of a metrics report against the service environments
// they belong to: the app must be one that holds a port on the reporting host, so a host cannot
// write another's metrics. It runs at the rate the report itself is accepted at.
func (g *Gateway) recordSamples(ctx context.Context, s *session, m *pb.Metrics, now time.Time) {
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
