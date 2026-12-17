package deploy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	pb "transform-deploy/control-plane/gen/deployer/v1"
	"transform-deploy/control-plane/internal/agentgw"
	"transform-deploy/control-plane/internal/events"
	"transform-deploy/control-plane/internal/registry"
	"transform-deploy/control-plane/internal/store"
	"transform-deploy/control-plane/internal/store/db"
	"transform-deploy/core/spec"
	"transform-deploy/core/watch"
)

const (
	maxLogTail   = 8 << 10
	minRedactLen = 4
)

var errEnded = errors.New("the deployment already ended") // internal: nothing left to start

// Run drives one deployment from pending to a final state: it picks a host,
// sends the command and follows it until the host answers. It can be repeated
// after a crash at any point: it continues where the record says it was.
// A *SnoozeError asks for the job to run again later.
func (d *Deployer) Run(ctx context.Context, id uuid.UUID) error {
	dep, err := d.Store.GetDeployment(ctx, id)
	if err != nil {
		if errors.Is(store.NotFound(err), store.ErrNotFound) {
			return nil
		}
		return err
	}
	switch dep.Status {
	case "pending":
		if err := d.start(ctx, id); err != nil {
			if errors.Is(err, errEnded) {
				return nil
			}
			return err
		}
	case "in_progress":
	default:
		return nil
	}
	return d.await(ctx, id)
}

// started is what start decided, for use after its transaction committed.
type started struct {
	dep    db.Deployment
	target db.DeploymentTarget
	ended  bool // the deployment ended inside start (skipped, canceled or failed)
}

