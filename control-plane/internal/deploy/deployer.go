package deploy

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	pb "transform-deploy/control-plane/gen/deployer/v1"
	"transform-deploy/control-plane/internal/blob"
	"transform-deploy/control-plane/internal/compute"
	"transform-deploy/control-plane/internal/config"
	"transform-deploy/control-plane/internal/registry"
	"transform-deploy/control-plane/internal/secrets"
	"transform-deploy/control-plane/internal/store"
	"transform-deploy/control-plane/internal/store/db"
	"transform-deploy/core/spec"
	"transform-deploy/core/watch"
)

// Trigger values of a deployment.
const (
	TriggerPush      = "push"
	TriggerManual    = "manual"
	TriggerRollback  = "rollback"
	TriggerEnvChange = "env_change"
	TriggerScale     = "scale"
)

// Gateway is the part of the agent gateway the deployer uses.
type Gateway interface {
	SubmitAs(ctx context.Context, hostID uuid.UUID, id string, cmd *pb.ControlMessage, deadline time.Time) (string, error)
	Command(ctx context.Context, requestID string) (db.AgentCommand, error)
	Cancel(ctx context.Context, requestID string) error
}

// Enqueuer schedules a deployment to be driven, in the transaction that created it.
type Enqueuer interface {
	EnqueueDeploy(ctx context.Context, tx pgx.Tx, deploymentID uuid.UUID) error
}

// Reporter hears about deployments, to tell the Git provider. It must not
// block or fail the deployment: errors are its own to log.
type Reporter interface {
	Report(ctx context.Context, r Report)
}

// Report is a change in a deployment's state.
type Report struct {
	Deployment db.Deployment
	ServiceEnv db.GetServiceEnvDetailRow
	// State is "in_progress", "success", "failure", "error" or "inactive".
	State       string
	Description string
}

// SnoozeError asks for the deployment's job to be tried again later without
// counting as a failed attempt.
type SnoozeError struct {
	After  time.Duration
	Reason string
}

func (e *SnoozeError) Error() string { return fmt.Sprintf("deployment waits: %s", e.Reason) }

// Deployer plans deployments and drives them to the end.
type Deployer struct {
	Store    *store.Store
	Log      *slog.Logger
	Gateway  Gateway
	Vault    *secrets.Vault
	Jobs     Enqueuer
	Registry config.Registry
	Tickets  registry.Tickets
	// Blob presigns static site archives; only S3 can.
	Blob blob.Store
	Cfg  config.Deploy
	// Catalog is the set of instance types; the built-in one when nil.
	Catalog *compute.Catalog
	// Edge says what platform domain services are named under; its zero value turns naming off.
	Edge     config.Edge
	Reporter Reporter
	Now      func() time.Time
}

func (d *Deployer) now() time.Time {
	if d.Now != nil {
		return d.Now()
	}
	return time.Now()
}

// PlanInput describes a deployment to create.
type PlanInput struct {
	ServiceEnvID uuid.UUID
	BuildID      uuid.UUID
	Trigger      string
	// Sha is the commit the artifact was built from (or, for an environment change, the one running).
	Sha         string
	Artifact    string
	RuntimeSpec []byte
	ServiceType string
	Force       bool
	// PushID, DecisionID and PushSeq are set for deployments that a push asked for.
	PushID     uuid.NullUUID
	DecisionID uuid.NullUUID
	PushSeq    *int64
	// RequestedBy is the user behind a manual deployment.
	RequestedBy uuid.NullUUID
}

