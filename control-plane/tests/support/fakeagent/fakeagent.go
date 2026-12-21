// Package fakeagent is a scriptable host agent for tests: it speaks the real
// protocol over real mutual TLS, so tests can play both well-behaved and hostile agents.
package fakeagent

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/metadata"

	pb "transform-deploy/control-plane/gen/deployer/v1"
)

// Creds is a client certificate bundle.
type Creds struct {
	CertPEM, KeyPEM, CAPEM []byte
}

// Agent is one connection to the gateway.
type Agent struct {
	t      testing.TB
	conn   *grpc.ClientConn
	stream pb.ControlPlane_SessionClient
	cancel context.CancelFunc
	in     chan result
}

type result struct {
	msg *pb.ControlMessage
	err error
}

// Dial connects and sends hello (nil sends none). The connection itself succeeds
// whenever the TLS handshake does; refusals arrive as errors from Next.
func Dial(t testing.TB, addr string, c Creds, hello *pb.Hello) *Agent {
	t.Helper()
	cert, err := tls.X509KeyPair(c.CertPEM, c.KeyPEM)
	if err != nil {
		t.Fatalf("agent key pair: %v", err)
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(c.CAPEM) {
		t.Fatal("bad CA PEM")
	}
	tc := credentials.NewTLS(&tls.Config{Certificates: []tls.Certificate{cert}, RootCAs: pool, ServerName: "localhost", MinVersion: tls.VersionTLS13})
	conn, err := grpc.NewClient(addr, grpc.WithTransportCredentials(tc))
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	a := &Agent{t: t, conn: conn, cancel: cancel, in: make(chan result, 256)}
	t.Cleanup(a.Close)
	stream, err := pb.NewControlPlaneClient(conn).Session(ctx)
	if err != nil {
		// A refused handshake surfaces here; tests see it as the stream's first error.
		a.in <- result{nil, err}
		a.stream = failedStream{err}
		return a
	}
	a.stream = stream
	go func() {
		for {
			m, err := stream.Recv()
			a.in <- result{m, err}
			if err != nil {
				return
			}
		}
	}()
	if hello != nil {
		a.Send(&pb.AgentMessage{Payload: &pb.AgentMessage_Hello{Hello: hello}})
	}
	return a
}

// Capabilities is what the real agent advertises, so tests place work on hosts the way production does.
func Capabilities() []string {
	return []string{"container", "logs", "static_site", "metrics", "command", "container_events", "exec", "exec_env", "volumes", "sleep", "sandbox", "snapshot"}
}

// Hello builds a Hello for an agent id.
func Hello(agentID string, apps ...*pb.ManagedApp) *pb.Hello {
	return &pb.Hello{AgentId: agentID, AgentVersion: "fake-1", Hostname: "fakehost", Capabilities: Capabilities(), Apps: apps}
}

// Send writes a message; it fails the test on a transport error.
func (a *Agent) Send(m *pb.AgentMessage) {
	a.t.Helper()
	if err := a.stream.Send(m); err != nil && !errors.Is(err, io.EOF) {
		a.t.Fatalf("send: %v", err)
	}
}

// TrySend is Send that reports the error.
func (a *Agent) TrySend(m *pb.AgentMessage) error { return a.stream.Send(m) }

// Next returns the next message from the control plane, or the stream's error.
func (a *Agent) Next(timeout time.Duration) (*pb.ControlMessage, error) {
	select {
	case r := <-a.in:
		return r.msg, r.err
	case <-time.After(timeout):
		return nil, context.DeadlineExceeded
	}
}

// MustNext is Next that fails the test on any error.
func (a *Agent) MustNext(timeout time.Duration) *pb.ControlMessage {
	a.t.Helper()
	m, err := a.Next(timeout)
	if err != nil {
		a.t.Fatalf("waiting for a message: %v", err)
	}
	return m
}

// WaitAck waits for the Ack that follows an accepted Hello.
func (a *Agent) WaitAck() error {
	m, err := a.Next(10 * time.Second)
	if err != nil {
		return err
	}
	if m.GetAck() == nil {
		a.t.Fatalf("expected Ack, got %v", m)
	}
	return nil
}

// Command waits for a command (skipping nothing: the next message must be one).
func (a *Agent) Command(timeout time.Duration) *pb.ControlMessage {
	a.t.Helper()
	return a.MustNext(timeout)
}

// Reply sends an agent message for a request.
func (a *Agent) Reply(requestID string, p any) {
	a.t.Helper()
	m := &pb.AgentMessage{RequestId: requestID}
	switch v := p.(type) {
	case *pb.CommandAccepted:
		m.Payload = &pb.AgentMessage_Accepted{Accepted: v}
	case *pb.Progress:
		m.Payload = &pb.AgentMessage_Progress{Progress: v}
	case *pb.CommandResult:
		m.Payload = &pb.AgentMessage_Result{Result: v}
	case *pb.CommandError:
		m.Payload = &pb.AgentMessage_Error{Error: v}
	case *pb.LogChunk:
		m.Payload = &pb.AgentMessage_LogChunk{LogChunk: v}
	case *pb.Heartbeat:
		m.Payload = &pb.AgentMessage_Heartbeat{Heartbeat: v}
	case *pb.Metrics:
		m.Payload = &pb.AgentMessage_Metrics{Metrics: v}
	case *pb.LogBatch:
		m.Payload = &pb.AgentMessage_LogBatch{LogBatch: v}
	case *pb.ContainerEvent:
		m.Payload = &pb.AgentMessage_ContainerEvent{ContainerEvent: v}
	case *pb.ExecOutput:
		m.Payload = &pb.AgentMessage_ExecOutput{ExecOutput: v}
	default:
		a.t.Fatalf("unsupported reply %T", p)
	}
	a.Send(m)
}

// Closed reports whether the stream has ended, and with what.
func (a *Agent) Closed(timeout time.Duration) (error, bool) {
	deadline := time.After(timeout)
	for {
		select {
		case r := <-a.in:
			if r.err != nil {
				return r.err, true
			}
		case <-deadline:
			return nil, false
		}
	}
}

// Close hangs up.
func (a *Agent) Close() {
	a.cancel()
	_ = a.conn.Close()
}

type failedStream struct{ err error }

func (f failedStream) Send(*pb.AgentMessage) error       { return f.err }
func (f failedStream) Recv() (*pb.ControlMessage, error) { return nil, f.err }
func (f failedStream) Header() (metadata.MD, error)      { return nil, f.err }
func (f failedStream) Trailer() metadata.MD              { return nil }
func (f failedStream) CloseSend() error                  { return nil }
func (f failedStream) Context() context.Context          { return context.Background() }
func (f failedStream) SendMsg(any) error                 { return f.err }
func (f failedStream) RecvMsg(any) error                 { return f.err }
