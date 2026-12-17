package build

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"transform-deploy/control-plane/internal/blob"
	"transform-deploy/control-plane/internal/gitprovider"
	"transform-deploy/control-plane/internal/registry"
	"transform-deploy/control-plane/internal/store"
	"transform-deploy/control-plane/internal/store/db"
	"transform-deploy/core/gitmirror"
)

// SnoozeError asks the job runner to try again later without using up an attempt.
type SnoozeError struct {
	After  time.Duration
	Reason string
}

func (e *SnoozeError) Error() string { return fmt.Sprintf("snooze %s: %s", e.After, e.Reason) }

var (
	errCanceled  = errors.New("build canceled")
	errLostClaim = errors.New("another worker took over this build")
)

// RunnerConfig holds a worker's settings.
type RunnerConfig struct {
	WorkerID       string
	WorkDir        string // checkouts and build outputs live under here
	OrgConcurrency int    // builds one organization may have running at once, across all workers
	// OrgLimit, when set, gives an organization's own cap (its plan's); a negative
	// answer means no cap. OrgConcurrency applies when it is nil.
	OrgLimit       func(ctx context.Context, org uuid.UUID) (int, error)
	StaleAfter     time.Duration // a running build whose heartbeat is older than this is abandoned
	HeartbeatEvery time.Duration
	PushTTL        time.Duration // lifetime of the registry ticket used to push
	LogMaxBytes    int64
	Limits         Limits
}

func (c *RunnerConfig) defaults() {
	d := DefaultLimits()
	if c.OrgConcurrency <= 0 {
		c.OrgConcurrency = 2
	}
	if c.StaleAfter <= 0 {
		c.StaleAfter = 60 * time.Second
	}
	if c.HeartbeatEvery <= 0 {
		c.HeartbeatEvery = 10 * time.Second
	}
	if c.PushTTL <= 0 {
		c.PushTTL = 15 * time.Minute
	}
	if c.LogMaxBytes <= 0 {
		c.LogMaxBytes = 8 << 20
	}
	if c.Limits.MaxSourceBytes <= 0 {
		c.Limits.MaxSourceBytes = d.MaxSourceBytes
	}
	if c.Limits.MaxArtifactBytes <= 0 {
		c.Limits.MaxArtifactBytes = d.MaxArtifactBytes
	}
	if c.Limits.MaxImageBytes <= 0 {
		c.Limits.MaxImageBytes = d.MaxImageBytes
	}
	if c.WorkerID == "" {
		c.WorkerID = "worker-" + uuid.NewString()[:8]
	}
}

// Runner runs one build from claim to result.
type Runner struct {
	Cfg      RunnerConfig
	Store    *store.Store
	Log      *slog.Logger
	Provider gitprovider.Provider
	Mirror   *gitmirror.Mirror
	Builder  Builder
	Registry *registry.Client
	Tickets  registry.Tickets
	// Blob stores static artifacts and archived logs. Without it static builds
	// fail and logs stay in the database.
	Blob blob.Store
	// Finished is called after a build reaches a final state.
	Finished func(ctx context.Context, b db.Build)
}

// Init applies defaults and prepares the work directory.
func (r *Runner) Init() error {
	r.Cfg.defaults()
	if r.Cfg.WorkDir == "" {
		return errors.New("build work directory is not set")
	}
	if err := os.MkdirAll(r.Cfg.WorkDir, 0o700); err != nil {
		return err
	}
	// Checkouts a crashed worker left behind.
	old, _ := filepath.Glob(filepath.Join(r.Cfg.WorkDir, "b-*"))
	for _, d := range old {
		if st, err := os.Stat(d); err == nil && time.Since(st.ModTime()) > time.Hour {
			_ = os.RemoveAll(d)
		}
	}
	return nil
}

// WorkerID names this worker in the database.
func (r *Runner) WorkerID() string { return r.Cfg.WorkerID }

type claimState int

const (
	claimed claimState = iota
	notClaimable
	orgBusy
)

