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

// ExecDone ends a command run in a container: the agent's final answer.
type ExecDone struct {
	OK       bool
	ExitCode int32
	Code     string // the agent's error code, when not OK
	Message  string
}

// ExecEvent is one thing on an exec: output, or the end.
type ExecEvent struct {
	Output *pb.ExecOutput
	Done   *ExecDone
}

// ExecSession is a command running in a container on some host. Read C until it closes; Close
// when done early, which kills the command. Nothing that passes through it is stored or logged here.
type ExecSession struct {
	C      <-chan ExecEvent
	input  func(ctx context.Context, data []byte, eof bool) error
	resize func(ctx context.Context, cols, rows uint32) error
	close  func()
	once   sync.Once
}

// MaxExecInput is the most one Input call carries; larger writes are split by the caller.
const MaxExecInput = 64 << 10

// Input feeds the command's standard input, in order with earlier calls.
func (e *ExecSession) Input(ctx context.Context, data []byte, eof bool) error {
	return e.input(ctx, data, eof)
}

// Resize tells a command that has a terminal that the terminal changed size.
func (e *ExecSession) Resize(ctx context.Context, cols, rows uint32) error {
	return e.resize(ctx, cols, rows)
}

// Close kills the command (if it still runs) and frees the session here.
func (e *ExecSession) Close() { e.once.Do(e.close) }

type execSub struct {
	ch   chan ExecEvent
	done bool
}

const (
	execBuffer      = 256
	maxExecsPerHost = 64
)

// ErrNoExec is returned for a host whose agent cannot run commands in containers.
var ErrNoExec = errors.New("this host's agent cannot run commands in containers")

// OpenExec runs a command in a container on the host. It is live, not queued: the host must be
// connected now, and when its session is on another replica the traffic goes through that replica.
func (g *Gateway) OpenExec(ctx context.Context, hostID uuid.UUID, req *pb.ExecStart) (*ExecSession, error) {
	if s := g.local(hostID); s != nil {
		return s.openExec(ctx, req)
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
	return g.peerExecOpen(ctx, row.ReplicaAddr, hostID, req)
}

func (s *session) openExec(ctx context.Context, req *pb.ExecStart) (*ExecSession, error) {
	id := "e-" + uuid.NewString()
	sub := &execSub{ch: make(chan ExecEvent, execBuffer)}
	s.execMu.Lock()
	if len(s.execs) >= maxExecsPerHost {
		s.execMu.Unlock()
		return nil, errors.New("too many shells open on this host")
	}
	s.execs[id] = sub
	s.execMu.Unlock()
	msg := &pb.ControlMessage{RequestId: id, Payload: &pb.ControlMessage_ExecStart{ExecStart: req}}
	if err := s.sendDirect(ctx, msg); err != nil {
		s.dropExec(id)
		return nil, err
	}
	return &ExecSession{
		C: sub.ch,
		input: func(ctx context.Context, data []byte, eof bool) error {
			return s.sendDirect(ctx, &pb.ControlMessage{Payload: &pb.ControlMessage_ExecInput{
				ExecInput: &pb.ExecInput{TargetRequestId: id, Data: data, Eof: eof}}})
		},
		resize: func(ctx context.Context, cols, rows uint32) error {
			return s.sendDirect(ctx, &pb.ControlMessage{Payload: &pb.ControlMessage_ExecResize{
				ExecResize: &pb.ExecResize{TargetRequestId: id, Cols: cols, Rows: rows}}})
		},
		close: func() {
			if s.dropExec(id) {
				s.cancelExec(id)
			}
		},
	}, nil
}

func (s *session) cancelExec(id string) {
	bg, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	_ = s.sendDirect(bg, &pb.ControlMessage{
		RequestId: "x-" + uuid.NewString(),
		Payload:   &pb.ControlMessage_Cancel{Cancel: &pb.Cancel{TargetRequestId: id}},
	})
}

// dropExec unregisters a session and reports whether it was still registered.
func (s *session) dropExec(id string) bool {
	s.execMu.Lock()
	defer s.execMu.Unlock()
	sub, ok := s.execs[id]
	if !ok {
		return false
	}
	delete(s.execs, id)
	if !sub.done {
		sub.done = true
		close(sub.ch)
	}
	return true
}

// routeExec delivers output to its session. A reader that cannot keep up loses the session: the
// command is killed rather than output being dropped from the middle of it.
func (s *session) routeExec(id string, o *pb.ExecOutput) {
	s.execMu.Lock()
	sub := s.execs[id]
	s.execMu.Unlock()
	if sub == nil {
		return
	}
	select {
	case sub.ch <- ExecEvent{Output: o}:
	default:
		if s.dropExec(id) {
			go s.cancelExec(id)
		}
	}
}

// finishExec ends a session with the agent's final answer. It reports whether id was an exec.
func (s *session) finishExec(id string, d ExecDone) bool {
	s.execMu.Lock()
	sub, ok := s.execs[id]
	if ok {
		delete(s.execs, id)
	}
	s.execMu.Unlock()
	if !ok {
		return false
	}
	if !sub.done {
		sub.done = true
		select {
		case sub.ch <- ExecEvent{Done: &d}:
		default: // the reader is hopelessly behind
		}
		close(sub.ch)
	}
	return true
}

// closeExecs ends every session when the host's connection does.
func (s *session) closeExecs() {
	s.execMu.Lock()
	subs := s.execs
	s.execs = map[string]*execSub{}
	s.execMu.Unlock()
	for _, sub := range subs {
		if !sub.done {
			sub.done = true
			select {
			case sub.ch <- ExecEvent{Done: &ExecDone{Code: "DISCONNECTED", Message: "the host disconnected"}}:
			default:
			}
			close(sub.ch)
		}
	}
}
