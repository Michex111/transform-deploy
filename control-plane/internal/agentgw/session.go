package agentgw

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"time"

	"github.com/google/uuid"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	pb "transform-deploy/control-plane/gen/deployer/v1"
	"transform-deploy/control-plane/internal/store"
	"transform-deploy/control-plane/internal/store/db"
)

// session is one live agent connection held by this replica.
type session struct {
	id     uuid.UUID
	host   db.Host
	cancel context.CancelCauseFunc

	wake   chan struct{}           // something may be waiting in the outbox
	direct chan *pb.ControlMessage // messages that are not outbox commands (cancels, log requests)

	firstDelivery bool // the next delivery also resends commands already marked sent

	logMu sync.Mutex
	logs  map[string]*logSub

	execMu sync.Mutex
	execs  map[string]*execSub

	lastMetrics  time.Time
	eventGates   map[eventKey]eventGate
	logBucket    bucket
	lastProgress time.Time
}

func newSession(h db.Host, cancel context.CancelCauseFunc) *session {
	return &session{
		id: uuid.New(), host: h, cancel: cancel,
		wake: make(chan struct{}, 1), direct: make(chan *pb.ControlMessage, 64), logs: map[string]*logSub{}, execs: map[string]*execSub{}, eventGates: map[eventKey]eventGate{},
	}
}

func (s *session) poke() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

func (s *session) sendDirect(ctx context.Context, m *pb.ControlMessage) error {
	select {
	case s.direct <- m:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(5 * time.Second):
		return errors.New("host is not accepting messages")
	}
}

type sender interface {
	Send(*pb.ControlMessage) error
}

// serve is the session's single goroutine: it reads from the agent, delivers
// commands, and is the only writer to the stream.
func (g *Gateway) serve(ctx context.Context, s *session, stream interface {
	sender
	Recv() (*pb.AgentMessage, error)
}) error {
	recv := make(chan recvResult)
	go func() {
		for {
			m, err := stream.Recv()
			select {
			case recv <- recvResult{m, err}:
			case <-ctx.Done():
				return
			}
			if err != nil {
				return
			}
		}
	}()
	silence := time.NewTimer(g.Cfg.HeartbeatTimeout)
	defer silence.Stop()
	tick := time.NewTicker(sweepEvery)
	defer tick.Stop()

	s.poke() // deliver whatever is waiting
	for {
		select {
		case <-ctx.Done():
			return context.Cause(ctx)
		case r := <-recv:
			if r.err != nil {
				return r.err
			}
			if !silence.Stop() {
				select {
				case <-silence.C:
				default:
				}
			}
			silence.Reset(g.Cfg.HeartbeatTimeout)
			g.handle(ctx, s, r.msg)
		case <-silence.C:
			return status.Error(codes.DeadlineExceeded, "no message from the agent within the heartbeat timeout")
		case <-s.wake:
			if err := g.deliver(ctx, s, stream); err != nil {
				return err
			}
		case m := <-s.direct:
			if err := stream.Send(m); err != nil {
				return err
			}
		case <-tick.C:
			n, err := g.Store.TouchAgentSession(ctx, db.TouchAgentSessionParams{HostID: s.host.ID, SessionID: s.id})
			if err != nil {
				g.Log.ErrorContext(ctx, "agent gateway: touch session", "err", err)
			} else if n == 0 {
				return errSuperseded // another connection took over, or the janitor reaped us
			}
			if err := g.deliver(ctx, s, stream); err != nil {
				return err
			}
		}
	}
}

