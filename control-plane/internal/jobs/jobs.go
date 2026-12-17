package jobs

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"
	"github.com/riverqueue/river/rivertype"

	"transform-deploy/control-plane/internal/build"
	"transform-deploy/control-plane/internal/deploy"
	"transform-deploy/control-plane/internal/pipeline"
)

// Queue names.
const (
	QueueResolve = "resolve"
	QueueBuild   = "build"
	QueueDeploy  = "deploy"
)

// ResolvePushArgs asks for a push to be resolved into decisions.
type ResolvePushArgs struct {
	PushID uuid.UUID `json:"push_id"`
}

// Kind implements river.JobArgs.
func (ResolvePushArgs) Kind() string { return "resolve_push" }

// InsertOpts implements river.JobArgsWithInsertOpts.
func (ResolvePushArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{Queue: QueueResolve, MaxAttempts: 8}
}

// BuildArgs asks for one build to run.
type BuildArgs struct {
	BuildID uuid.UUID `json:"build_id"`
}

// Kind implements river.JobArgs.
func (BuildArgs) Kind() string { return "build" }

// InsertOpts implements river.JobArgsWithInsertOpts.
func (BuildArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{Queue: QueueBuild, MaxAttempts: 3}
}

// DeployArgs asks for one deployment to be carried out.
type DeployArgs struct {
	DeploymentID uuid.UUID `json:"deployment_id"`
}

// Kind implements river.JobArgs.
func (DeployArgs) Kind() string { return "deploy" }

// InsertOpts implements river.JobArgsWithInsertOpts. A deployment has one job:
// asking again while it is waiting or running changes nothing.
func (DeployArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{
		Queue: QueueDeploy, MaxAttempts: 5,
		UniqueOpts: river.UniqueOpts{ByArgs: true, ByState: []rivertype.JobState{
			rivertype.JobStateAvailable, rivertype.JobStatePending, rivertype.JobStateRunning,
			rivertype.JobStateRetryable, rivertype.JobStateScheduled}},
	}
}

// PlanDeploysArgs asks for the deployments a finished build is waiting for to be planned
// (the zero BuildID: every one that is waiting).
type PlanDeploysArgs struct {
	BuildID uuid.UUID `json:"build_id"`
}

// Kind implements river.JobArgs.
func (PlanDeploysArgs) Kind() string { return "plan_deploys" }

// InsertOpts implements river.JobArgsWithInsertOpts.
func (PlanDeploysArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{Queue: QueueDeploy, MaxAttempts: 8}
}

// Client wraps River with the control plane's job kinds.
type Client struct {
	*river.Client[pgx.Tx]
	// Resolver does the work of ResolvePushArgs jobs. Set it after construction:
	// the resolver itself needs the client to enqueue builds.
	Resolver *pipeline.Resolver
	// Builds does the work of BuildArgs jobs; only the worker role sets it.
	Builds BuildRunner
	// BuildTimeout bounds one attempt of a build job.
	BuildTimeout time.Duration
	// Deploys does the work of deployment jobs; the api role sets it.
	Deploys *deploy.Deployer
}

// BuildRunner runs one queued build. See build.Runner.RunBuild.
type BuildRunner interface {
	RunBuild(ctx context.Context, id uuid.UUID, final bool) error
}

// NewClient creates a client on pool. When runResolve is false it can only insert jobs.
func NewClient(pool *pgxpool.Pool, log *slog.Logger, runResolve bool, deployConcurrency int) (*Client, error) {
	c := &Client{}
	workers := river.NewWorkers()
	river.AddWorker(workers, &resolveWorker{c: c})
	river.AddWorker(workers, &buildWorker{c: c})
	river.AddWorker(workers, &deployWorker{c: c})
	river.AddWorker(workers, &planDeploysWorker{c: c})
	river.AddWorker(workers, &sweepWorker{c: c})

	cfg := &river.Config{Workers: workers, Logger: log}
	if runResolve {
		cfg.Queues = map[string]river.QueueConfig{QueueResolve: {MaxWorkers: 4}, QueueDeploy: {MaxWorkers: max(deployConcurrency, 1)}}
		// Deployments wait on their hosts, so a job that died with its process is rescued sooner than River's hour.
		cfg.RescueStuckJobsAfter = 20 * time.Minute
		cfg.PeriodicJobs = []*river.PeriodicJob{river.NewPeriodicJob(
			river.PeriodicInterval(30*time.Second),
			func() (river.JobArgs, *river.InsertOpts) { return SweepDeploysArgs{}, nil },
			&river.PeriodicJobOpts{RunOnStart: true},
		)}
	}
	rc, err := river.NewClient(riverpgxv5.New(pool), cfg)
	if err != nil {
		return nil, fmt.Errorf("job client: %w", err)
	}
	c.Client = rc
	return c, nil
}

// NewBuildClient creates the client of the worker role: it runs only build jobs,
// concurrency at a time. timeout bounds one attempt and should exceed the
// builder's own limit, which is what normally ends a build.
func NewBuildClient(pool *pgxpool.Pool, log *slog.Logger, runner BuildRunner, concurrency int, timeout time.Duration) (*Client, error) {
	c := &Client{Builds: runner, BuildTimeout: timeout}
	workers := river.NewWorkers()
	river.AddWorker(workers, &resolveWorker{c: c})
	river.AddWorker(workers, &buildWorker{c: c})
	river.AddWorker(workers, &deployWorker{c: c})
	river.AddWorker(workers, &planDeploysWorker{c: c})
	river.AddWorker(workers, &sweepWorker{c: c})
	rc, err := river.NewClient(riverpgxv5.New(pool), &river.Config{
		Workers: workers, Logger: log,
		Queues: map[string]river.QueueConfig{QueueBuild: {MaxWorkers: max(concurrency, 1)}},
		// A build that outlives its timeout is stuck; give it back to the queue.
		RescueStuckJobsAfter: timeout + 10*time.Minute,
	})
	if err != nil {
		return nil, fmt.Errorf("job client: %w", err)
	}
	c.Client = rc
	return c, nil
}

