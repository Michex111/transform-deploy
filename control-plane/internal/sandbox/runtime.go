package sandbox

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"strings"
	"time"

	"github.com/google/uuid"

	pb "transform-deploy/control-plane/gen/deployer/v1"
	"transform-deploy/control-plane/internal/agentgw"
	"transform-deploy/control-plane/internal/deploy"
	"transform-deploy/control-plane/internal/registry"
	"transform-deploy/control-plane/internal/store"
	"transform-deploy/control-plane/internal/store/db"
)

// Runtime starts sandboxes somewhere and runs commands in them. Agent is the implementation that uses the host
// agents' hardened containers; a microVM runtime would be another.
type Runtime interface {
	// Place chooses where the sandbox runs and the host ports of its ports, in the caller's transaction, and
	// records them on the sandbox.
	Place(ctx context.Context, q *db.Queries, sb db.Sandbox) (db.Sandbox, error)
	// Start asks for the sandbox to be started where it was placed. Asking again sends nothing twice.
	Start(ctx context.Context, sb db.Sandbox) error
	// Started says whether the start is over: (true, nil) when the sandbox runs, (true, err) when it could not
	// start, (false, nil) while it is still starting.
	Started(ctx context.Context, sb db.Sandbox) (bool, error)
	// Exec runs a command in the sandbox to its end and returns its exit status; out gets what it prints.
	Exec(ctx context.Context, sb db.Sandbox, cmd, env []string, out func(stderr bool, data []byte)) (int32, error)
	// Shell says where a terminal session for the sandbox is opened.
	Shell(sb db.Sandbox) (host uuid.UUID, app string, err error)
	// Stop asks for the sandbox's container to be removed. It does not wait.
	Stop(ctx context.Context, sb db.Sandbox) error
	// SnapshotImage is where a snapshot of the organization is kept.
	SnapshotImage(org, snapshot uuid.UUID) (string, error)
	// Snapshot asks for the sandbox's filesystem to be saved as the snapshot. It does not wait.
	Snapshot(ctx context.Context, sb db.Sandbox, snapshot db.SandboxSnapshot) error
	// Snapshotted says whether a snapshot is saved: (true, size, digest, nil) when it is, (true, 0, "", err) when
	// it failed, (false, ...) while it is being saved.
	Snapshotted(ctx context.Context, snapshot db.SandboxSnapshot) (bool, int64, string, error)
}

// Gateway is what Agent needs of the agent gateway.
type Gateway interface {
	SubmitAs(ctx context.Context, hostID uuid.UUID, id string, cmd *pb.ControlMessage, deadline time.Time) (string, error)
	Command(ctx context.Context, requestID string) (db.AgentCommand, error)
	OpenExec(ctx context.Context, hostID uuid.UUID, req *pb.ExecStart) (*agentgw.ExecSession, error)
}

// Agent runs sandboxes as hardened containers on the hosts, through their agents.
type Agent struct {
	Store   *store.Store
	Gateway Gateway
	// Hosts lists the hosts with what is reserved on each (deploy.Deployer.Candidates).
	Hosts func(ctx context.Context, q *db.Queries, own uuid.UUID) ([]deploy.Candidate, map[uuid.UUID]db.Host, error)
	// Registry and Tickets reach the platform registry, where snapshots are kept.
	Registry string
	Tickets  registry.Tickets
	// PortMin and PortMax are the hosts' port range, shared with services.
	PortMin, PortMax int
	// Pids caps the processes in a sandbox.
	Pids int
	// StartTimeout is how long a host may take to start one (the first pull of an image is the long part).
	StartTimeout time.Duration
	Now          func() time.Time
}

var _ Runtime = (*Agent)(nil)

func (a *Agent) now() time.Time {
	if a.Now != nil {
		return a.Now()
	}
	return time.Now()
}

// ErrNoHost is returned when no host can take the sandbox now; its text says why.
type ErrNoHost struct{ Reasons []string }

func (e *ErrNoHost) Error() string {
	if len(e.Reasons) == 0 {
		return "no host can run a sandbox right now"
	}
	return "no host can run this sandbox right now: " + strings.Join(e.Reasons, "; ")
}

// keepAlive is what a sandbox's container runs: it makes the work directory and waits, so that the container
// lives until it is stopped. Commands come in through exec.
var keepAlive = []string{"/bin/sh", "-c", "mkdir -p " + Workdir + "; trap 'exit 0' TERM INT; while :; do sleep 3600 & wait $!; done"}

// The agent commands of a sandbox have ids derived from it, so that asking again (after a crash, from another
// replica) is the same command, which the gateway sends once.
func requestID(id uuid.UUID, what string) string {
	return "c-" + uuid.NewSHA1(id, []byte("sandbox "+what)).String()
}

