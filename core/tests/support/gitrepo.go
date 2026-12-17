package support

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Repo is a real git repository in a temp directory, driven through the git
// binary in an isolated environment (no user or system config).
type Repo struct {
	t    testing.TB
	Dir  string
	home string
}

// RequireGit skips the test when git is not installed.
func RequireGit(t testing.TB) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
}

// NewRepo creates an empty repository on branch main. It allows partial
// clones from it, as GitHub does, so mirror tests can fetch blobless.
func NewRepo(t testing.TB) *Repo {
	t.Helper()
	RequireGit(t)
	r := &Repo{t: t, Dir: t.TempDir(), home: t.TempDir()}
	r.Git("init", "-q")
	r.Git("symbolic-ref", "HEAD", "refs/heads/main")
	r.Git("config", "uploadpack.allowFilter", "true")
	r.Git("config", "uploadpack.allowAnySHA1InWant", "true")
	r.Git("config", "core.autocrlf", "false")
	r.Git("config", "commit.gpgsign", "false")
	return r
}

// Git runs git in the repository and returns trimmed stdout. It fails the test on error.
func (r *Repo) Git(args ...string) string {
	r.t.Helper()
	return r.gitIn(r.Dir, args...)
}

func (r *Repo) gitIn(dir string, args ...string) string {
	r.t.Helper()
	cmd := exec.CommandContext(context.Background(), "git", args...)
	cmd.Dir = dir
	cmd.Env = []string{
		"PATH=" + os.Getenv("PATH"),
		"HOME=" + r.home,
		"LC_ALL=C",
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_CONFIG_GLOBAL=/dev/null",
		"GIT_TERMINAL_PROMPT=0",
		"GIT_AUTHOR_NAME=Test", "GIT_AUTHOR_EMAIL=test@example.com",
		"GIT_COMMITTER_NAME=Test", "GIT_COMMITTER_EMAIL=test@example.com",
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		r.t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return strings.TrimSpace(string(out))
}

// Write creates or replaces a file (and its directories).
func (r *Repo) Write(path, content string) { r.WriteMode(path, content, 0o644) }

// WriteMode is Write with an explicit permission, for executables.
func (r *Repo) WriteMode(path, content string, mode os.FileMode) {
	r.t.Helper()
	full := filepath.Join(r.Dir, filepath.FromSlash(path))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		r.t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(content), mode); err != nil {
		r.t.Fatal(err)
	}
	if err := os.Chmod(full, mode); err != nil {
		r.t.Fatal(err)
	}
}

// Remove deletes a file.
func (r *Repo) Remove(path string) {
	r.t.Helper()
	if err := os.RemoveAll(filepath.Join(r.Dir, filepath.FromSlash(path))); err != nil {
		r.t.Fatal(err)
	}
}

// Move renames a file.
func (r *Repo) Move(from, to string) {
	r.t.Helper()
	dst := filepath.Join(r.Dir, filepath.FromSlash(to))
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		r.t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(r.Dir, filepath.FromSlash(from)), dst); err != nil {
		r.t.Fatal(err)
	}
}

// Symlink creates a symbolic link at path pointing at target.
func (r *Repo) Symlink(target, path string) {
	r.t.Helper()
	full := filepath.Join(r.Dir, filepath.FromSlash(path))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		r.t.Fatal(err)
	}
	_ = os.Remove(full)
	if err := os.Symlink(target, full); err != nil {
		r.t.Fatal(err)
	}
}

// Submodule creates a nested repository at path, or advances it by one commit
// if it already exists, and returns its commit id. Committing the parent then
// records that id as a submodule pointer (mode 160000), as a real submodule does.
func (r *Repo) Submodule(path string) string {
	r.t.Helper()
	full := filepath.Join(r.Dir, filepath.FromSlash(path))
	if _, err := os.Stat(filepath.Join(full, ".git")); err != nil {
		if err := os.MkdirAll(full, 0o755); err != nil {
			r.t.Fatal(err)
		}
		r.gitIn(full, "init", "-q")
	}
	n := 0
	if b, err := os.ReadFile(filepath.Join(full, "tick")); err == nil {
		n = len(b)
	}
	if err := os.WriteFile(filepath.Join(full, "tick"), []byte(strings.Repeat("x", n+1)), 0o644); err != nil {
		r.t.Fatal(err)
	}
	r.gitIn(full, "add", "-A")
	r.gitIn(full, "-c", "commit.gpgsign=false", "commit", "-q", "-m", "tick")
	return r.gitIn(full, "rev-parse", "HEAD")
}

// Commit stages everything in the working tree and commits it, returning the
// new commit id. It fails the test if there is nothing to commit.
func (r *Repo) Commit(msg string) string {
	r.t.Helper()
	r.Git("add", "-A")
	return r.CommitStaged(msg)
}

// CommitStaged commits only what is already staged.
func (r *Repo) CommitStaged(msg string) string {
	r.t.Helper()
	r.Git("commit", "-q", "-m", msg)
	return r.Head()
}

// Head is the current commit id.
func (r *Repo) Head() string { return r.Git("rev-parse", "HEAD") }

// ResetHard moves the branch (and working tree) to rev, like a force push of an older commit.
func (r *Repo) ResetHard(rev string) { r.Git("reset", "-q", "--hard", rev) }

// NewMonorepo creates the fixture monorepo, committed once, and returns it.
//
//	transform.yaml            api, worker, web
//	services/api/             container, watches services/api and packages/shared (minus *.md)
//	services/worker/          container, watches services/worker and packages/shared
//	apps/web/                 static site, watches apps/web and packages/ui
//	packages/shared, packages/ui, docs/, README.md, .github/
func NewMonorepo(t testing.TB) *Repo {
	t.Helper()
	r := NewRepo(t)
	r.Write("transform.yaml", MonorepoSpec)
	r.Write("README.md", "# monorepo\n")
	r.Write("docs/guide.md", "guide\n")
	r.Write(".github/workflows/ci.yml", "name: ci\n")
	r.Write("services/api/Dockerfile", "FROM scratch\nCOPY . /app\n")
	r.Write("services/api/main.go", "package main\n")
	r.Write("services/api/README.md", "api\n")
	r.Write("services/worker/Dockerfile", "FROM scratch\n")
	r.Write("services/worker/main.go", "package main\n")
	r.Write("apps/web/package.json", "{}\n")
	r.Write("apps/web/src/index.html", "<h1>hi</h1>\n")
	r.Write("packages/shared/lib.ts", "export {}\n")
	r.Write("packages/shared/README.md", "shared\n")
	r.Write("packages/ui/button.tsx", "export {}\n")
	r.Commit("initial")
	return r
}

// GitIn runs git in another directory with this repository's isolated environment.
func (r *Repo) GitIn(dir string, args ...string) string {
	r.t.Helper()
	return r.gitIn(dir, args...)
}
