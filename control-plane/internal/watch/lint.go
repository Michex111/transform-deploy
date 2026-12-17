package watch

import (
	"fmt"
	"path"
	"strings"

	"transform-deploy/control-plane/internal/gitmirror"
	"transform-deploy/control-plane/internal/glob"
	"transform-deploy/control-plane/internal/spec"
)

// Lint checks a valid spec against the files that actually exist in a commit.
// It finds mistakes that a syntax check cannot: a Dockerfile that is not there,
// a build context that does not exist, a watch pattern that matches nothing.
// pos maps a spec path to a line and column (spec.Result.Position).
//
// The control plane runs the same check on every push, so a problem shown here
// is the problem that would fail the check run.
func Lint(f *spec.File, entries []gitmirror.Entry, pos func(path ...any) (int, int)) []spec.Issue {
	have := make(map[string]bool, len(entries))
	dirs := map[string]bool{".": true}
	for _, e := range entries {
		have[e.Path] = true
		for d := path.Dir(e.Path); d != "." && !dirs[d]; d = path.Dir(d) {
			dirs[d] = true
		}
	}

	var out []spec.Issue
	for _, name := range f.Names() {
		svc := f.Services[name]
		base := []any{"services", name}
		label := "services." + name
		report := func(sev spec.Severity, at []any, lbl, msg string) {
			line, col := pos(at...)
			out = append(out, spec.Issue{Severity: sev, Line: line, Col: col, Path: lbl, Message: msg})
		}

		m, err := NewMatcher(svc)
		if err != nil {
			report(spec.Error, append(base, "watch"), label+".watch", err.Error())
			continue
		}
		if len(m.Select(entries)) == 0 {
			report(spec.Warning, base, label, "no files in the repository are inputs of this service, so it would never deploy")
		}
		for i, p := range svc.Watch {
			if strings.HasPrefix(p, "!") {
				continue
			}
			single, err := glob.Compile([]string{p})
			if err != nil {
				continue
			}
			matched := false
			for _, e := range entries {
				if ok, _ := single.Match(e.Path); ok {
					matched = true
					break
				}
			}
			if !matched {
				report(spec.Warning, append(append([]any{}, base...), "watch", i), label+".watch",
					fmt.Sprintf("pattern %q matches no files in the repository", p))
			}
		}

		if svc.Type == spec.TypeContainer {
			if df := svc.DockerfilePath(); !have[df] {
				at := append(append([]any{}, base...), "build", "dockerfile")
				if svc.Build.Dockerfile == "" {
					at = append(append([]any{}, base...), "build")
				}
				report(spec.Error, at, label+".build.dockerfile", fmt.Sprintf("Dockerfile %q does not exist in the repository", df))
			}
			if ctx := svc.ContextDir(); !dirs[ctx] {
				report(spec.Error, append(append([]any{}, base...), "build", "context"), label+".build.context",
					fmt.Sprintf("build context %q does not exist in the repository", ctx))
			}
		}
	}
	return out
}