func (d *Deployer) start(ctx context.Context, id uuid.UUID) error {
	var out started
	var detail db.GetServiceEnvDetailRow
	var final string // the state start ended the deployment in, for reporting
	var finalMsg string
	var waitingNote string // why the deployment cannot start yet, when that is placement
	var waitingOrg uuid.UUID
	err := d.Store.WithPgxTx(ctx, func(_ pgx.Tx, q *db.Queries) error {
		out, final, finalMsg, waitingNote = started{}, "", "", ""
		cur, err := q.GetDeployment(ctx, id)
		if err != nil {
			return err
		}
		se, err := q.LockServiceEnv(ctx, cur.ServiceEnvID)
		if err != nil {
			return err
		}
		if cur, err = q.GetDeployment(ctx, id); err != nil {
			return err
		}
		if cur.Status != "pending" {
			return errEnded
		}
		if busy, err := q.OtherActiveDeployment(ctx, db.OtherActiveDeploymentParams{ServiceEnvID: se.ID, ID: id}); err != nil {
			return err
		} else if busy {
			return &SnoozeError{After: 3 * time.Second, Reason: "another deployment of this service environment is running"}
		}
		end := func(status, msg string) error {
			dep, err := q.FinishDeployment(ctx, db.FinishDeploymentParams{ID: id, Status: status, Error: &msg})
			if err != nil {
				return err
			}
			out, final, finalMsg = started{dep: dep, ended: true}, status, msg
			if err := recordStatus(ctx, q, dep, status, msg); err != nil {
				return err
			}
			return q.InsertDeploymentEvent(ctx, db.InsertDeploymentEventParams{OrgID: dep.OrgID, DeploymentID: id, Kind: status, Message: msg})
		}
		if cur.CancelRequestedAt != nil {
			return end("canceled", "canceled before it started")
		}
		switch {
		case se.DeletedAt != nil:
			return end("skipped", "the service is deleted in this environment; restore it to deploy again")
		case se.SuspendedAt != nil:
			return end("skipped", "the service is suspended; resume it to deploy")
		}
		rk := watch.ReleaseKeyJSON(cur.Artifact, cur.RuntimeSpec, se.EnvVersion)
		if !cur.Force && se.DeployedReleaseKey != nil && *se.DeployedReleaseKey == rk {
			return end("skipped", "this release is already running")
		}
		if detail, err = q.GetServiceEnvDetail(ctx, se.ID); err != nil {
			return err
		}
		rs, err := spec.ParseRuntimeSpec(cur.RuntimeSpec)
		if err != nil {
			return end("failed", "the stored runtime configuration is unreadable: "+err.Error())
		}
		host, port, err := d.place(ctx, q, detail, rs, cur.ServiceType)
		if err != nil {
			var nh *NoHostError
			if errors.As(err, &nh) {
				if d.now().Sub(cur.CreatedAt) < d.Cfg.QueueTimeout {
					waitingNote, waitingOrg = "waiting for a host: "+nh.Error(), cur.OrgID
					return &SnoozeError{After: 5 * time.Second, Reason: nh.Error()}
				}
				return end("failed", nh.Error())
			}
			var pe *portsExhausted
			if errors.As(err, &pe) {
				return end("failed", pe.Error())
			}
			return err
		}
		dep, err := q.StartDeployment(ctx, db.StartDeploymentParams{ID: id, ReleaseKey: rk, EnvVersion: se.EnvVersion})
		if err != nil {
			return err
		}
		app := App(se.ID)
		// The address the port will be published on is decided here and kept: the router finds the
		// service where it was published, whatever the host's address becomes later.
		var bind *netip.Addr
		if cur.ServiceType == spec.TypeContainer {
			a := netip.MustParseAddr("127.0.0.1")
			if host.PrivateIp != nil {
				a = *host.PrivateIp
			}
			bind = &a
		}
		tg, err := q.InsertDeploymentTarget(ctx, db.InsertDeploymentTargetParams{
			OrgID: dep.OrgID, DeploymentID: id, HostID: host.ID, RequestID: "c-" + uuid.NewString(), App: &app,
			Port:   pgtype.Int4{Int32: int32(port), Valid: port > 0}, //nolint:gosec // within the configured range
			HostIp: bind,
		})
		if err != nil {
			return err
		}
		out = started{dep: dep, target: tg}
		if err := recordLifecycle(ctx, q, dep, events.DeployStarted, "assigned to host "+host.Name); err != nil {
			return err
		}
		return q.InsertDeploymentEvent(ctx, db.InsertDeploymentEventParams{
			OrgID: dep.OrgID, DeploymentID: id, Kind: "placed", Message: "assigned to host " + host.Name})
	})
	var snooze *SnoozeError
	if errors.As(err, &snooze) && waitingNote != "" {
		// The transaction rolled back, so the note is written on its own: a person looking at a
		// deployment that is not starting should be able to see why.
		if nerr := d.Store.InsertDeploymentEventOnce(ctx, db.InsertDeploymentEventOnceParams{
			OrgID: waitingOrg, DeploymentID: id, Kind: "waiting", Message: waitingNote}); nerr != nil {
			d.Log.WarnContext(ctx, "record why a deployment waits", "deployment_id", id.String(), "err", nerr)
		}
	}
	if err != nil {
		return err
	}
	if out.ended {
		d.report(ctx, out.dep, final, finalMsg)
		return nil
	}
	d.report(ctx, out.dep, "in_progress", "")
	return d.dispatch(ctx, out.dep, out.target)
}

type portsExhausted struct{ host string }

func (e *portsExhausted) Error() string { return "host " + e.host + " has no free ports left" }