// PlanTx records a deployment and schedules it, inside the caller's transaction.
//
// Pushes are ordered: a deployment for a push is not made while a later push
// already has one waiting, running or live for the same service environment
// (it is recorded as superseded, so the history says why nothing happened).
// Any other new deployment replaces the ones still waiting. Running ones are not
// interrupted: the new one starts when they end.
func (d *Deployer) PlanTx(ctx context.Context, tx pgx.Tx, q *db.Queries, org uuid.UUID, in PlanInput) (db.Deployment, error) {
	se, err := q.LockServiceEnv(ctx, in.ServiceEnvID)
	if err != nil {
		return db.Deployment{}, err
	}
	if se.OrgID != org {
		return db.Deployment{}, store.ErrNotFound
	}
	if in.Trigger == TriggerPush && !in.Force && in.ServiceType == spec.TypeContainer && se.DeployedReleaseKey != nil &&
		*se.DeployedReleaseKey == watch.ReleaseKeyJSON(in.Artifact, in.RuntimeSpec, se.EnvVersion) {
		// Same release as the one running, so the push is here because the number of instances changed.
		if rs, err := spec.ParseRuntimeSpec(in.RuntimeSpec); err == nil && rs.Count() != int(se.DeployedInstances) {
			in.Trigger = TriggerScale
		}
	}
	p := db.InsertDeploymentParams{
		OrgID: org, ServiceEnvID: se.ID, BuildID: in.BuildID, PushID: in.PushID, DecisionID: in.DecisionID,
		ReleaseKey: watch.ReleaseKeyJSON(in.Artifact, in.RuntimeSpec, se.EnvVersion), Trigger: in.Trigger, Status: "pending",
		Sha: in.Sha, Artifact: in.Artifact, RuntimeSpec: in.RuntimeSpec, ServiceType: in.ServiceType, EnvVersion: se.EnvVersion,
		PushSeq: in.PushSeq, Force: in.Force, RequestedBy: in.RequestedBy,
	}
	if in.PushSeq != nil {
		newer, err := q.NewerPushDeploymentExists(ctx, db.NewerPushDeploymentExistsParams{ServiceEnvID: se.ID, PushSeq: in.PushSeq})
		if err != nil {
			return db.Deployment{}, err
		}
		if newer {
			msg := "a newer push is already being deployed"
			p.Status, p.Error = "superseded", &msg
		}
	}
	dep, err := q.InsertDeployment(ctx, p)
	if err != nil {
		if errors.Is(store.NotFound(err), store.ErrNotFound) {
			// The decision already has its deployment (a retry, or the sweeper got there first).
			return db.Deployment{}, ErrAlreadyPlanned
		}
		return db.Deployment{}, err
	}
	if dep.Status != "pending" {
		return dep, nil
	}
	if _, err := q.SupersedePendingDeployments(ctx, db.SupersedePendingDeploymentsParams{ServiceEnvID: se.ID, ID: dep.ID}); err != nil {
		return db.Deployment{}, err
	}
	if err := q.InsertDeploymentEvent(ctx, db.InsertDeploymentEventParams{
		OrgID: org, DeploymentID: dep.ID, Kind: "planned", Message: planMessage(in)}); err != nil {
		return db.Deployment{}, err
	}
	if err := d.Jobs.EnqueueDeploy(ctx, tx, dep.ID); err != nil {
		return db.Deployment{}, fmt.Errorf("enqueue deployment: %w", err)
	}
	return dep, nil
}

// ErrAlreadyPlanned is returned when a decision already has a deployment.
var ErrAlreadyPlanned = errors.New("the decision already has a deployment")

func planMessage(in PlanInput) string {
	switch in.Trigger {
	case TriggerPush:
		return "deployment requested by a push"
	case TriggerRollback:
		return "rollback requested"
	case TriggerEnvChange:
		return "environment variables changed"
	case TriggerScale:
		return "the number of instances changed"
	}
	return "deployment requested"
}

