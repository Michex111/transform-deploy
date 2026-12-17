package gitmirror_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"transform-deploy/control-plane/internal/gitmirror"
	"transform-deploy/control-plane/tests/support"
)

func ctx(t *testing.T) context.Context {
	t.Helper()
	c, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	return c
}

func tree(t *testing.T, r *gitmirror.Repo, rev string) map[string]gitmirror.Entry {
	t.Helper()
	entries, err := r.ListTree(ctx(t), rev)
	if err != nil {
		t.Fatalf("ListTree(%s): %v", rev, err)
	}
	m := map[string]gitmirror.Entry{}
	for _, e := range entries {
		m[e.Path] = e
	}
	return m
}

func changes(t *testing.T, r *gitmirror.Repo, base, head string) []string {
	t.Helper()
	cs, err := r.DiffNames(ctx(t), base, head)
	if err != nil {
		t.Fatalf("DiffNames: %v", err)
	}
	var out []string
	for _, c := range cs {
		out = append(out, string(c.Status)+" "+c.Path)
	}
	sort.Strings(out)
	return out
}

func TestListTreeReportsModesAndOddNames(t *testing.T) {
	repo := support.NewRepo(t)
	repo.Write("plain.txt", "a")
	repo.WriteMode("bin/run.sh", "#!/bin/sh\n", 0o755)
	repo.Write("dir with space/file name.txt", "b")
	repo.Write("unicode/日本語/ünï.txt", "c")
	repo.Write("-dash.txt", "d")
	repo.Write("quote\"s.txt", "e")
	repo.Write("new\nline.txt", "f")
	repo.Symlink("plain.txt", "link")
	subCommit := repo.Submodule("vendor/lib")
	head := repo.Commit("files")

	got := tree(t, gitmirror.Open(repo.Dir), head)
	wantModes := map[string]string{
		"plain.txt":                    "100644",
		"bin/run.sh":                   "100755",
		"dir with space/file name.txt": "100644",
		"unicode/日本語/ünï.txt":          "100644",
		"-dash.txt":                    "100644",
		"quote\"s.txt":                 "100644",
		"new\nline.txt":                "100644",
		"link":                         "120000",
		"vendor/lib":                   "160000",
	}
	if len(got) != len(wantModes) {
		t.Errorf("got %d entries, want %d: %v", len(got), len(wantModes), got)
	}
	for p, mode := range wantModes {
		e, ok := got[p]
		if !ok {
			t.Errorf("missing %q", p)
			continue
		}
		if e.Mode != mode {
			t.Errorf("%q mode = %s, want %s", p, e.Mode, mode)
		}
		if len(e.OID) != 40 {
			t.Errorf("%q oid = %q", p, e.OID)
		}
	}
	// A submodule's id is the commit it points at, so bumping it is a change.
	if got["vendor/lib"].OID != subCommit {
		t.Errorf("gitlink oid = %s", got["vendor/lib"].OID)
	}
}

func TestListTreeAtOlderRevisionAndSymbolicNames(t *testing.T) {
	repo := support.NewRepo(t)
	repo.Write("a.txt", "1")
	first := repo.Commit("one")
	repo.Write("b.txt", "2")
	repo.Commit("two")
	r := gitmirror.Open(repo.Dir)

	if _, ok := tree(t, r, first)["b.txt"]; ok {
		t.Error("old revision contains a later file")
	}
	for _, rev := range []string{"HEAD", "main", "HEAD~1", first[:12]} {
		if _, err := r.ResolveCommit(ctx(t), rev); err != nil {
			t.Errorf("ResolveCommit(%q): %v", rev, err)
		}
	}
}

func TestRevisionsAreValidated(t *testing.T) {
	repo := support.NewRepo(t)
	repo.Write("a", "1")
	repo.Commit("one")
	r := gitmirror.Open(repo.Dir)
	for _, rev := range []string{"", "-p", "--output=/tmp/x", "a..b", "HEAD;ls", "HEAD x", "$(id)", "`id`", "a:b", "*"} {
		if _, err := r.ResolveCommit(ctx(t), rev); err == nil || errors.Is(err, gitmirror.ErrNotFound) {
			t.Errorf("ResolveCommit(%q) = %v, want a validation error", rev, err)
		}
	}
}

func TestUnknownCommitIsNotFound(t *testing.T) {
	repo := support.NewRepo(t)
	repo.Write("a", "1")
	repo.Commit("one")
	r := gitmirror.Open(repo.Dir)
	missing := strings.Repeat("ab", 20)
	if r.HasCommit(ctx(t), missing) {
		t.Error("HasCommit(missing) = true")
	}
	if _, err := r.ListTree(ctx(t), missing); !errors.Is(err, gitmirror.ErrNotFound) {
		t.Errorf("ListTree(missing) = %v, want ErrNotFound", err)
	}
	if _, err := r.DiffNames(ctx(t), missing, "HEAD"); !errors.Is(err, gitmirror.ErrNotFound) {
		t.Errorf("DiffNames(missing, HEAD) = %v, want ErrNotFound", err)
	}
}

