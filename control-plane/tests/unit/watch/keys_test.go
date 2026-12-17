package watch_test

import (
	"strings"
	"testing"

	"transform-deploy/control-plane/internal/gitmirror"
	"transform-deploy/control-plane/internal/watch"
	"transform-deploy/control-plane/tests/support"
)

func TestWhichServicesAPushAffects(t *testing.T) {
	cases := []struct {
		name string
		edit func(r *support.Repo)
		want string // services whose content key changes
	}{
		{"root README", func(r *support.Repo) { r.Write("README.md", "# changed\n") }, ""},
		{"docs", func(r *support.Repo) { r.Write("docs/guide.md", "new guide\n") }, ""},
		{"CI config", func(r *support.Repo) { r.Write(".github/workflows/ci.yml", "name: other\n") }, ""},
		{"new unwatched file", func(r *support.Repo) { r.Write("tools/new.sh", "echo\n") }, ""},
		{"api source", func(r *support.Repo) { r.Write("services/api/main.go", "package main // v2\n") }, "api"},
		{"worker source", func(r *support.Repo) { r.Write("services/worker/main.go", "package main // v2\n") }, "worker"},
		{"web source", func(r *support.Repo) { r.Write("apps/web/src/index.html", "<h1>new</h1>\n") }, "web"},
		{"shared package hits both containers", func(r *support.Repo) { r.Write("packages/shared/lib.ts", "export const x = 1\n") }, "api,worker"},
		{"ui package hits only the site", func(r *support.Repo) { r.Write("packages/ui/button.tsx", "export const y = 2\n") }, "web"},
		{"markdown under a watched path is excluded for api", func(r *support.Repo) { r.Write("services/api/README.md", "docs only\n") }, ""},
		{"markdown in shared still reaches worker, which has no exclusion", func(r *support.Repo) { r.Write("packages/shared/README.md", "notes\n") }, "worker"},
		{"api Dockerfile", func(r *support.Repo) { r.Write("services/api/Dockerfile", "FROM scratch\n# v2\n") }, "api"},
		{"new file in a watched folder", func(r *support.Repo) { r.Write("services/worker/jobs/new.go", "package jobs\n") }, "worker"},
		{"delete a watched file", func(r *support.Repo) { r.Remove("packages/shared/lib.ts") }, "api,worker"},
		{"delete an unwatched file", func(r *support.Repo) { r.Remove("docs/guide.md") }, ""},
		{"mode-only change", func(r *support.Repo) { r.WriteMode("services/api/main.go", "package main\n", 0o755) }, "api"},
		{"move a file between services", func(r *support.Repo) { r.Move("services/api/main.go", "services/worker/main2.go") }, "api,worker"},
		{"move a file between unwatched folders", func(r *support.Repo) { r.Move("docs/guide.md", "docs/guide2.md") }, ""},
		{"move a file out of a watched folder", func(r *support.Repo) { r.Move("apps/web/package.json", "tools/package.json") }, "web"},
		{"symlink replaces a watched file", func(r *support.Repo) {
			r.Remove("packages/ui/button.tsx")
			r.Symlink("../shared/lib.ts", "packages/ui/button.tsx")
		}, "web"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			repo := support.NewMonorepo(t)
			if got := afterChange(t, repo, func() { c.edit(repo) }); got != c.want {
				t.Errorf("services affected = %q, want %q", got, c.want)
			}
		})
	}
}

func TestSubmoduleBumpUnderAWatchedFolderCountsOnlyThere(t *testing.T) {
	repo := support.NewMonorepo(t)
	repo.Submodule("packages/shared/vendored")
	repo.Submodule("docs/vendored")
	repo.Commit("add submodules")

	if got := afterChange(t, repo, func() { repo.Submodule("packages/shared/vendored") }); got != "api,worker" {
		t.Errorf("bump inside packages/shared affected %q, want api,worker", got)
	}
	if got := afterChange(t, repo, func() { repo.Submodule("docs/vendored") }); got != "" {
		t.Errorf("bump inside docs affected %q, want nothing", got)
	}
}

