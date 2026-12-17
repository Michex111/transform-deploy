package builds_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"transform-deploy/control-plane/internal/build"
	"transform-deploy/control-plane/internal/registry"
	"transform-deploy/control-plane/internal/store/db"
)

func TestASuccessfulContainerBuildIsPushedAndLogged(t *testing.T) {
	r := newRig(t)
	var digest string
	r.builder.fn = writeImage(t, &digest)
	b := r.queued(r.a, "api", containerSpec)

	if err := r.run(b.ID, false); err != nil {
		t.Fatal(err)
	}
	got := r.get(b.ID)
	if got.Status != "succeeded" || got.ImageDigest == nil || *got.ImageDigest != digest || got.Attempts != 1 ||
		got.FinishedAt == nil || got.HeartbeatAt != nil || got.ImageSize == nil || *got.ImageSize <= 0 || got.Error != nil || got.Failure != nil {
		t.Fatalf("%+v", got)
	}
	if got.Worker == nil || *got.Worker != "worker-1" {
		t.Fatalf("worker %v", got.Worker)
	}

	// The builder got exactly the commit's files, and no git data.
	for _, want := range []string{"transform.yaml", "services/api/Dockerfile", "packages/shared/lib.ts"} {
		if !contains(r.builder.files, want) {
			t.Errorf("the builder did not see %s: %v", want, r.builder.files)
		}
	}
	for _, f := range r.builder.files {
		if f == ".git" || strings.HasPrefix(f, ".git/") {
			t.Errorf("git data in the build context: %s", f)
		}
	}

	// The image is in the registry, by digest and under a build tag, pullable with a pull ticket.
	repo := registry.RepoName(r.a.org.ID, b.ServiceID)
	pull := r.reg.Ticket(t, registry.PullGrants(r.a.org.ID, b.ServiceID), time.Minute)
	img, err := r.reg.Client().Image(r.ctx, pull, repo, digest)
	if err != nil {
		t.Fatal(err)
	}
	if d, _ := img.Digest(); d.String() != digest {
		t.Fatalf("pulled %s, want %s", d, digest)
	}
	if _, err := r.reg.Client().Image(r.ctx, pull, repo, "b-"+b.ID.String()[:8]); err != nil {
		t.Fatalf("the build tag is missing: %v", err)
	}
	if _, err := r.reg.Client().Image(r.ctx, "", repo, digest); err == nil {
		t.Fatal("an anonymous client could pull")
	}
	other := r.reg.Ticket(t, registry.PullGrants(uuid.New(), b.ServiceID), time.Minute)
	if _, err := r.reg.Client().Image(r.ctx, other, repo, digest); err == nil {
		t.Fatal("another organization's pull ticket could pull")
	}

	// The log moved to the archive and left no rows behind.
	text := r.archived(got)
	for _, want := range []string{"sys build " + b.ID.String()[:8], "sys fetching acme/shop", "out #1 building", "sys pushed " + repo + "@" + digest} {
		if !strings.Contains(text, want) {
			t.Errorf("log lacks %q:\n%s", want, text)
		}
	}
	if n := r.logRows(b.ID); n != 0 {
		t.Fatalf("%d log rows remain after archiving", n)
	}
	if got.LogBytes == 0 || got.LogTruncated {
		t.Fatalf("log accounting: %d %v", got.LogBytes, got.LogTruncated)
	}
	if strings.Contains(r.logs.String(), "ghs_") {
		t.Fatal("an installation token reached the server log")
	}
	if n := r.runner.Cfg.WorkDir; n == "" || dirEntries(t, n) != 0 {
		t.Fatalf("the work directory was not cleaned: %d entries", dirEntries(t, n))
	}
}

