package agentgw

import (
	"context"
	"crypto/x509"
	"errors"
	"io"
	"strings"
	"time"
	"transform-deploy/control-plane/internal/hostinfo"

	"github.com/google/uuid"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/peer"
	"google.golang.org/grpc/status"

	pb "transform-deploy/control-plane/gen/deployer/v1"
	"transform-deploy/control-plane/internal/pki"
	"transform-deploy/control-plane/internal/store"
	"transform-deploy/control-plane/internal/store/db"
)

var (
	errKicked     = errors.New("host disconnected by an operator")
	errShutdown   = errors.New("control plane shutting down")
	errSuperseded = errors.New("replaced by a newer connection from the same host")
)

type grpcServer struct {
	pb.UnimplementedControlPlaneServer
	g *Gateway
}

// peerCert returns the verified client certificate of the connection.
func peerCert(ctx context.Context) (*x509.Certificate, bool) {
	p, ok := peer.FromContext(ctx)
	if !ok {
		return nil, false
	}
	info, ok := p.AuthInfo.(credentials.TLSInfo)
	if !ok || len(info.State.VerifiedChains) == 0 || len(info.State.VerifiedChains[0]) == 0 {
		return nil, false
	}
	return info.State.VerifiedChains[0][0], true
}

type recvResult struct {
	msg *pb.AgentMessage
	err error
}

// Session is the whole life of one agent connection.
func (s *grpcServer) Session(stream pb.ControlPlane_SessionServer) error {
	g := s.g
	ctx, cancel := context.WithCancelCause(stream.Context())
	defer cancel(nil)

	cert, ok := peerCert(ctx)
	if !ok {
		return status.Error(codes.Unauthenticated, "a client certificate is required")
	}

	// The agent speaks first: its Hello says who it is and what it runs.
	first := make(chan recvResult, 1)
	go func() {
		m, err := stream.Recv()
		first <- recvResult{m, err}
	}()
	var hello *pb.Hello
	select {
	case r := <-first:
		if r.err != nil {
			return status.Error(codes.InvalidArgument, "expected Hello")
		}
		hello = r.msg.GetHello()
		if hello == nil {
			return status.Error(codes.InvalidArgument, "the first message must be Hello")
		}
	case <-time.After(g.helloTimeout()):
		return status.Error(codes.DeadlineExceeded, "no Hello")
	case <-ctx.Done():
		return ctx.Err()
	}

	host, err := g.admit(ctx, cert, hello)
	if err != nil {
		return err
	}
	sess := newSession(host, cancel)
	if err := g.attach(ctx, sess, hello); err != nil {
		g.Log.ErrorContext(ctx, "agent gateway: attach", "host_id", host.ID.String(), "err", err)
		return status.Error(codes.Unavailable, "try again")
	}
	reason := "closed by the agent"
	defer func() { g.detach(sess, reason) }()
	if err := stream.Send(&pb.ControlMessage{Payload: &pb.ControlMessage_Ack{Ack: &pb.Ack{}}}); err != nil {
		reason = "could not send Ack"
		return err
	}

	err = g.serve(ctx, sess, stream)
	switch {
	case err == nil || errors.Is(err, io.EOF):
		return nil
	case errors.Is(context.Cause(ctx), errKicked), errors.Is(context.Cause(ctx), errSuperseded), errors.Is(context.Cause(ctx), errShutdown):
		reason = context.Cause(ctx).Error()
		return status.Error(codes.Aborted, reason)
	}
	reason = err.Error()
	return err
}

// admit decides whether this certificate and Hello may become a session.
// Every refusal looks the same to the caller so enrolled names cannot be probed.
func (g *Gateway) admit(ctx context.Context, cert *x509.Certificate, hello *pb.Hello) (db.Host, error) {
	deny := status.Error(codes.PermissionDenied, "this host is not enrolled, or its certificate is no longer valid")
	cn := cert.Subject.CommonName
	if !pki.AgentIDPattern.MatchString(cn) || hello.GetAgentId() != cn {
		g.Log.WarnContext(ctx, "agent gateway: refused (agent id does not match certificate)")
		return db.Host{}, deny
	}
	host, err := g.Store.GetHostByAgentID(ctx, cn)
	if err != nil {
		if errors.Is(store.NotFound(err), store.ErrNotFound) {
			g.Log.WarnContext(ctx, "agent gateway: refused (not enrolled)", "agent_id", cn)
			return db.Host{}, deny
		}
		g.Log.ErrorContext(ctx, "agent gateway: host lookup", "err", err)
		return db.Host{}, status.Error(codes.Unavailable, "try again")
	}
	if host.Status == "disabled" {
		g.Log.WarnContext(ctx, "agent gateway: refused (disabled)", "host_id", host.ID.String())
		return db.Host{}, deny
	}
	// Only the certificate this host was last issued works: enrolling again revokes the old one.
	if host.CertFingerprint == nil || *host.CertFingerprint != pki.Fingerprint(cert.Raw) {
		g.Log.WarnContext(ctx, "agent gateway: refused (certificate is not the one issued)", "host_id", host.ID.String())
		return db.Host{}, deny
	}
	return host, nil
}

