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
}

// NewClient creates a client on pool. When runResolve is false it can only insert jobs.
func NewClient(pool *pgxpool.Pool, log *slog.Logger, runResolve bool) (*Client, error) {
	c := &Client{}
	workers := river.NewWorkers()
	river.AddWorker(workers, &resolveWorker{c: c})
	river.AddWorker(workers, &buildPlaceholder{})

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

// buildPlaceholder registers the build job kind so resolving can enqueue builds
// before the worker role exists. Nothing runs the build queue in this role.
type buildPlaceholder struct {
	river.WorkerDefaults[BuildArgs]
}

func (*buildPlaceholder) Work(context.Context, *river.Job[BuildArgs]) error {
	return errors.New("no builder is running in this process")
}