func startRequest(id uuid.UUID) string { return requestID(id, "start") }
func stopRequest(id uuid.UUID) string  { return requestID(id, "stop") }
func snapRequest(id uuid.UUID) string  { return requestID(id, "snapshot") }

// snapshotRepo is the registry repository of an organization's snapshots; each snapshot is a tag.
func snapshotRepo(org uuid.UUID) string { return org.String() + "/sandbox-snapshots" }

// Place implements Runtime.
func (a *Agent) Place(ctx context.Context, q *db.Queries, sb db.Sandbox) (db.Sandbox, error) {
	cands, byID, err := a.Hosts(ctx, q, uuid.Nil)
	if err != nil {
		return sb, err
	}
	need := deploy.Need{CPU: float64(sb.Vcpu), Memory: int64(sb.MemoryGb) << 30, Capabilities: []string{"sandbox", "exec", "exec_env"}}
	if sb.SnapshotID.Valid {
		need.Capabilities = append(need.Capabilities, "snapshot")
	}
	c, err := deploy.Place(cands, nil, need)
	if err != nil {
		var nh *deploy.NoHostError
		if errors.As(err, &nh) {
			return sb, &ErrNoHost{Reasons: nh.Reasons}
		}
		return sb, err
	}
	host := byID[c.ID]
	ip := netip.MustParseAddr("127.0.0.1")
	if host.PrivateIp != nil {
		ip = *host.PrivateIp
	}
	if err := q.LockHostPorts(ctx, host.ID.String()); err != nil {
		return sb, err
	}
	for _, p := range sb.Ports {
		_, err := q.AllocateSandboxPort(ctx, db.AllocateSandboxPortParams{
			HostID: host.ID, SandboxID: sb.ID, ContainerPort: p, Min: int32(a.PortMin), Max: int32(a.PortMax), //nolint:gosec // validated config
		})
		if err != nil {
			if errors.Is(store.NotFound(err), store.ErrNotFound) {
				return sb, &ErrNoHost{Reasons: []string{"host " + host.Name + " has no free port"}}
			}
			return sb, err
		}
	}
	return q.PlaceSandbox(ctx, db.PlaceSandboxParams{ID: sb.ID, HostID: uuid.NullUUID{UUID: host.ID, Valid: true}, HostIp: &ip, StartRequest: ptr(startRequest(sb.ID))})
}

func ptr[T any](v T) *T { return &v }

// Start implements Runtime.
func (a *Agent) Start(ctx context.Context, sb db.Sandbox) error {
	if !sb.HostID.Valid || sb.HostIp == nil {
		return errors.New("the sandbox was not placed")
	}
	ports, err := a.Store.ListSandboxPorts(ctx, sb.ID)
	if err != nil {
		return err
	}
	dc := &pb.DeployContainer{
		App:     agentgw.SandboxApp(sb.ID),
		Image:   sb.Image,
		Env:     map[string]string{"TRANSFORM_SANDBOX": sb.ID.String()},
		Command: keepAlive,
		Resources: &pb.Resources{
			NanoCpus: uint64(sb.Vcpu) * 1e9, MemoryBytes: uint64(sb.MemoryGb) << 30, PidsLimit: uint32(max(a.Pids, 0)), //nolint:gosec // validated
		},
		// A network of the organization's sandboxes: not its services', and nobody else's.
		Network: "sbx-" + sb.OrgID.String(),
	}
	for _, p := range ports {
		dc.Ports = append(dc.Ports, &pb.PortMapping{HostPort: uint32(p.Port), ContainerPort: uint32(p.ContainerPort), HostIp: sb.HostIp.String()}) //nolint:gosec // validated ranges
	}
	if sb.SnapshotID.Valid {
		auth, err := a.pullAuth(sb.OrgID)
		if err != nil {
			return err
		}
		dc.RegistryAuth = auth
	}
	cmd := &pb.ControlMessage{Payload: &pb.ControlMessage_DeployContainer{DeployContainer: dc}}
	timeout := a.StartTimeout
	if timeout <= 0 {
		timeout = 10 * time.Minute
	}
	_, err = a.Gateway.SubmitAs(ctx, sb.HostID.UUID, startRequest(sb.ID), cmd, a.now().Add(timeout))
	return err
}

func (a *Agent) pullAuth(org uuid.UUID) (string, error) {
	if a.Registry == "" {
		return "", errors.New("CP_REGISTRY_ADDR is not set, so snapshots cannot be used")
	}
	tk, err := a.Tickets.Mint("sandbox", []registry.Grant{{Repo: snapshotRepo(org), Actions: []string{"pull"}}}, time.Hour, a.now())
	if err != nil {
		return "", err
	}
	return registry.DockerAuth(a.Registry, tk), nil
}

// Started implements Runtime.
func (a *Agent) Started(ctx context.Context, sb db.Sandbox) (bool, error) {
	return a.finished(ctx, startRequest(sb.ID))
}

