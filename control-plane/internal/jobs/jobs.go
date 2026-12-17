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

	"transform-deploy/control-plane/internal/build"
	"transform-deploy/control-plane/internal/pipeline"
)

// Queue names.
const (
	QueueResolve = "resolve"
	QueueBuild   = "build"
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
}

// BuildRunner runs one queued build. See build.Runner.RunBuild.
type BuildRunner interface {
	RunBuild(ctx context.Context, id uuid.UUID, final bool) error
}

// NewClient creates a client on pool. When runResolve is false it can only insert jobs.
func NewClient(pool *pgxpool.Pool, log *slog.Logger, runResolve bool) (*Client, error) {
	c := &Client{}
	workers := river.NewWorkers()
	river.AddWorker(workers, &resolveWorker{c: c})
	river.AddWorker(workers, &buildWorker{c: c})

	cfg := &river.Config{Workers: workers, Logger: log}
	if runResolve {
		cfg.Queues = map[string]river.QueueConfig{QueueResolve: {MaxWorkers: 4}}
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