// place chooses the host for a deployment and, for containers, its port. It runs
// inside start's transaction, which holds the service environment's lock.
func (d *Deployer) place(ctx context.Context, q *db.Queries, se db.GetServiceEnvDetailRow, rs spec.RuntimeSpec, typ string) (db.Host, int, error) {
	hosts, err := q.ListHosts(ctx)
	if err != nil {
		return db.Host{}, 0, err
	}
	res, err := q.ListReservations(ctx)
	if err != nil {
		return db.Host{}, 0, err
	}
	live, err := d.liveHost(ctx, q, se)
	if err != nil {
		return db.Host{}, 0, err
	}
	var selector map[string]string
	_ = json.Unmarshal(se.HostSelector, &selector)

	need := Need{}
	if typ == spec.TypeContainer {
		need = needOf(rs)
	}
	cands := make([]Candidate, 0, len(hosts))
	byID := map[uuid.UUID]db.Host{}
	for _, h := range hosts {
		byID[h.ID] = h
		c := Candidate{ID: h.ID, Name: h.Name, Online: h.Status == "online", Sticky: h.ID == live, Capabilities: h.Capabilities}
		if h.Cpus.Valid {
			c.CPUs = float64(h.Cpus.Int32)
		}
		if h.MemTotal != nil {
			c.Memory = *h.MemTotal
		}
		_ = json.Unmarshal(h.Labels, &c.Labels)
		for _, r := range res {
			if r.HostID != h.ID {
				continue
			}
			n := reservationOf(r.RuntimeSpec)
			c.ReservedCPU += n.CPU
			c.ReservedMemory += n.Memory
			c.Apps++
			if r.ServiceEnvID == se.ID {
				c.Own = n
			}
		}
		cands = append(cands, c)
	}
	chosen, err := Place(cands, selector, need)
	if err != nil {
		return db.Host{}, 0, err
	}
	host := byID[chosen.ID]
	if typ != spec.TypeContainer {
		return host, 0, nil
	}
	if err := q.LockHostPorts(ctx, host.ID.String()); err != nil {
		return db.Host{}, 0, err
	}
	a, err := q.GetPortAllocationOnHost(ctx, db.GetPortAllocationOnHostParams{HostID: host.ID, ServiceEnvID: se.ID})
	if errors.Is(store.NotFound(err), store.ErrNotFound) {
		a, err = q.AllocatePort(ctx, db.AllocatePortParams{
			HostID: host.ID, ServiceEnvID: se.ID, Column3: int32(d.Cfg.PortMin), Column4: int32(d.Cfg.PortMax)}) //nolint:gosec // validated config
		if errors.Is(store.NotFound(err), store.ErrNotFound) {
			return db.Host{}, 0, &portsExhausted{host: host.Name}
		}
	}
	if err != nil {
		return db.Host{}, 0, err
	}
	return host, int(a.Port), nil
}

// liveHost is the host the service environment currently runs on, or the zero UUID.
func (d *Deployer) liveHost(ctx context.Context, q *db.Queries, se db.GetServiceEnvDetailRow) (uuid.UUID, error) {
	if !se.CurrentDeploymentID.Valid {
		return uuid.Nil, nil
	}
	t, err := q.GetDeploymentTarget(ctx, se.CurrentDeploymentID.UUID)
	if errors.Is(store.NotFound(err), store.ErrNotFound) {
		return uuid.Nil, nil
	}
	if err != nil {
		return uuid.Nil, err
	}
	return t.HostID, nil
}

func needOf(rs spec.RuntimeSpec) Need {
	n := Need{CPU: DefaultCPU, Memory: DefaultMemory}
	if len(rs.Command) > 0 {
		// An agent that predates the field would start the image's own command and say nothing: refuse such a host.
		n.Capabilities = []string{"command"}
	}
	if rs.NanoCPUs > 0 {
		n.CPU = float64(rs.NanoCPUs) / 1e9
	}
	if rs.MemoryBytes > 0 {
		n.Memory = rs.MemoryBytes
	}
	return n
}

func reservationOf(raw []byte) Need {
	rs, err := spec.ParseRuntimeSpec(raw)
	if err != nil {
		return Need{CPU: DefaultCPU, Memory: DefaultMemory}
	}
	return needOf(rs)
}