func TestBuildFailuresTheUserCanFixAreFinalAndExplained(t *testing.T) {
	r := newRig(t)
	r.builder.fn = func(_ context.Context, req build.Request) error {
		req.Log.Line("out", "#2 RUN make")
		req.Log.Line("err", "#2 make: *** [all] Error 2")
		return build.Userf(build.FailBuild, `process "make" did not complete successfully: exit code: 2`)
	}
	b := r.queued(r.a, "api", containerSpec)
	if err := r.run(b.ID, false); err != nil {
		t.Fatalf("a user error must not be retried: %v", err)
	}
	got := r.get(b.ID)
	if got.Status != "failed" || got.Failure == nil || *got.Failure != "build" || got.Error == nil || !strings.Contains(*got.Error, "exit code: 2") || got.FinishedAt == nil {
		t.Fatalf("%+v", got)
	}
	if text := r.archived(got); !strings.Contains(text, "err #2 make: *** [all] Error 2") {
		t.Fatalf("the output before the failure is missing:\n%s", text)
	}
	if r.builder.count() != 1 {
		t.Fatalf("%d attempts", r.builder.count())
	}
	if _, err := r.reg.Client().Image(r.ctx, r.reg.Ticket(t, registry.PullGrants(r.a.org.ID, b.ServiceID), time.Minute), registry.RepoName(r.a.org.ID, b.ServiceID), "b-"+b.ID.String()[:8]); err == nil {
		t.Fatal("a failed build left an image")
	}
	// A finished build is never run again, even if the job is delivered twice.
	if err := r.run(b.ID, false); err != nil || r.builder.count() != 1 {
		t.Fatalf("rerun: %v, %d builder calls", err, r.builder.count())
	}
}

func TestInfrastructureTroubleIsRetriedAndNeverBlamedOnTheUser(t *testing.T) {
	r := newRig(t)
	var digest string
	good := writeImage(t, &digest)
	var mu sync.Mutex
	fail := true
	r.builder.fn = func(ctx context.Context, req build.Request) error {
		mu.Lock()
		f := fail
		mu.Unlock()
		if f {
			return errors.New("dial unix /var/run/docker.sock: connect: connection refused")
		}
		return good(ctx, req)
	}
	b := r.queued(r.a, "api", containerSpec)
	if err := r.run(b.ID, false); err == nil {
		t.Fatal("an infrastructure error must be returned so the job is retried")
	}
	got := r.get(b.ID)
	if got.Status != "queued" || got.Worker != nil || got.HeartbeatAt != nil || got.Attempts != 1 || got.FinishedAt != nil {
		t.Fatalf("the build must go back to the queue: %+v", got)
	}
	mu.Lock()
	fail = false
	mu.Unlock()
	if err := r.run(b.ID, false); err != nil {
		t.Fatal(err)
	}
	if got := r.get(b.ID); got.Status != "succeeded" || got.Attempts != 2 {
		t.Fatalf("%+v", got)
	}

	// On the last attempt it fails, with a message that does not leak internals.
	mu.Lock()
	fail = true
	mu.Unlock()
	b2 := r.queued(r.a, "worker", containerSpec)
	if err := r.run(b2.ID, true); err != nil {
		t.Fatalf("the last attempt ends the job: %v", err)
	}
	got = r.get(b2.ID)
	if got.Status != "failed" || got.Failure == nil || *got.Failure != "internal" || got.Error == nil || strings.Contains(*got.Error, "docker.sock") {
		t.Fatalf("%+v", got)
	}
}

func TestCancelingARunningBuildStopsTheBuilder(t *testing.T) {
	r := newRig(t)
	started, stopped := make(chan struct{}), make(chan struct{})
	r.builder.fn = func(ctx context.Context, req build.Request) error {
		req.Log.Line("out", "#1 RUN sleep 600")
		close(started)
		<-ctx.Done()
		close(stopped)
		return ctx.Err()
	}
	b := r.queued(r.a, "api", containerSpec)
	done := make(chan error, 1)
	go func() { done <- r.run(b.ID, false) }()
	<-started

	got, err := r.st.RequestBuildCancel(r.ctx, db.RequestBuildCancelParams{OrgID: r.a.org.ID, ID: b.ID})
	must(t, err)
	if got.Status != "running" || got.CancelRequestedAt == nil {
		t.Fatalf("a running build is told to stop, not marked: %+v", got)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the build did not stop")
	}
	select {
	case <-stopped:
	default:
		t.Fatal("the builder's context was not canceled")
	}
	if got := r.get(b.ID); got.Status != "canceled" || got.FinishedAt == nil || got.Failure != nil {
		t.Fatalf("%+v", got)
	}
	if text := r.archived(r.get(b.ID)); !strings.Contains(text, "#1 RUN sleep 600") {
		t.Fatalf("the log up to the cancellation is lost:\n%s", text)
	}
}