// claim takes the build for this worker unless its organization is at its
// limit. The advisory lock makes the count and the claim one decision.
func (r *Runner) claim(ctx context.Context, src db.GetBuildSourceRow) (db.Build, claimState, error) {
	var out db.Build
	state := notClaimable
	w := r.Cfg.WorkerID
	stale := r.Cfg.StaleAfter.Seconds()
	err := r.Store.WithPgxTx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		if _, err := tx.Exec(ctx, `select pg_advisory_xact_lock(hashtextextended($1, 0))`, "build-org:"+src.OrgID.String()); err != nil {
			return err
		}
		n, err := q.CountRunningOrgBuilds(ctx, db.CountRunningOrgBuildsParams{OrgID: src.OrgID, ID: src.BuildID, Column3: stale})
		if err != nil {
			return err
		}
		limit := r.Cfg.OrgConcurrency
		if r.Cfg.OrgLimit != nil {
			if limit, err = r.Cfg.OrgLimit(ctx, src.OrgID); err != nil {
				return err
			}
			// A plan that allows no builds at all would park every build forever.
			if limit == 0 {
				limit = 1
			}
		}
		if limit > 0 && int(n) >= limit {
			state = orgBusy
			return nil
		}
		b, err := q.ClaimBuild(ctx, db.ClaimBuildParams{ID: src.BuildID, Worker: &w, Column3: stale})
		if errors.Is(store.NotFound(err), store.ErrNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		out, state = b, claimed
		return nil
	})
	return out, state, err
}

// RunBuild is the job: it returns nil when the build is finished (successfully
// or not) or was not ours to run, a *SnoozeError to be retried later without
// counting an attempt, and any other error for infrastructure trouble worth
// retrying. final is true on the last attempt.
func (r *Runner) RunBuild(ctx context.Context, id uuid.UUID, final bool) error {
	src, err := r.Store.GetBuildSource(ctx, id)
	if err != nil {
		if errors.Is(store.NotFound(err), store.ErrNotFound) {
			return nil
		}
		return err
	}
	b, state, err := r.claim(ctx, src)
	if err != nil {
		return err
	}
	switch state {
	case orgBusy:
		return &SnoozeError{After: 15 * time.Second, Reason: "the organization is at its build limit"}
	case notClaimable:
		return nil // finished, canceled or running elsewhere
	}

	log := r.Log.With("build", id, "org", src.OrgID, "service", src.ServiceName, "attempt", b.Attempts)
	bctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	go r.watch(bctx, cancel, id, log)

	sink := NewLogSink(r.Store, log, id, r.Cfg.LogMaxBytes, nil)
	res, runErr := r.run(bctx, src, sink)
	bytes, trunc := sink.Close()

	fctx, fcancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer fcancel()
	w := r.Cfg.WorkerID

	finish := func(status, failure, msg string) {
		fb, ferr := r.Store.FinishBuildFailed(fctx, db.FinishBuildFailedParams{ID: id, Worker: &w, Status: status, Failure: nilIfEmpty(failure), Error: &msg})
		r.afterFinish(fctx, src, fb, ferr, bytes, trunc, log)
	}
	cause := context.Cause(bctx)
	switch {
	case runErr == nil:
		fb, ferr := r.Store.FinishBuildSucceeded(fctx, db.FinishBuildSucceededParams{
			ID: id, Worker: &w, ImageDigest: res.imageDigest, ArtifactSha256: res.artifactSHA, ImageSize: res.imageSize, ArtifactSize: res.artifactSize,
		})
		r.afterFinish(fctx, src, fb, ferr, bytes, trunc, log)
		return nil
	case errors.Is(cause, errLostClaim):
		log.WarnContext(ctx, "lost the claim on a build")
		return nil
	case errors.Is(cause, errCanceled):
		finish("canceled", "", "canceled")
		return nil
	}
	if ue, ok := AsUserError(runErr); ok {
		finish("failed", ue.Failure, ue.Msg)
		return nil
	}
	var sn *SnoozeError
	if errors.As(runErr, &sn) {
		_ = r.Store.ReleaseBuild(fctx, db.ReleaseBuildParams{ID: id, Worker: &w})
		return sn
	}
	if ctx.Err() != nil || final {
		log.ErrorContext(ctx, "build failed internally", "err", runErr, "final", final)
		if ctx.Err() != nil && !final {
			// The worker is shutting down: hand the build back for another worker.
			_ = r.Store.ReleaseBuild(fctx, db.ReleaseBuildParams{ID: id, Worker: &w})
			return ctx.Err()
		}
		finish("failed", FailInternal, "internal error: the build could not be completed; please try again")
		return nil
	}
	log.ErrorContext(ctx, "build hit an infrastructure error; will retry", "err", runErr)
	_ = r.Store.ReleaseBuild(fctx, db.ReleaseBuildParams{ID: id, Worker: &w})
	return runErr
}

type result struct {
	imageDigest, artifactSHA *string
	imageSize, artifactSize  *int64
}