// dispatch assembles the deployment's command and hands it to the gateway.
// Everything it needs is read again from the database, so a repeat after a crash
// sends the very same command (the gateway ignores a repeated request id).
func (d *Deployer) dispatch(ctx context.Context, dep db.Deployment, tg db.DeploymentTarget) error {
	detail, err := d.Store.GetServiceEnvDetail(ctx, dep.ServiceEnvID)
	if err != nil {
		return err
	}
	rs, err := spec.ParseRuntimeSpec(dep.RuntimeSpec)
	if err != nil {
		return d.failEarly(ctx, dep, tg, "the stored runtime configuration is unreadable: "+err.Error(), nil)
	}
	vars, err := d.loadVars(ctx, dep.OrgID, dep.ServiceEnvID)
	if err != nil {
		return err
	}
	in := Input{
		OrgID: dep.OrgID, ServiceID: detail.ServiceID, ServiceEnvID: dep.ServiceEnvID, ServiceName: detail.ServiceName,
		EnvName: detail.EnvironmentName, Sha: dep.Sha, Type: dep.ServiceType, Artifact: dep.Artifact, Spec: rs, Vars: vars,
		RegistryAddr: d.Registry.Addr,
	}
	if tg.Port.Valid {
		in.HostPort = int(tg.Port.Int32)
	}
	in.Pids = d.Cfg.ContainerPids
	if tg.HostIp != nil {
		in.HostIP = tg.HostIp.String()
	}
	secrets := secretValues(vars, rs)
	ttl := d.Cfg.QueueTimeout + d.Cfg.RunTimeout + time.Minute
	switch dep.ServiceType {
	case spec.TypeStatic:
		if d.Blob == nil {
			return d.failEarly(ctx, dep, tg, "static sites need S3 object storage (CP_S3_*), which is not configured", secrets)
		}
		u, err := d.Blob.PresignGet(ctx, artifactKey(dep.OrgID, detail.ServiceID, dep.Artifact), ttl)
		if err != nil {
			return d.failEarly(ctx, dep, tg, "the static site archive cannot be handed to the host: "+err.Error(), secrets)
		}
		in.ArtifactURL = u
		in.Site = SiteTarget{Bucket: d.siteBucket(), Region: d.Cfg.SitesRegion, Endpoint: d.Cfg.SitesEndpoint, Prefix: d.Cfg.SitesPrefix}
	default:
		tk, err := d.Tickets.Mint("deploy "+dep.ID.String(), registry.PullGrants(dep.OrgID, detail.ServiceID), ttl, d.now())
		if err != nil {
			return err
		}
		in.Ticket = tk
	}
	cmd, err := Assemble(in)
	if err != nil {
		return d.failEarly(ctx, dep, tg, err.Error(), secrets)
	}
	if _, err := d.Gateway.SubmitAs(ctx, tg.HostID, tg.RequestID, cmd.Msg, d.now().Add(d.Cfg.QueueTimeout)); err != nil {
		if errors.Is(err, agentgw.ErrHostDisabled) || errors.Is(err, agentgw.ErrHostNotFound) {
			return d.failEarly(ctx, dep, tg, "the host cannot take deployments: "+err.Error(), secrets)
		}
		return err
	}
	return d.event(ctx, dep, "submitted", "sent to the host")
}

func (d *Deployer) siteBucket() string {
	return d.Cfg.SitesBucket
}

func artifactKey(org, service uuid.UUID, sha string) string {
	return "artifacts/" + org.String() + "/" + service.String() + "/" + strings.TrimPrefix(sha, "sha256:") + ".tar.gz"
}

func (d *Deployer) event(ctx context.Context, dep db.Deployment, kind, msg string) error {
	return d.Store.InsertDeploymentEvent(ctx, db.InsertDeploymentEventParams{OrgID: dep.OrgID, DeploymentID: dep.ID, Kind: kind, Message: msg})
}

// loadVars decrypts the service environment's variables.
func (d *Deployer) loadVars(ctx context.Context, org, serviceEnv uuid.UUID) ([]Var, error) {
	rows, err := d.Store.ListEnvVars(ctx, db.ListEnvVarsParams{OrgID: org, ServiceEnvID: serviceEnv})
	if err != nil {
		return nil, err
	}
	out := make([]Var, 0, len(rows))
	for _, r := range rows {
		v, err := d.Vault.Open(ctx, org, serviceEnv, r.Key, r.ValueEnc)
		if err != nil {
			return nil, fmt.Errorf("variable %s: %w", r.Key, err)
		}
		out = append(out, Var{Key: r.Key, Value: string(v), Secret: r.IsSecret})
	}
	return out, nil
}

