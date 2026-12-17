package cli_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"transform-deploy/control-plane/internal/cli"
	"transform-deploy/control-plane/tests/support"
)

func run(t *testing.T, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	var out, errb bytes.Buffer
	code = cli.Run(args, &out, &errb)
	return code, out.String(), errb.String()
}

func mustContain(t *testing.T, what, got string, subs ...string) {
	t.Helper()
	for _, s := range subs {
		if !strings.Contains(got, s) {
			t.Errorf("%s does not contain %q:\n%s", what, s, got)
		}
	}
}

func mustNotContain(t *testing.T, what, got string, subs ...string) {
	t.Helper()
	for _, s := range subs {
		if strings.Contains(got, s) {
			t.Errorf("%s contains %q but should not:\n%s", what, s, got)
		}
	}
}

func TestTopLevelCommands(t *testing.T) {
	if code, out, _ := run(t, "version"); code != 0 || !strings.HasPrefix(out, "transform ") {
		t.Errorf("version: %d %q", code, out)
	}
	if code, out, _ := run(t, "--help"); code != 0 || !strings.Contains(out, "config validate") {
		t.Errorf("help: %d %q", code, out)
	}
	if code, _, errOut := run(t); code != 2 || !strings.Contains(errOut, "usage:") {
		t.Errorf("no args: %d %q", code, errOut)
	}
	if code, _, errOut := run(t, "frobnicate"); code != 2 || !strings.Contains(errOut, `unknown command "frobnicate"`) {
		t.Errorf("unknown command: %d %q", code, errOut)
	}
	if code, _, _ := run(t, "config"); code != 2 {
		t.Errorf("config without subcommand: %d", code)
	}
	if code, _, _ := run(t, "config", "nope"); code != 2 {
		t.Errorf("config nope: %d", code)
	}
}

func TestConfigSchemaPrintsJSON(t *testing.T) {
	code, out, _ := run(t, "config", "schema")
	if code != 0 {
		t.Fatalf("exit %d", code)
	}
	var doc map[string]any
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("not JSON: %v", err)
	}
	if doc["$schema"] == nil || doc["title"] != "transform.yaml" {
		t.Errorf("unexpected schema header: %v", doc["title"])
	}
}

func TestValidateAcceptsAGoodFileInARepo(t *testing.T) {
	repo := support.NewMonorepo(t)
	path := filepath.Join(repo.Dir, "transform.yaml")
	code, out, errOut := run(t, "config", "validate", path)
	if code != 0 {
		t.Fatalf("exit %d\n%s%s", code, out, errOut)
	}
	mustContain(t, "output", out, "is valid: 3 services (api, web, worker)", "checked against HEAD")
	mustNotContain(t, "output", out, "error", "warning")
}

func TestValidateReportsLineNumbers(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "transform.yaml")
	src := "version: 1\nservices:\n  api:\n    type: container\n    watchs: [a/**]\n    run: { port: 70000 }\n"
	if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	code, out, _ := run(t, "config", "validate", path)
	if code != 1 {
		t.Fatalf("exit %d, want 1\n%s", code, out)
	}
	mustContain(t, "output", out, "transform.yaml:5: error", `unknown key "watchs"`)
	mustNotContain(t, "output", out, "is valid")
}

func TestValidateComparesWithTheRepositoryFiles(t *testing.T) {
	repo := support.NewRepo(t)
	repo.Write("transform.yaml", `version: 1
services:
  api:
    type: container
    watch: [svc/**, nowhere/**]
    build: { context: svc, dockerfile: svc/Missing.Dockerfile }
    run: { port: 80 }
  ghost:
    type: container
    watch: [ghost/**]
    build: { context: ghost }
    run: { port: 81 }
`)
	repo.Write("svc/main.go", "package main\n")
	repo.Commit("initial")

	code, out, _ := run(t, "config", "validate", filepath.Join(repo.Dir, "transform.yaml"))
	if code != 1 {
		t.Fatalf("exit %d, want 1 (missing Dockerfile)\n%s", code, out)
	}
	mustContain(t, "output", out,
		`error: services.api.build.dockerfile: Dockerfile "svc/Missing.Dockerfile" does not exist`,
		`warning: services.api.watch: pattern "nowhere/**" matches no files`,
		`build context "ghost" does not exist`,
		"would never deploy",
	)
	// Positions point at the offending lines.
	mustContain(t, "output", out, "transform.yaml:6:", "transform.yaml:5:")
}

func TestValidateWarnsWhenTheFileIsNotAtTheRoot(t *testing.T) {
	repo := support.NewMonorepo(t)
	repo.Write("sub/transform.yaml", support.MonorepoSpec)
	repo.Commit("nested spec")
	code, out, _ := run(t, "config", "validate", filepath.Join(repo.Dir, "sub", "transform.yaml"))
	mustContain(t, "output", out, "must be at the repository root")
	if code == 0 {
		// Dockerfile paths resolve against the root, so the nested file is also unusable; either way it must not pass silently.
		mustContain(t, "output", out, "warning")
	}
}

