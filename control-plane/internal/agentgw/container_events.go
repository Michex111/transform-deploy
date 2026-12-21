package agentgw

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"

	pb "transform-deploy/control-plane/gen/deployer/v1"
	"transform-deploy/control-plane/internal/events"
	"transform-deploy/control-plane/internal/store/db"
)

const (
	maxTrackedEvents = 1024
	maxSuppressed    = 1 << 20
)

// eventGate is when an event of one kind for one service environment was last recorded on this
// session, and how many were left out since.
type eventGate struct {
	last       time.Time
	suppressed uint32
}

type eventKey struct {
	serviceEnv uuid.UUID
	kind       events.Kind
	instance   int
}

// containerEventKinds maps what the agent reports to the timeline.
var containerEventKinds = map[pb.ContainerEvent_Kind]events.Kind{
	pb.ContainerEvent_CRASHED:   events.InstanceCrashed,
	pb.ContainerEvent_OOM:       events.InstanceOOM,
	pb.ContainerEvent_RESTARTED: events.InstanceRestarted,
	pb.ContainerEvent_UNHEALTHY: events.InstanceUnhealthy,
}

// containerEvent records something that happened to a container on this host: a crash, an
// out-of-memory kill, a restart, a failing health check. The agent is trusted to be its host and
// no further, so the app it names must be one this host holds a port for, a flood from a crash loop
// is cut to one event per kind per EventGap, and only bounded numbers and fixed sentences reach the
// timeline (never text from the container).
func (g *Gateway) containerEvent(ctx context.Context, s *session, ev *pb.ContainerEvent) {
	kind, ok := containerEventKinds[ev.GetKind()]
	if !ok {
		g.metrics.containerEvents.WithLabelValues("unknown_kind").Inc()
		return
	}
	if hex, ok := ParseSandboxApp(ev.GetApp()); ok {
		g.sandboxEvent(ctx, s, hex, kind, ev.GetExitCode())
		return
	}
	prefix, instance, ok := ParseApp(ev.GetApp())
	if !ok {
		g.metrics.containerEvents.WithLabelValues("not_a_service").Inc()
		return
	}
	se, err := g.Store.FindServiceEnvOnHost(ctx, db.FindServiceEnvOnHostParams{HostID: s.host.ID, Column2: prefix, Column3: int32(instance)}) //nolint:gosec // at most 999
	if err != nil {
		// Normal after a service is moved or removed while its old container is still dying.
		g.metrics.containerEvents.WithLabelValues("no_such_service").Inc()
		return
	}

	now := g.now()
	key := eventKey{se.ID, kind, instance}
	gate, seen := s.eventGates[key]
	extra := min(ev.GetSuppressed(), maxSuppressed)
	if seen && now.Sub(gate.last) < g.Cfg.EventGap {
		gate.suppressed = min(gate.suppressed+1+extra, maxSuppressed)
		s.eventGates[key] = gate
		g.metrics.containerEvents.WithLabelValues("rate_limited").Inc()
		return
	}
	if len(s.eventGates) >= maxTrackedEvents {
		s.eventGates = map[eventKey]eventGate{}
	}
	s.eventGates[key] = eventGate{last: now}

	payload := map[string]any{"message": containerEventMessage(kind, ev.GetExitCode()), "container_id": clip(ev.GetContainerId(), 12)}
	if kind == events.InstanceCrashed && ev.GetExitCode() >= 0 {
		payload["exit_code"] = ev.GetExitCode()
	}
	if instance > 0 {
		payload["instance"] = instance
	}
	if n := gate.suppressed + extra; n > 0 {
		payload["suppressed"] = n
	}
	if _, err := events.Record(ctx, g.Store, events.Event{
		OrgID: se.OrgID, ProjectID: se.ProjectID, ServiceEnvID: se.ID, Kind: kind, Actor: events.System, Payload: payload,
	}); err != nil {
		g.Log.ErrorContext(ctx, "agent gateway: record container event", "err", err, "kind", string(kind))
		return
	}
	g.metrics.containerEvents.WithLabelValues(string(kind)).Inc()
}

func containerEventMessage(kind events.Kind, exitCode int32) string {
	switch kind {
	case events.InstanceCrashed:
		if exitCode >= 0 {
			return fmt.Sprintf("the process exited with code %d", exitCode)
		}
		return "the process exited"
	case events.InstanceOOM:
		return "killed for using more memory than its limit"
	case events.InstanceRestarted:
		return "the container was started again"
	default:
		return "the health check is failing"
	}
}

// sandboxEvent writes what happened to a sandbox's container into the sandbox's log, as a fixed sentence.
func (g *Gateway) sandboxEvent(ctx context.Context, s *session, hex string, kind events.Kind, exitCode int32) {
	// A crash loop is one line per kind per EventGap, as for a service.
	id, _ := uuid.Parse(hex)
	key, now := eventKey{id, kind, 0}, g.now()
	if gate, seen := s.eventGates[key]; seen && now.Sub(gate.last) < g.Cfg.EventGap {
		g.metrics.containerEvents.WithLabelValues("rate_limited").Inc()
		return
	}
	if len(s.eventGates) >= maxTrackedEvents {
		s.eventGates = map[eventKey]eventGate{}
	}
	s.eventGates[key] = eventGate{last: now}
	err := g.Store.InsertSandboxLogOnHost(ctx, db.InsertSandboxLogOnHostParams{
		HostID: uuid.NullUUID{UUID: s.host.ID, Valid: true}, Column2: hex, Stream: "stderr", Text: "The sandbox's container: " + containerEventMessage(kind, exitCode) + ".",
	})
	if err != nil {
		g.Log.ErrorContext(ctx, "agent gateway: record sandbox event", "err", err)
		return
	}
	g.metrics.containerEvents.WithLabelValues("sandbox").Inc()
}