func secretValues(vars []Var, rs spec.RuntimeSpec) []string {
	declared := map[string]bool{}
	for _, n := range rs.Secrets {
		declared[n] = true
	}
	var out []string
	for _, v := range vars {
		if (v.Secret || declared[v.Key]) && len(v.Value) >= minRedactLen {
			out = append(out, v.Value)
		}
	}
	return out
}

// redact removes secret values from text that came from outside.
func redact(s string, secrets []string) string {
	for _, v := range secrets {
		s = strings.ReplaceAll(s, v, "***")
	}
	return s
}

// failEarly ends a deployment whose command was never sent.
func (d *Deployer) failEarly(ctx context.Context, dep db.Deployment, tg db.DeploymentTarget, msg string, secrets []string) error {
	msg = redact(msg, secrets)
	return d.complete(ctx, dep, tg, "failed", msg, "", "CONFIG")
}

// await follows the deployment's command until it ends.
func (d *Deployer) await(ctx context.Context, id uuid.UUID) error {
	var lastProgress string
	cancelSent := false
	poll := d.Cfg.Poll
	for {
		dep, err := d.Store.GetDeployment(ctx, id)
		if err != nil {
			return err
		}
		if dep.Status != "in_progress" {
			return nil
		}
		tg, err := d.Store.GetDeploymentTarget(ctx, id)
		if err != nil {
			return err
		}
		cmd, err := d.Gateway.Command(ctx, tg.RequestID)
		switch {
		case errors.Is(err, agentgw.ErrHostNotFound):
			// Recorded but never sent: we crashed in between. Send it now.
			if err := d.dispatch(ctx, dep, tg); err != nil {
				return err
			}
			continue
		case err != nil:
			return err
		}

		if dep.CancelRequestedAt != nil && !cancelSent {
			cancelSent = true
			if err := d.Gateway.Cancel(ctx, tg.RequestID); err != nil {
				d.Log.WarnContext(ctx, "cancel a deployment command", "deployment_id", id.String(), "err", err)
			}
			continue
		}
		if p := string(cmd.Progress); p != "" && p != lastProgress {
			lastProgress = p
			var pr struct{ Phase, Detail string }
			_ = json.Unmarshal(cmd.Progress, &pr)
			if cmd.Status == "accepted" || pr.Phase != "" {
				_ = d.event(ctx, dep, "progress", strings.TrimSpace(pr.Phase+" "+pr.Detail))
			}
		}
		if cmd.Status == "accepted" && tg.Status == "pending" {
			_ = d.Store.SetDeploymentTargetStatus(ctx, db.SetDeploymentTargetStatusParams{ID: tg.ID, Status: "running"})
			_ = d.event(ctx, dep, "accepted", "the host started the deployment")
		}

		switch cmd.Status {
		case "succeeded":
			return d.complete(ctx, dep, tg, "succeeded", "", "", "")
		case "canceled":
			return d.complete(ctx, dep, tg, "canceled", "canceled", "", "CANCELLED")
		case "expired":
			return d.complete(ctx, dep, tg, "failed", "the host did not take the deployment in time (is it online?)", "", "UNDELIVERABLE")
		case "interrupted":
			return d.complete(ctx, dep, tg, "failed", "the connection to the host was lost while it was deploying; deploy again to be sure of its state", "", "INTERRUPTED")
		case "failed":
			var e struct{ Code, Message, Detail string }
			_ = json.Unmarshal(cmd.Error, &e)
			status, msg := "failed", e.Message
			if msg == "" {
				msg = "the host reported a failure"
			}
			if e.Code == pb.ErrorCode_CANCELLED.String() {
				status = "canceled"
			}
			return d.complete(ctx, dep, tg, status, msg, e.Detail, e.Code)
		}

		if limit := d.Cfg.QueueTimeout + d.Cfg.RunTimeout; dep.StartedAt != nil && d.now().Sub(*dep.StartedAt) > limit {
			_ = d.Gateway.Cancel(ctx, tg.RequestID)
			return d.complete(ctx, dep, tg, "failed", fmt.Sprintf("the host did not finish within %s", limit), "", "TIMEOUT")
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(poll):
		}
	}
}