func TestValidateOutsideAGitRepository(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "transform.yaml")
	src := "version: 1\nservices:\n  w:\n    type: static\n    watch: [w/**]\n    build: { image: node:22, command: make, output: w/dist }\n"
	if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	code, out, _ := run(t, "config", "validate", path)
	if code != 0 {
		t.Fatalf("exit %d\n%s", code, out)
	}
	mustContain(t, "output", out, "is valid", "not inside a git repository")

	code, out, _ = run(t, "config", "validate", "--no-git", path)
	if code != 0 || strings.Contains(out, "git repository") {
		t.Errorf("--no-git: %d %q", code, out)
	}
}

func TestValidateFileProblems(t *testing.T) {
	if code, _, errOut := run(t, "config", "validate", filepath.Join(t.TempDir(), "absent.yaml")); code != 1 || !strings.Contains(errOut, "no such file") {
		t.Errorf("missing file: %d %q", code, errOut)
	}
	if code, _, _ := run(t, "config", "validate", "a.yaml", "b.yaml"); code != 2 {
		t.Errorf("two files: %d", code)
	}
	if code, _, _ := run(t, "config", "validate", "--bogus"); code != 2 {
		t.Errorf("bad flag: %d", code)
	}
	if code, _, _ := run(t, "config", "validate", "-h"); code != 0 {
		t.Errorf("-h: %d", code)
	}
}

// --- why ----------------------------------------------------------------

func why(t *testing.T, repo *support.Repo, args ...string) (int, string, string) {
	t.Helper()
	return run(t, append([]string{"why", "--repo", repo.Dir}, args...)...)
}

func TestWhyWithoutABaseListsInputsByPattern(t *testing.T) {
	repo := support.NewMonorepo(t)
	code, out, errOut := why(t, repo, "api")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	mustContain(t, "output", out,
		"api (container)", "content key",
		"matches services/api/**", "matches packages/shared/**",
	)
	mustNotContain(t, "output", out, "worker (", "web (", "SKIP", "BUILD")

	_, out, _ = why(t, repo, "api", "--files")
	mustContain(t, "output", out, "services/api/main.go  (matches services/api/**)", "packages/shared/lib.ts")
	mustNotContain(t, "output", out, "services/api/README.md") // excluded by !**/*.md
}

func TestWhyLabelsFilesThatAreAlwaysInputs(t *testing.T) {
	repo := support.NewRepo(t)
	repo.Write("transform.yaml", "version: 1\nservices:\n  api:\n    type: container\n    watch: [src/**]\n    build: { dockerfile: deploy/api.Dockerfile }\n    run: { port: 80 }\n")
	repo.Write("src/main.go", "package main\n")
	repo.Write("deploy/api.Dockerfile", "FROM scratch\n")
	base := repo.Commit("initial")
	_, out, _ := why(t, repo, "api")
	mustContain(t, "output", out, "always an input (Dockerfile or .dockerignore)", "matches src/**")

	repo.Write("deploy/api.Dockerfile", "FROM scratch\n# v2\n")
	repo.Commit("edit")
	_, out, _ = why(t, repo, "--base", base)
	mustContain(t, "output", out, "BUILD", "deploy/api.Dockerfile (modified) always an input")
}

func TestWhyWithABaseGivesVerdictsAndReasons(t *testing.T) {
	repo := support.NewMonorepo(t)
	base := repo.Head()
	repo.Write("packages/shared/lib.ts", "export const changed = 1\n")
	repo.Write("README.md", "# edited\n")
	repo.Commit("shared change")

	code, out, errOut := why(t, repo, "--base", base)
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	mustContain(t, "output", out, "comparing "+base[:12], "(2 files changed)")

	sections := strings.Split(out, "\n\n")
	byName := map[string]string{}
	for _, s := range sections {
		for _, name := range []string{"api (", "worker (", "web ("} {
			if strings.Contains(s, "\n"+name) || strings.HasPrefix(s, name) || strings.Contains(s, name) && strings.Index(s, name) < 40 {
				byName[strings.TrimSuffix(name, " (")] = s
			}
		}
	}
	mustContain(t, "api", byName["api"], "BUILD", "packages/shared/lib.ts (modified) matches packages/shared/**")
	mustContain(t, "worker", byName["worker"], "BUILD", "packages/shared/lib.ts (modified)")
	mustContain(t, "web", byName["web"], "SKIP", "no input changed")
	mustNotContain(t, "api", byName["api"], "README.md") // the root README is not an input of anything
}

func TestWhyIgnoresChangesThatTouchNoInputs(t *testing.T) {
	repo := support.NewMonorepo(t)
	base := repo.Head()
	repo.Write("docs/guide.md", "edited\n")
	repo.Write("services/api/README.md", "excluded for api\n")
	repo.Commit("docs only")
	_, out, _ := why(t, repo, "--base", base)
	if strings.Contains(out, "BUILD") {
		t.Errorf("nothing should build:\n%s", out)
	}
	if strings.Count(out, "SKIP") != 3 {
		t.Errorf("want 3 skips:\n%s", out)
	}
}

