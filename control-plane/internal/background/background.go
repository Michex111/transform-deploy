// Package background runs the control plane's periodic work (alert checks, webhook deliveries, idle services going to
// sleep, expired sandboxes, usage roll-ups, ...): plain loops, one per task, each guarded by a Postgres advisory lock so
// that among api replicas exactly one runs a task at a time. Nothing here depends on the job queue, which only exists when
// GitHub is configured.
//
// A task is registered once (Runner.Add) and started with the others (Runner.Start, from App.Run). Tests do not start the
// loops: they call RunOnce (or RunAll) and look at what happened, so no test waits for a ticker.
package background

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Task is one piece of periodic work.
type Task struct {
	// Name identifies the task in logs and in its advisory lock; it must be unique.
	Name string
	// Every is how often the task runs. The first run is one interval after Start, plus a small offset per task so that
	// replicas started together do not all knock at once.
	Every time.Duration
	// Run does one pass. It should be idempotent: a pass interrupted by a restart is simply done again later.
	Run func(ctx context.Context) error
}

// Runner holds the registered tasks.
type Runner struct {
	Pool *pgxpool.Pool
	Log  *slog.Logger

	mu    sync.Mutex
	tasks map[string]Task
}

// ErrUnknown is returned by RunOnce for a name that was never registered.
var ErrUnknown = errors.New("background: unknown task")

// Add registers a task. A second task with the same name replaces the first.
func (r *Runner) Add(t Task) {
	if t.Name == "" || t.Run == nil || t.Every <= 0 {
		panic(fmt.Sprintf("background: task %q needs a name, an interval and a function", t.Name))
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.tasks == nil {
		r.tasks = map[string]Task{}
	}
	r.tasks[t.Name] = t
}

// Names lists the registered tasks, sorted.
func (r *Runner) Names() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]string, 0, len(r.tasks))
	for n := range r.tasks {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

// Start runs every task on its interval until ctx is done.
func (r *Runner) Start(ctx context.Context) {
	for i, name := range r.Names() {
		r.mu.Lock()
		t := r.tasks[name]
		r.mu.Unlock()
		go r.loop(ctx, t, time.Duration(i)*time.Second)
	}
}

func (r *Runner) loop(ctx context.Context, t Task, offset time.Duration) {
	timer := time.NewTimer(t.Every + offset)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
		if err := r.RunOnce(ctx, t.Name); err != nil && ctx.Err() == nil {
			r.log().ErrorContext(ctx, "background task failed", "task", t.Name, "err", err)
		}
		timer.Reset(t.Every)
	}
}

// RunOnce does one pass of the named task, unless another replica is running it (then it returns nil at once).
func (r *Runner) RunOnce(ctx context.Context, name string) error {
	r.mu.Lock()
	t, ok := r.tasks[name]
	r.mu.Unlock()
	if !ok {
		return fmt.Errorf("%w: %s", ErrUnknown, name)
	}
	if r.Pool == nil {
		return t.Run(ctx)
	}
	conn, err := r.Pool.Acquire(ctx)
	if err != nil {
		return err
	}
	defer conn.Release()
	var got bool
	if err := conn.QueryRow(ctx, `select pg_try_advisory_lock(hashtextextended($1, 0))`, "background:"+name).Scan(&got); err != nil {
		return err
	}
	if !got {
		return nil
	}
	defer func() {
		// Unlock on a fresh context: the pass may have ended because ctx did.
		uctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		_, _ = conn.Exec(uctx, `select pg_advisory_unlock(hashtextextended($1, 0))`, "background:"+name)
	}()
	return t.Run(ctx)
}

// RunAll does one pass of every task, in name order, and returns the first error after trying them all.
func (r *Runner) RunAll(ctx context.Context) error {
	var first error
	for _, n := range r.Names() {
		if err := r.RunOnce(ctx, n); err != nil && first == nil {
			first = fmt.Errorf("%s: %w", n, err)
		}
	}
	return first
}

func (r *Runner) log() *slog.Logger {
	if r.Log != nil {
		return r.Log
	}
	return slog.Default()
}
