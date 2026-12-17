package watch_test

import (
	"strings"
	"testing"

	"transform-deploy/control-plane/internal/gitmirror"
	"transform-deploy/control-plane/internal/spec"
	"transform-deploy/control-plane/internal/watch"
	"transform-deploy/control-plane/tests/support"
)

func lint(t *testing.T, repo *support.Repo) []spec.Issue {
	t.Helper()
	r := gitmirror.Open(repo.Dir)
	data, err := r.Show(ctx(t), "HEAD", spec.FileName, spec.MaxFileBytes)
	if err != nil {
		t.Fatal(err)
	}
	res := spec.Parse(data)
	if res.HasErrors() {
		t.Fatalf("spec invalid: %v", res.Errors())
	}
	entries, err := r.ListTree(ctx(t), "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	return watch.Lint(res.File, entries, res.Position)
}

func TestLintIsQuietForAHealthyMonorepo(t *testing.T) {
	if issues := lint(t, support.NewMonorepo(t)); len(issues) != 0 {
		t.Errorf("unexpected issues: %v", issues)
	}
}

func TestLintFindsMistakesThatNeedTheFileList(t *testing.T) {
	repo := support.NewRepo(t)
	repo.Write("transform.yaml", `version: 1
services:
  api:
    type: container
    watch:
      - svc/**
      - nowhere/**
      - "!svc/**/*.md"
    build:
      context: svc
      dockerfile: svc/Gone.Dockerfile
    run: { port: 80 }
  empty:
    type: container
    watch: [empty/**]
    build: { context: missing-dir }
    run: { port: 81 }
`)
	repo.Write("svc/main.go", "package main\n")
	repo.Commit("initial")

	byMsg := map[string]spec.Issue{}
	for _, i := range lint(t, repo) {
		byMsg[i.Message] = i
	}
	cases := []struct {
		contains string
		sev      spec.Severity
		line     int
	}{
		{`Dockerfile "svc/Gone.Dockerfile" does not exist`, spec.Error, 11},
		{`pattern "nowhere/**" matches no files`, spec.Warning, 7},
		{`build context "missing-dir" does not exist`, spec.Error, 16},
		{`would never deploy`, spec.Warning, 13},
		{`Dockerfile "missing-dir/Dockerfile" does not exist`, spec.Error, 16},
	}
	for _, c := range cases {
		found := false
		for msg, i := range byMsg {
			if strings.Contains(msg, c.contains) {
				found = true
				if i.Severity != c.sev || i.Line != c.line {
					t.Errorf("%q: %s at line %d, want %s at line %d", c.contains, i.Severity, i.Line, c.sev, c.line)
				}
			}
		}
		if !found {
			t.Errorf("no issue containing %q; got %v", c.contains, byMsg)
		}
	}
	// An exclusion that matches nothing is not worth a warning.
	for msg := range byMsg {
		if strings.Contains(msg, `"!svc/**/*.md"`) {
			t.Errorf("exclusions should not be reported as matching nothing: %s", msg)
		}
	}
}

func TestSpecPositionsPointAtTheRightLines(t *testing.T) {
	src := "version: 1\nservices:\n  api:\n    type: container\n    watch:\n      - a/**\n      - b/**\n    run:\n      port: 80\n"
	res := spec.Parse([]byte(src))
	if res.HasErrors() {
		t.Fatal(res.Errors())
	}
	for _, c := range []struct {
		path []any
		line int
	}{
		{[]any{"services", "api"}, 3},
		{[]any{"services", "api", "type"}, 4},
		{[]any{"services", "api", "watch"}, 5},
		{[]any{"services", "api", "watch", 1}, 7},
		{[]any{"services", "api", "run", "port"}, 9},
		{[]any{"services", "api", "run", "nope"}, 8}, // missing key: the deepest part that exists
		{[]any{"services", "ghost"}, 2},
	} {
		if line, _ := res.Position(c.path...); line != c.line {
			t.Errorf("Position(%v) line = %d, want %d", c.path, line, c.line)
		}
	}
}