func TestCancelingAQueuedBuildNeverRunsIt(t *testing.T) {
	r := newRig(t)
	b := r.queued(r.a, "api", containerSpec)
	got, err := r.st.RequestBuildCancel(r.ctx, db.RequestBuildCancelParams{OrgID: r.a.org.ID, ID: b.ID})
	must(t, err)
	if got.Status != "canceled" || got.FinishedAt == nil {
		t.Fatalf("%+v", got)
	}
	if err := r.run(b.ID, false); err != nil || r.builder.count() != 0 {
		t.Fatalf("%v, builder called %d times", err, r.builder.count())
	}
	// Another organization cannot cancel it, and a finished build cannot be canceled again.
	if _, err := r.st.RequestBuildCancel(r.ctx, db.RequestBuildCancelParams{OrgID: uuid.New(), ID: b.ID}); err == nil {
		t.Fatal("canceled another organization's build")
	}
	if _, err := r.st.RequestBuildCancel(r.ctx, db.RequestBuildCancelParams{OrgID: r.a.org.ID, ID: b.ID}); err == nil {
		t.Fatal("canceled a build twice")
	}
}

func TestAnOrganizationCannotRunMoreBuildsThanItsLimit(t *testing.T) {
	r := newRig(t, func(c *build.RunnerConfig) { c.OrgConcurrency = 1 })
	b2org := r.newOrg("globex", "globex/app")
	release := make(chan struct{})
	started := make(chan uuid.UUID, 4)
	var digest string
	good := writeImage(t, &digest)
	first := r.queued(r.a, "api", containerSpec)
	second := r.queued(r.a, "worker", containerSpec)
	foreign := r.queued(b2org, "api", containerSpec)
	r.builder.fn = func(ctx context.Context, req build.Request) error {
		id, _ := uuid.Parse(req.ID)
		started <- id
		if id == first.ID {
			<-release
		}
		return good(ctx, req)
	}

	done := make(chan error, 1)
	go func() { done <- r.run(first.ID, false) }()
	<-started

	err := r.run(second.ID, false)
	var sn *build.SnoozeError
	if !errors.As(err, &sn) || sn.After <= 0 {
		t.Fatalf("the second build of the organization must wait, got %v", err)
	}
	if got := r.get(second.ID); got.Status != "queued" || got.Attempts != 0 || got.Worker != nil {
		t.Fatalf("a waiting build must stay untouched: %+v", got)
	}
	// Another organization is not held up by it.
	if err := r.run(foreign.ID, false); err != nil {
		t.Fatalf("another organization was blocked: %v", err)
	}
	if got := r.get(foreign.ID); got.Status != "succeeded" {
		t.Fatalf("%+v", got)
	}

	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if err := r.run(second.ID, false); err != nil {
		t.Fatal(err)
	}
	if got := r.get(second.ID); got.Status != "succeeded" {
		t.Fatalf("%+v", got)
	}
}

func TestTwoWorkersNeverRunTheSameBuild(t *testing.T) {
	r := newRig(t)
	var digest string
	good := writeImage(t, &digest)
	r.builder.fn = func(ctx context.Context, req build.Request) error {
		time.Sleep(300 * time.Millisecond)
		return good(ctx, req)
	}
	b := r.queued(r.a, "api", containerSpec)
	cfg := r.runner.Cfg
	cfg.WorkerID = "worker-2"
	other := r.newRunner(cfg)

	var wg sync.WaitGroup
	for _, run := range []*build.Runner{r.runner, other, r.runner, other} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := run.RunBuild(r.ctx, b.ID, false); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if r.builder.count() != 1 {
		t.Fatalf("the build ran %d times", r.builder.count())
	}
	if got := r.get(b.ID); got.Status != "succeeded" || got.Attempts != 1 {
		t.Fatalf("%+v", got)
	}
}

