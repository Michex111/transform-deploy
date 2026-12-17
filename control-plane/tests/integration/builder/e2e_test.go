package builder_test

import (
	"archive/tar"
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	v1 "github.com/google/go-containerregistry/pkg/v1"
	"github.com/google/go-containerregistry/pkg/v1/mutate"
	"github.com/google/uuid"

	"transform-deploy/control-plane/internal/blob"
	"transform-deploy/control-plane/internal/build"
	"transform-deploy/control-plane/internal/gitmirror"
	"transform-deploy/control-plane/internal/jobs"
	"transform-deploy/control-plane/internal/pipeline"
	"transform-deploy/control-plane/internal/registry"
	"transform-deploy/control-plane/internal/spec"
	"transform-deploy/control-plane/internal/store"
	"transform-deploy/control-plane/internal/store/db"
	"transform-deploy/control-plane/internal/watch"
	"transform-deploy/control-plane/tests/support"
	"transform-deploy/control-plane/tests/support/fakegithub"
)

const e2eSpec = `version: 1
services:
  api:
    type: container
    watch:
      - services/api/**
      - packages/shared/**
      - "!**/*.md"
    build:
      context: .
      dockerfile: services/api/Dockerfile
    run:
      port: 8000
  worker:
    type: container
    watch:
      - services/worker/**
      - packages/shared/**
    build:
      dockerfile: services/worker/Dockerfile
    run:
      port: 9000
`