func TestWhyAcceptsFlagsAfterTheServiceName(t *testing.T) {
	repo := support.NewMonorepo(t)
	base := repo.Head()
	repo.Write("services/worker/main.go", "package main // v2\n")
	repo.Commit("worker change")
	code, out, _ := run(t, "why", "worker", "--repo", repo.Dir, "--base", base)
	if code != 0 {
		t.Fatalf("exit %d", code)
	}
	mustContain(t, "output", out, "worker (container)", "BUILD", "services/worker/main.go (modified) matches services/worker/**")
	mustNotContain(t, "output", out, "api (")
}

func TestWhyCountsOverflowAndSpecChanges(t *testing.T) {
	repo := support.NewMonorepo(t)
	base := repo.Head()
	for i := 0; i < 6; i++ {
		repo.Write("services/worker/gen/f"+string(rune('a'+i))+".go", "package gen\n")
	}
	repo.Commit("many files")
	_, out, _ := why(t, repo, "worker", "--base", base)
	mustContain(t, "output", out, "and 3 more changed inputs")
	if strings.Count(out, "(added)") != 3 {
		t.Errorf("should list three examples:\n%s", out)
	}

	_, all, _ := why(t, repo, "worker", "--base", base, "--files")
	if strings.Count(all, "(added)") != 6 {
		t.Errorf("--files should list every changed input:\n%s", all)
	}

	// A build-setting change touches no file but still rebuilds that service.
	base2 := repo.Head()
	repo.Write("transform.yaml", strings.Replace(support.MonorepoSpec, "NODE_ENV: production", "NODE_ENV: staging", 1))
	repo.Commit("build arg")
	_, out, _ = why(t, repo, "--base", base2)
	mustContain(t, "output", out, "transform.yaml: this service's build settings or watch list changed")
	if strings.Count(out, "BUILD") != 1 || strings.Count(out, "SKIP") != 2 {
		t.Errorf("only api should rebuild:\n%s", out)
	}
}

func TestWhyNewServices(t *testing.T) {
	repo := support.NewMonorepo(t)
	base := repo.Head()
	repo.Write("transform.yaml", support.MonorepoSpec+`  admin:
    type: container
    watch: [services/admin/**]
    build: { dockerfile: services/admin/Dockerfile }
    run: { port: 9100 }
`)
	repo.Write("services/admin/Dockerfile", "FROM scratch\n")
	repo.Commit("add admin")
	_, out, _ := why(t, repo, "admin", "--base", base)
	mustContain(t, "output", out, "BUILD", "new service")
}

func TestWhyErrors(t *testing.T) {
	repo := support.NewMonorepo(t)

	code, _, errOut := why(t, repo, "nope")
	if code != 1 || !strings.Contains(errOut, `no service "nope"`) || !strings.Contains(errOut, "api, web, worker") {
		t.Errorf("unknown service: %d %q", code, errOut)
	}
	code, _, errOut = why(t, repo, "--base", strings.Repeat("ab", 20))
	if code != 1 || !strings.Contains(errOut, "is not in this repository") {
		t.Errorf("unknown base: %d %q", code, errOut)
	}
	code, _, errOut = why(t, repo, "--base", "--evil")
	if code == 0 || strings.Contains(errOut, "panic") {
		t.Errorf("hostile base: %d %q", code, errOut)
	}
	code, _, errOut = why(t, repo, "--head", "does-not-exist")
	if code != 1 {
		t.Errorf("unknown head: %d %q", code, errOut)
	}
	if code, _, _ := why(t, repo, "a", "b"); code != 2 {
		t.Errorf("two services: %d", code)
	}
	if code, _, _ := run(t, "why", "--repo", t.TempDir()); code != 1 {
		t.Errorf("not a repo: %d", code)
	}

	// Invalid spec at head: names the problem, exits 1.
	repo.Write("transform.yaml", "version: 1\nservices:\n  api:\n    type: container\n    bogus: 1\n")
	repo.Commit("break the spec")
	code, _, errOut = why(t, repo, "api")
	if code != 1 || !strings.Contains(errOut, "unknown key") || !strings.Contains(errOut, "transform.yaml@") {
		t.Errorf("invalid spec: %d %q", code, errOut)
	}

	// No spec at all.
	empty := support.NewRepo(t)
	empty.Write("a.txt", "x")
	empty.Commit("no spec")
	code, _, errOut = why(t, empty)
	if code != 1 || !strings.Contains(errOut, "there is no transform.yaml") {
		t.Errorf("no spec: %d %q", code, errOut)
	}
}

func TestWhyAgreesWithTheEngineAcrossARevert(t *testing.T) {
	repo := support.NewMonorepo(t)
	original := repo.Head()
	repo.Write("packages/shared/lib.ts", "export const bad = 1\n")
	repo.Commit("bad")
	repo.Git("revert", "--no-edit", "HEAD")

	// Comparing the original with the reverted tree: nothing differs, so nothing builds.
	_, out, _ := why(t, repo, "--base", original)
	if strings.Contains(out, "BUILD") || strings.Count(out, "SKIP") != 3 {
		t.Errorf("a revert must skip every service:\n%s", out)
	}
}