func TestABuildAbandonedByADeadWorkerIsTakenOver(t *testing.T) {
	r := newRig(t)
	var digest string
	r.builder.fn = writeImage(t, &digest)
	b := r.queued(r.a, "api", containerSpec)

	// A worker claimed it and then vanished: running, with an old heartbeat.
	_, err := r.st.Pool.Exec(r.ctx, `update builds set status='running', worker='dead', attempts=1, started_at=now()-interval '10 minutes', heartbeat_at=now()-interval '5 minutes' where id=$1`, b.ID)
	must(t, err)
	if err := r.run(b.ID, false); err != nil {
		t.Fatal(err)
	}
	got := r.get(b.ID)
	if got.Status != "succeeded" || got.Attempts != 2 || got.Worker == nil || *got.Worker != "worker-1" {
		t.Fatalf("%+v", got)
	}
	// If the dead worker comes back and tries to report, it changes nothing.
	dead := "dead"
	if _, err := r.st.FinishBuildFailed(r.ctx, db.FinishBuildFailedParams{ID: b.ID, Worker: &dead, Status: "failed", Error: &dead}); err == nil {
		t.Fatal("a worker that lost its claim could write a result")
	}

	// A build that a live worker is on is left alone.
	live := r.queued(r.a, "worker", containerSpec)
	_, err = r.st.Pool.Exec(r.ctx, `update builds set status='running', worker='alive', attempts=1, heartbeat_at=now() where id=$1`, live.ID)
	must(t, err)
	before := r.builder.count()
	if err := r.run(live.ID, false); err != nil || r.builder.count() != before {
		t.Fatalf("a running build was taken over: %v", err)
	}
	// A worker that does not own it cannot report on it, release it or keep it alive.
	msg, digest := "x", "sha256:"+strings.Repeat("e", 64)
	if _, err := r.st.FinishBuildSucceeded(r.ctx, db.FinishBuildSucceededParams{ID: live.ID, Worker: &dead, ImageDigest: &digest}); err == nil {
		t.Fatal("a stranger reported success")
	}
	if _, err := r.st.FinishBuildFailed(r.ctx, db.FinishBuildFailedParams{ID: live.ID, Worker: &dead, Status: "failed", Error: &msg}); err == nil {
		t.Fatal("a stranger reported failure")
	}
	if err := r.st.ReleaseBuild(r.ctx, db.ReleaseBuildParams{ID: live.ID, Worker: &dead}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.st.HeartbeatBuild(r.ctx, db.HeartbeatBuildParams{ID: live.ID, Worker: &dead}); err == nil {
		t.Fatal("a stranger kept the build alive")
	}
	if got := r.get(live.ID); got.Status != "running" || got.Worker == nil || *got.Worker != "alive" {
		t.Fatalf("a stranger changed the build: %+v", got)
	}
}

func TestAWorkerThatLosesItsClaimStopsAndWritesNothing(t *testing.T) {
	r := newRig(t)
	started, stopped := make(chan struct{}), make(chan struct{})
	r.builder.fn = func(ctx context.Context, _ build.Request) error {
		close(started)
		<-ctx.Done()
		close(stopped)
		return ctx.Err()
	}
	b := r.queued(r.a, "api", containerSpec)
	done := make(chan error, 1)
	go func() { done <- r.run(b.ID, false) }()
	<-started
	_, err := r.st.Pool.Exec(r.ctx, `update builds set worker='another-worker' where id=$1`, b.ID)
	must(t, err)
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the worker kept building after losing its claim")
	}
	<-stopped
	got := r.get(b.ID)
	if got.Status != "running" || got.Worker == nil || *got.Worker != "another-worker" || got.FinishedAt != nil {
		t.Fatalf("the old worker wrote to a build it no longer owned: %+v", got)
	}
}

func TestSourceProblemsAreExplainedNotRetried(t *testing.T) {
	type tc struct {
		name   string
		setup  func(r *rig, b db.Build)
		tweak  func(c *build.RunnerConfig)
		sha    string
		failed string
		msg    string
	}
	for _, c := range []tc{
		{name: "the commit is gone", sha: strings.Repeat("ab", 20), failed: "source", msg: "no longer on GitHub"},
		{name: "the installation is suspended in our records", failed: "source", msg: "suspended",
			setup: func(r *rig, _ db.Build) {
				_, err := r.st.Pool.Exec(r.ctx, `update git_installations set suspended_at = now()`)
				must(r.t, err)
			}},
		{name: "the installation was removed on GitHub", failed: "source", msg: "no longer accessible",
			setup: func(r *rig, _ db.Build) { r.gh.Delete(r.a.inst) }},
		{name: "the repository is too large", failed: "limit", msg: "larger than",
			tweak: func(c *build.RunnerConfig) { c.Limits.MaxSourceBytes = 100 }},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newRig(t, c.tweak)
			b := r.queued(r.a, "api", containerSpec)
			if c.sha != "" {
				_, err := r.st.Pool.Exec(r.ctx, `update builds set sha = $2 where id = $1`, b.ID, c.sha)
				must(t, err)
			}
			if c.setup != nil {
				c.setup(r, b)
			}
			if err := r.run(b.ID, false); err != nil {
				t.Fatalf("this cannot succeed on retry, so the job must end: %v", err)
			}
			got := r.get(b.ID)
			if got.Status != "failed" || got.Failure == nil || *got.Failure != c.failed || got.Error == nil || !strings.Contains(*got.Error, c.msg) {
				t.Fatalf("%+v", got)
			}
			if r.builder.count() != 0 {
				t.Fatal("the builder ran without source")
			}
		})
	}
}

