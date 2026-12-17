package watch_test

import (
	"fmt"
	"testing"

	"transform-deploy/control-plane/internal/gitmirror"
	"transform-deploy/control-plane/internal/watch"
	"transform-deploy/control-plane/tests/support"
)

// The decision uses content keys and the explanation uses a file diff. They are
// computed independently, so this test holds them to each other: for any two
// commits, a service's keys are equal exactly when the diff touches none of its
// inputs. If they ever disagree, either the key or the diff is wrong.
func TestKeysAndDiffsAgreeAcrossAScriptedHistory(t *testing.T) {
	repo := support.NewMonorepo(t)
	r := gitmirror.Open(repo.Dir)

	shas := []string{repo.Head()}
	step := func(name string, edit func()) {
		t.Helper()
		edit()
		shas = append(shas, repo.Commit(name))
	}
	step("readme", func() { repo.Write("README.md", "# v2\n") })
	step("api source", func() { repo.Write("services/api/main.go", "package main // v2\n") })
	step("shared lib", func() { repo.Write("packages/shared/lib.ts", "export const a = 1\n") })
	step("api markdown (excluded)", func() { repo.Write("services/api/README.md", "docs\n") })
	step("rename in worker", func() { repo.Move("services/worker/main.go", "services/worker/app.go") })
	step("chmod web file", func() { repo.WriteMode("apps/web/src/index.html", "<h1>hi</h1>\n", 0o755) })
	step("delete ui file", func() { repo.Remove("packages/ui/button.tsx") })
	step("new worker file", func() { repo.Write("services/worker/jobs/a.go", "package jobs\n") })
	step("revert shared lib", func() { repo.Git("revert", "--no-edit", shas[3]); repo.Write(".keep", "") })
	step("comment-only spec edit", func() { repo.Write("transform.yaml", "# note\n"+support.MonorepoSpec) })
	step("move docs into shared", func() { repo.Move("docs/guide.md", "packages/shared/guide.md") })
	step("add and bump a submodule under ui", func() { repo.Submodule("packages/ui/sub") })
	step("bump it again", func() { repo.Submodule("packages/ui/sub") })
	step("symlink over a file", func() {
		repo.Remove("services/api/main.go")
		repo.Symlink("../worker/app.go", "services/api/main.go")
	})
	step("remove api Dockerfile", func() { repo.Remove("services/api/Dockerfile") })
	step("restore api Dockerfile", func() { repo.Write("services/api/Dockerfile", "FROM scratch\nCOPY . /app\n") })

	keys := make([]map[string]string, len(shas))
	for i, sha := range shas {
		keys[i] = keysAt(t, r, sha)
	}

	pairs, equalPairs := 0, 0
	for i := 0; i < len(shas); i++ {
		for j := i + 1; j < len(shas); j++ {
			for _, name := range []string{"api", "worker", "web"} {
				m, _ := matcherAt(t, r, shas[j], name)
				e, err := watch.Explain(ctx(t), r, m, shas[i], shas[j], nil)
				if err != nil {
					t.Fatal(err)
				}
				same := keys[i][name] == keys[j][name]
				pairs++
				if same {
					equalPairs++
				}
				if same != e.Empty() {
					t.Errorf("%s between commit %d and %d: keys equal = %v but the diff touches %d input(s) (%s)",
						name, i, j, same, e.Total, describe(e))
				}
			}
		}
	}
	// The script must exercise both outcomes, or the property above proves nothing.
	if equalPairs == 0 || equalPairs == pairs {
		t.Fatalf("degenerate script: %d of %d pairs had equal keys", equalPairs, pairs)
	}
	t.Logf("checked %d commit pairs; %d had equal keys", pairs, equalPairs)
}

func describe(e watch.Explanation) string {
	s := ""
	for _, f := range e.Files {
		s += fmt.Sprintf("%c %s; ", f.Status, f.Path)
	}
	return s
}
