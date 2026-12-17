package pipeline_test

import (
	"context"
	"fmt"
	"log/slog"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"transform-deploy/control-plane/internal/gitmirror"
	"transform-deploy/control-plane/internal/pipeline"
	"transform-deploy/control-plane/internal/spec"
	"transform-deploy/control-plane/internal/store"
	"transform-deploy/control-plane/internal/store/db"
	"transform-deploy/control-plane/internal/watch"
	"transform-deploy/control-plane/tests/support"
	"transform-deploy/control-plane/tests/support/fakegithub"
)

const zero = "0000000000000000000000000000000000000000"

// recorder stands in for the job queue: it remembers which builds were enqueued.
type recorder struct {
	mu  sync.Mutex
	ids []uuid.UUID
}

func (r *recorder) EnqueueBuild(_ context.Context, _ pgx.Tx, id uuid.UUID) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.ids = append(r.ids, id)
	return nil
}

func (r *recorder) count() int { r.mu.Lock(); defer r.mu.Unlock(); return len(r.ids) }

type harness struct {
	t      *testing.T
	ctx    context.Context
	st     *store.Store
	gh     *fakegithub.Server
	src    *support.Repo
	repo   *fakegithub.Repo
	inst   *fakegithub.Installation
	jobs   *recorder
	res    *pipeline.Resolver
	logs   *support.SyncBuffer
	org    db.Org
	proj   db.Project
	prod   db.Environment
	dbInst db.GitInstallation
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	dsn := support.Database(t)
	ctx := context.Background()
	if err := store.Migrate(ctx, dsn); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(st.Close)

	gh := fakegithub.New(t)
	inst := gh.AddInstallation("acme", "Organization")
	src := support.NewMonorepo(t)
	repo := gh.AddRepo(inst, "acme/shop", src)

	logs := &support.SyncBuffer{}
	log := slog.New(slog.NewJSONHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	rec := &recorder{}
	h := &harness{t: t, ctx: ctx, st: st, gh: gh, src: src, repo: repo, inst: inst, jobs: rec, logs: logs}
	h.res = &pipeline.Resolver{
		Store: st, Provider: gh.Provider(), Jobs: rec, Log: log,
		Mirror: &gitmirror.Mirror{Root: t.TempDir(), AllowInsecureHTTP: true},
	}

	h.org, err = st.CreateOrg(ctx, db.CreateOrgParams{Slug: "acme", Name: "Acme"})
	must(t, err)
	h.dbInst, err = st.CreateInstallation(ctx, db.CreateInstallationParams{
		OrgID: h.org.ID, Provider: "github", InstallationID: inst.ID, AccountLogin: "acme", AccountType: "Organization"})
	must(t, err)
	h.proj, err = st.CreateProject(ctx, db.CreateProjectParams{
		OrgID: h.org.ID, InstallationID: h.dbInst.ID, Provider: "github", RepoID: repo.ID,
		FullName: "acme/shop", DefaultBranch: "main", ConfigPath: "transform.yaml"})
	must(t, err)
	h.prod, err = st.CreateEnvironment(ctx, db.CreateEnvironmentParams{OrgID: h.org.ID, ProjectID: h.proj.ID, Name: "production", Branch: "main"})
	must(t, err)
	return h
}

func must(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// commit makes a commit in the source repository and returns its id.
func (h *harness) commit(msg string, files map[string]string) string {
	h.t.Helper()
	for p, c := range files {
		h.src.Write(p, c)
	}
	return h.src.Commit(msg)
}

// push records a push of `after` to main and returns it (not yet resolved).
func (h *harness) push(before, after string) db.Push {
	return h.pushTo("refs/heads/main", before, after, "")
}

var deliveries int

func (h *harness) pushTo(ref, before, after, message string) db.Push {
	h.t.Helper()
	h.repo.Sync()
	if before == "" {
		before = zero
	}
	deliveries++
	p, err := h.st.InsertPush(h.ctx, db.InsertPushParams{
		OrgID: h.org.ID, ProjectID: h.proj.ID, DeliveryID: fmt.Sprintf("d-%d-%s", deliveries, uuid.NewString()[:6]),
		Ref: ref, BeforeSha: before, AfterSha: after, Pusher: "dev", HeadMessage: message, Source: "webhook"})
	must(h.t, err)
	return p
}

// resolve runs the resolver on a push and fails the test on an error.
func (h *harness) resolve(p db.Push) db.Push {
	h.t.Helper()
	must(h.t, h.res.ResolvePush(h.ctx, p.ID, false))
	out, err := h.st.GetPush(h.ctx, p.ID)
	must(h.t, err)
	return out
}

// decisions returns the push's decisions keyed "service/environment".
func (h *harness) decisions(p db.Push) map[string]db.ListDecisionsForPushesRow {
	h.t.Helper()
	rows, err := h.st.ListDecisionsForPushes(h.ctx, db.ListDecisionsForPushesParams{OrgID: h.org.ID, Column2: []uuid.UUID{p.ID}})
	must(h.t, err)
	out := map[string]db.ListDecisionsForPushesRow{}
	for _, r := range rows {
		out[r.ServiceName+"/"+r.EnvironmentName] = r
	}
	return out
}

// outcomes is decisions reduced to "service/env" -> outcome, for compact assertions.
func (h *harness) outcomes(p db.Push) map[string]string {
	out := map[string]string{}
	for k, d := range h.decisions(p) {
		out[k] = d.Outcome
	}
	return out
}

func eq(t *testing.T, got, want map[string]string) {
	t.Helper()
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("outcomes\n got  %v\n want %v", got, want)
	}
}

// buildCount counts build rows, optionally by status.
func (h *harness) buildCount(status string) int {
	h.t.Helper()
	q := `select count(*) from builds`
	var args []any
	if status != "" {
		q += ` where status = $1`
		args = append(args, status)
	}
	var n int
	must(h.t, h.st.Pool.QueryRow(h.ctx, q, args...).Scan(&n))
	return n
}

// finishAndDeploy plays the part of the builder and the deployer for a decision:
// the build succeeds with a digest and the service environment points at it.
func (h *harness) finishAndDeploy(p db.Push, service, env string) {
	h.t.Helper()
	d, ok := h.decisions(p)[service+"/"+env]
	if !ok {
		h.t.Fatalf("no decision for %s/%s", service, env)
	}
	svc := h.specAt(p.AfterSha).Services[service]
	digest := "sha256:" + strings.Repeat("a", 60) + fmt.Sprintf("%04d", len(*d.ContentKey)+int(p.Seq))
	if d.BuildID.Valid {
		if _, err := h.st.Pool.Exec(h.ctx,
			`update builds set status='succeeded', image_digest=coalesce(image_digest,$2), finished_at=now() where id=$1 and status in ('queued','running')`,
			d.BuildID.UUID, digest); err != nil {
			h.t.Fatal(err)
		}
	}
	var artifact string
	must(h.t, h.st.Pool.QueryRow(h.ctx, `select coalesce(image_digest, artifact_sha256) from builds where id = $1`, d.BuildID.UUID).Scan(&artifact))
	var envVersion int64
	must(h.t, h.st.Pool.QueryRow(h.ctx,
		`select env_version from service_envs where service_id=$1 and environment_id=$2`, d.ServiceID, d.EnvironmentID).Scan(&envVersion))
	rk := watch.ReleaseKey(artifact, svc, envVersion)
	_, err := h.st.Pool.Exec(h.ctx, `
		update service_envs set deployed_release_key=$3, deployed_content_key=$4, last_deployed_sha=$5, current_build_id=$6
		where service_id=$1 and environment_id=$2`,
		d.ServiceID, d.EnvironmentID, rk, *d.ContentKey, p.AfterSha, d.BuildID.UUID)
	must(h.t, err)
}

// deployAll finishes and deploys every Build or Redeploy decision of a push.
func (h *harness) deployAll(p db.Push) {
	h.t.Helper()
	for k, d := range h.decisions(p) {
		if d.Outcome == "build" || d.Outcome == "redeploy" {
			svc, env, _ := strings.Cut(k, "/")
			h.finishAndDeploy(p, svc, env)
		}
	}
}

func (h *harness) specAt(sha string) *spec.File {
	h.t.Helper()
	res := spec.Parse([]byte(h.src.Git("show", sha+":transform.yaml")))
	if res.HasErrors() {
		h.t.Fatalf("spec at %s: %v", sha, res.Errors())
	}
	return res.File
}

func (h *harness) service(name string) db.Service {
	h.t.Helper()
	var s db.Service
	rows, err := h.st.ListServices(h.ctx, db.ListServicesParams{OrgID: h.org.ID, ProjectID: h.proj.ID})
	must(h.t, err)
	for _, r := range rows {
		if r.Name == name {
			s = r
		}
	}
	if s.ID == uuid.Nil {
		h.t.Fatalf("no service %q", name)
	}
	return s
}

func (h *harness) lastCheck() fakegithub.CheckRun {
	h.t.Helper()
	runs := h.gh.CheckRuns("acme/shop")
	if len(runs) == 0 {
		h.t.Fatal("no check run was reported")
	}
	return runs[len(runs)-1]
}

func dbArchive(h *harness) db.ArchiveProjectParams {
	return db.ArchiveProjectParams{OrgID: h.org.ID, ID: h.proj.ID}
}

// execGit runs git in the mirror directory (the only one under the mirror root).
func execGit(t *testing.T, h *harness, args ...string) (string, error) {
	t.Helper()
	dirs, _ := filepath.Glob(filepath.Join(h.res.Mirror.Root, "*.git"))
	if len(dirs) != 1 {
		t.Fatalf("want one mirror, found %v", dirs)
	}
	cmd := exec.CommandContext(h.ctx, "git", append([]string{"-C", dirs[0]}, args...)...) //nolint:gosec // fixed test arguments
	out, err := cmd.CombinedOutput()
	return string(out), err
}