func TestAGitHubRateLimitSnoozesInsteadOfFailing(t *testing.T) {
	r := newRig(t)
	b := r.queued(r.a, "api", containerSpec)
	r.gh.FailNext("/app/installations/", http.StatusTooManyRequests, 1, http.Header{"Retry-After": {"90"}})
	err := r.run(b.ID, false)
	var sn *build.SnoozeError
	if !errors.As(err, &sn) || sn.After < 90*time.Second {
		t.Fatalf("got %v", err)
	}
	if got := r.get(b.ID); got.Status != "queued" || got.Worker != nil {
		t.Fatalf("%+v", got)
	}
}

func TestStaticSitesAreStoredByContent(t *testing.T) {
	r := newRig(t)
	r.builder.fn = func(_ context.Context, req build.Request) error {
		return osWrite(req.OutPath, supportSite(map[string]string{"index.html": "<h1>hello</h1>", "app/main.js": "console.log(1)"}))
	}
	b := r.queued(r.a, "web", staticSpec)
	if err := r.run(b.ID, false); err != nil {
		t.Fatal(err)
	}
	got := r.get(b.ID)
	if got.Status != "succeeded" || got.ArtifactSha256 == nil || got.ImageDigest != nil || got.ArtifactSize == nil {
		t.Fatalf("%+v", got)
	}
	rc, err := r.blobs.Get(r.ctx, build.ArtifactKey(r.a.org.ID, b.ServiceID, *got.ArtifactSha256))
	must(t, err)
	data, _ := io.ReadAll(rc)
	_ = rc.Close()
	sum := sha256.Sum256(data)
	if hex.EncodeToString(sum[:]) != *got.ArtifactSha256 || int64(len(data)) != *got.ArtifactSize {
		t.Fatal("the stored archive does not match the recorded digest")
	}

	// Without object storage a static build says so, plainly, and is not retried.
	r2 := newRig(t)
	r2.runner.Blob = nil
	r2.builder.fn = r.builder.fn
	b2 := r2.queued(r2.a, "web", staticSpec)
	if err := r2.run(b2.ID, false); err != nil {
		t.Fatal(err)
	}
	if got := r2.get(b2.ID); got.Status != "failed" || got.Failure == nil || *got.Failure != "config" || !strings.Contains(*got.Error, "artifact storage") {
		t.Fatalf("%+v", got)
	}
	if r2.builder.count() != 0 {
		t.Fatal("built a site that could not be stored")
	}
}

func TestAHugeLogIsCappedAndSaysSo(t *testing.T) {
	r := newRig(t, func(c *build.RunnerConfig) { c.LogMaxBytes = 4000 })
	var digest string
	good := writeImage(t, &digest)
	r.builder.fn = func(ctx context.Context, req build.Request) error {
		for i := range 5000 {
			req.Log.Line("out", fmt.Sprintf("#1 line %d of an endless build", i))
		}
		return good(ctx, req)
	}
	b := r.queued(r.a, "api", containerSpec)
	if err := r.run(b.ID, false); err != nil {
		t.Fatal(err)
	}
	got := r.get(b.ID)
	if got.Status != "succeeded" || !got.LogTruncated || got.LogBytes > 4100 {
		t.Fatalf("%+v", got)
	}
	text := r.archived(got)
	if n := strings.Count(text, "\n"); n > 200 || !strings.Contains(text, "log limit reached") {
		t.Fatalf("%d lines kept:\n%.300s", n, text)
	}
}