// afterFinish archives the log and tells the observer. Neither can change the build's result.
func (r *Runner) afterFinish(ctx context.Context, src db.GetBuildSourceRow, b db.Build, err error, bytes int64, trunc bool, log *slog.Logger) {
	if err != nil {
		if !errors.Is(store.NotFound(err), store.ErrNotFound) {
			log.ErrorContext(ctx, "record build result", "err", err)
		}
		return // not ours any more
	}
	var key *string
	if r.Blob != nil {
		if k, aerr := Archive(ctx, r.Store, r.Blob, src.OrgID, src.BuildID); aerr != nil {
			log.WarnContext(ctx, "archive build log", "err", aerr)
		} else {
			key = &k
		}
	}
	if err := r.Store.SetBuildLogKey(ctx, db.SetBuildLogKeyParams{ID: src.BuildID, LogKey: key, LogBytes: bytes, LogTruncated: trunc}); err != nil {
		log.WarnContext(ctx, "record build log", "err", err)
	} else if key != nil {
		if err := r.Store.DeleteBuildLogs(ctx, src.BuildID); err != nil {
			log.WarnContext(ctx, "delete archived build log lines", "err", err)
		}
	}
	if r.Finished != nil {
		r.Finished(ctx, b)
	}
}

// watch keeps the claim alive and notices cancellation or a lost claim.
func (r *Runner) watch(ctx context.Context, cancel context.CancelCauseFunc, id uuid.UUID, log *slog.Logger) {
	t := time.NewTicker(r.Cfg.HeartbeatEvery)
	defer t.Stop()
	w := r.Cfg.WorkerID
	misses := 0
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		hctx, hc := context.WithTimeout(ctx, 10*time.Second)
		cr, err := r.Store.HeartbeatBuild(hctx, db.HeartbeatBuildParams{ID: id, Worker: &w})
		hc()
		switch {
		case errors.Is(store.NotFound(err), store.ErrNotFound):
			cancel(errLostClaim)
			return
		case err != nil:
			// The database is unreachable. Keep building, but not forever: past
			// the stale threshold another worker may legitimately take over.
			misses++
			log.WarnContext(ctx, "build heartbeat failed", "err", err)
			if time.Duration(misses)*r.Cfg.HeartbeatEvery > r.Cfg.StaleAfter {
				cancel(errLostClaim)
				return
			}
		default:
			misses = 0
			if cr != nil {
				cancel(errCanceled)
				return
			}
		}
	}
}

func (r *Runner) run(ctx context.Context, src db.GetBuildSourceRow, sink *LogSink) (result, error) {
	var res result
	sink.Line("sys", fmt.Sprintf("build %s of service %s at %s", shortID(src.BuildID), src.ServiceName, src.Sha[:min(12, len(src.Sha))]))
	spec, err := ParseSpec(src.BuildSpec)
	if err != nil {
		return res, Userf(FailConfig, "%v", err)
	}
	if spec.Type == KindStatic && r.Blob == nil {
		return res, Userf(FailConfig, "static sites need artifact storage, which is not configured on this platform")
	}
	if src.SuspendedAt != nil {
		return res, Userf(FailSource, "the GitHub installation is suspended")
	}

	work, err := os.MkdirTemp(r.Cfg.WorkDir, "b-")
	if err != nil {
		return res, err
	}
	defer func() { _ = os.RemoveAll(work) }()
	srcDir := filepath.Join(work, "src")
	if err := os.Mkdir(srcDir, 0o700); err != nil {
		return res, err
	}

	tok, err := r.Provider.InstallationToken(ctx, src.InstallationID, gitprovider.ScopeBuild)
	if err != nil {
		return res, r.providerErr(err)
	}
	sink.Redact(tok.Value)
	repo, err := r.Provider.Repo(ctx, src.InstallationID, src.RepoID)
	if err != nil {
		return res, r.providerErr(err)
	}
	sink.Line("sys", "fetching "+src.FullName)
	if err := r.Mirror.Checkout(ctx, repo.CloneURL, gitmirror.Auth{Token: tok.Value}, src.Sha, srcDir, r.Cfg.Limits.MaxSourceBytes); err != nil {
		switch {
		case errors.Is(err, gitmirror.ErrNotFound):
			return res, Userf(FailSource, "commit %s is no longer on GitHub (was the branch force-pushed?)", src.Sha[:min(12, len(src.Sha))])
		case errors.Is(err, gitmirror.ErrTooLarge):
			return res, Userf(FailLimit, "the repository at this commit is larger than %d MiB", r.Cfg.Limits.MaxSourceBytes>>20)
		}
		return res, fmt.Errorf("fetch source: %w", err)
	}

	out := filepath.Join(work, "out.tar")
	if err := r.Builder.Build(ctx, Request{ID: src.BuildID.String(), SrcDir: srcDir, Spec: spec, OutPath: out, Log: sink}); err != nil {
		return res, err
	}
	sink.Line("sys", "build finished; publishing")

	if spec.Type == KindStatic {
		return r.publishStatic(ctx, src, out, work, sink)
	}
	return r.publishImage(ctx, src, out, work, sink)
}