// attach makes sess the host's session: records it, replaces any older one,
// interrupts what the old connection was running, and stores the Hello.
func (g *Gateway) attach(ctx context.Context, sess *session, hello *pb.Hello) error {
	host := sess.host
	version := clip(hello.GetAgentVersion(), 64)

	var prevReplica string
	var prevSession uuid.UUID
	err := g.Store.WithTx(ctx, func(q *db.Queries) error {
		if prev, err := q.LockAgentSession(ctx, host.ID); err == nil {
			prevReplica, prevSession = prev.ReplicaAddr, prev.SessionID
		} else if !errors.Is(store.NotFound(err), store.ErrNotFound) {
			return err
		}
		return q.UpsertAgentSession(ctx, db.UpsertAgentSessionParams{
			HostID: host.ID, SessionID: sess.id, ReplicaAddr: g.replicaAddr(), AgentVersion: version})
	})
	if err != nil {
		return err
	}
	g.mu.Lock()
	old := g.sessions[host.ID]
	g.sessions[host.ID] = sess
	g.mu.Unlock()
	if old != nil {
		old.cancel(errSuperseded)
	} else if prevSession != uuid.Nil && prevReplica != "" && prevReplica != g.replicaAddr() {
		// Held by another replica: it notices on its next heartbeat write, but tell it now.
		go func() {
			bg, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			defer cancel()
			_ = g.peerPost(bg, prevReplica, "/internal/v1/kick", peerRequest{HostID: host.ID})
		}()
	}

	caps := make([]string, 0, len(hello.GetCapabilities()))
	for _, c := range hello.GetCapabilities() {
		if len(caps) < maxCapabilities {
			caps = append(caps, clip(c, 32))
		}
	}
	if err := g.Store.MarkHostOnline(ctx, db.MarkHostOnlineParams{
		ID: host.ID, AgentVersion: version, Hostname: clip(hello.GetHostname(), 253), Capabilities: caps}); err != nil {
		return err
	}
	g.applyHostReport(ctx, host.ID, hello.GetHost())
	// Anything the previous connection was running was cancelled by the agent when it ended.
	g.interrupt(ctx, host.ID)
	apps := cleanApps(hello.GetApps())
	if err := g.storeApps(ctx, host.ID, apps); err != nil {
		return err
	}
	g.event(ctx, host.ID, "connected", map[string]any{"agent_version": version, "apps": len(apps)})
	g.reconcile(ctx, host.ID, apps)
	sess.firstDelivery = true
	g.metrics.connected.Inc()
	return nil
}

// detach ends sess: it leaves the registry, and if it was still the host's
// session the host goes offline and its running commands are interrupted.
func (g *Gateway) detach(sess *session, reason string) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	host := sess.host.ID
	g.mu.Lock()
	if g.sessions[host] == sess {
		delete(g.sessions, host)
	}
	g.mu.Unlock()
	g.metrics.connected.Dec()
	sess.closeLogs()
	sess.closeExecs()

	n, err := g.Store.DeleteAgentSession(ctx, db.DeleteAgentSessionParams{HostID: host, SessionID: sess.id})
	if err != nil {
		g.Log.ErrorContext(ctx, "agent gateway: delete session", "err", err)
		return // the janitor finishes the job
	}
	if n == 0 {
		return // replaced: the newer session owns the host and already interrupted the old commands
	}
	_ = g.Store.MarkHostOffline(ctx, host)
	g.interrupt(ctx, host)
	g.event(ctx, host, "disconnected", map[string]any{"reason": clip(reason, 200)})
}

func (g *Gateway) helloTimeout() time.Duration {
	if g.Cfg.HelloTimeout > 0 {
		return g.Cfg.HelloTimeout
	}
	return defaultHello
}

func (g *Gateway) replicaAddr() string {
	if g.replica != "" {
		return g.replica
	}
	return "local:" + g.selfID
}

func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return strings.ToValidUTF8(s[:n], "")
}

// applyHostReport stores what the agent says about its machine. It never fails the connection: a
// host that cannot describe itself still runs what it is told to.
func (g *Gateway) applyHostReport(ctx context.Context, host uuid.UUID, h *pb.HostInfo) {
	r, dropped := hostinfo.Clean(h)
	if dropped {
		g.Log.WarnContext(ctx, "agent gateway: part of the host description was refused", "host_id", host.String())
	}
	p := db.ApplyHostReportParams{ID: host, Cpus: r.CPUs, MemTotal: r.MemTotal, PrivateIp: r.PrivateIP, Labels: r.Labels}
	if err := g.Store.ApplyHostReport(ctx, p); err != nil {
		g.Log.ErrorContext(ctx, "agent gateway: store the host description", "host_id", host.String(), "err", err)
	}
}

// maxCapabilities bounds what one agent may claim; there are 12 kinds today.
const maxCapabilities = 32
