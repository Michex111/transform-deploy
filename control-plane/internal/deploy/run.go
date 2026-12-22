package deploy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/netip"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	pb "transform-deploy/control-plane/gen/deployer/v1"
	"transform-deploy/control-plane/internal/agentgw"
	"transform-deploy/control-plane/internal/compute"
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
	dep   db.Deployment
	ended bool // the deployment ended inside start (skipped, canceled or failed)
}

func (d *Deployer) start(ctx context.Context, id uuid.UUID) error {
	var out started
	var detail db.GetServiceEnvDetailRow
	var final string // the state start ended the deployment in, for reporting
	var finalMsg string
	var waitingNote string // why the deployment cannot start yet, when that is placement
	var waitingOrg uuid.UUID
	var pinnedWait bool // the wait is for the host that holds the service's disk
	err := d.Store.WithPgxTx(ctx, func(_ pgx.Tx, q *db.Queries) error {
		out, final, finalMsg, waitingNote, pinnedWait = started{}, "", "", "", false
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
		sus, err := q.OrgSuspension(ctx, se.OrgID)
		if err != nil {
			return err
		}
		switch {
		case sus.SuspendedAt != nil:
			return end("skipped", "the organization is suspended; nothing is deployed until the platform resumes it")
		case se.DeletedAt != nil:
			return end("skipped", "the service is deleted in this environment; restore it to deploy again")
		case se.SuspendedAt != nil:
			return end("skipped", "the service is suspended; resume it to deploy")
		}
		rs, err := spec.ParseRuntimeSpec(cur.RuntimeSpec)
		if err != nil {
			return end("failed", "the stored runtime configuration is unreadable: "+err.Error())
		}
		rk := watch.ReleaseKeyJSON(cur.Artifact, cur.RuntimeSpec, se.EnvVersion)
		isContainer := cur.ServiceType == spec.TypeContainer
		want := 1
		if isContainer {
			want = rs.Count()
			if cur.Trigger == TriggerRollback {
				// A rollback changes the release, not the capacity: it runs on as many instances as now.
				want = max(1, int(se.DeployedInstances))
			}
		}
		sameRelease := se.DeployedReleaseKey != nil && *se.DeployedReleaseKey == rk
		// The release is the one running, but with a different number of copies: add or remove instances
		// and leave the others alone.
		scaling := isContainer && sameRelease && !cur.Force && want != int(se.DeployedInstances)
		if !cur.Force && sameRelease && !scaling {
			return end("skipped", "this release is already running")
		}
		if detail, err = q.GetServiceEnvDetail(ctx, se.ID); err != nil {
			return err
		}
		var running []db.DeploymentTarget
		if se.CurrentDeploymentID.Valid {
			if running, err = q.ListTargetsOfDeployment(ctx, se.CurrentDeploymentID.UUID); err != nil {
				return err
			}
		}
		sized, err := d.sized(rs)
		if err != nil {
			return end("failed", err.Error())
		}
		disk, err := d.diskFor(ctx, q, se, rs)
		if err != nil {
			if errors.Is(err, errDiskShrinks) {
				return end("failed", err.Error())
			}
			return err
		}
		plan, err := d.place(ctx, q, detail, sized, cur.ServiceType, want, running, scaling, disk.pin)
		if err != nil {
			var nh *NoHostError
			if errors.As(err, &nh) {
				pinnedWait = disk.pin != nil && disk.pin.Status == "active"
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
		if isContainer {
			if err := d.settleDisk(ctx, q, se, rs, disk, plan); err != nil {
				return err
			}
		}
		for _, p := range plan {
			if p.keep != nil {
				since := d.now()
				if p.keep.FinishedAt != nil {
					since = *p.keep.FinishedAt
				}
				if _, err := q.InsertKeptDeploymentTarget(ctx, db.InsertKeptDeploymentTargetParams{
					OrgID: dep.OrgID, DeploymentID: id, HostID: p.keep.HostID, RequestID: "k-" + uuid.NewString(), App: p.keep.App,
					Port: p.keep.Port, HostIp: p.keep.HostIp, Instance: p.keep.Instance, RunningSince: since,
				}); err != nil {
					return err
				}
				continue
			}
			app := InstanceApp(se.ID, p.instance)
			// The address the port will be published on is decided here and kept: the router finds the
			// service where it was published, whatever the host's address becomes later.
			var bind *netip.Addr
			if isContainer {
				a := netip.MustParseAddr("127.0.0.1")
				if p.host.PrivateIp != nil {
					a = *p.host.PrivateIp
				}
				bind = &a
			}
			if _, err := q.InsertDeploymentTarget(ctx, db.InsertDeploymentTargetParams{
				OrgID: dep.OrgID, DeploymentID: id, HostID: p.host.ID, RequestID: "c-" + uuid.NewString(), App: &app,
				Port:     pgtype.Int4{Int32: int32(p.port), Valid: p.port > 0}, //nolint:gosec // within the configured range
				HostIp:   bind,
				Instance: int32(p.instance), //nolint:gosec // at most MaxInstances
			}); err != nil {
				return err
			}
		}
		out = started{dep: dep}
		msg := assignment(plan, scaling, int(se.DeployedInstances))
		if err := recordLifecycle(ctx, q, dep, events.DeployStarted, msg); err != nil {
			return err
		}
		return q.InsertDeploymentEvent(ctx, db.InsertDeploymentEventParams{
			OrgID: dep.OrgID, DeploymentID: dep.ID, Kind: "placed", Message: msg})
	})
	var snooze *SnoozeError
	if errors.As(err, &snooze) && waitingNote != "" {
		// The transaction rolled back, so the note is written on its own: a person looking at a
		// deployment that is not starting should be able to see why.
		if pinnedWait {
			d.diskHostAway(ctx, id, waitingOrg, detail.ID, waitingNote)
		}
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
	return nil
}

// assignment says where a deployment's instances go, in a sentence for its history.
func assignment(plan []planned, scaling bool, before int) string {
	if len(plan) == 1 && !scaling {
		return "assigned to host " + plan[0].host.Name
	}
	var added, kept, shared []string
	onHost := map[string]int{}
	for _, p := range plan {
		onHost[p.host.Name]++
		if p.keep != nil {
			kept = append(kept, strconv.Itoa(p.instance))
			continue
		}
		added = append(added, fmt.Sprintf("%d on %s", p.instance, p.host.Name))
	}
	for name, n := range onHost {
		if n > 1 {
			shared = append(shared, name)
		}
	}
	sort.Strings(shared)
	msg := fmt.Sprintf("%d instances", len(plan))
	if scaling {
		msg = fmt.Sprintf("scaling from %d to %d instances", before, len(plan))
	}
	if len(kept) > 0 {
		msg += "; instances " + strings.Join(kept, ", ") + " keep running"
	}
	if len(added) > 0 {
		msg += "; assigned: " + strings.Join(added, ", ")
	}
	if len(shared) > 0 {
		msg += "; several instances share " + strings.Join(shared, ", ") + " because no other host could take them"
	}
	return msg
}

type portsExhausted struct{ host string }

func (e *portsExhausted) Error() string { return "host " + e.host + " has no free ports left" }

// planned is where one instance of a deployment goes.
type planned struct {
	instance int
	host     db.Host
	port     int
	// keep is set when the instance already runs this release and the deployment leaves it as it is.
	keep *db.DeploymentTarget
}

// place chooses the host (and for containers, the port) of each instance of a deployment. It runs
// inside start's transaction, which holds the service environment's lock. running is where the
// instances of the live release are: an instance stays on its host when that still qualifies.
func (d *Deployer) place(ctx context.Context, q *db.Queries, se db.GetServiceEnvDetailRow, rs spec.RuntimeSpec, typ string, want int,
	running []db.DeploymentTarget, scaling bool, pin *db.Volume) ([]planned, error) {
	cands, byID, err := d.Candidates(ctx, q, se.ID)
	if err != nil {
		return nil, err
	}
	var selector map[string]string
	_ = json.Unmarshal(se.HostSelector, &selector)

	need := Need{}
	if typ == spec.TypeContainer {
		need = needOf(rs)
	}
	liveBy := map[int]db.DeploymentTarget{}
	sticky := map[int]uuid.UUID{}
	for _, t := range running {
		liveBy[int(t.Instance)] = t
		sticky[int(t.Instance)] = t.HostID
	}
	out := make([]planned, 0, want)
	var toPlace []int
	for i := range want {
		if t, ok := liveBy[i]; ok && scaling {
			out = append(out, planned{instance: i, host: byID[t.HostID], keep: &t})
			continue
		}
		toPlace = append(toPlace, i)
	}

	if pin != nil && pin.Status == "removing" {
		return nil, &NoHostError{Reasons: []string{"its previous disk is still being deleted from its host; the new one is made when that is done"}}
	}
	if pin != nil {
		// The data is on one host and does not move: only that host will do.
		only := cands[:0:0]
		for _, c := range cands {
			if c.ID == pin.HostID {
				only = append(only, c)
			}
		}
		cands = only
	}
	placed, err := PlaceInstances(cands, selector, need, toPlace, sticky)
	if err != nil {
		var nh *NoHostError
		if pin != nil && errors.As(err, &nh) {
			name := pin.HostID.String()
			if h, ok := byID[pin.HostID]; ok {
				name = h.Name
			}
			why := "its disk lives on host " + name + " and cannot move to another"
			if len(nh.Reasons) == 0 {
				nh.Reasons = []string{name + " is not enrolled any more"}
			}
			return nil, &NoHostError{Reasons: append([]string{why}, nh.Reasons...)}
		}
		return nil, err
	}
	for _, p := range placed {
		out = append(out, planned{instance: p.Instance, host: byID[p.Host.ID]})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].instance < out[j].instance })
	if typ != spec.TypeContainer {
		return out, nil
	}

	// Ports are handed out under a lock per host, taken in one order so that two deployments placing on
	// the same hosts cannot wait for each other.
	locks := map[string]bool{}
	for _, p := range out {
		if p.keep == nil {
			locks[p.host.ID.String()] = true
		}
	}
	keys := make([]string, 0, len(locks))
	for k := range locks {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if err := q.LockHostPorts(ctx, k); err != nil {
			return nil, err
		}
	}
	for i := range out {
		p := &out[i]
		if p.keep != nil {
			continue
		}
		a, err := q.GetPortAllocationOnHost(ctx, db.GetPortAllocationOnHostParams{HostID: p.host.ID, ServiceEnvID: se.ID, Instance: int32(p.instance)}) //nolint:gosec // at most MaxInstances
		if errors.Is(store.NotFound(err), store.ErrNotFound) {
			a, err = q.AllocatePort(ctx, db.AllocatePortParams{
				HostID: p.host.ID, ServiceEnvID: se.ID, Column3: int32(d.Cfg.PortMin), Column4: int32(d.Cfg.PortMax), //nolint:gosec // validated config
				Instance: int32(p.instance)}) //nolint:gosec // at most MaxInstances
			if errors.Is(store.NotFound(err), store.ErrNotFound) {
				return nil, &portsExhausted{host: p.host.Name}
			}
		}
		if err != nil {
			return nil, err
		}
		p.port = int(a.Port)
	}
	return out, nil
}

// Candidates are the hosts with what is reserved on each: every service instance's size and every running
// sandbox's. own is the service environment being placed (uuid.Nil for none): what its instances hold is kept
// apart, because they are about to be replaced.
func (d *Deployer) Candidates(ctx context.Context, q *db.Queries, own uuid.UUID) ([]Candidate, map[uuid.UUID]db.Host, error) {
	hosts, err := q.ListHosts(ctx)
	if err != nil {
		return nil, nil, err
	}
	res, err := q.ListReservations(ctx)
	if err != nil {
		return nil, nil, err
	}
	sbx, err := q.ListSandboxReservations(ctx)
	if err != nil {
		return nil, nil, err
	}
	byID := map[uuid.UUID]db.Host{}
	cands := make([]Candidate, 0, len(hosts))
	for _, h := range hosts {
		byID[h.ID] = h
		c := Candidate{ID: h.ID, Name: h.Name, Online: h.Status == "online", Capabilities: h.Capabilities, OwnByInstance: map[int]Need{}}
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
			n := d.reservationOf(r.RuntimeSpec)
			c.ReservedCPU += n.CPU
			c.ReservedMemory += n.Memory
			c.Apps++
			if own != uuid.Nil && r.ServiceEnvID == own {
				c.OwnByInstance[int(r.Instance)] = n
			}
		}
		for _, r := range sbx {
			if r.HostID.UUID == h.ID {
				c.ReservedCPU += float64(r.Vcpu)
				c.ReservedMemory += int64(r.MemoryGb) << 30
				c.Apps++
			}
		}
		cands = append(cands, c)
	}
	return cands, byID, nil
}

