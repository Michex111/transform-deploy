package watch_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"transform-deploy/control-plane/internal/gitmirror"
	"transform-deploy/control-plane/internal/spec"
	"transform-deploy/control-plane/internal/watch"
	"transform-deploy/control-plane/tests/support"
)

func ctx(t testing.TB) context.Context {
	t.Helper()
	c, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	return c
}

// serviceFile reads and validates transform.yaml at rev, like the control plane does for a push.
func serviceFile(t testing.TB, r *gitmirror.Repo, rev string) *spec.File {
	t.Helper()
	data, err := r.Show(ctx(t), rev, spec.FileName, spec.MaxFileBytes)
	if err != nil {
		t.Fatalf("read transform.yaml at %s: %v", rev, err)
	}
	res := spec.Parse(data)
	if res.HasErrors() {
		t.Fatalf("transform.yaml at %s is invalid: %v", rev, res.Errors())
	}
	return res.File
}

// keysAt computes every service's content key at rev, from the tree alone.
func keysAt(t testing.TB, r *gitmirror.Repo, rev string) map[string]string {
	t.Helper()
	f := serviceFile(t, r, rev)
	entries, err := r.ListTree(ctx(t), rev)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, name := range f.Names() {
		m, err := watch.NewMatcher(f.Services[name])
		if err != nil {
			t.Fatal(err)
		}
		out[name], _ = m.ContentKey(entries)
	}
	return out
}

// changedBetween returns the sorted names of services whose content key differs.
func changedBetween(a, b map[string]string) string {
	var names []string
	for _, n := range []string{"api", "web", "worker"} {
		if a[n] != b[n] {
			names = append(names, n)
		}
	}
	return strings.Join(names, ",")
}

// afterChange applies edit to the repo, commits it, and returns the services whose keys changed.
func afterChange(t testing.TB, repo *support.Repo, edit func()) string {
	t.Helper()
	r := gitmirror.Open(repo.Dir)
	before := keysAt(t, r, repo.Head())
	edit()
	repo.Commit("change")
	return changedBetween(before, keysAt(t, r, repo.Head()))
}

func replaceSpec(old, new string) string {
	if !strings.Contains(support.MonorepoSpec, old) {
		panic("spec fixture does not contain " + old)
	}
	return strings.Replace(support.MonorepoSpec, old, new, 1)
}
