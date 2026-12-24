package agentgw

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"regexp"
	"sync"
	"time"

	"github.com/google/uuid"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/keepalive"
	"google.golang.org/protobuf/proto"

	pb "transform-deploy/control-plane/gen/deployer/v1"
	"transform-deploy/control-plane/internal/auth"
	"transform-deploy/control-plane/internal/config"
	"transform-deploy/control-plane/internal/entitlements"
	"transform-deploy/control-plane/internal/logstore"
	"transform-deploy/control-plane/internal/metricstore"
	"transform-deploy/control-plane/internal/pki"
	"transform-deploy/control-plane/internal/store"
	"transform-deploy/control-plane/internal/store/db"
)

// Errors callers can act on.
var (
	ErrHostNotFound = errors.New("no such host")
	ErrHostDisabled = errors.New("host is disabled")
	ErrHostOffline  = errors.New("host is not connected")
	ErrBadCommand   = errors.New("not a command the outbox can carry")
)

var reCommandID = regexp.MustCompile(`^c-[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

const (
	maxCommandBytes = 512 << 10
	maxRecvBytes    = 4 << 20
	defaultHello    = 10 * time.Second
	sweepEvery      = 5 * time.Second
	metricsEvery    = 5 * time.Second // at most one stored metrics sample per host in this window
	metricsKeep     = 24 * time.Hour
)

// Observer hears about changes the rest of the control plane may react to. Calls
// happen after the change is committed, on the gateway's goroutines: keep them
// quick and never block.
type Observer interface {
	// CommandChanged reports a command's new state (accepted, progress, or terminal).
	CommandChanged(ctx context.Context, c db.AgentCommand)
	// HostEvent reports connect, disconnect and drift events.
	HostEvent(ctx context.Context, hostID uuid.UUID, kind string, detail map[string]any)
}

// Gateway serves agents and owns the command outbox.
type Gateway struct {
	Store *store.Store
	Log   *slog.Logger
	CA    *pki.CA
	Cfg   config.Gateway
	// Metrics stores what services use; nil drops it.
	Metrics *metricstore.Store
	// Logs stores the log lines agents ship; nil drops them.
	Logs *logstore.Store
	// Secret derives the key that seals command payloads at rest.
	Secret []byte
	Now    func() time.Time

	replica string // how other replicas reach this one; "" when running alone
	selfID  string

	mu        sync.Mutex
	sessions  map[uuid.UUID]*session
	observers []Observer
	// waiters are Await calls by request id, woken when the command changes on this replica.
	waiters  map[string][]chan struct{}
	peerHTTP *http.Client
	// peerExecs are sessions this replica opened for another one, by the id it was told.
	peerExecs map[string]*ExecSession

	grpcSrv  *grpc.Server
	grpcAddr string
	// PeerAddrBound is where the peer API is bound (useful with port 0).
	PeerAddrBound string
	peerSrv       *http.Server
	cancel        context.CancelFunc
	wg            sync.WaitGroup
	metrics       *gwMetrics
}

// New creates a gateway. Call Start to open its listeners.
func New(st *store.Store, log *slog.Logger, ca *pki.CA, cfg config.Gateway, secret []byte) *Gateway {
	g := &Gateway{
		Store: st, Log: log, CA: ca, Cfg: cfg, Secret: secret,
		sessions: map[uuid.UUID]*session{}, selfID: uuid.NewString(), peerExecs: map[string]*ExecSession{},
		peerHTTP: &http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
		metrics:  newMetrics(),
	}
	g.replica = cfg.PeerAdvertise
	return g
}

func (g *Gateway) now() time.Time {
	if g.Now != nil {
		return g.Now()
	}
	return time.Now()
}

// Observe registers an observer.
func (g *Gateway) Observe(o Observer) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.observers = append(g.observers, o)
}

func (g *Gateway) notifyCommand(ctx context.Context, c db.AgentCommand) {
	g.mu.Lock()
	obs := append([]Observer(nil), g.observers...)
	for _, ch := range g.waiters[c.RequestID] {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
	g.mu.Unlock()
	for _, o := range obs {
		o.CommandChanged(ctx, c)
	}
}

func (g *Gateway) notifyHost(ctx context.Context, hostID uuid.UUID, kind string, detail map[string]any) {
	g.mu.Lock()
	obs := append([]Observer(nil), g.observers...)
	g.mu.Unlock()
	for _, o := range obs {
		o.HostEvent(ctx, hostID, kind, detail)
	}
}

func (g *Gateway) sealer() auth.Sealer {
	return auth.Sealer{Secret: g.Secret, Purpose: "agent command payload"}
}

// Addr is where the gRPC listener is bound (useful with port 0). Empty before Start.
func (g *Gateway) Addr() string { return g.grpcAddr }

// Start opens the gRPC listener (and the peer API when configured) and the background loops.
// It returns once listening.
func (g *Gateway) Start(ctx context.Context) error {
	srvCert, err := tls.LoadX509KeyPair(g.caPath(pki.ServerCertFile), g.caPath(pki.ServerKeyFile))
	if err != nil {
		return fmt.Errorf("agent gateway server certificate (run `transform-cp ca init`): %w", err)
	}
	tlsCfg := &tls.Config{
		Certificates: []tls.Certificate{srvCert}, MinVersion: tls.VersionTLS13,
		ClientAuth: tls.RequireAndVerifyClientCert, ClientCAs: g.CA.Pool(),
	}
	g.grpcSrv = grpc.NewServer(
		grpc.Creds(credentials.NewTLS(tlsCfg)),
		grpc.MaxRecvMsgSize(maxRecvBytes),
		grpc.MaxConcurrentStreams(8),
		grpc.ConnectionTimeout(10*time.Second),
		grpc.KeepaliveEnforcementPolicy(keepalive.EnforcementPolicy{MinTime: 10 * time.Second, PermitWithoutStream: true}),
		grpc.KeepaliveParams(keepalive.ServerParameters{Time: 30 * time.Second, Timeout: 10 * time.Second}),
	)
	pb.RegisterControlPlaneServer(g.grpcSrv, &grpcServer{g: g})
	ln, err := (&net.ListenConfig{}).Listen(ctx, "tcp", g.Cfg.Addr)
	if err != nil {
		return fmt.Errorf("agent gateway listen: %w", err)
	}
	g.grpcAddr = ln.Addr().String()

	bg, cancel := context.WithCancel(context.WithoutCancel(ctx))
	g.cancel = cancel
	g.wg.Add(1)
	go func() {
		defer g.wg.Done()
		if err := g.grpcSrv.Serve(ln); err != nil && !errors.Is(err, grpc.ErrServerStopped) {
			g.Log.ErrorContext(bg, "agent gateway stopped", "err", err)
		}
	}()
	if g.Cfg.PeerAddr != "" {
		if err := g.startPeer(bg); err != nil {
			g.grpcSrv.Stop()
			cancel()
			return err
		}
	}
	g.wg.Add(1)
	go func() { defer g.wg.Done(); g.janitor(bg) }()
	g.Log.InfoContext(ctx, "agent gateway listening", "addr", g.grpcAddr)
	return nil
}

// Stop hangs up on every agent and stops the loops. Agents reconnect elsewhere.
func (g *Gateway) Stop(ctx context.Context) error {
	if g.cancel != nil {
		g.cancel()
	}
	g.mu.Lock()
	for _, s := range g.sessions {
		s.cancel(errShutdown)
	}
	g.mu.Unlock()
	done := make(chan struct{})
	go func() {
		if g.grpcSrv != nil {
			g.grpcSrv.GracefulStop()
		}
		close(done)
	}()
	select {
	case <-done:
	case <-ctx.Done():
		if g.grpcSrv != nil {
			g.grpcSrv.Stop()
		}
	}
	var err error
	if g.peerSrv != nil {
		err = g.peerSrv.Shutdown(ctx)
	}
	g.wg.Wait()
	return err
}

func (g *Gateway) caPath(name string) string { return g.Cfg.CADir + "/" + name }

// ---------------------------------------------------------------- commands

// command payload kinds the outbox carries.
func commandKind(m *pb.ControlMessage) (string, bool) {
	switch m.GetPayload().(type) {
	case *pb.ControlMessage_DeployContainer:
		return "deploy_container", true
	case *pb.ControlMessage_StopContainer:
		return "stop_container", true
	case *pb.ControlMessage_ContainerStatus:
		return "container_status", true
	case *pb.ControlMessage_DeployStaticSite:
		return "deploy_static_site", true
	case *pb.ControlMessage_RemoveVolume:
		return "remove_volume", true
	case *pb.ControlMessage_SleepContainer:
		return "sleep_container", true
	case *pb.ControlMessage_WakeContainer:
		return "wake_container", true
	case *pb.ControlMessage_SnapshotContainer:
		return "snapshot_container", true
	}
	return "", false
}

// Submit stores a command for a host and wakes whoever holds its session. The
// command is delivered when the host is (or becomes) connected, and expires
// unsent at deadline (zero = never). The returned request id identifies it in
// CommandChanged notifications and Command.
//
// cmd's RequestID is assigned here. Its payload may contain secret values: they
// are sealed in the database and erased as soon as the command finishes.
func (g *Gateway) Submit(ctx context.Context, hostID uuid.UUID, cmd *pb.ControlMessage, deadline time.Time) (string, error) {
	return g.SubmitAs(ctx, hostID, "c-"+uuid.NewString(), cmd, deadline)
}

// SubmitAs is Submit with a request id chosen by the caller, who can then record
// the id before the command exists. Submitting the same id for the same host again
// is not an error and sends nothing twice: a caller that crashed between recording
// the id and submitting can simply repeat itself.
func (g *Gateway) SubmitAs(ctx context.Context, hostID uuid.UUID, id string, cmd *pb.ControlMessage, deadline time.Time) (string, error) {
	if !reCommandID.MatchString(id) {
		return "", fmt.Errorf("%w: bad request id", ErrBadCommand)
	}
	kind, ok := commandKind(cmd)
	if !ok {
		return "", ErrBadCommand
	}
	host, err := g.Store.GetHost(ctx, hostID)
	if err != nil {
		if errors.Is(store.NotFound(err), store.ErrNotFound) {
			return "", ErrHostNotFound
		}
		return "", err
	}
	if host.Status == "disabled" {
		return "", ErrHostDisabled
	}
	msg := proto.Clone(cmd).(*pb.ControlMessage)
	msg.RequestId = id
	raw, err := proto.Marshal(msg)
	if err != nil {
		return "", err
	}
	if len(raw) > maxCommandBytes {
		return "", fmt.Errorf("%w: larger than %d bytes", ErrBadCommand, maxCommandBytes)
	}
	sealed, err := g.sealer().EncryptBytes(raw, []byte(id))
	if err != nil {
		return "", err
	}
	var dl *time.Time
	if !deadline.IsZero() {
		dl = &deadline
	}
	if _, err := g.Store.InsertCommand(ctx, db.InsertCommandParams{HostID: hostID, RequestID: id, Kind: kind, Payload: sealed, Deadline: dl}); err != nil {
		if store.IsUnique(err) {
			if existing, gerr := g.Store.GetCommand(ctx, id); gerr == nil && existing.HostID == hostID {
				return id, nil
			}
		}
		return "", err
	}
	g.metrics.submitted.WithLabelValues(kind).Inc()
	g.Wake(ctx, hostID)
	return id, nil
}

// Finished says whether a command's status is final.
func Finished(status string) bool {
	switch status {
	case "succeeded", "failed", "canceled", "expired", "interrupted":
		return true
	}
	return false
}

// Await returns a command once it has finished, or ctx's error. The agent's answer wakes it at once when the host is
// connected to this replica; for a host on another replica it reads the command every 10 ms.
func (g *Gateway) Await(ctx context.Context, requestID string) (db.AgentCommand, error) {
	ch := make(chan struct{}, 1)
	g.mu.Lock()
	if g.waiters == nil {
		g.waiters = map[string][]chan struct{}{}
	}
	g.waiters[requestID] = append(g.waiters[requestID], ch)
	g.mu.Unlock()
	defer func() {
		g.mu.Lock()
		defer g.mu.Unlock()
		w := g.waiters[requestID]
		for i, c := range w {
			if c == ch {
				w = append(w[:i], w[i+1:]...)
				break
			}
		}
		if len(w) == 0 {
			delete(g.waiters, requestID)
		} else {
			g.waiters[requestID] = w
		}
	}()
	for {
		c, err := g.Command(ctx, requestID)
		if err != nil || Finished(c.Status) {
			return c, err
		}
		every := 10 * time.Millisecond
		if g.local(c.HostID) != nil {
			every = 250 * time.Millisecond // the answer arrives here and wakes us; this only guards against a lost one
		}
		t := time.NewTimer(every)
		select {
		case <-ch:
		case <-t.C:
		case <-ctx.Done():
			t.Stop()
			return c, ctx.Err()
		}
		t.Stop()
	}
}

// Command returns a command's current state.
func (g *Gateway) Command(ctx context.Context, requestID string) (db.AgentCommand, error) {
	c, err := g.Store.GetCommand(ctx, requestID)
	if errors.Is(store.NotFound(err), store.ErrNotFound) {
		return c, ErrHostNotFound
	}
	return c, err
}

// Cancel stops a command: a pending one never goes out; a sent or running one is
// cancelled on the agent, which then answers it with a CANCELLED error.
func (g *Gateway) Cancel(ctx context.Context, requestID string) error {
	if c, err := g.Store.CancelPendingCommand(ctx, requestID); err == nil {
		g.notifyCommand(ctx, c)
		return nil
	} else if !errors.Is(store.NotFound(err), store.ErrNotFound) {
		return err
	}
	c, err := g.Store.GetCommand(ctx, requestID)
	if err != nil {
		if errors.Is(store.NotFound(err), store.ErrNotFound) {
			return ErrHostNotFound
		}
		return err
	}
	if c.Status != "sent" && c.Status != "accepted" {
		return nil // already finished
	}
	msg := &pb.ControlMessage{
		RequestId: "x-" + uuid.NewString(),
		Payload:   &pb.ControlMessage_Cancel{Cancel: &pb.Cancel{TargetRequestId: requestID}},
	}
	if s := g.local(c.HostID); s != nil {
		return s.sendDirect(ctx, msg)
	}
	return g.peerCancel(ctx, c.HostID, requestID)
}

// Wake tells the replica holding the host's session that it has work.
func (g *Gateway) Wake(ctx context.Context, hostID uuid.UUID) {
	if s := g.local(hostID); s != nil {
		s.poke()
		return
	}
	row, err := g.Store.GetAgentSession(ctx, hostID)
	if err != nil {
		return // not connected: delivered when it is
	}
	if !g.isPeer(row.ReplicaAddr) {
		return
	}
	if err := g.peerPost(ctx, row.ReplicaAddr, "/internal/v1/wake", peerRequest{HostID: hostID}); err != nil {
		// The holder's own sweep (every few seconds) still picks the command up.
		g.Log.WarnContext(ctx, "agent gateway: peer wake failed", "host_id", hostID.String(), "err", err)
	}
}

// Kick disconnects a host, wherever it is connected.
func (g *Gateway) Kick(ctx context.Context, hostID uuid.UUID) {
	if s := g.local(hostID); s != nil {
		s.cancel(errKicked)
		return
	}
	row, err := g.Store.GetAgentSession(ctx, hostID)
	if err != nil || !g.isPeer(row.ReplicaAddr) {
		return
	}
	if err := g.peerPost(ctx, row.ReplicaAddr, "/internal/v1/kick", peerRequest{HostID: hostID}); err != nil {
		g.Log.WarnContext(ctx, "agent gateway: peer kick failed", "host_id", hostID.String(), "err", err)
	}
}

// Connected reports whether a host has a live session on any replica.
func (g *Gateway) Connected(ctx context.Context, hostID uuid.UUID) bool {
	if g.local(hostID) != nil {
		return true
	}
	_, err := g.Store.GetAgentSession(ctx, hostID)
	return err == nil
}

func (g *Gateway) local(hostID uuid.UUID) *session {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.sessions[hostID]
}

// ---------------------------------------------------------------- janitor

// janitor reaps sessions whose replica stopped refreshing them, expires commands
// nobody delivered in time, and prunes old metrics. Every replica runs one; the
// queries are safe to run concurrently.
func (g *Gateway) janitor(ctx context.Context) {
	t := time.NewTicker(sweepEvery * 3)
	defer t.Stop()
	lastPrune, lastLogs, lastRoll := time.Time{}, time.Time{}, time.Time{}
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		g.sweepOnce(ctx)
		g.maintainVolumes(ctx) // a cheap indexed query; a removal is started and noted on the next tick
		if g.Logs != nil && g.now().Sub(lastLogs) > 15*time.Minute {
			lastLogs = g.now()
			if rep, err := g.Logs.Maintain(ctx, g.logRetention); err != nil {
				g.Log.ErrorContext(ctx, "agent gateway: maintain runtime logs", "err", err)
			} else if rep.Dropped+rep.Deleted+rep.Archived > 0 {
				g.Log.InfoContext(ctx, "agent gateway: expired runtime logs", "archived", rep.Archived, "deleted", rep.Deleted, "dropped_partitions", rep.Dropped)
			}
		}
		if g.Metrics != nil && g.now().Sub(lastRoll) > time.Minute {
			lastRoll = g.now()
			if rep, err := g.Metrics.Maintain(ctx, g.metricsRetention); err != nil {
				g.Log.ErrorContext(ctx, "agent gateway: maintain metrics", "err", err)
			} else if rep.Rolled+rep.Expired > 0 {
				g.Log.DebugContext(ctx, "agent gateway: rolled up metrics", "rolled", rep.Rolled, "expired", rep.Expired)
			}
		}
		if g.now().Sub(lastPrune) > 10*time.Minute {
			lastPrune = g.now()
			if n, err := g.Store.PruneHostMetrics(ctx, g.now().Add(-metricsKeep)); err != nil {
				g.Log.ErrorContext(ctx, "agent gateway: prune metrics", "err", err)
			} else if n > 0 {
				g.Log.InfoContext(ctx, "agent gateway: pruned metrics", "rows", n)
			}
		}
	}
}

// logRetention is how long an organization's plan keeps its logs.
func (g *Gateway) logRetention(ctx context.Context, org uuid.UUID) (int, bool, error) {
	return logstore.PlanRetention(entitlements.StoreSource{Q: g.Store.Queries})(ctx, org)
}

// metricsRetention is how long an organization's plan keeps its metrics.
func (g *Gateway) metricsRetention(ctx context.Context, org uuid.UUID) (int, bool, error) {
	return metricstore.PlanRetention(entitlements.StoreSource{Q: g.Store.Queries})(ctx, org)
}

// Sweep runs the janitor's checks once (the janitor does this every few seconds).
func (g *Gateway) Sweep(ctx context.Context) { g.sweepOnce(ctx) }

func (g *Gateway) sweepOnce(ctx context.Context) {
	cutoff := g.now().Add(-g.Cfg.HeartbeatTimeout - sweepEvery)
	reaped, err := g.Store.ReapStaleSessions(ctx, cutoff)
	if err != nil {
		g.Log.ErrorContext(ctx, "agent gateway: reap sessions", "err", err)
		return
	}
	for _, r := range reaped {
		g.hostGone(ctx, r.HostID, "heartbeat lost")
	}
	if orphaned, err := g.Store.OfflineOrphanedHosts(ctx); err == nil {
		for _, id := range orphaned {
			g.hostGone(ctx, id, "session lost")
		}
	}
	expired, err := g.Store.ExpireCommands(ctx)
	if err != nil {
		g.Log.ErrorContext(ctx, "agent gateway: expire commands", "err", err)
		return
	}
	for _, c := range expired {
		g.metrics.finished.WithLabelValues(c.Kind, "expired").Inc()
		g.notifyCommand(ctx, c)
	}
}

// hostGone records that a host's session ended without its own replica noticing.
func (g *Gateway) hostGone(ctx context.Context, hostID uuid.UUID, reason string) {
	if g.local(hostID) != nil {
		return // reconnected here in the meantime
	}
	_ = g.Store.MarkHostOffline(ctx, hostID)
	g.interrupt(ctx, hostID)
	g.event(ctx, hostID, "disconnected", map[string]any{"reason": reason})
}

func (g *Gateway) interrupt(ctx context.Context, hostID uuid.UUID) {
	rows, err := g.Store.InterruptAccepted(ctx, hostID)
	if err != nil {
		g.Log.ErrorContext(ctx, "agent gateway: interrupt commands", "err", err)
		return
	}
	for _, c := range rows {
		g.metrics.finished.WithLabelValues(c.Kind, "interrupted").Inc()
		g.notifyCommand(ctx, c)
	}
}
