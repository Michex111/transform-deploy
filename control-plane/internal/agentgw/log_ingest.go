package agentgw

import (
	"context"
	"fmt"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	pb "transform-deploy/control-plane/gen/deployer/v1"
	"transform-deploy/control-plane/internal/logstore"
	"transform-deploy/control-plane/internal/store/db"
)

const (
	// maxBatchLines bounds one batch from an agent; the rest are dropped.
	maxBatchLines = 2000
	// defaultLogRate is how many lines per second one host may add, unless configured.
	defaultLogRate = 3000
)

// bucket is a token bucket measured in lines.
type bucket struct {
	tokens float64
	last   time.Time
}

// take removes up to n tokens and returns how many it removed.
func (b *bucket) take(n int, now time.Time, rate float64) int {
	if b.last.IsZero() {
		b.tokens = rate // a host may start with a second's worth
	} else {
		b.tokens = min(rate, b.tokens+now.Sub(b.last).Seconds()*rate)
	}
	b.last = now
	got := min(n, int(b.tokens))
	b.tokens -= float64(got)
	return got
}

func (g *Gateway) logRate() float64 {
	if g.Cfg.LogLinesPerSec > 0 {
		return float64(g.Cfg.LogLinesPerSec)
	}
	return defaultLogRate
}

// logBatch stores the lines an agent shipped. The agent is trusted to be its host and no further: the
// app must be a service environment with a port on this host, a host may add only so many lines a
// second, and a batch only so many lines. What does not fit is dropped, and said so in the log itself.
func (g *Gateway) logBatch(ctx context.Context, s *session, b *pb.LogBatch) {
	if g.Logs == nil {
		return
	}
	prefix, instance, ok := ParseApp(b.GetApp())
	if !ok {
		g.metrics.logLines.WithLabelValues("not_a_service").Add(float64(len(b.GetRecords())))
		return
	}
	inst := int32(instance) //nolint:gosec // at most 999
	se, err := g.Store.FindServiceEnvOnHost(ctx, db.FindServiceEnvOnHostParams{HostID: s.host.ID, Column2: prefix, Column3: inst})
	if err != nil {
		g.metrics.logLines.WithLabelValues("no_such_service").Add(float64(len(b.GetRecords())))
		return
	}
	recs := b.GetRecords()
	dropped := int(min(b.GetDropped(), 1<<24))
	if len(recs) > maxBatchLines {
		dropped += len(recs) - maxBatchLines
		recs = recs[:maxBatchLines]
	}
	now := g.now()
	allowed := s.logBucket.take(len(recs), now, g.logRate())
	if allowed < len(recs) {
		dropped += len(recs) - allowed
		g.metrics.logLines.WithLabelValues("rate_limited").Add(float64(len(recs) - allowed))
		recs = recs[:allowed]
	}
	lines := make([]logstore.Line, 0, len(recs)+1)
	var last time.Time
	for _, r := range recs {
		stream := logstore.Stdout
		if r.GetStream() == pb.LogChunk_STDERR {
			stream = logstore.Stderr
		}
		ts := time.Unix(0, r.GetTsUnixNanos()).UTC()
		last = ts
		lines = append(lines, logstore.Line{OrgID: se.OrgID, ServiceEnvID: se.ID, Instance: inst, Stream: stream, TS: ts, Text: r.GetLine()})
	}
	if dropped > 0 {
		if last.IsZero() {
			last = now
		}
		lines = append(lines, logstore.Line{OrgID: se.OrgID, ServiceEnvID: se.ID, Instance: inst, Stream: logstore.System, TS: last,
			Text: fmt.Sprintf("[transform] %d log lines were dropped here: the service wrote them faster than they can be kept", dropped)})
		g.metrics.logLines.WithLabelValues("dropped").Add(float64(dropped))
	}
	if len(lines) == 0 {
		return
	}
	stored, refused, err := g.Logs.Append(ctx, lines)
	if err != nil {
		g.Log.ErrorContext(ctx, "agent gateway: store runtime logs", "err", err, "host_id", s.host.ID.String())
		return
	}
	g.metrics.logLines.WithLabelValues("stored").Add(float64(stored))
	if refused > 0 {
		g.metrics.logLines.WithLabelValues("too_old").Add(float64(refused))
	}
}

func newLogLines() *prometheus.CounterVec {
	return prometheus.NewCounterVec(prometheus.CounterOpts{Name: "cp_runtime_log_lines_total", Help: "Log lines from agents, by what became of them."}, []string{"result"})
}