// deliver sends what the outbox holds for this host. After a (re)connect it
// resends commands already marked sent: the agent forgets what it was told
// when a stream ends.
func (g *Gateway) deliver(ctx context.Context, s *session, stream sender) error {
	var rows []db.AgentCommand
	var err error
	if s.firstDelivery {
		rows, err = g.Store.Redeliver(ctx, s.host.ID)
		s.firstDelivery = false
	} else {
		rows, err = g.Store.DeliverPending(ctx, s.host.ID)
	}
	if err != nil {
		g.Log.ErrorContext(ctx, "agent gateway: claim commands", "err", err)
		return nil // try again on the next tick
	}
	for i, c := range rows {
		raw, err := g.sealer().DecryptBytes(c.Payload, []byte(c.RequestID))
		if err != nil {
			g.failUndeliverable(ctx, c, "payload could not be opened")
			continue
		}
		var msg pb.ControlMessage
		if err := proto.Unmarshal(raw, &msg); err != nil {
			g.failUndeliverable(ctx, c, "payload could not be read")
			continue
		}
		if err := stream.Send(&msg); err != nil {
			// The rest stay 'sent' and go again after the reconnect.
			_ = i
			return err
		}
	}
	return nil
}

func (g *Gateway) failUndeliverable(ctx context.Context, c db.AgentCommand, why string) {
	errJSON, _ := json.Marshal(map[string]string{"code": "UNDELIVERABLE", "message": why})
	done, err := g.Store.CompleteCommand(ctx, db.CompleteCommandParams{
		HostID: c.HostID, RequestID: c.RequestID, Status: "failed", Error: errJSON})
	if err != nil {
		g.Log.ErrorContext(ctx, "agent gateway: fail undeliverable command", "err", err)
		return
	}
	g.metrics.finished.WithLabelValues(done.Kind, "failed").Inc()
	g.notifyCommand(ctx, done)
}

// handle processes one message from the agent.
func (g *Gateway) handle(ctx context.Context, s *session, m *pb.AgentMessage) {
	switch p := m.GetPayload().(type) {
	case *pb.AgentMessage_Heartbeat:
		g.metrics.messages.WithLabelValues("heartbeat").Inc()
		_ = g.Store.TouchHostSeen(ctx, s.host.ID)
	case *pb.AgentMessage_Accepted:
		g.metrics.messages.WithLabelValues("accepted").Inc()
		if c, err := g.Store.MarkCommandAccepted(ctx, db.MarkCommandAcceptedParams{HostID: s.host.ID, RequestID: m.GetRequestId()}); err == nil {
			g.notifyCommand(ctx, c)
		}
	case *pb.AgentMessage_Progress:
		g.metrics.messages.WithLabelValues("progress").Inc()
		g.progress(ctx, s, m.GetRequestId(), p.Progress)
	case *pb.AgentMessage_Result:
		g.metrics.messages.WithLabelValues("result").Inc()
		if s.finishLog(m.GetRequestId(), LogDone{OK: true, Summary: clip(p.Result.GetSummary(), 500)}) {
			return
		}
		if s.finishExec(m.GetRequestId(), ExecDone{OK: true, ExitCode: p.Result.GetExec().GetExitCode(), Message: clip(p.Result.GetSummary(), 200)}) {
			return
		}
		g.complete(ctx, s, m.GetRequestId(), "succeeded", resultJSON(p.Result), nil)
	case *pb.AgentMessage_Error:
		g.metrics.messages.WithLabelValues("error").Inc()
		e := errorJSON(p.Error)
		if s.finishLog(m.GetRequestId(), LogDone{Code: p.Error.GetCode().String(), Message: clip(p.Error.GetMessage(), 500)}) {
			return
		}
		if s.finishExec(m.GetRequestId(), ExecDone{Code: p.Error.GetCode().String(), Message: clip(p.Error.GetMessage(), 300)}) {
			return
		}
		state := "failed"
		if p.Error.GetCode() == pb.ErrorCode_CANCELLED {
			state = "canceled"
		}
		g.complete(ctx, s, m.GetRequestId(), state, nil, e)
	case *pb.AgentMessage_LogChunk:
		g.metrics.messages.WithLabelValues("log_chunk").Inc()
		s.routeLog(m.GetRequestId(), p.LogChunk)
	case *pb.AgentMessage_ExecOutput:
		g.metrics.messages.WithLabelValues("exec_output").Inc()
		s.routeExec(m.GetRequestId(), p.ExecOutput)
	case *pb.AgentMessage_Metrics:
		g.metrics.messages.WithLabelValues("metrics").Inc()
		g.ingestMetrics(ctx, s, p.Metrics)
	case *pb.AgentMessage_LogBatch:
		g.metrics.messages.WithLabelValues("log_batch").Inc()
		g.logBatch(ctx, s, p.LogBatch)
	case *pb.AgentMessage_ContainerEvent:
		g.metrics.messages.WithLabelValues("container_event").Inc()
		g.containerEvent(ctx, s, p.ContainerEvent)
	case *pb.AgentMessage_Hello:
		g.Log.WarnContext(ctx, "agent gateway: second Hello ignored", "host_id", s.host.ID.String())
	default:
		g.Log.WarnContext(ctx, "agent gateway: empty message ignored", "host_id", s.host.ID.String())
	}
}