// TestAPushBuildsOnlyWhatChanged is the whole path of Phase 5 with nothing
// pretended: a push to a (fake) GitHub is resolved against each service's
// watched folders, River hands the builds to a worker, the worker fetches the
// commit, builds it in a real isolated BuildKit and pushes the image to the
// real registry, which only accepts the control plane's tokens.
func TestAPushBuildsOnlyWhatChanged(t *testing.T) {
	support.RequireDocker(t)
	ctx := context.Background()
	dsn := support.Database(t)
	must(t, store.Migrate(ctx, dsn))
	st, err := store.Open(ctx, dsn)
	must(t, err)
	t.Cleanup(st.Close)
	reg := support.RealRegistry(t)
	e := newEnv(t, nil)

	gh := fakegithub.New(t)
	inst := gh.AddInstallation("acme", "Organization")
	src := support.NewMonorepo(t)
	src.Write("transform.yaml", e2eSpec)
	src.Commit("e2e spec")
	repo := gh.AddRepo(inst, "acme/shop", src)

	org, err := st.CreateOrg(ctx, db.CreateOrgParams{Slug: "acme", Name: "Acme"})
	must(t, err)
	di, err := st.CreateInstallation(ctx, db.CreateInstallationParams{OrgID: org.ID, Provider: "github", InstallationID: inst.ID, AccountLogin: "acme", AccountType: "Organization"})
	must(t, err)
	proj, err := st.CreateProject(ctx, db.CreateProjectParams{OrgID: org.ID, InstallationID: di.ID, Provider: "github", RepoID: repo.ID, FullName: "acme/shop", DefaultBranch: "main", ConfigPath: "transform.yaml"})
	must(t, err)
	_, err = st.CreateEnvironment(ctx, db.CreateEnvironmentParams{OrgID: org.ID, ProjectID: proj.ID, Name: "production", Branch: "main"})
	must(t, err)

	bs, err := blob.NewFS(t.TempDir())
	must(t, err)
	log := slog.New(slog.DiscardHandler)
	runner := &build.Runner{
		Cfg:   build.RunnerConfig{WorkerID: "e2e", WorkDir: t.TempDir(), OrgConcurrency: 2, HeartbeatEvery: time.Second, Limits: e.b.Limits()},
		Store: st, Log: log, Provider: gh.Provider(), Mirror: &gitmirror.Mirror{AllowInsecureHTTP: true},
		Builder: e.b, Registry: reg.Client(), Tickets: reg.Tickets, Blob: bs,
	}
	must(t, runner.Init())
	jc, err := jobs.NewBuildClient(st.Pool, log, runner, 2, 10*time.Minute)
	must(t, err)
	must(t, jc.Start(ctx))
	t.Cleanup(func() {
		c, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		_ = jc.Stop(c)
	})
	res := &pipeline.Resolver{Store: st, Provider: gh.Provider(), Jobs: jc, Log: log, Mirror: &gitmirror.Mirror{Root: t.TempDir(), AllowInsecureHTTP: true}}

	push := func(before, after string) db.Push {
		t.Helper()
		repo.Sync()
		if before == "" {
			before = strings.Repeat("0", 40)
		}
		p, err := st.InsertPush(ctx, db.InsertPushParams{OrgID: org.ID, ProjectID: proj.ID, DeliveryID: "d-" + uuid.NewString(),
			Ref: "refs/heads/main", BeforeSha: before, AfterSha: after, Pusher: "dev", Source: "webhook"})
		must(t, err)
		must(t, res.ResolvePush(ctx, p.ID, false))
		return p
	}
	outcomes := func(p db.Push) map[string]string {
		rows, err := st.ListDecisionsForPushes(ctx, db.ListDecisionsForPushesParams{OrgID: org.ID, Column2: []uuid.UUID{p.ID}})
		must(t, err)
		m := map[string]string{}
		for _, r := range rows {
			m[r.ServiceName] = r.Outcome
		}
		return m
	}
	builds := func() map[string][]db.Build {
		rows, err := st.Pool.Query(ctx, `select b.id from builds b order by b.created_at`)
		must(t, err)
		defer rows.Close()
		out := map[string][]db.Build{}
		for rows.Next() {
			var id uuid.UUID
			must(t, rows.Scan(&id))
			b, err := st.GetBuild(ctx, id)
			must(t, err)
			var name string
			must(t, st.Pool.QueryRow(ctx, `select name from services where id = $1`, b.ServiceID).Scan(&name))
			out[name] = append(out[name], b)
		}
		return out
	}
	// deploy plays the deployer (Phase 6) for a push: every service environment
	// that the push decided to build or redeploy now runs the build's artifact.
	deploy := func(p db.Push) {
		t.Helper()
		parsed := spec.Parse([]byte(src.Git("show", p.AfterSha+":transform.yaml")))
		if parsed.HasErrors() {
			t.Fatal(parsed.Errors())
		}
		rows, err := st.ListDecisionsForPushes(ctx, db.ListDecisionsForPushesParams{OrgID: org.ID, Column2: []uuid.UUID{p.ID}})
		must(t, err)
		for _, d := range rows {
			if (d.Outcome != "build" && d.Outcome != "redeploy") || !d.BuildID.Valid {
				continue
			}
			var artifact string
			var ver int64
			must(t, st.Pool.QueryRow(ctx, `select coalesce(image_digest, artifact_sha256) from builds where id = $1`, d.BuildID.UUID).Scan(&artifact))
			must(t, st.Pool.QueryRow(ctx, `select env_version from service_envs where service_id=$1 and environment_id=$2`, d.ServiceID, d.EnvironmentID).Scan(&ver))
			_, err := st.Pool.Exec(ctx, `update service_envs set deployed_release_key=$3, deployed_content_key=$4, last_deployed_sha=$5, current_build_id=$6
				where service_id=$1 and environment_id=$2`,
				d.ServiceID, d.EnvironmentID, watch.ReleaseKey(artifact, parsed.File.Services[d.ServiceName], ver), *d.ContentKey, p.AfterSha, d.BuildID.UUID)
			must(t, err)
		}
	}
	waitSettled := func(want int) map[string][]db.Build {
		t.Helper()
		deadline := time.Now().Add(4 * time.Minute)
		for time.Now().Before(deadline) {
			all := builds()
			n, done := 0, true
			for _, bs := range all {
				for _, b := range bs {
					n++
					if b.Status == "queued" || b.Status == "running" {
						done = false
					}
				}
			}
			if done && n == want {
				return all
			}
			time.Sleep(500 * time.Millisecond)
		}
		t.Fatalf("builds did not settle: %v", builds())
		return nil
	}

	// 1. The first push builds both services, for real.
	first := src.Head()
	p1 := push("", first)
	if got := outcomes(p1); got["api"] != "build" || got["worker"] != "build" {
		t.Fatalf("%v", got)
	}
	all := waitSettled(2)
	deploy(p1)
	for name, bs := range all {
		if len(bs) != 1 || bs[0].Status != "succeeded" || bs[0].ImageDigest == nil || bs[0].Sha != first {
			t.Fatalf("%s: %+v", name, bs)
		}
	}

	// The api image really contains the commit's files (its Dockerfile copies the context), the worker's does not.
	pullTicket := func(b db.Build) string {
		return reg.Ticket(t, registry.PullGrants(org.ID, b.ServiceID), time.Minute)
	}
	api := all["api"][0]
	img, err := reg.Client().Image(ctx, pullTicket(api), registry.RepoName(org.ID, api.ServiceID), *api.ImageDigest)
	if err != nil {
		t.Fatal(err)
	}
	files := fsOf(t, img)
	if files["app/services/api/main.go"] != "package main\n" || files["app/transform.yaml"] == "" {
		t.Fatalf("the image does not hold the commit: %d files", len(files))
	}
	if _, leaked := files["app/.git/HEAD"]; leaked {
		t.Fatal("git data got into the image")
	}
	for _, b := range []db.Build{api, all["worker"][0]} {
		b, _ = st.GetBuild(ctx, b.ID)
		if b.LogKey == nil || b.LogBytes == 0 {
			t.Fatalf("build %s has no archived log", b.ID)
		}
		rc, err := bs.Get(ctx, *b.LogKey)
		must(t, err)
		text, _ := io.ReadAll(rc)
		_ = rc.Close()
		if !strings.Contains(string(text), "pushed "+registry.RepoName(org.ID, b.ServiceID)+"@"+*b.ImageDigest) || !strings.Contains(string(text), "COPY") && b.ID == api.ID {
			t.Fatalf("log of %s:\n%s", b.ID, text)
		}
	}

	// 2. A change under services/api builds only the api.
	src.Write("services/api/main.go", "package main // v2\n")
	second := src.Commit("api change")
	p2 := push(first, second)
	if got := outcomes(p2); got["api"] != "build" || got["worker"] != "skip" {
		t.Fatalf("%v", got)
	}
	all = waitSettled(3)
	deploy(p2)
	if len(all["api"]) != 2 || len(all["worker"]) != 1 {
		t.Fatalf("only the api should have been rebuilt: api=%d worker=%d", len(all["api"]), len(all["worker"]))
	}
	for _, b := range all["api"] {
		if b.Status != "succeeded" {
			t.Fatalf("%+v", b)
		}
	}
	newest := all["api"][1]
	img, err = reg.Client().Image(ctx, pullTicket(newest), registry.RepoName(org.ID, newest.ServiceID), *newest.ImageDigest)
	must(t, err)
	if fsOf(t, img)["app/services/api/main.go"] != "package main // v2\n" {
		t.Fatal("the second image is not the second commit")
	}

	// 3. A change in shared code builds both; a README change builds nothing.
	src.Write("packages/shared/lib.ts", "export const v = 2\n")
	third := src.Commit("shared change")
	p3 := push(second, third)
	if got := outcomes(p3); got["api"] != "build" || got["worker"] != "build" {
		t.Fatalf("%v", got)
	}
	waitSettled(5)
	deploy(p3)
	src.Write("README.md", "# changed\n")
	fourth := src.Commit("docs")
	if got := outcomes(push(third, fourth)); got["api"] != "skip" || got["worker"] != "skip" {
		t.Fatalf("%v", got)
	}
	time.Sleep(2 * time.Second)
	if n := len(builds()["api"]) + len(builds()["worker"]); n != 5 {
		t.Fatalf("a docs-only push produced builds: %d in total", n)
	}

	// Everything the builder made is gone, and nothing bypassed the token rules.
	if left := leftovers(t, e.net); len(left) != 0 {
		t.Fatalf("%v", left)
	}
	if _, err := reg.Client().Image(ctx, "", registry.RepoName(org.ID, api.ServiceID), *api.ImageDigest); err == nil {
		t.Fatal("an anonymous client pulled the image")
	}
}

func must(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// fsOf flattens an image into path -> content of its regular files.
func fsOf(t *testing.T, img v1.Image) map[string]string {
	t.Helper()
	out := map[string]string{}
	tr := tar.NewReader(mutate.Extract(img))
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return out
		}
		must(t, err)
		if h.Typeflag == tar.TypeReg {
			b, _ := io.ReadAll(tr)
			out[strings.TrimPrefix(h.Name, "/")] = string(b)
		}
	}
}
