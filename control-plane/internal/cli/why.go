package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"
	"time"

	"transform-deploy/control-plane/internal/gitmirror"
	"transform-deploy/control-plane/internal/spec"
	"transform-deploy/control-plane/internal/watch"
)

const whyHelp = `usage: transform why [service] [--base REV] [--head REV] [--repo DIR] [--files]

Without --base, shows which files are inputs of each service and which watch
pattern selects them. With --base, compares two commits the way the control
plane does on a push and says whether each service would be built, and why.
Both commits are read from git, not the working tree.
`

func runWhy(args []string, stdout, stderr io.Writer) int {
	fs := newFlagSet("transform why", stderr)
	fs.Usage = func() { _, _ = fmt.Fprint(stderr, whyHelp); fs.PrintDefaults() }
	repoDir := fs.String("repo", ".", "the repository to read")
	base := fs.String("base", "", "the commit that is deployed now (compare against it)")
	head := fs.String("head", "HEAD", "the commit being pushed")
	all := fs.Bool("files", false, "list every input file, not a summary")
	pos, code, done := parseFlags(fs, args)
	if done {
		return code
	}
	if len(pos) > 1 {
		_, _ = fmt.Fprint(stderr, whyHelp)
		return ExitUsage
	}
	want := ""
	if len(pos) == 1 {
		want = pos[0]
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	repo := gitmirror.Open(*repoDir)

	fail := func(format string, a ...any) int {
		_, _ = fmt.Fprintf(stderr, "transform: "+format+"\n", a...)
		return ExitFailure
	}

	headSHA, err := repo.ResolveCommit(ctx, *head)
	if err != nil {
		return fail("%v", err)
	}
	headRes, err := readSpec(ctx, repo, headSHA)
	if err != nil {
		return fail("%v", err)
	}
	if headRes.HasErrors() {
		for _, i := range headRes.Issues {
			_, _ = fmt.Fprintln(stderr, i.Format(spec.FileName+"@"+short(headSHA)))
		}
		return fail("%s at %s is invalid; fix it first (transform config validate)", spec.FileName, short(headSHA))
	}
	names := headRes.File.Names()
	if want != "" {
		if _, ok := headRes.File.Services[want]; !ok {
			return fail("no service %q at %s (services: %s)", want, short(headSHA), strings.Join(names, ", "))
		}
		names = []string{want}
	}
	headEntries, err := repo.ListTree(ctx, headSHA)
	if err != nil {
		return fail("%v", err)
	}

	var (
		baseSHA     string
		baseFile    *spec.File
		baseEntries []gitmirror.Entry
		changes     []gitmirror.Change
	)
	if *base != "" {
		if baseSHA, err = repo.ResolveCommit(ctx, *base); err != nil {
			if errors.Is(err, gitmirror.ErrNotFound) {
				return fail("base commit %s is not in this repository (fetch it first)", *base)
			}
			return fail("%v", err)
		}
		baseRes, err := readSpec(ctx, repo, baseSHA)
		if err == nil && !baseRes.HasErrors() {
			baseFile = baseRes.File
		}
		if baseEntries, err = repo.ListTree(ctx, baseSHA); err != nil {
			return fail("%v", err)
		}
		if changes, err = repo.DiffNames(ctx, baseSHA, headSHA); err != nil {
			return fail("%v", err)
		}
		_, _ = fmt.Fprintf(stdout, "comparing %s -> %s (%s changed)\n\n", short(baseSHA), short(headSHA), plural(len(changes), "file", "files"))
	}

	for n, name := range names {
		if n > 0 {
			_, _ = fmt.Fprintln(stdout)
		}
		svc := headRes.File.Services[name]
		m, err := watch.NewMatcher(svc)
		if err != nil {
			return fail("service %s: %v", name, err)
		}
		key, files := m.ContentKey(headEntries)
		_, _ = fmt.Fprintf(stdout, "%s (%s)\n", name, svc.Type)

		if baseSHA == "" {
			printInputs(stdout, files, key, *all)
			continue
		}

		var baseSvc *spec.Service
		if baseFile != nil {
			baseSvc = baseFile.Services[name]
		}
		if baseSvc == nil {
			_, _ = fmt.Fprintf(stdout, "  BUILD   new service: it is not in %s\n", short(baseSHA))
			printInputs(stdout, files, key, *all)
			continue
		}
		bm, err := watch.NewMatcher(baseSvc)
		if err != nil {
			return fail("service %s at base: %v", name, err)
		}
		baseKey, _ := bm.ContentKey(baseEntries)
		e := m.Explain(changes, baseSvc)

		if baseKey == key {
			_, _ = fmt.Fprintln(stdout, "  SKIP    no input changed")
		} else {
			printReasons(stdout, e, *all)
		}
		printInputs(stdout, files, key, false)
	}
	return ExitOK
}

func readSpec(ctx context.Context, repo *gitmirror.Repo, sha string) (*spec.Result, error) {
	data, err := repo.Show(ctx, sha, spec.FileName, spec.MaxFileBytes)
	if err != nil {
		if errors.Is(err, gitmirror.ErrNotFound) {
			return nil, fmt.Errorf("there is no %s at the root of %s", spec.FileName, short(sha))
		}
		return nil, err
	}
	return spec.Parse(data), nil
}

var statusWord = map[byte]string{'A': "added", 'M': "modified", 'D': "deleted", 'T': "type changed"}

func printReasons(w io.Writer, e watch.Explanation, all bool) {
	limit := 3
	if all {
		limit = len(e.Files)
	}
	first := true
	for i, f := range e.Files {
		if i >= limit {
			break
		}
		lead := "          "
		if first {
			lead, first = "  BUILD   ", false
		}
		_, _ = fmt.Fprintf(w, "%s%s (%s) %s\n", lead, f.Path, statusWord[f.Status], f.Reason)
	}
	if rest := e.Total - min(limit, len(e.Files)); rest > 0 {
		lead := "          "
		if first {
			lead = "  BUILD   "
		}
		_, _ = fmt.Fprintf(w, "%sand %s\n", lead, plural(rest, "more changed input", "more changed inputs"))
	}
	if e.SpecChanged {
		lead := "          "
		if first {
			lead = "  BUILD   "
		}
		_, _ = fmt.Fprintf(w, "%s%s: this service's build settings or watch list changed\n", lead, spec.FileName)
		first = false
	}
	if first && e.Total == 0 {
		_, _ = fmt.Fprintln(w, "  BUILD   the inputs differ from the base commit")
	}
}

func printInputs(w io.Writer, files []watch.Selected, key string, all bool) {
	_, _ = fmt.Fprintf(w, "  inputs  %s, content key %s\n", plural(len(files), "file", "files"), short(key))
	if all {
		for _, f := range files {
			_, _ = fmt.Fprintf(w, "          %s  (%s)\n", f.Path, f.Reason)
		}
		return
	}
	counts := map[string]int{}
	for _, f := range files {
		counts[f.Reason.String()]++
	}
	reasons := make([]string, 0, len(counts))
	for r := range counts {
		reasons = append(reasons, r)
	}
	sort.Strings(reasons)
	for _, r := range reasons {
		_, _ = fmt.Fprintf(w, "          %-34s %s\n", r, plural(counts[r], "file", "files"))
	}
}