func (r *Runner) providerErr(err error) error {
	var rl *gitprovider.RateLimitError
	switch {
	case errors.As(err, &rl):
		return &SnoozeError{After: max(rl.RetryAfter, 30*time.Second), Reason: "GitHub rate limit"}
	case errors.Is(err, gitprovider.ErrNotFound), errors.Is(err, gitprovider.ErrInstallationGone):
		return Userf(FailSource, "the repository is no longer accessible to the GitHub installation")
	}
	return fmt.Errorf("github: %w", err)
}

func (r *Runner) publishImage(ctx context.Context, src db.GetBuildSourceRow, out, work string, sink *LogSink) (result, error) {
	var res result
	f, err := os.Open(out) //nolint:gosec // a path the worker made
	if err != nil {
		return res, err
	}
	dir := filepath.Join(work, "oci")
	err = ExtractOCI(f, dir, r.Cfg.Limits.MaxImageBytes)
	_ = f.Close()
	if err != nil {
		if _, ok := AsUserError(err); ok {
			return res, err
		}
		return res, fmt.Errorf("unpack image: %w", err)
	}
	img, err := LoadImage(dir)
	if err != nil {
		return res, err
	}
	ticket, err := r.Tickets.Mint("build:"+src.BuildID.String(), registry.PushGrants(src.OrgID), r.Cfg.PushTTL, time.Now())
	if err != nil {
		return res, err
	}
	sink.Redact(ticket)
	repo := registry.RepoName(src.OrgID, src.ServiceID)
	digest, err := r.Registry.Push(ctx, ticket, repo, "b-"+src.BuildID.String()[:8], img)
	if err != nil {
		return res, fmt.Errorf("push image: %w", err)
	}
	var size int64
	if m, merr := img.Manifest(); merr == nil {
		size = m.Config.Size
		for _, l := range m.Layers {
			size += l.Size
		}
	}
	sink.Line("sys", fmt.Sprintf("pushed %s@%s", repo, digest))
	res.imageDigest, res.imageSize = &digest, &size
	return res, nil
}

func (r *Runner) publishStatic(ctx context.Context, src db.GetBuildSourceRow, out, work string, sink *LogSink) (result, error) {
	var res result
	packed := filepath.Join(work, "site.tar.gz")
	art, err := PackStaticFile(out, packed, r.Cfg.Limits.MaxArtifactBytes, func(p string) {
		sink.Line("sys", "skipped symbolic link "+p+" (static sites cannot contain links)")
	})
	if err != nil {
		return res, err
	}
	f, err := os.Open(packed) //nolint:gosec // a path the worker made
	if err != nil {
		return res, err
	}
	defer func() { _ = f.Close() }()
	if err := r.Blob.Put(ctx, ArtifactKey(src.OrgID, src.ServiceID, art.SHA256), f, 0); err != nil {
		return res, fmt.Errorf("store artifact: %w", err)
	}
	sink.Line("sys", fmt.Sprintf("stored %d files (%d KiB packed) sha256:%s", art.Files, art.Size>>10, art.SHA256))
	res.artifactSHA, res.artifactSize = &art.SHA256, &art.Size
	return res, nil
}

// ArtifactKey is where a static site's archive is stored: by content, under its service.
func ArtifactKey(org, service uuid.UUID, sha string) string {
	return "artifacts/" + org.String() + "/" + service.String() + "/" + sha + ".tar.gz"
}

func shortID(id uuid.UUID) string { return id.String()[:8] }

func nilIfEmpty(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// Sweeper removes builder containers that no live build owns.
type Sweeper interface {
	Sweep(ctx context.Context, grace time.Duration, live func(ctx context.Context, ids []string) (map[string]bool, error)) (int, error)
}

// RunJanitor sweeps leftovers every interval until ctx ends.
func (r *Runner) RunJanitor(ctx context.Context, sw Sweeper, every time.Duration) {
	live := func(ctx context.Context, ids []string) (map[string]bool, error) {
		var uu []uuid.UUID
		for _, s := range ids {
			if u, err := uuid.Parse(s); err == nil {
				uu = append(uu, u)
			}
		}
		rows, err := r.Store.ListLiveBuilds(ctx, db.ListLiveBuildsParams{Column1: uu, Column2: (2 * r.Cfg.StaleAfter).Seconds()})
		if err != nil {
			return nil, err
		}
		m := map[string]bool{}
		for _, id := range rows {
			m[id.String()] = true
		}
		return m, nil
	}
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		if n, err := sw.Sweep(ctx, 2*time.Minute, live); err != nil {
			r.Log.WarnContext(ctx, "sweep build containers", "err", err)
		} else if n > 0 {
			r.Log.InfoContext(ctx, "removed abandoned builders", "count", n)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
