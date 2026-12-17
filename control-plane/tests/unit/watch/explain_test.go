package watch_test

import (
	"fmt"
	"strings"
	"testing"

	"transform-deploy/control-plane/internal/gitmirror"
	"transform-deploy/control-plane/internal/spec"
	"transform-deploy/control-plane/internal/watch"
	"transform-deploy/control-plane/tests/support"
)

func matcherAt(t testing.TB, r *gitmirror.Repo, rev, name string) (*watch.Matcher, *spec.Service) {
	t.Helper()
	svc := serviceFile(t, r, rev).Services[name]
	m, err := watch.NewMatcher(svc)
	if err != nil {
		t.Fatal(err)
	}
	return m, svc
}

func TestExplainNamesTheFileAndThePattern(t *testing.T) {
	repo := support.NewMonorepo(t)
	r := gitmirror.Open(repo.Dir)
	base := repo.Head()
	repo.Write("packages/shared/lib.ts", "export const changed = true\n")
	repo.Write("services/api/README.md", "excluded\n")
	repo.Write("docs/guide.md", "unrelated\n")
	head := repo.Commit("edit")

	m, svc := matcherAt(t, r, head, "api")
	e, err := watch.Explain(ctx(t), r, m, base, head, svc)
	if err != nil {
		t.Fatal(err)
	}
	if e.Total != 1 || len(e.Files) != 1 || e.Files[0].Path != "packages/shared/lib.ts" {
		t.Fatalf("explanation = %+v, want only packages/shared/lib.ts", e)
	}
	f := e.Files[0]
	if f.Status != 'M' || f.Reason.Pattern != "packages/shared/**" || f.Reason.Implicit {
		t.Errorf("file = %+v", f)
	}
	if got := f.Reason.String(); got != "matches packages/shared/**" {
		t.Errorf("reason text = %q", got)
	}

	// The same change seen by the static site is irrelevant.
	web, webSvc := matcherAt(t, r, head, "web")
	e, _ = watch.Explain(ctx(t), r, web, base, head, webSvc)
	if !e.Empty() {
		t.Errorf("web should be unaffected: %+v", e)
	}
}

func TestExplainShowsDeletionsAndBothSidesOfAMove(t *testing.T) {
	repo := support.NewMonorepo(t)
	r := gitmirror.Open(repo.Dir)
	base := repo.Head()
	repo.Move("services/api/main.go", "services/worker/main.go.moved")
	repo.Remove("packages/shared/lib.ts")
	head := repo.Commit("move and delete")

	m, svc := matcherAt(t, r, head, "worker")
	e, err := watch.Explain(ctx(t), r, m, base, head, svc)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, f := range e.Files {
		got = append(got, fmt.Sprintf("%c %s", f.Status, f.Path))
	}
	want := "D packages/shared/lib.ts, A services/worker/main.go.moved"
	if strings.Join(got, ", ") != want {
		t.Errorf("worker sees %q, want %q", got, want)
	}
}

func TestExplainCapsTheFileList(t *testing.T) {
	repo := support.NewMonorepo(t)
	r := gitmirror.Open(repo.Dir)
	base := repo.Head()
	for i := 0; i < 150; i++ {
		repo.Write(fmt.Sprintf("services/worker/gen/f%03d.go", i), "package gen\n")
	}
	head := repo.Commit("generated")
	m, svc := matcherAt(t, r, head, "worker")
	e, err := watch.Explain(ctx(t), r, m, base, head, svc)
	if err != nil {
		t.Fatal(err)
	}
	if e.Total != 150 || len(e.Files) != watch.MaxExplainFiles || !e.Truncated {
		t.Errorf("total=%d listed=%d truncated=%v", e.Total, len(e.Files), e.Truncated)
	}
}

func TestExplainWhenTheBaseCommitIsGone(t *testing.T) {
	repo := support.NewMonorepo(t)
	r := gitmirror.Open(repo.Dir)
	m, svc := matcherAt(t, r, "HEAD", "api")
	e, err := watch.Explain(ctx(t), r, m, strings.Repeat("ab", 20), repo.Head(), svc)
	if err != nil {
		t.Fatalf("a missing base is not an error: %v", err)
	}
	if !e.BaseMissing || e.Empty() {
		t.Errorf("explanation = %+v, want BaseMissing and not Empty", e)
	}
}

func TestExplainReportsSpecChangesThatTouchNoFiles(t *testing.T) {
	repo := support.NewMonorepo(t)
	r := gitmirror.Open(repo.Dir)
	base := repo.Head()
	repo.Write("transform.yaml", replaceSpec("NODE_ENV: production", "NODE_ENV: staging"))
	head := repo.Commit("change a build arg")

	baseSvc := serviceFile(t, r, base).Services["api"]
	m, _ := matcherAt(t, r, head, "api")
	e, _ := watch.Explain(ctx(t), r, m, base, head, baseSvc)
	if e.Total != 0 || !e.SpecChanged || e.Empty() {
		t.Errorf("api explanation = %+v, want a spec change and no files", e)
	}

	// The worker's own section did not change.
	wm, _ := matcherAt(t, r, head, "worker")
	we, _ := watch.Explain(ctx(t), r, wm, base, head, serviceFile(t, r, base).Services["worker"])
	if !we.Empty() {
		t.Errorf("worker explanation = %+v, want empty", we)
	}

	// A runtime-only edit does not count as a build change.
	repo.Write("transform.yaml", strings.Replace(replaceSpec("NODE_ENV: production", "NODE_ENV: staging"), "port: 8000", "port: 8001", 1))
	head2 := repo.Commit("change a port")
	m2, _ := matcherAt(t, r, head2, "api")
	e2, _ := watch.Explain(ctx(t), r, m2, head, head2, serviceFile(t, r, head).Services["api"])
	if !e2.Empty() {
		t.Errorf("a port change must not look like a build change: %+v", e2)
	}
}

func TestExplainLabelsAlwaysInputs(t *testing.T) {
	repo := support.NewRepo(t)
	repo.Write("transform.yaml", `version: 1
services:
  api:
    type: container
    watch: [src/**]
    build: { dockerfile: deploy/api.Dockerfile }
    run: { port: 80 }
`)
	repo.Write("src/main.go", "package main\n")
	repo.Write("deploy/api.Dockerfile", "FROM scratch\n")
	base := repo.Commit("initial")
	repo.Write("deploy/api.Dockerfile", "FROM scratch\n# v2\n")
	head := repo.Commit("edit dockerfile")

	r := gitmirror.Open(repo.Dir)
	m, svc := matcherAt(t, r, head, "api")
	e, err := watch.Explain(ctx(t), r, m, base, head, svc)
	if err != nil {
		t.Fatal(err)
	}
	if len(e.Files) != 1 || !e.Files[0].Reason.Implicit || !strings.Contains(e.Files[0].Reason.String(), "Dockerfile") {
		t.Errorf("explanation = %+v", e)
	}
}
