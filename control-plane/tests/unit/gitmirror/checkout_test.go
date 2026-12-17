package gitmirror_test

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"transform-deploy/control-plane/internal/gitmirror"
	"transform-deploy/control-plane/tests/support"
)

func walk(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || p == root {
			return err
		}
		rel, _ := filepath.Rel(root, p)
		switch {
		case d.Type()&fs.ModeSymlink != 0:
			l, _ := os.Readlink(p)
			out[rel] = "-> " + l
		case d.IsDir():
			out[rel] = "dir"
		default:
			b, _ := os.ReadFile(p)
			out[rel] = string(b)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestCheckoutWritesPlainFilesOfOneCommit(t *testing.T) {
	src := support.NewMonorepo(t)
	first := src.Head()
	src.WriteMode("scripts/run.sh", "#!/bin/sh\n", 0o755)
	src.Symlink("../README.md", "docs/readme-link")
	sub := src.Submodule("vendor/lib")
	src.Write("services/api/main.go", "package main // second\n")
	second := src.Commit("second")
	if sub == "" {
		t.Fatal("no submodule commit")
	}

	m := newMirror(t)
	dest := t.TempDir()
	if err := m.Checkout(ctx(t), src.Dir, gitmirror.Auth{}, second, dest, 0); err != nil {
		t.Fatal(err)
	}
	files := walk(t, dest)
	if files["services/api/main.go"] != "package main // second\n" || files["README.md"] != "# monorepo\n" {
		t.Fatalf("content: %v", files)
	}
	if st, _ := os.Stat(filepath.Join(dest, "scripts/run.sh")); st == nil || st.Mode()&0o111 == 0 {
		t.Fatal("the executable bit was lost")
	}
	if files["docs/readme-link"] != "-> ../README.md" {
		t.Fatalf("a symlink must stay a symlink, got %q", files["docs/readme-link"])
	}
	if files["vendor/lib"] != "dir" || len(files) == 0 {
		t.Fatalf("a submodule must be an empty directory, got %q", files["vendor/lib"])
	}
	for p := range files {
		if p == ".git" || strings.HasPrefix(p, ".git/") || strings.Contains(p, "/.git/") {
			t.Fatalf("git data is in the build context: %s", p)
		}
		if strings.HasPrefix(p, "vendor/lib/") {
			t.Fatalf("submodule content was fetched: %s", p)
		}
	}

	// An older commit gives the older tree, not the head.
	old := t.TempDir()
	if err := m.Checkout(ctx(t), src.Dir, gitmirror.Auth{}, first, old, 0); err != nil {
		t.Fatal(err)
	}
	if got := walk(t, old); got["services/api/main.go"] != "package main\n" || got["scripts/run.sh"] != "" && got["scripts/run.sh"] != "dir" {
		if _, ok := got["scripts/run.sh"]; ok {
			t.Fatalf("a file from a later commit is present: %v", got["scripts/run.sh"])
		}
		t.Fatalf("old tree: %q", got["services/api/main.go"])
	}
}

func TestCheckoutRefusesBadInput(t *testing.T) {
	src := support.NewMonorepo(t)
	head := src.Head()
	m := newMirror(t)

	full := t.TempDir()
	_ = os.WriteFile(filepath.Join(full, "x"), nil, 0o600)
	if err := m.Checkout(ctx(t), src.Dir, gitmirror.Auth{}, head, full, 0); err == nil {
		t.Fatal("checked out over existing files")
	}
	for _, sha := range []string{"", "main", "HEAD", "--upload-pack=touch /tmp/pwned", head[:10], strings.ToUpper(head)} {
		if err := m.Checkout(ctx(t), src.Dir, gitmirror.Auth{}, sha, t.TempDir(), 0); err == nil {
			t.Errorf("accepted %q as a commit", sha)
		}
	}
	err := m.Checkout(ctx(t), src.Dir, gitmirror.Auth{}, strings.Repeat("ab", 20), t.TempDir(), 0)
	if !errors.Is(err, gitmirror.ErrNotFound) {
		t.Fatalf("a commit the remote lacks: %v", err)
	}
	strict := &gitmirror.Mirror{Root: t.TempDir()} // file protocol not allowed
	if err := strict.Checkout(ctx(t), src.Dir, gitmirror.Auth{}, head, t.TempDir(), 0); err == nil {
		t.Fatal("a local path was accepted as a remote")
	}
	if err := m.Checkout(ctx(t), "https://user:pw@example.com/x.git", gitmirror.Auth{}, head, t.TempDir(), 0); err == nil {
		t.Fatal("credentials in the URL were accepted")
	}
}

func TestCheckoutSizeLimit(t *testing.T) {
	src := support.NewRepo(t)
	src.Write("big.bin", strings.Repeat("x", 100_000))
	src.Write("small.txt", "x")
	head := src.Commit("big")
	m := newMirror(t)
	err := m.Checkout(ctx(t), src.Dir, gitmirror.Auth{}, head, t.TempDir(), 50_000)
	if !errors.Is(err, gitmirror.ErrTooLarge) {
		t.Fatalf("%v", err)
	}
	if err := m.Checkout(ctx(t), src.Dir, gitmirror.Auth{}, head, t.TempDir(), 100_001); err != nil {
		t.Fatalf("exactly fits: %v", err)
	}
}

func TestCheckoutIgnoresRepositoryFilters(t *testing.T) {
	// A repository can name filters in .gitattributes; what a filter runs comes
	// from configuration the repository cannot supply. LFS is the common case.
	src := support.NewRepo(t)
	src.Write(".gitattributes", "*.bin filter=lfs diff=lfs merge=lfs -text\n* filter=evil\n")
	src.Write("model.bin", "version https://git-lfs.github.com/spec/v1\noid sha256:00\nsize 1\n")
	src.Write("a.txt", "plain\n")
	head := src.Commit("attrs")
	dest := t.TempDir()
	if err := newMirror(t).Checkout(ctx(t), src.Dir, gitmirror.Auth{}, head, dest, 0); err != nil {
		t.Fatal(err)
	}
	if got := walk(t, dest); got["a.txt"] != "plain\n" || !strings.HasPrefix(got["model.bin"], "version https://git-lfs") {
		t.Fatalf("%v", got)
	}
}

func TestSafeJoinNeverFollowsSymlinks(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	_ = os.WriteFile(filepath.Join(outside, "secret"), []byte("s"), 0o600)
	_ = os.MkdirAll(filepath.Join(root, "svc"), 0o755)
	_ = os.WriteFile(filepath.Join(root, "svc", "Dockerfile"), []byte("FROM scratch\n"), 0o644)
	_ = os.Symlink(outside, filepath.Join(root, "linked"))
	_ = os.Symlink("/etc/passwd", filepath.Join(root, "svc", "Dockerfile.evil"))
	_ = os.Symlink("svc", filepath.Join(root, "alias"))

	if p, err := gitmirror.SafeJoin(root, "svc/Dockerfile"); err != nil || p != filepath.Join(root, "svc", "Dockerfile") {
		t.Fatalf("%q %v", p, err)
	}
	for _, rel := range []string{
		"linked/secret", "linked", "svc/Dockerfile.evil", "alias/Dockerfile", // links in the middle or at the end
		"", "/etc/passwd", "../x", "svc/../../x", "svc//Dockerfile", "./svc", "svc\\Dockerfile", "missing/file",
	} {
		if p, err := gitmirror.SafeJoin(root, rel); err == nil {
			t.Errorf("SafeJoin(%q) = %q, want an error", rel, p)
		}
	}
}
