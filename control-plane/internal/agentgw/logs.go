package agentgw

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/google/uuid"

	pb "transform-deploy/control-plane/gen/deployer/v1"
	"transform-deploy/control-plane/internal/store"
)

// LogDone ends a log stream: the agent's final answer.
type LogDone struct {
	OK      bool
	Summary string
	Code    string // the agent's error code, when not OK
	Message string
}

// LogEvent is one thing on a log stream: a chunk, or the end.
type LogEvent struct {
	Chunk *pb.LogChunk
	Done  *LogDone
}

// LogStream is a live log request. Read C until it closes; Close when done early.
type LogStream struct {
	C     <-chan LogEvent
	close func()
	once  sync.Once
}

// Close stops the stream on the agent and frees it here.
func (l *LogStream) Close() { l.once.Do(l.close) }

type logSub struct {
	ch   chan LogEvent
	done bool
}

const logBuffer = 256

// OpenLogs asks the host's agent for a container's logs. Logs are not queued:
// the host must be connected now. The agent masks secret values before they leave it.
func (g *Gateway) OpenLogs(ctx context.Context, hostID uuid.UUID, req *pb.StreamLogs) (*LogStream, error) {
	if s := g.local(hostID); s != nil {
		return s.openLogs(ctx, req)
	}
	row, err := g.Store.GetAgentSession(ctx, hostID)
	if err != nil {
		if errors.Is(store.NotFound(err), store.ErrNotFound) {
			return nil, ErrHostOffline
		}
		return nil, err
	}
	if !g.isPeer(row.ReplicaAddr) {
		return nil, ErrHostOffline
	}
	return g.peerLogs(ctx, row.ReplicaAddr, hostID, req)
}

func (s *session) openLogs(ctx context.Context, req *pb.StreamLogs) (*LogStream, error) {
	id := "l-" + uuid.NewString()
	sub := &logSub{ch: make(chan LogEvent, logBuffer)}
	s.logMu.Lock()
	if len(s.logs) >= 32 {
		s.logMu.Unlock()
		return nil, errors.New("too many log streams open for this host")
	}
	s.logs[id] = sub
	s.logMu.Unlock()
	msg := &pb.ControlMessage{RequestId: id, Payload: &pb.ControlMessage_StreamLogs{StreamLogs: req}}
	if err := s.sendDirect(ctx, msg); err != nil {
		s.dropLog(id)
		return nil, err
	}
	return &LogStream{C: sub.ch, close: func() {
		if s.dropLog(id) {
			bg, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			_ = s.sendDirect(bg, &pb.ControlMessage{
				RequestId: "x-" + uuid.NewString(),
				Payload:   &pb.ControlMessage_Cancel{Cancel: &pb.Cancel{TargetRequestId: id}},
			})
		}
	}}, nil
}

// dropLog unregisters a stream and reports whether it was still registered.
func (s *session) dropLog(id string) bool {
	s.logMu.Lock()
	defer s.logMu.Unlock()
	sub, ok := s.logs[id]
	if !ok {
		return false
	}
	delete(s.logs, id)
	if !sub.done {
		sub.done = true
		close(sub.ch)
	}
	return true
}

// routeLog delivers a chunk to its stream. A reader that cannot keep up loses the stream.
func (s *session) routeLog(id string, c *pb.LogChunk) {
	s.logMu.Lock()
	sub := s.logs[id]
	s.logMu.Unlock()
	if sub == nil {
		return
	}
	select {
	case sub.ch <- LogEvent{Chunk: c}:
	default:
		if s.dropLog(id) {
			go func() {
				bg, cancel := context.WithTimeout(context.Background(), time.Second)
				defer cancel()
				_ = s.sendDirect(bg, &pb.ControlMessage{
					RequestId: "x-" + uuid.NewString(),
					Payload:   &pb.ControlMessage_Cancel{Cancel: &pb.Cancel{TargetRequestId: id}},
				})
			}()
		}
	}
}

// finishLog ends a stream with the agent's final answer. It reports whether id was a log stream.
func (s *session) finishLog(id string, d LogDone) bool {
	s.logMu.Lock()
	sub, ok := s.logs[id]
	if ok {
		delete(s.logs, id)
	}
	s.logMu.Unlock()
	if !ok {
		return false
	}
	if !sub.done {
		sub.done = true
		select {
		case sub.ch <- LogEvent{Done: &d}:
		default: // a full buffer: the reader is gone or hopelessly behind
		}
		close(sub.ch)
	}
	return true
}

// closeLogs ends every stream when the session does.
func (s *session) closeLogs() {
	s.logMu.Lock()
	subs := s.logs
	s.logs = map[string]*logSub{}
	s.logMu.Unlock()
	for _, sub := range subs {
		if !sub.done {
			sub.done = true
			select {
			case sub.ch <- LogEvent{Done: &LogDone{Code: "DISCONNECTED", Message: "the host disconnected"}}:
			default:
			}
			close(sub.ch)
		}
	}
}