func TestDiffNames(t *testing.T) {
	repo := support.NewRepo(t)
	repo.Write("keep.txt", "k")
	repo.Write("edit.txt", "v1")
	repo.Write("gone.txt", "bye")
	repo.Write("old/name.txt", "same content that is long enough to be detected as a rename")
	repo.WriteMode("tool.sh", "#!/bin/sh\n", 0o644)
	repo.Write("swap", "regular file")
	repo.Submodule("sub")
	a := repo.Commit("a")

	repo.Write("edit.txt", "v2")
	repo.Remove("gone.txt")
	repo.Write("added.txt", "new")
	repo.Move("old/name.txt", "new/name.txt")
	repo.WriteMode("tool.sh", "#!/bin/sh\n", 0o755) // mode-only change
	repo.Remove("swap")
	repo.Symlink("keep.txt", "swap") // file -> symlink
	repo.Submodule("sub")            // advance the submodule pointer
	b := repo.Commit("b")

	r := gitmirror.Open(repo.Dir)
	got := changes(t, r, a, b)
	want := []string{
		"A added.txt",
		"A new/name.txt", // a rename is a deletion plus an addition, so both paths count
		"D gone.txt",
		"D old/name.txt",
		"M edit.txt",
		"M sub",
		"M tool.sh",
		"T swap",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("changes:\n got %q\nwant %q", got, want)
	}
	if same := changes(t, r, b, b); len(same) != 0 {
		t.Errorf("diff of a commit with itself = %v", same)
	}
}

func TestShow(t *testing.T) {
	repo := support.NewRepo(t)
	repo.Write("transform.yaml", "version: 1\n")
	repo.Write("big.bin", strings.Repeat("x", 5000))
	repo.Symlink("transform.yaml", "linked.yaml")
	repo.Submodule("sub")
	repo.Commit("one")
	r := gitmirror.Open(repo.Dir)

	data, err := r.Show(ctx(t), "HEAD", "transform.yaml", 1024)
	if err != nil || string(data) != "version: 1\n" {
		t.Fatalf("Show = %q, %v", data, err)
	}
	if _, err := r.Show(ctx(t), "HEAD", "nope.yaml", 1024); !errors.Is(err, gitmirror.ErrNotFound) {
		t.Errorf("missing file: %v, want ErrNotFound", err)
	}
	if _, err := r.Show(ctx(t), "HEAD", "big.bin", 1024); !errors.Is(err, gitmirror.ErrTooLarge) {
		t.Errorf("big file: %v, want ErrTooLarge", err)
	}
	for _, p := range []string{"linked.yaml", "sub"} {
		if _, err := r.Show(ctx(t), "HEAD", p, 1024); err == nil || !strings.Contains(err.Error(), "not a regular file") {
			t.Errorf("Show(%s) = %v, want a not-a-regular-file error", p, err)
		}
	}
	for _, p := range []string{"", "-x", "a\x00b"} {
		if _, err := r.Show(ctx(t), "HEAD", p, 1024); err == nil {
			t.Errorf("Show(%q) accepted", p)
		}
	}
}

func TestSurroundingGitEnvironmentIsIgnored(t *testing.T) {
	repo := support.NewRepo(t)
	repo.Write("a.txt", "1")
	head := repo.Commit("one")

	// A hostile or accidental environment must not redirect git elsewhere.
	elsewhere := t.TempDir()
	t.Setenv("GIT_DIR", elsewhere)
	t.Setenv("GIT_WORK_TREE", elsewhere)
	t.Setenv("GIT_INDEX_FILE", elsewhere+"/index")
	t.Setenv("GIT_CONFIG_COUNT", "1")
	t.Setenv("GIT_CONFIG_KEY_0", "core.bare")
	t.Setenv("GIT_CONFIG_VALUE_0", "true")
	if _, err := os.Stat(elsewhere + "/index"); err == nil {
		t.Fatal("setup")
	}
	if _, ok := tree(t, gitmirror.Open(repo.Dir), head)["a.txt"]; !ok {
		t.Error("ListTree was affected by the surrounding GIT_* environment")
	}
}

func TestToplevel(t *testing.T) {
	repo := support.NewRepo(t)
	repo.Write("a/b/file.txt", "x")
	repo.Commit("one")
	got, err := gitmirror.Open(repo.Dir + "/a/b").Toplevel(ctx(t))
	if err != nil {
		t.Fatal(err)
	}
	want, err := filepath.EvalSymlinks(repo.Dir)
	if err != nil {
		t.Fatal(err)
	}
	if got, _ = filepath.EvalSymlinks(got); got != want {
		t.Errorf("Toplevel = %q, want %q", got, want)
	}
	if _, err := gitmirror.Open(t.TempDir()).Toplevel(ctx(t)); err == nil {
		t.Error("Toplevel of a non-repository succeeded")
	}
}