// complete records how a deployment ended. Only a success moves what is
// deployed; a failure leaves the service environment as it was (the host rolled
// back on its own), and gives back a port that nothing ended up using.
func (d *Deployer) complete(ctx context.Context, dep db.Deployment, tg db.DeploymentTarget, status, msg, logTail, code string) error {
	var secrets []string
	if status != "succeeded" {
		// What a host sends back may quote the environment it was given. The host
		// redacts what it was told is secret; this is the second line of defence.
		if vars, err := d.loadVars(ctx, dep.OrgID, dep.ServiceEnvID); err == nil {
			rs, _ := spec.ParseRuntimeSpec(dep.RuntimeSpec)
			secrets = secretValues(vars, rs)
		}
	}
	msg, logTail = redact(msg, secrets), redact(logTail, secrets)
	if len(logTail) > maxLogTail {
		logTail = logTail[len(logTail)-maxLogTail:]
	}
	var stopOld *db.DeploymentTarget
	var finished db.Deployment
	err := d.Store.WithPgxTx(ctx, func(_ pgx.Tx, q *db.Queries) error {
		stopOld = nil
		se, err := q.LockServiceEnv(ctx, dep.ServiceEnvID)
		if err != nil {
			return err
		}
		var errMsg *string
		if msg != "" {
			errMsg = &msg
		}
		cur, err := q.FinishDeployment(ctx, db.FinishDeploymentParams{ID: dep.ID, Status: status, Error: errMsg})
		if err != nil {
			if errors.Is(store.NotFound(err), store.ErrNotFound) {
				return errEnded // someone else ended it
			}
			return err
		}
		finished = cur
		var tgDetail, tgTail, tgCode *string
		if msg != "" {
			tgDetail = &msg
		}
		if logTail != "" {
			tgTail = &logTail
		}
		if code != "" {
			tgCode = &code
		}
		if err := q.FinishDeploymentTarget(ctx, db.FinishDeploymentTargetParams{ID: tg.ID, Status: status, Detail: tgDetail, LogTail: tgTail, ErrorCode: tgCode}); err != nil {
			return err
		}
		var prev uuid.UUID
		if se.CurrentDeploymentID.Valid {
			if t, err := q.GetDeploymentTarget(ctx, se.CurrentDeploymentID.UUID); err == nil {
				prev = t.HostID
			}
		}
		if status == "succeeded" {
			b, err := q.GetBuild(ctx, dep.BuildID)
			if err != nil {
				return err
			}
			sha := dep.Sha
			if sha == "" && se.LastDeployedSha != nil {
				sha = *se.LastDeployedSha
			}
			if err := q.AdvanceServiceEnv(ctx, db.AdvanceServiceEnvParams{
				ID: se.ID, DeployedReleaseKey: &cur.ReleaseKey, DeployedContentKey: &b.ContentKey, LastDeployedSha: &sha,
				CurrentBuildID: uuid.NullUUID{UUID: b.ID, Valid: true}, CurrentDeploymentID: uuid.NullUUID{UUID: dep.ID, Valid: true},
			}); err != nil {
				return err
			}
			if prev != uuid.Nil && prev != tg.HostID && dep.ServiceType == spec.TypeContainer {
				// It moved. The old host's container and port are released once it can be told.
				if err := q.DeletePortAllocation(ctx, db.DeletePortAllocationParams{HostID: prev, ServiceEnvID: se.ID}); err != nil {
					return err
				}
				old := tg
				old.HostID = prev
				stopOld = &old
			}
		} else if tg.HostID != prev && dep.ServiceType == spec.TypeContainer {
			// The attempt's port was never used by anything that still runs.
			if err := q.DeletePortAllocation(ctx, db.DeletePortAllocationParams{HostID: tg.HostID, ServiceEnvID: se.ID}); err != nil {
				return err
			}
		}
		if err := recordStatus(ctx, q, dep, status, msg); err != nil {
			return err
		}
		return q.InsertDeploymentEvent(ctx, db.InsertDeploymentEventParams{OrgID: dep.OrgID, DeploymentID: dep.ID, Kind: status, Message: msg})
	})
	if errors.Is(err, errEnded) {
		return nil
	}
	if err != nil {
		return err
	}
	if stopOld != nil {
		d.stopOnOldHost(ctx, finished, *stopOld)
	}
	if status == "succeeded" {
		if err := d.EnsurePlatformDomain(ctx, dep.ServiceEnvID); err != nil {
			d.Log.ErrorContext(ctx, "name a service environment", "service_env_id", dep.ServiceEnvID.String(), "err", err)
		}
	}
	d.report(ctx, finished, map[string]string{"succeeded": "success", "failed": "failure", "canceled": "inactive"}[status], msg)
	return nil
}