// sized fills in the CPU and memory an instance type stands for, where the spec set none itself.
func (d *Deployer) sized(rs spec.RuntimeSpec) (spec.RuntimeSpec, error) {
	if rs.InstanceType == "" {
		return rs, nil
	}
	t, ok := d.catalog().Get(rs.InstanceType)
	if !ok {
		return rs, fmt.Errorf("the instance type %q is not offered by this platform", rs.InstanceType)
	}
	if rs.NanoCPUs == 0 {
		rs.NanoCPUs = int64(math.Round(t.CPU * 1e9))
	}
	if rs.MemoryBytes == 0 {
		rs.MemoryBytes = t.Memory
	}
	return rs, nil
}

func (d *Deployer) catalog() *compute.Catalog {
	if d.Catalog != nil {
		return d.Catalog
	}
	return compute.Default()
}

func needOf(rs spec.RuntimeSpec) Need {
	n := Need{CPU: DefaultCPU, Memory: DefaultMemory}
	if len(rs.Command) > 0 {
		// An agent that predates the field would start the image's own command and say nothing: refuse such a host.
		n.Capabilities = []string{"command"}
	}
	if rs.DiskPath != "" {
		// An agent without volumes would start the container with its disk missing, writing the data somewhere it is lost.
		n.Capabilities = append(n.Capabilities, "volumes")
	}
	if rs.NanoCPUs > 0 {
		n.CPU = float64(rs.NanoCPUs) / 1e9
	}
	if rs.MemoryBytes > 0 {
		n.Memory = rs.MemoryBytes
	}
	return n
}

