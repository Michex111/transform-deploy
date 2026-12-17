package builds_test

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"transform-deploy/control-plane/internal/blob"
	"transform-deploy/control-plane/internal/build"
	"transform-deploy/control-plane/internal/gitmirror"
	"transform-deploy/control-plane/internal/registry"
	"transform-deploy/control-plane/internal/store"
	"transform-deploy/control-plane/internal/store/db"
	"transform-deploy/control-plane/tests/support"
	"transform-deploy/control-plane/tests/support/fakegithub"
)

func must(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// fakeBuilder stands in for BuildKit: what it does is set per test.
type fakeBuilder struct {
	mu    sync.Mutex
	calls int
	files []string // the source files seen by the first call
	fn    func(ctx context.Context, req build.Request) error
}

func (f *fakeBuilder) Build(ctx context.Context, req build.Request) error {
	f.mu.Lock()
	f.calls++
	first := f.calls == 1
	f.mu.Unlock()
	if first {
		var files []string
		_ = filepath.WalkDir(req.SrcDir, func(p string, d os.DirEntry, err error) error {
			if err == nil && p != req.SrcDir {
				rel, _ := filepath.Rel(req.SrcDir, p)
				files = append(files, rel)
			}
			return nil
		})
		sort.Strings(files)
		f.mu.Lock()
		f.files = files
		f.mu.Unlock()
	}
	if f.fn != nil {
		return f.fn(ctx, req)
	}
	return nil
}

func (f *fakeBuilder) count() int { f.mu.Lock(); defer f.mu.Unlock(); return f.calls }

type org struct {
	org  db.Org
	proj db.Project
	inst *fakegithub.Installation
	repo *fakegithub.Repo
	src  *support.Repo
}

type rig struct {
	t       *testing.T
	ctx     context.Context
	st      *store.Store
	gh      *fakegithub.Server
	reg     *support.RegistryRig
	blobs   *blob.FS
	builder *fakeBuilder
	runner  *build.Runner
	logs    *support.SyncBuffer
	a       org // the default organization, owner of the monorepo
}

func (r *rig) newOrg(slug, full string) org {
	r.t.Helper()
	inst := r.gh.AddInstallation(slug, "Organization")
	src := support.NewMonorepo(r.t)
	repo := r.gh.AddRepo(inst, full, src)
	o, err := r.st.CreateOrg(r.ctx, db.CreateOrgParams{Slug: slug, Name: slug})
	must(r.t, err)
	di, err := r.st.CreateInstallation(r.ctx, db.CreateInstallationParams{OrgID: o.ID, Provider: "github", InstallationID: inst.ID, AccountLogin: slug, AccountType: "Organization"})
	must(r.t, err)
	p, err := r.st.CreateProject(r.ctx, db.CreateProjectParams{OrgID: o.ID, InstallationID: di.ID, Provider: "github", RepoID: repo.ID, FullName: full, DefaultBranch: "main", ConfigPath: "transform.yaml"})
	must(r.t, err)
	return org{org: o, proj: p, inst: inst, repo: repo, src: src}
}

func newRig(t *testing.T, tweak ...func(*build.RunnerConfig)) *rig {
	t.Helper()
	dsn := support.Database(t)
	ctx := context.Background()
	must(t, store.Migrate(ctx, dsn))
	st, err := store.Open(ctx, dsn)
	must(t, err)
	t.Cleanup(st.Close)

	r := &rig{t: t, ctx: ctx, st: st, gh: fakegithub.New(t), reg: support.MemRegistry(t), builder: &fakeBuilder{}, logs: &support.SyncBuffer{}}
	r.blobs, err = blob.NewFS(t.TempDir())
	must(t, err)
	r.a = r.newOrg("acme", "acme/shop")
	cfg := build.RunnerConfig{
		WorkerID: "worker-1", WorkDir: t.TempDir(), OrgConcurrency: 2, HeartbeatEvery: 50 * time.Millisecond,
		StaleAfter: 2 * time.Second, LogMaxBytes: 1 << 20,
	}
	for _, f := range tweak {
		if f != nil {
			f(&cfg)
		}
	}
	r.runner = r.newRunner(cfg)
	return r
}

func (r *rig) newRunner(cfg build.RunnerConfig) *build.Runner {
	run := &build.Runner{
		Cfg: cfg, Store: r.st, Log: slog.New(slog.NewJSONHandler(r.logs, &slog.HandlerOptions{Level: slog.LevelDebug})),
		Provider: r.gh.Provider(), Mirror: &gitmirror.Mirror{AllowInsecureHTTP: true}, Builder: r.builder,
		Registry: r.reg.Client(), Tickets: r.reg.Tickets, Blob: r.blobs,
	}
	must(r.t, run.Init())
	return run
}

const containerSpec = `{"v":1,"type":"container","context":".","dockerfile":"services/api/Dockerfile","target":"","args":{},"image":"","command":"","output":""}`
const staticSpec = `{"v":1,"type":"static","context":"","dockerfile":"","target":"","args":{},"image":"node:22","command":"npm run build","output":"dist"}`

// queued makes a queued build of a new service of the organization, at its repository's head.
func (r *rig) queued(o org, name, spec string) db.Build {
	r.t.Helper()
	typ := "container"
	if strings.Contains(spec, `"static"`) {
		typ = "static"
	}
	svc, err := r.st.UpsertService(r.ctx, db.UpsertServiceParams{OrgID: o.org.ID, ProjectID: o.proj.ID, Name: name, Type: typ})
	must(r.t, err)
	o.repo.Sync()
	var key [16]byte
	_, _ = rand.Read(key[:])
	b, err := r.st.InsertBuild(r.ctx, db.InsertBuildParams{OrgID: o.org.ID, ServiceID: svc.ID, ContentKey: hex.EncodeToString(key[:]), Sha: o.src.Head(), BuildSpec: []byte(spec)})
	must(r.t, err)
	return b
}

func (r *rig) get(id uuid.UUID) db.Build {
	r.t.Helper()
	b, err := r.st.GetBuild(r.ctx, id)
	must(r.t, err)
	return b
}

func (r *rig) run(id uuid.UUID, final bool) error { return r.runner.RunBuild(r.ctx, id, final) }

// archived returns the build's archived log as one text.
func (r *rig) archived(b db.Build) string {
	r.t.Helper()
	if b.LogKey == nil {
		r.t.Fatal("the log was not archived")
	}
	rc, err := r.blobs.Get(r.ctx, *b.LogKey)
	must(r.t, err)
	defer func() { _ = rc.Close() }()
	var out strings.Builder
	dec := json.NewDecoder(rc)
	for dec.More() {
		var e build.Entry
		must(r.t, dec.Decode(&e))
		out.WriteString(e.Stream + " " + e.Line + "\n")
	}
	return out.String()
}

func (r *rig) logRows(id uuid.UUID) int {
	var n int
	must(r.t, r.st.Pool.QueryRow(r.ctx, `select count(*) from build_logs where build_id = $1`, id).Scan(&n))
	return n
}

// writeImage is the default successful builder: it writes an image export.
func writeImage(t *testing.T, digestOut *string) func(context.Context, build.Request) error {
	tarball, digest := support.OCITar(t)
	*digestOut = digest
	return func(_ context.Context, req build.Request) error {
		req.Log.Line("out", "#1 building")
		return os.WriteFile(req.OutPath, tarball, 0o600)
	}
}

var _ = registry.RepoName