// EnqueueBuild implements pipeline.Enqueuer.
func (c *Client) EnqueueBuild(ctx context.Context, tx pgx.Tx, buildID uuid.UUID) error {
	_, err := c.InsertTx(ctx, tx, BuildArgs{BuildID: buildID}, nil)
	return err
}

// EnqueueResolve schedules a push to be resolved. Call it in the transaction that stored the push.
func (c *Client) EnqueueResolve(ctx context.Context, tx pgx.Tx, pushID uuid.UUID) error {
	_, err := c.InsertTx(ctx, tx, ResolvePushArgs{PushID: pushID}, nil)
	return err
}

type resolveWorker struct {
	river.WorkerDefaults[ResolvePushArgs]
	c *Client
}

// Timeout bounds one attempt: a clone of a large repository is the slow part.
func (w *resolveWorker) Timeout(*river.Job[ResolvePushArgs]) time.Duration { return 10 * time.Minute }

func (w *resolveWorker) Work(ctx context.Context, job *river.Job[ResolvePushArgs]) error {
	if w.c.Resolver == nil {
		return errors.New("resolver is not configured")
	}
	err := w.c.Resolver.ResolvePush(ctx, job.Args.PushID, job.Attempt >= job.MaxAttempts)
	var sn *pipeline.SnoozeError
	if errors.As(err, &sn) {
		return river.JobSnooze(sn.After) // GitHub asked us to wait: do not burn an attempt
	}
	return err
}

// buildWorker runs build jobs in the worker role. In the api role it exists only
// so that builds can be enqueued; no queue runs it there.
type buildWorker struct {
	river.WorkerDefaults[BuildArgs]
	c *Client
}

// Timeout bounds one attempt.
func (w *buildWorker) Timeout(*river.Job[BuildArgs]) time.Duration {
	if w.c.BuildTimeout > 0 {
		return w.c.BuildTimeout
	}
	return 45 * time.Minute
}

func (w *buildWorker) Work(ctx context.Context, job *river.Job[BuildArgs]) error {
	if w.c.Builds == nil {
		return errors.New("no builder is running in this process")
	}
	err := w.c.Builds.RunBuild(ctx, job.Args.BuildID, job.Attempt >= job.MaxAttempts)
	var sn *build.SnoozeError
	if errors.As(err, &sn) {
		return river.JobSnooze(sn.After)
	}
	return err
}

// EnqueueDeploy implements deploy.Enqueuer.
func (c *Client) EnqueueDeploy(ctx context.Context, tx pgx.Tx, id uuid.UUID) error {
	_, err := c.InsertTx(ctx, tx, DeployArgs{DeploymentID: id}, nil)
	return err
}

// BuildFinished schedules the deployments that wait for a build. The worker role
// calls it when a build succeeds; if it never gets to, the periodic sweep does it.
func (c *Client) BuildFinished(ctx context.Context, buildID uuid.UUID) error {
	_, err := c.Insert(ctx, PlanDeploysArgs{BuildID: buildID}, nil)
	return err
}

// SweepDeploysArgs asks for missed deployments to be planned and lost jobs nudged.
type SweepDeploysArgs struct{}

// Kind implements river.JobArgs.
func (SweepDeploysArgs) Kind() string { return "sweep_deploys" }

// InsertOpts implements river.JobArgsWithInsertOpts.
func (SweepDeploysArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{Queue: QueueDeploy, MaxAttempts: 1,
		UniqueOpts: river.UniqueOpts{ByArgs: true, ByPeriod: 20 * time.Second}}
}

type deployWorker struct {
	river.WorkerDefaults[DeployArgs]
	c *Client
}

// Timeout bounds one attempt: waiting for a host, then the host's own time.
func (w *deployWorker) Timeout(*river.Job[DeployArgs]) time.Duration {
	if d := w.c.Deploys; d != nil {
		return d.Cfg.QueueTimeout + d.Cfg.RunTimeout + 2*time.Minute
	}
	return 20 * time.Minute
}

func (w *deployWorker) Work(ctx context.Context, job *river.Job[DeployArgs]) error {
	d := w.c.Deploys
	if d == nil {
		return errors.New("deployments are not configured in this process")
	}
	err := d.Run(ctx, job.Args.DeploymentID)
	var sn *deploy.SnoozeError
	if errors.As(err, &sn) {
		return river.JobSnooze(sn.After)
	}
	if err != nil && job.Attempt >= job.MaxAttempts {
		d.Abandon(context.WithoutCancel(ctx), job.Args.DeploymentID, err)
		return nil
	}
	return err
}

type planDeploysWorker struct {
	river.WorkerDefaults[PlanDeploysArgs]
	c *Client
}

func (w *planDeploysWorker) Work(ctx context.Context, job *river.Job[PlanDeploysArgs]) error {
	if w.c.Deploys == nil {
		return errors.New("deployments are not configured in this process")
	}
	_, err := w.c.Deploys.PlanForBuild(ctx, job.Args.BuildID, 100)
	return err
}

type sweepWorker struct {
	river.WorkerDefaults[SweepDeploysArgs]
	c *Client
}

func (w *sweepWorker) Work(ctx context.Context, _ *river.Job[SweepDeploysArgs]) error {
	if w.c.Deploys == nil {
		return nil
	}
	return w.c.Deploys.Sweep(ctx)
}