// reservationOf is what a stored runtime spec has asked of its host.
func (d *Deployer) reservationOf(raw []byte) Need {
	rs, err := spec.ParseRuntimeSpec(raw)
	if err != nil {
		return Need{CPU: DefaultCPU, Memory: DefaultMemory}
	}
	if sized, err := d.sized(rs); err == nil {
		rs = sized
	}
	return needOf(rs)
}

// dispatch assembles the command that deploys one instance and hands it to the gateway.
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
	if rs, err = d.sized(rs); err != nil {
		return d.failEarly(ctx, dep, tg, err.Error(), nil)
	}
	vars, err := d.loadVars(ctx, dep.OrgID, dep.ServiceEnvID)
	if err != nil {
		return err
	}
	in := Input{
		OrgID: dep.OrgID, ServiceID: detail.ServiceID, ServiceEnvID: dep.ServiceEnvID, ServiceName: detail.ServiceName,
		EnvName: detail.EnvironmentName, Sha: dep.Sha, Type: dep.ServiceType, Artifact: dep.Artifact, Spec: rs, Vars: vars,
		RegistryAddr: d.Registry.Addr, Instance: int(tg.Instance),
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
	return d.event(ctx, dep, "submitted", d.label(ctx, dep, tg)+"sent to the host")
}