func TestTheLogSinkCleansWhatItStores(t *testing.T) {
	r := newRig(t)
	b := r.queued(r.a, "api", containerSpec)
	s := build.NewLogSink(r.st, nil2(r), b.ID, 1<<20, nil)
	s.Redact("ghs_supersecrettoken")
	s.Redact("abc") // too short to redact: it would mangle ordinary text
	s.Line("out", "clone https://x-access-token:ghs_supersecrettoken@github.test/acme/shop.git abc")
	s.Line("out", "nul\x00byte and bad \xff\xfe utf8")
	s.Line("out", strings.Repeat("é", 6000))
	if n, _ := s.Close(); n == 0 {
		t.Fatal("nothing counted")
	}
	rows, err := r.st.ListBuildLogs(r.ctx, db.ListBuildLogsParams{BuildID: b.ID, Seq: 0, Limit: 10})
	must(t, err)
	if len(rows) != 3 {
		t.Fatalf("%d rows", len(rows))
	}
	if strings.Contains(rows[0].Line, "supersecret") || !strings.Contains(rows[0].Line, "x-access-token:***@") || !strings.HasSuffix(rows[0].Line, " abc") {
		t.Fatalf("%q", rows[0].Line)
	}
	if strings.ContainsRune(rows[1].Line, 0) || !strings.Contains(rows[1].Line, "bad") {
		t.Fatalf("%q", rows[1].Line)
	}
	if len(rows[2].Line) > 4200 || !strings.HasSuffix(rows[2].Line, "[line cut]") {
		t.Fatalf("a long line was stored whole: %d bytes", len(rows[2].Line))
	}
	for i, r := range rows {
		if r.Seq != int64(i+1) {
			t.Fatalf("sequence %v", rows)
		}
	}
}

func TestAnUnreachableRegistryIsRetried(t *testing.T) {
	r := newRig(t)
	var digest string
	r.builder.fn = writeImage(t, &digest)
	r.runner.Registry.Addr = "127.0.0.1:1"
	b := r.queued(r.a, "api", containerSpec)
	if err := r.run(b.ID, false); err == nil {
		t.Fatal("a registry outage must be retried, not reported as the user's failure")
	}
	if got := r.get(b.ID); got.Status != "queued" {
		t.Fatalf("%+v", got)
	}
}

func contains(l []string, s string) bool {
	for _, x := range l {
		if x == s {
			return true
		}
	}
	return false
}

func dirEntries(t *testing.T, dir string) int {
	t.Helper()
	m, err := globDir(dir)
	must(t, err)
	return len(m)
}

// The plan's limit, not the platform setting, decides how many builds one organization runs at once.
func TestTheOrganizationsOwnLimitOverridesThePlatformSetting(t *testing.T) {
	// The platform setting would allow two; the limit function says one for alpha and unlimited for globex.
	var alphaID uuid.UUID
	r := newRig(t, func(c *build.RunnerConfig) {
		c.OrgConcurrency = 2
		c.OrgLimit = func(_ context.Context, org uuid.UUID) (int, error) {
			if org == alphaID {
				return 1, nil
			}
			return -1, nil
		}
	})
	alphaID = r.a.org.ID
	globex := r.newOrg("globex", "globex/app")
	release := make(chan struct{})
	started := make(chan uuid.UUID, 8)
	var digest string
	good := writeImage(t, &digest)
	a1 := r.queued(r.a, "api", containerSpec)
	a2 := r.queued(r.a, "worker", containerSpec)
	g1 := r.queued(globex, "api", containerSpec)
	g2 := r.queued(globex, "worker", containerSpec)
	g3 := r.queued(globex, "web", containerSpec)
	r.builder.fn = func(ctx context.Context, req build.Request) error {
		id, _ := uuid.Parse(req.ID)
		started <- id
		if id != a2.ID {
			<-release
		}
		return good(ctx, req)
	}

	done := make(chan error, 4)
	for _, id := range []uuid.UUID{a1.ID, g1.ID, g2.ID, g3.ID} {
		go func() { done <- r.run(id, false) }()
	}
	for range 4 { // three unlimited builds and alpha's one are all running together
		select {
		case <-started:
		case <-time.After(10 * time.Second):
			t.Fatal("builds did not start; the unlimited organization is being held back")
		}
	}
	var sn *build.SnoozeError
	if err := r.run(a2.ID, false); !errors.As(err, &sn) {
		t.Fatalf("alpha's second build must wait at its own limit of one, got %v", err)
	}
	close(release)
	for range 4 {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	if err := r.run(a2.ID, false); err != nil {
		t.Fatal(err)
	}
}

// A limit that cannot be looked up must not let a build through unchecked, and must not lose it either.
func TestAFailedLimitLookupDefersTheBuild(t *testing.T) {
	r := newRig(t, func(c *build.RunnerConfig) {
		c.OrgLimit = func(context.Context, uuid.UUID) (int, error) { return 0, errors.New("plans unavailable") }
	})
	b := r.queued(r.a, "api", containerSpec)
	if err := r.run(b.ID, false); err == nil {
		t.Fatal("a build ran although its limit could not be read")
	}
	if got := r.get(b.ID); got.Status != "queued" || r.builder.count() != 0 {
		t.Fatalf("%+v, builder called %d times", got, r.builder.count())
	}
}