// PlanDecision plans the deployment a "redeploy" decision asks for, in the
// resolver's transaction. A decision for a build still being built is planned
// later, by PlanForBuild, when the build succeeds.
func (d *Deployer) PlanDecision(ctx context.Context, tx pgx.Tx, q *db.Queries, org uuid.UUID, decisionID, pushID uuid.UUID, pushSeq int64, sha string,
	se db.ServiceEnv, b db.Build, runtimeSpec []byte, serviceType string, force bool) error {
	artifact := b.ArtifactSha256
	if b.ImageDigest != nil {
		artifact = b.ImageDigest
	}
	if artifact == nil {
		return fmt.Errorf("build %s has no artifact", b.ID)
	}
	_, err := d.PlanTx(ctx, tx, q, org, PlanInput{
		ServiceEnvID: se.ID, BuildID: b.ID, Trigger: TriggerPush, Sha: sha, Artifact: *artifact, RuntimeSpec: runtimeSpec,
		ServiceType: serviceType, Force: force, PushID: uuid.NullUUID{UUID: pushID, Valid: true},
		DecisionID: uuid.NullUUID{UUID: decisionID, Valid: true}, PushSeq: &pushSeq,
	})
	if errors.Is(err, ErrAlreadyPlanned) {
		return nil
	}
	return err
}

// PlanForBuild plans the deployments that wait for a build (all of them when
// buildID is the zero UUID): every "build" decision whose build succeeded, that no
// later push has overruled and that has no deployment yet. It is safe to call
// repeatedly. It returns how many deployments it planned.
func (d *Deployer) PlanForBuild(ctx context.Context, buildID uuid.UUID, limit int32) (int, error) {
	arg := uuid.NullUUID{UUID: buildID, Valid: buildID != uuid.Nil}
	rows, err := d.Store.ListDecisionsToDeploy(ctx, db.ListDecisionsToDeployParams{BuildID: arg, MaxRows: limit})
	if err != nil {
		return 0, err
	}
	n := 0
	for _, r := range rows {
		artifact := r.ArtifactSha256
		if r.ImageDigest != nil {
			artifact = r.ImageDigest
		}
		if artifact == nil {
			continue
		}
		seq := r.PushSeq
		err := d.Store.WithPgxTx(ctx, func(tx pgx.Tx, q *db.Queries) error {
			se, err := q.GetServiceEnvForDecision(ctx, db.GetServiceEnvForDecisionParams{ServiceID: r.ServiceID, EnvironmentID: r.EnvironmentID})
			if err != nil {
				return err
			}
			_, err = d.PlanTx(ctx, tx, q, r.OrgID, PlanInput{
				ServiceEnvID: se.ID, BuildID: r.BuildID.UUID, Trigger: TriggerPush, Sha: r.AfterSha, Artifact: *artifact,
				RuntimeSpec: r.RuntimeSpec, ServiceType: r.ServiceType, Force: r.PushForce,
				PushID: uuid.NullUUID{UUID: r.PushID, Valid: true}, DecisionID: uuid.NullUUID{UUID: r.DecisionID, Valid: true}, PushSeq: &seq,
			})
			return err
		})
		switch {
		case err == nil:
			n++
		case errors.Is(err, ErrAlreadyPlanned):
		default:
			d.Log.ErrorContext(ctx, "plan a deployment for a finished build", "decision_id", r.DecisionID.String(), "err", err)
		}
	}
	return n, nil
}

// Sweep plans deployments that were missed (a worker died between finishing a
// build and saying so) and nudges deployments whose job has gone missing.
func (d *Deployer) Sweep(ctx context.Context) error {
	d.backfillDomains(ctx)
	if _, err := d.Store.ClearStaleDraining(ctx); err != nil {
		d.Log.WarnContext(ctx, "put instances back in rotation", "err", err)
	}
	if _, err := d.PlanForBuild(ctx, uuid.Nil, 100); err != nil {
		return err
	}
	stuck := d.Cfg.QueueTimeout + d.Cfg.RunTimeout + 2*time.Minute
	ids, err := d.Store.ListStuckDeployments(ctx, stuck.Seconds())
	if err != nil {
		return err
	}
	for _, id := range ids {
		if err := d.Store.WithPgxTx(ctx, func(tx pgx.Tx, _ *db.Queries) error { return d.Jobs.EnqueueDeploy(ctx, tx, id) }); err != nil {
			d.Log.ErrorContext(ctx, "re-enqueue a deployment", "deployment_id", id.String(), "err", err)
		}
	}
	return nil
}