// finished reads a command: done or not, and why it failed.
func (a *Agent) finished(ctx context.Context, rid string) (bool, error) {
	c, err := a.Gateway.Command(ctx, rid)
	if err != nil {
		return false, err
	}
	switch c.Status {
	case "succeeded":
		return true, nil
	case "failed", "canceled", "expired", "interrupted":
		var e struct {
			Message string `json:"message"`
		}
		_ = json.Unmarshal(c.Error, &e)
		if e.Message == "" {
			e.Message = c.Status
		}
		return true, errors.New(clip(e.Message, 300))
	}
	return false, nil
}

func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

// Exec implements Runtime.
func (a *Agent) Exec(ctx context.Context, sb db.Sandbox, cmd, env []string, out func(stderr bool, data []byte)) (int32, error) {
	host, app, err := a.Shell(sb)
	if err != nil {
		return -1, err
	}
	es, err := a.Gateway.OpenExec(ctx, host, &pb.ExecStart{App: app, Command: cmd, Env: env, Workdir: Workdir})
	if err != nil {
		return -1, err
	}
	defer es.Close()
	for {
		select {
		case <-ctx.Done():
			return -1, ctx.Err()
		case ev, ok := <-es.C:
			if !ok {
				return -1, errors.New("the command's connection ended without an answer")
			}
			if ev.Done != nil {
				if !ev.Done.OK {
					return -1, errors.New(clip(ev.Done.Message, 300))
				}
				return ev.Done.ExitCode, nil
			}
			out(ev.Output.GetStream() == pb.LogChunk_STDERR, ev.Output.GetData())
		}
	}
}

// Shell implements Runtime.
func (a *Agent) Shell(sb db.Sandbox) (uuid.UUID, string, error) {
	if !sb.HostID.Valid {
		return uuid.Nil, "", errors.New("the sandbox was not placed")
	}
	return sb.HostID.UUID, agentgw.SandboxApp(sb.ID), nil
}

// Stop implements Runtime.
func (a *Agent) Stop(ctx context.Context, sb db.Sandbox) error {
	if !sb.HostID.Valid {
		return nil // never placed: nothing runs
	}
	cmd := &pb.ControlMessage{Payload: &pb.ControlMessage_StopContainer{StopContainer: &pb.StopContainer{App: agentgw.SandboxApp(sb.ID), Remove: true}}}
	// A host that is away gets it when it is back; a day later the container is the host's drift to report.
	_, err := a.Gateway.SubmitAs(ctx, sb.HostID.UUID, stopRequest(sb.ID), cmd, a.now().Add(24*time.Hour))
	return err
}

// SnapshotImage implements Runtime.
func (a *Agent) SnapshotImage(org, snapshot uuid.UUID) (string, error) {
	if a.Registry == "" {
		return "", errors.New("CP_REGISTRY_ADDR is not set, so snapshots cannot be kept")
	}
	return a.Registry + "/" + snapshotRepo(org) + ":" + snapshot.String(), nil
}

// Snapshot implements Runtime.
func (a *Agent) Snapshot(ctx context.Context, sb db.Sandbox, snap db.SandboxSnapshot) error {
	if !sb.HostID.Valid {
		return errors.New("the sandbox was not placed")
	}
	tk, err := a.Tickets.Mint("sandbox snapshot", []registry.Grant{{Repo: snapshotRepo(sb.OrgID), Actions: []string{"pull", "push"}}}, time.Hour, a.now())
	if err != nil {
		return err
	}
	cmd := &pb.ControlMessage{Payload: &pb.ControlMessage_SnapshotContainer{SnapshotContainer: &pb.SnapshotContainer{
		App: agentgw.SandboxApp(sb.ID), Image: snap.Image, RegistryAuth: registry.DockerAuth(a.Registry, tk),
	}}}
	_, err = a.Gateway.SubmitAs(ctx, sb.HostID.UUID, snapRequest(snap.ID), cmd, a.now().Add(30*time.Minute))
	return err
}

// Snapshotted implements Runtime.
func (a *Agent) Snapshotted(ctx context.Context, snap db.SandboxSnapshot) (bool, int64, string, error) {
	done, err := a.finished(ctx, snapRequest(snap.ID))
	if !done || err != nil {
		return done, 0, "", err
	}
	c, err := a.Gateway.Command(ctx, snapRequest(snap.ID))
	if err != nil {
		return false, 0, "", err
	}
	var r struct {
		Snapshot struct {
			SizeBytes int64  `json:"size_bytes"`
			Digest    string `json:"digest"`
		} `json:"snapshot"`
	}
	if err := json.Unmarshal(c.Result, &r); err != nil {
		return true, 0, "", fmt.Errorf("the host's answer is unreadable: %w", err)
	}
	return true, r.Snapshot.SizeBytes, r.Snapshot.Digest, nil
}
