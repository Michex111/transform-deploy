package github_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"

	"transform-deploy/control-plane/internal/store/db"
	"transform-deploy/control-plane/tests/support"
	"transform-deploy/control-plane/tests/support/fakegithub"
)

const zero = "0000000000000000000000000000000000000000"

// world is the app wired to a fake GitHub that hosts one monorepo, with the
// repository already connected to an organization (as the connect flow would).
type world struct {
	t    *testing.T
	app  *support.App
	gh   *fakegithub.Server
	inst *fakegithub.Installation
	repo *fakegithub.Repo
	src  *support.Repo
	org  db.Org
	proj db.Project
}

func newWorld(t *testing.T, opts ...support.AppOption) *world {
	t.Helper()
	gh := fakegithub.New(t)
	app := support.StartApp(t, append([]support.AppOption{gh.AppOption()}, opts...)...)
	inst := gh.AddInstallation("acme", "Organization")
	src := support.NewMonorepo(t)
	repo := gh.AddRepo(inst, "acme/shop", src)

	ctx := context.Background()
	org, err := app.Store.CreateOrg(ctx, db.CreateOrgParams{Slug: "acme", Name: "Acme"})
	if err != nil {
		t.Fatal(err)
	}
	dbInst, err := app.Store.CreateInstallation(ctx, db.CreateInstallationParams{
		OrgID: org.ID, Provider: "github", InstallationID: inst.ID, AccountLogin: "acme", AccountType: "Organization"})
	if err != nil {
		t.Fatal(err)
	}
	proj, err := app.Store.CreateProject(ctx, db.CreateProjectParams{
		OrgID: org.ID, InstallationID: dbInst.ID, Provider: "github", RepoID: repo.ID,
		FullName: "acme/shop", DefaultBranch: "main", ConfigPath: "transform.yaml"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := app.Store.CreateEnvironment(ctx, db.CreateEnvironmentParams{OrgID: org.ID, ProjectID: proj.ID, Name: "production", Branch: "main"}); err != nil {
		t.Fatal(err)
	}
	return &world{t: t, app: app, gh: gh, inst: inst, repo: repo, src: src, org: org, proj: proj}
}

// push sends a signed push webhook for the source repository's current head.
func (w *world) push(before, after string) fakegithub.Delivery {
	w.t.Helper()
	return w.gh.SendPush(w.app.URL, fakegithub.PushEvent{
		Installation: w.inst, Repo: w.repo, Ref: "refs/heads/main", Before: before, After: after, Message: "a commit", Pusher: "dev"})
}

func (w *world) pushes() []db.Push {
	w.t.Helper()
	rows, err := w.app.Store.ListPushes(context.Background(), db.ListPushesParams{OrgID: w.org.ID, ProjectID: w.proj.ID, Limit: 100})
	if err != nil {
		w.t.Fatal(err)
	}
	return rows
}

// settle waits until every stored push has reached a final state.
func (w *world) settle() []db.Push {
	w.t.Helper()
	deadline := time.Now().Add(45 * time.Second)
	for {
		all := w.pushes()
		done := true
		for _, p := range all {
			if p.Status == "received" || p.Status == "resolving" {
				done = false
			}
		}
		if done {
			return all
		}
		if time.Now().After(deadline) {
			w.t.Fatalf("pushes did not settle: %s", describe(all))
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func describe(ps []db.Push) string {
	s := ""
	for _, p := range ps {
		s += fmt.Sprintf("[%d %s] ", p.Seq, p.Status)
	}
	return s
}

func (w *world) outcomes(p db.Push) map[string]string {
	w.t.Helper()
	rows, err := w.app.Store.ListDecisionsForPushes(context.Background(), db.ListDecisionsForPushesParams{OrgID: w.org.ID, Column2: []uuid.UUID{p.ID}})
	if err != nil {
		w.t.Fatal(err)
	}
	out := map[string]string{}
	for _, r := range rows {
		out[r.ServiceName+"/"+r.EnvironmentName] = r.Outcome
	}
	return out
}

func (w *world) count(query string, args ...any) int {
	w.t.Helper()
	var n int
	if err := w.app.Store.Pool.QueryRow(context.Background(), query, args...).Scan(&n); err != nil {
		w.t.Fatal(err)
	}
	return n
}

// newServer serves a handler on its own httptest server.
func newServer(t *testing.T, h http.Handler) string {
	t.Helper()
	mux := http.NewServeMux()
	mux.Handle("POST /webhooks/github", h)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv.URL
}
