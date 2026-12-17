package cli

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"transform-deploy/control-plane/internal/gitmirror"
	"transform-deploy/control-plane/internal/spec"
	"transform-deploy/control-plane/internal/watch"
)

func runSchema(stdout io.Writer) int {
	_, _ = stdout.Write(spec.SchemaJSON())
	return ExitOK
}

func runValidate(args []string, stdout, stderr io.Writer) int {
	fs := newFlagSet("transform config validate", stderr)
	noGit := fs.Bool("no-git", false, "check the file's syntax only; skip comparing it with the repository's files")
	pos, code, done := parseFlags(fs, args)
	if done {
		return code
	}
	if len(pos) > 1 {
		_, _ = fmt.Fprintln(stderr, "usage: transform config validate [file]")
		return ExitUsage
	}
	file := spec.FileName
	if len(pos) == 1 {
		file = pos[0]
	}

	data, err := readLimited(file)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "transform: %v\n", err)
		return ExitFailure
	}
	res := spec.Parse(data)
	issues := append([]spec.Issue(nil), res.Issues...)
	note := ""

	if !res.HasErrors() && !*noGit {
		extra, n := lintAgainstRepo(file, res)
		issues = append(issues, extra...)
		note = n
	}

	errs, warns := 0, 0
	for _, i := range issues {
		_, _ = fmt.Fprintln(stdout, i.Format(file))
		if i.Severity == spec.Error {
			errs++
		} else {
			warns++
		}
	}
	switch {
	case errs > 0:
		_, _ = fmt.Fprintf(stdout, "%s: %s, %s\n", file, plural(errs, "error", "errors"), plural(warns, "warning", "warnings"))
		return ExitFailure
	case res.File == nil:
		return ExitFailure
	}
	msg := fmt.Sprintf("%s is valid: %s (%s)", file, plural(len(res.File.Services), "service", "services"), strings.Join(res.File.Names(), ", "))
	if warns > 0 {
		msg += fmt.Sprintf(", %s", plural(warns, "warning", "warnings"))
	}
	_, _ = fmt.Fprintln(stdout, msg)
	if note != "" {
		_, _ = fmt.Fprintln(stdout, note)
	}
	return ExitOK
}

func readLimited(path string) ([]byte, error) {
	f, err := os.Open(path) //nolint:gosec // G304: the user names the file to validate
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(io.LimitReader(f, spec.MaxFileBytes+1))
	if err != nil {
		return nil, err
	}
	return data, nil
}

// lintAgainstRepo compares the spec with the files committed at HEAD, which is
// what the control plane sees. It returns the extra issues and a note about what was checked.
func lintAgainstRepo(file string, res *spec.Result) ([]spec.Issue, string) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	abs, err := filepath.Abs(file)
	if err != nil {
		return nil, ""
	}
	dir := filepath.Dir(abs)
	repo := gitmirror.Open(dir)
	top, err := repo.Toplevel(ctx)
	if err != nil {
		return nil, "(not inside a git repository, so file paths were not checked)"
	}
	var extra []spec.Issue
	if !same(top, dir) {
		extra = append(extra, spec.Issue{Severity: spec.Warning, Message: fmt.Sprintf(
			"%s must be at the repository root (%s) to be read by the control plane", spec.FileName, top)})
	}
	entries, err := repo.ListTree(ctx, "HEAD")
	if err != nil {
		return extra, "(the repository has no commits yet, so file paths were not checked)"
	}
	sha, _ := repo.ResolveCommit(ctx, "HEAD")
	extra = append(extra, watch.Lint(res.File, entries, res.Position)...)
	return extra, fmt.Sprintf("(file paths checked against HEAD %s; uncommitted files are not counted)", short(sha))
}

func same(a, b string) bool {
	ra, err1 := filepath.EvalSymlinks(a)
	rb, err2 := filepath.EvalSymlinks(b)
	if err1 != nil || err2 != nil {
		return filepath.Clean(a) == filepath.Clean(b)
	}
	return ra == rb
}