// progress records the latest progress of a command. Progress is for people
// watching, so a chatty agent is simply sampled.
func (g *Gateway) progress(ctx context.Context, s *session, id string, p *pb.Progress) {
	now := g.now()
	if now.Sub(s.lastProgress) < 200*time.Millisecond {
		return
	}
	s.lastProgress = now
	raw, _ := json.Marshal(map[string]string{"phase": clip(p.GetPhase(), 40), "detail": clip(p.GetDetail(), 500)})
	if c, err := g.Store.SetCommandProgress(ctx, db.SetCommandProgressParams{HostID: s.host.ID, RequestID: id, Progress: raw}); err == nil {
		g.notifyCommand(ctx, c)
	}
}

func (g *Gateway) complete(ctx context.Context, s *session, id, state string, result, errJSON []byte) {
	c, err := g.Store.CompleteCommand(ctx, db.CompleteCommandParams{
		HostID: s.host.ID, RequestID: id, Status: state, Result: result, Error: errJSON})
	if err != nil {
		if !errors.Is(store.NotFound(err), store.ErrNotFound) {
			g.Log.ErrorContext(ctx, "agent gateway: complete command", "err", err)
		}
		// Not ours or already finished: a Cancel's own reply, a duplicate, or a stray id. Nothing to do.
		return
	}
	g.metrics.finished.WithLabelValues(c.Kind, state).Inc()
	g.notifyCommand(ctx, c)
}

func resultJSON(r *pb.CommandResult) []byte {
	out := map[string]any{"summary": clip(r.GetSummary(), 1000)}
	switch d := r.GetDetail().(type) {
	case *pb.CommandResult_Deploy:
		out["deploy"] = map[string]string{"container_id": clip(d.Deploy.GetContainerId(), 100), "image": clip(d.Deploy.GetImage(), 500)}
	case *pb.CommandResult_Status:
		out["status"] = map[string]any{
			"exists": d.Status.GetExists(), "state": clip(d.Status.GetState(), 50),
			"image": clip(d.Status.GetImage(), 500), "container_id": clip(d.Status.GetContainerId(), 100),
		}
	case *pb.CommandResult_StaticSite:
		out["static_site"] = map[string]uint32{"uploaded": d.StaticSite.GetUploaded(), "deleted": d.StaticSite.GetDeleted(), "unchanged": d.StaticSite.GetUnchanged()}
	case *pb.CommandResult_Wake:
		out["wake"] = map[string]uint32{"wake_ms": d.Wake.GetWakeMs()}
	case *pb.CommandResult_Snapshot:
		out["snapshot"] = map[string]any{"size_bytes": d.Snapshot.GetSizeBytes(), "digest": clip(d.Snapshot.GetDigest(), 100)}
	}
	b, _ := json.Marshal(out)
	return b
}

// errorJSON keeps the agent's explanation. Its detail (the last log lines after a
// failed health check) has secret values masked by the agent, and is bounded here.
func errorJSON(e *pb.CommandError) []byte {
	b, _ := json.Marshal(map[string]string{
		"code": e.GetCode().String(), "message": clip(e.GetMessage(), 1000), "detail": clip(e.GetDetail(), 16<<10),
	})
	return b
}