// label prefixes a deployment event with the instance it is about, when the deployment has several.
func (d *Deployer) label(ctx context.Context, dep db.Deployment, tg db.DeploymentTarget) string {
	ts, err := d.Store.ListTargetsOfDeployment(ctx, dep.ID)
	if err != nil || len(ts) < 2 {
		return ""
	}
	return fmt.Sprintf("instance %d: ", tg.Instance)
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
	own := map[string]bool{}
	for _, r := range rows {
		v, err := d.Vault.Open(ctx, org, serviceEnv, r.Key, r.ValueEnc)
		if err != nil {
			return nil, fmt.Errorf("variable %s: %w", r.Key, err)
		}
		own[r.Key] = true
		out = append(out, Var{Key: r.Key, Value: string(v), Secret: r.IsSecret})
	}
	// The team's shared variables linked to this project; the service's own win over them.
	shared, err := d.Store.ListSharedEnvVarsForServiceEnv(ctx, db.ListSharedEnvVarsForServiceEnvParams{OrgID: org, ID: serviceEnv})
	if err != nil {
		return nil, err
	}
	for _, r := range shared {
		if own[r.Key] {
			continue
		}
		v, err := d.Vault.Open(ctx, org, uuid.Nil, r.Key, r.ValueEnc)
		if err != nil {
			return nil, fmt.Errorf("shared variable %s: %w", r.Key, err)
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

// failEarly ends a deployment whose command for one instance was never sent.
func (d *Deployer) failEarly(ctx context.Context, dep db.Deployment, tg db.DeploymentTarget, msg string, secrets []string) error {
	msg = redact(msg, secrets)
	if err := d.finishTarget(ctx, dep, tg, "failed", msg, "", "CONFIG"); err != nil {
		return err
	}
	return d.complete(ctx, dep, "failed", msg)
}

// rollout is what await remembers while it works through a deployment's instances.
type rollout struct {
	lastProgress string
	cancelSent   bool
	// current is the target being waited for, and since when.
	current uuid.UUID
	since   time.Time
}

// await carries a deployment through its instances, one at a time (at most one instance of the
// service is being replaced at any moment), until every one has the new release or one fails. It can
// be called again after a crash and carries on with the instance the records say is next.
func (d *Deployer) await(ctx context.Context, id uuid.UUID) error {
	var r rollout
	poll := d.Cfg.Poll
	for {
		dep, err := d.Store.GetDeployment(ctx, id)
		if err != nil {
			return err
		}
		if dep.Status != "in_progress" {
			return nil
		}
		targets, err := d.Store.ListTargetsOfDeployment(ctx, id)
		if err != nil {
			return err
		}
		var tg *db.DeploymentTarget
		work := 0
		for i := range targets {
			if !targets[i].Kept {
				work++
			}
			if tg == nil && !targets[i].Kept && targets[i].FinishedAt == nil {
				tg = &targets[i]
			}
		}
		if tg == nil {
			return d.complete(ctx, dep, "succeeded", "")
		}
		if r.current != tg.ID {
			r = rollout{current: tg.ID, since: d.now()}
		}
		multi := len(targets) > 1
		prefix := ""
		if multi {
			prefix = fmt.Sprintf("instance %d: ", tg.Instance)
		}
		if tg.Status == "pending" {
			if err := d.drain(ctx, dep, *tg, targets); err != nil {
				return err
			}
		}
		cmd, err := d.Gateway.Command(ctx, tg.RequestID)
		switch {
		case errors.Is(err, agentgw.ErrHostNotFound):
			// Recorded but never sent: we crashed in between. Send it now.
			if err := d.dispatch(ctx, dep, *tg); err != nil {
				return err
			}
			continue
		case err != nil:
			return err
		}

		if dep.CancelRequestedAt != nil && !r.cancelSent {
			r.cancelSent = true
			if err := d.Gateway.Cancel(ctx, tg.RequestID); err != nil {
				d.Log.WarnContext(ctx, "cancel a deployment command", "deployment_id", id.String(), "err", err)
			}
			continue
		}
		if p := string(cmd.Progress); p != "" && p != r.lastProgress {
			r.lastProgress = p
			var pr struct{ Phase, Detail string }
			_ = json.Unmarshal(cmd.Progress, &pr)
			if cmd.Status == "accepted" || pr.Phase != "" {
				_ = d.event(ctx, dep, "progress", prefix+strings.TrimSpace(pr.Phase+" "+pr.Detail))
			}
		}
		if cmd.Status == "accepted" && tg.Status == "pending" {
			_ = d.Store.SetDeploymentTargetStatus(ctx, db.SetDeploymentTargetStatusParams{ID: tg.ID, Status: "running"})
			_ = d.event(ctx, dep, "accepted", prefix+"the host started the deployment")
		}

		// fail ends the deployment at this instance: the host rolled it back on its own, the instances
		// that were not reached are left as they are, and the ones already replaced run the new release.
		fail := func(status, msg, tail, code string) error {
			if err := d.finishTarget(ctx, dep, *tg, status, msg, tail, code); err != nil {
				return err
			}
			if multi && tg.Instance > 0 && status == "failed" {
				msg = fmt.Sprintf("instance %d failed (%s); the %d before it already run the new release, the others still run the old one", tg.Instance, msg, tg.Instance)
			} else if multi && status == "failed" {
				msg = fmt.Sprintf("instance %d failed (%s); the others still run the old release", tg.Instance, msg)
			}
			return d.complete(ctx, dep, status, msg)
		}
		switch cmd.Status {
		case "succeeded":
			if err := d.finishTarget(ctx, dep, *tg, "succeeded", "", "", ""); err != nil {
				return err
			}
			d.undrain(ctx, dep, *tg, targets)
			continue
		case "canceled":
			return fail("canceled", "canceled", "", "CANCELLED")
		case "expired":
			return fail("failed", "the host did not take the deployment in time (is it online?)", "", "UNDELIVERABLE")
		case "interrupted":
			return fail("failed", "the connection to the host was lost while it was deploying; deploy again to be sure of its state", "", "INTERRUPTED")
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
			return fail(status, msg, e.Detail, e.Code)
		}

		if limit := d.Cfg.QueueTimeout + d.Cfg.RunTimeout; d.now().Sub(r.since) > limit {
			_ = d.Gateway.Cancel(ctx, tg.RequestID)
			return fail("failed", fmt.Sprintf("the host did not finish within %s", limit), "", "TIMEOUT")
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(poll):
		}
	}
}

// liveTarget is the target of the live release that this instance replaces in place: the same instance on
// the same host and port. It is nil when the instance is new or moves.
func (d *Deployer) liveTarget(ctx context.Context, dep db.Deployment, tg db.DeploymentTarget) *db.DeploymentTarget {
	se, err := d.Store.GetServiceEnvDetail(ctx, dep.ServiceEnvID)
	if err != nil || !se.CurrentDeploymentID.Valid {
		return nil
	}
	live, err := d.Store.GetDeploymentTargetOfInstance(ctx, db.GetDeploymentTargetOfInstanceParams{DeploymentID: se.CurrentDeploymentID.UUID, Instance: tg.Instance})
	if err != nil || live.HostID != tg.HostID || live.Port != tg.Port {
		return nil
	}
	return &live
}

// drain takes the instance that is about to be replaced out of the router's rotation, and waits for the
// router to notice, so that the swap does not drop requests. It does nothing when the service has no
// other instance to take the traffic: a single instance is replaced as it always was.
func (d *Deployer) drain(ctx context.Context, dep db.Deployment, tg db.DeploymentTarget, targets []db.DeploymentTarget) error {
	if len(targets) < 2 || dep.ServiceType != spec.TypeContainer {
		return nil
	}
	live := d.liveTarget(ctx, dep, tg)
	if live == nil || live.DrainingAt != nil {
		return nil
	}
	se, err := d.Store.GetServiceEnvDetail(ctx, dep.ServiceEnvID)
	if err != nil {
		return err
	}
	serving, err := d.Store.ListTargetsOfDeployment(ctx, se.CurrentDeploymentID.UUID)
	if err != nil {
		return err
	}
	if len(serving) < 2 {
		return nil
	}
	if err := d.Store.SetTargetDraining(ctx, db.SetTargetDrainingParams{ID: live.ID, Draining: true}); err != nil {
		return err
	}
	_ = d.event(ctx, dep, "draining", fmt.Sprintf("instance %d: taken out of rotation while it is replaced", tg.Instance))
	return d.wait(ctx, d.Cfg.DrainDelay)
}

// undrain puts a replaced instance back in the router's rotation.
func (d *Deployer) undrain(ctx context.Context, dep db.Deployment, tg db.DeploymentTarget, _ []db.DeploymentTarget) {
	live := d.liveTarget(ctx, dep, tg)
	if live == nil || live.DrainingAt == nil {
		return
	}
	if err := d.Store.SetTargetDraining(ctx, db.SetTargetDrainingParams{ID: live.ID, Draining: false}); err != nil {
		d.Log.WarnContext(ctx, "put an instance back in rotation", "deployment_id", dep.ID.String(), "err", err)
	}
}

// wait sleeps for the delay, or until the context ends.
func (d *Deployer) wait(ctx context.Context, delay time.Duration) error {
	if delay <= 0 {
		return nil
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(delay):
		return nil
	}
}

// finishTarget records how one instance's command ended.
func (d *Deployer) finishTarget(ctx context.Context, dep db.Deployment, tg db.DeploymentTarget, status, msg, logTail, code string) error {
	msg, logTail = d.scrub(ctx, dep, status, msg, logTail)
	var detail, tail, errCode *string
	if msg != "" {
		detail = &msg
	}
	if logTail != "" {
		tail = &logTail
	}
	if code != "" {
		errCode = &code
	}
	return d.Store.FinishDeploymentTarget(ctx, db.FinishDeploymentTargetParams{ID: tg.ID, Status: status, Detail: detail, LogTail: tail, ErrorCode: errCode})
}

// scrub removes secrets from what a host sent back, and bounds it. What a host sends back may quote the
// environment it was given: the host redacts what it was told is secret, and this is the second line of defence.
func (d *Deployer) scrub(ctx context.Context, dep db.Deployment, status, msg, logTail string) (string, string) {
	var secrets []string
	if status != "succeeded" {
		if vars, err := d.loadVars(ctx, dep.OrgID, dep.ServiceEnvID); err == nil {
			rs, _ := spec.ParseRuntimeSpec(dep.RuntimeSpec)
			secrets = secretValues(vars, rs)
		}
	}
	msg, logTail = redact(msg, secrets), redact(logTail, secrets)
	if len(logTail) > maxLogTail {
		logTail = logTail[len(logTail)-maxLogTail:]
	}
	return msg, logTail
}

// stop is a container to remove from a host.
type stop struct {
	host uuid.UUID
	app  string
}

// complete records how a deployment ended. Only a success moves what is deployed (and the number of
// instances); a failure leaves the service environment as it was, and gives back the ports of attempts
// that nothing live uses and the containers they started.
func (d *Deployer) complete(ctx context.Context, dep db.Deployment, status, msg string) error {
	msg, _ = d.scrub(ctx, dep, status, msg, "")
	var stops []stop
	var finished db.Deployment
	err := d.Store.WithPgxTx(ctx, func(_ pgx.Tx, q *db.Queries) error {
		stops = nil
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
		targets, err := q.ListTargetsOfDeployment(ctx, dep.ID)
		if err != nil {
			return err
		}
		// Instances the deployment never reached are not left looking as if they were still to come.
		for _, t := range targets {
			if t.FinishedAt == nil {
				note := "not attempted"
				if err := q.FinishDeploymentTarget(ctx, db.FinishDeploymentTargetParams{ID: t.ID, Status: "canceled", Detail: &note}); err != nil {
					return err
				}
			}
		}
		var live []db.DeploymentTarget
		if se.CurrentDeploymentID.Valid {
			if live, err = q.ListTargetsOfDeployment(ctx, se.CurrentDeploymentID.UUID); err != nil {
				return err
			}
		}
		liveBy := map[int32]db.DeploymentTarget{}
		for _, t := range live {
			liveBy[t.Instance] = t
		}
		container := dep.ServiceType == spec.TypeContainer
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
				DeployedInstances: int32(max(1, len(targets))), //nolint:gosec // at most MaxInstances
			}); err != nil {
				return err
			}
			if container {
				newBy := map[int32]db.DeploymentTarget{}
				for _, t := range targets {
					newBy[t.Instance] = t
				}
				for _, old := range live {
					if n, ok := newBy[old.Instance]; ok && n.HostID == old.HostID {
						continue
					}
					// Removed or moved: its container and port are released once it can be told.
					if err := q.DeletePortAllocation(ctx, db.DeletePortAllocationParams{HostID: old.HostID, ServiceEnvID: se.ID, Instance: old.Instance}); err != nil {
						return err
					}
					if old.App != nil {
						stops = append(stops, stop{old.HostID, *old.App})
					}
				}
			}
		} else if container {
			for _, t := range targets {
				if t.Kept {
					continue
				}
				if l, ok := liveBy[t.Instance]; ok && l.HostID == t.HostID {
					continue // the live instance holds this port
				}
				// The attempt's port was never used by anything that still runs; a container it did
				// manage to start is stopped.
				if err := q.DeletePortAllocation(ctx, db.DeletePortAllocationParams{HostID: t.HostID, ServiceEnvID: se.ID, Instance: t.Instance}); err != nil {
					return err
				}
				if t.Status == "succeeded" && t.App != nil {
					stops = append(stops, stop{t.HostID, *t.App})
				}
			}
		}
		if se.CurrentDeploymentID.Valid {
			// Whatever was taken out of rotation for this deployment is put back (after a success it is
			// no longer routed at all).
			if err := q.ClearDrainingOfDeployment(ctx, se.CurrentDeploymentID.UUID); err != nil {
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
	if len(stops) > 0 {
		if status == "succeeded" {
			// The router stopped sending them requests when the release moved; give those already
			// on their way time to finish before the containers go.
			if err := d.wait(ctx, d.Cfg.DrainDelay); err != nil {
				return err
			}
		}
		d.stopApps(ctx, finished, stops)
	}
	if status == "succeeded" {
		if err := d.EnsurePlatformDomain(ctx, dep.ServiceEnvID); err != nil {
			d.Log.ErrorContext(ctx, "name a service environment", "service_env_id", dep.ServiceEnvID.String(), "err", err)
		}
	}
	d.report(ctx, finished, map[string]string{"succeeded": "success", "failed": "failure", "canceled": "inactive"}[status], msg)
	return nil
}

// stopApps tells hosts to remove containers. The commands wait in the outbox for as long as a host is away.
func (d *Deployer) stopApps(ctx context.Context, dep db.Deployment, stops []stop) {
	for _, s := range stops {
		cmd := &pb.ControlMessage{Payload: &pb.ControlMessage_StopContainer{StopContainer: &pb.StopContainer{App: s.app, Remove: true}}}
		if _, err := d.Gateway.SubmitAs(ctx, s.host, "c-"+uuid.NewString(), cmd, time.Time{}); err != nil {
			d.Log.WarnContext(ctx, "remove a container that is no longer wanted", "deployment_id", dep.ID.String(), "app", s.app, "err", err)
		}
	}
}

// StopRunning tells the hosts a service environment's containers are on to remove them. A static site has
// nothing to stop: the router stops serving it. The commands wait in the outbox while a host is away.
func (d *Deployer) StopRunning(ctx context.Context, serviceEnvID uuid.UUID) error {
	se, err := d.Store.GetServiceEnvDetail(ctx, serviceEnvID)
	if err != nil {
		return err
	}
	if se.ServiceType != spec.TypeContainer || !se.CurrentDeploymentID.Valid {
		return nil
	}
	targets, err := d.Store.ListTargetsOfDeployment(ctx, se.CurrentDeploymentID.UUID)
	if err != nil {
		return err
	}
	var firstErr error
	for _, tg := range targets {
		app := InstanceApp(serviceEnvID, int(tg.Instance))
		cmd := &pb.ControlMessage{Payload: &pb.ControlMessage_StopContainer{StopContainer: &pb.StopContainer{App: app, Remove: true}}}
		if _, err := d.Gateway.SubmitAs(ctx, tg.HostID, "c-"+uuid.NewString(), cmd, time.Time{}); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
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
	if dep.Status == "pending" {
		m := msg
		if fin, err := d.Store.FinishDeployment(ctx, db.FinishDeploymentParams{ID: id, Status: "failed", Error: &m}); err == nil {
			if err := recordStatus(ctx, d.Store.Queries, fin, "failed", msg); err != nil {
				d.Log.ErrorContext(ctx, "record the end of an abandoned deployment", "deployment_id", id.String(), "err", err)
			}
			d.report(ctx, fin, "error", msg)
		}
		return
	}
	if err := d.complete(ctx, dep, "failed", msg); err != nil {
		d.Log.ErrorContext(ctx, "end an abandoned deployment", "deployment_id", id.String(), "err", err)
	}
}