func TestDockerfileOutsideTheWatchListIsStillAnInput(t *testing.T) {
	repo := support.NewRepo(t)
	repo.Write("transform.yaml", `version: 1
services:
  api:
    type: container
    watch: [src/**]
    build: { context: ., dockerfile: deploy/api.Dockerfile }
    run: { port: 80 }
`)
	repo.Write("src/main.go", "package main\n")
	repo.Write("deploy/api.Dockerfile", "FROM scratch\n")
	repo.Write("deploy/api.Dockerfile.dockerignore", "*.md\n")
	repo.Write(".dockerignore", "node_modules\n")
	repo.Write("deploy/other.txt", "unrelated\n")
	repo.Commit("initial")

	for path, want := range map[string]bool{
		"deploy/api.Dockerfile":              true,
		"deploy/api.Dockerfile.dockerignore": true,
		".dockerignore":                      true,
		"deploy/other.txt":                   false,
		"src/main.go":                        true,
	} {
		got := afterChange(t, repo, func() { repo.Write(path, "edited "+path+"\n") }) == "api"
		if got != want {
			t.Errorf("editing %s: affects api = %v, want %v", path, got, want)
		}
	}
}

func TestAnExcludedDockerfileIsStillAnInput(t *testing.T) {
	repo := support.NewRepo(t)
	repo.Write("transform.yaml", `version: 1
services:
  api:
    type: container
    watch: ["svc/**", "!**/Dockerfile"]
    build: { context: svc }
    run: { port: 80 }
`)
	repo.Write("svc/Dockerfile", "FROM scratch\n")
	repo.Write("svc/main.go", "package main\n")
	repo.Commit("initial")
	if got := afterChange(t, repo, func() { repo.Write("svc/Dockerfile", "FROM scratch\n# v2\n") }); got != "api" {
		t.Errorf("excluding the Dockerfile from watch must not hide it from the build; affected %q", got)
	}
}

func TestSpecEditsOnlyAffectTheServicesTheyTouch(t *testing.T) {
	cases := []struct {
		name string
		spec string
		want string
	}{
		{"comment only", "# a comment\n" + support.MonorepoSpec, ""},
		{"reformatted and reordered", strings.Replace(support.MonorepoSpec, "version: 1\n", "version: 1   # same\n", 1), ""},
		{"api build arg", replaceSpec("NODE_ENV: production", "NODE_ENV: staging"), "api"},
		{"api dockerfile", replaceSpec("dockerfile: services/api/Dockerfile", "dockerfile: services/api/Dockerfile.prod"), "api"},
		{"web build command", replaceSpec("pnpm --filter web build", "pnpm --filter web build:prod"), "web"},
		{"api port is runtime only", replaceSpec("port: 8000", "port: 8001"), ""},
		{"api health is runtime only", replaceSpec("{ http: /healthz, timeout: 60s }", "{ http: /ready }"), ""},
		{"api memory is runtime only", replaceSpec("memory: 512Mi", "memory: 1Gi"), ""},
		{"api secrets are runtime only", replaceSpec("secrets: [DATABASE_URL]", "secrets: [DATABASE_URL, REDIS_URL]"), ""},
		{"worker watches docs too", replaceSpec("      - services/worker/**\n", "      - services/worker/**\n      - docs/**\n"), "worker"},
		{"worker watch narrowed to nothing new", replaceSpec("      - services/worker/**\n      - packages/shared/**\n", "      - services/worker/**\n      - packages/shared/**\n      - nothing/here/**\n"), ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			repo := support.NewMonorepo(t)
			if got := afterChange(t, repo, func() { repo.Write("transform.yaml", c.spec) }); got != c.want {
				t.Errorf("services rebuilt = %q, want %q", got, c.want)
			}
		})
	}
}

func TestRevertRestoresTheOriginalKeys(t *testing.T) {
	repo := support.NewMonorepo(t)
	r := gitmirror.Open(repo.Dir)
	original := keysAt(t, r, repo.Head())

	repo.Write("packages/shared/lib.ts", "export const broken = true\n")
	bad := repo.Commit("bad change")
	if changedBetween(original, keysAt(t, r, bad)) != "api,worker" {
		t.Fatal("the bad change should have affected api and worker")
	}
	repo.Git("revert", "--no-edit", "HEAD")
	reverted := repo.Head()
	if reverted == bad || reverted == "" {
		t.Fatal("revert did not create a commit")
	}
	if got := changedBetween(original, keysAt(t, r, reverted)); got != "" {
		t.Errorf("after the revert, keys differ from the original for %q; a revert must reuse the cached build", got)
	}
}