// stopOnOldHost tells the host a service moved away from to remove its container.
// The command waits in the outbox for as long as the host is away.
func (d *Deployer) stopOnOldHost(ctx context.Context, dep db.Deployment, old db.DeploymentTarget) {
	cmd := &pb.ControlMessage{Payload: &pb.ControlMessage_StopContainer{StopContainer: &pb.StopContainer{App: App(dep.ServiceEnvID), Remove: true}}}
	if _, err := d.Gateway.SubmitAs(ctx, old.HostID, "c-"+uuid.NewString(), cmd, time.Time{}); err != nil {
		d.Log.WarnContext(ctx, "remove the old container after a move", "deployment_id", dep.ID.String(), "err", err)
	}
}

// StopRunning tells the host a service environment's container is on to remove it. A static site has
// nothing to stop: the router stops serving it. The command waits in the outbox while the host is away.
func (d *Deployer) StopRunning(ctx context.Context, serviceEnvID uuid.UUID) error {
	se, err := d.Store.GetServiceEnvDetail(ctx, serviceEnvID)
	if err != nil {
		return err
	}
	if se.ServiceType != spec.TypeContainer || !se.CurrentDeploymentID.Valid {
		return nil
	}
	tg, err := d.Store.GetDeploymentTarget(ctx, se.CurrentDeploymentID.UUID)
	if err != nil {
		return err
	}
	cmd := &pb.ControlMessage{Payload: &pb.ControlMessage_StopContainer{StopContainer: &pb.StopContainer{App: App(serviceEnvID), Remove: true}}}
	_, err = d.Gateway.SubmitAs(ctx, tg.HostID, "c-"+uuid.NewString(), cmd, time.Time{})
	return err
}

func (d *Deployer) report(ctx context.Context, dep db.Deployment, state, msg string) {
	if d.Reporter == nil || state == "" {
		return
	}
	detail, err := d.Store.GetServiceEnvDetail(ctx, dep.ServiceEnvID)
	if err != nil {
		return
	}
	d.Reporter.Report(ctx, Report{Deployment: dep, ServiceEnv: detail, State: state, Description: msg})
}

// Abandon ends a deployment that its job could not carry out after every retry.
// The reason is logged, not shown: it may name internals.
func (d *Deployer) Abandon(ctx context.Context, id uuid.UUID, cause error) {
	dep, err := d.Store.GetDeployment(ctx, id)
	if err != nil || (dep.Status != "pending" && dep.Status != "in_progress") {
		return
	}
	d.Log.ErrorContext(ctx, "deployment gave up", "deployment_id", id.String(), "err", cause)
	const msg = "the deployment could not be carried out because of an internal error; try again"
	tg, err := d.Store.GetDeploymentTarget(ctx, id)
	if err != nil {
		m := msg
		if fin, err := d.Store.FinishDeployment(ctx, db.FinishDeploymentParams{ID: id, Status: "failed", Error: &m}); err == nil {
			if err := recordStatus(ctx, d.Store.Queries, fin, "failed", msg); err != nil {
				d.Log.ErrorContext(ctx, "record the end of an abandoned deployment", "deployment_id", id.String(), "err", err)
			}
			d.report(ctx, fin, "error", msg)
		}
		return
	}
	if err := d.complete(ctx, dep, tg, "failed", msg, "", "INTERNAL"); err != nil {
		d.Log.ErrorContext(ctx, "end an abandoned deployment", "deployment_id", id.String(), "err", err)
	}
}