func TestKeysDependOnContentNotHistory(t *testing.T) {
	files := map[string]string{
		"transform.yaml":          support.MonorepoSpec,
		"services/api/Dockerfile": "FROM scratch\n",
		"services/api/main.go":    "package main\n",
		"packages/shared/lib.ts":  "export {}\n",
	}

	// Repo A: files added in one commit.
	a := support.NewRepo(t)
	for p, c := range files {
		a.Write(p, c)
	}
	a.Commit("everything at once")

	// Repo B: the same final tree reached through detours, a rewrite and a force-push-like reset.
	b := support.NewRepo(t)
	b.Write("services/api/main.go", "wrong\n")
	b.Commit("first attempt")
	b.Write("packages/shared/lib.ts", "export const tmp = 1\n")
	b.Commit("detour")
	b.ResetHard(b.Git("rev-list", "--max-parents=0", "HEAD"))
	for _, p := range []string{"transform.yaml", "services/api/Dockerfile", "packages/shared/lib.ts", "services/api/main.go"} {
		b.Write(p, files[p])
	}
	b.Commit("different history, same files")

	ka, kb := keysAt(t, gitmirror.Open(a.Dir), a.Head()), keysAt(t, gitmirror.Open(b.Dir), b.Head())
	for name := range ka {
		if ka[name] != kb[name] {
			t.Errorf("service %s: key depends on history (%s vs %s)", name, ka[name], kb[name])
		}
	}
	if a.Head() == b.Head() {
		t.Fatal("test setup: histories should differ")
	}
}

func TestFileNamesAndContentsBothMatter(t *testing.T) {
	repo := support.NewMonorepo(t)
	if got := afterChange(t, repo, func() {
		repo.Move("services/worker/main.go", "services/worker/main_renamed.go")
	}); got != "worker" {
		t.Errorf("renaming a file did not change its service's key: %q", got)
	}
	if got := afterChange(t, repo, func() {
		repo.Write("services/worker/main_renamed.go", "package main\n// edited\n")
	}); got != "worker" {
		t.Errorf("editing a file did not change its service's key: %q", got)
	}
}

func TestKeysAreStableAcrossCalls(t *testing.T) {
	repo := support.NewMonorepo(t)
	r := gitmirror.Open(repo.Dir)
	a, b := keysAt(t, r, repo.Head()), keysAt(t, r, repo.Head())
	for n := range a {
		if a[n] != b[n] || len(a[n]) != 64 {
			t.Errorf("key for %s unstable or malformed: %q %q", n, a[n], b[n])
		}
	}
	if a["api"] == a["worker"] || a["api"] == a["web"] {
		t.Error("different services share a key")
	}
}

func TestContentKeyDoesNotDependOnInputOrder(t *testing.T) {
	repo := support.NewMonorepo(t)
	r := gitmirror.Open(repo.Dir)
	svc := serviceFile(t, r, "HEAD").Services["api"]
	m, err := watch.NewMatcher(svc)
	if err != nil {
		t.Fatal(err)
	}
	entries, err := r.ListTree(ctx(t), "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	key, files := m.ContentKey(entries)
	if len(files) < 3 {
		t.Fatalf("expected several inputs, got %d", len(files))
	}
	reversed := make([]watch.Selected, len(files))
	for i, f := range files {
		reversed[len(files)-1-i] = f
	}
	if got := watch.ContentKey(svc, reversed); got != key {
		t.Errorf("key changed when inputs were reordered:\n%s\n%s", key, got)
	}
}

func TestEveryPartOfAnInputChangesTheKey(t *testing.T) {
	repo := support.NewMonorepo(t)
	r := gitmirror.Open(repo.Dir)
	svc := serviceFile(t, r, "HEAD").Services["worker"]
	base := []watch.Selected{{Entry: gitmirror.Entry{Path: "a.go", Mode: "100644", OID: strings.Repeat("1", 40)}}}
	want := watch.ContentKey(svc, base)
	for name, mutated := range map[string]gitmirror.Entry{
		"path": {Path: "b.go", Mode: "100644", OID: strings.Repeat("1", 40)},
		"mode": {Path: "a.go", Mode: "100755", OID: strings.Repeat("1", 40)},
		"oid":  {Path: "a.go", Mode: "100644", OID: strings.Repeat("2", 40)},
	} {
		if watch.ContentKey(svc, []watch.Selected{{Entry: mutated}}) == want {
			t.Errorf("changing the %s did not change the key", name)
		}
	}
	// Without separators these two would hash the same bytes ("a100644" + oid).
	oid := strings.Repeat("1", 40)
	x := watch.ContentKey(svc, []watch.Selected{{Entry: gitmirror.Entry{Path: "a", Mode: "100644", OID: oid}}})
	y := watch.ContentKey(svc, []watch.Selected{{Entry: gitmirror.Entry{Path: "a1", Mode: "00644", OID: oid}}})
	if x == y {
		t.Error("field boundaries are ambiguous")
	}
}
