package cli

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"regexp"
	"sort"
	"strings"

	"transform-deploy/cli/internal/apiclient"
)

const (
	maxEnvFile = 1 << 20
	maxEnvVars = 200
)

var reSecretish = regexp.MustCompile(`(?i)(secret|token|passw(or)?d|api_?key|private_?key|credential)`)

// importChange is what importing one variable does.
type importChange struct {
	Key    string
	Kind   string // added, changed, rewritten (a secret: its value cannot be compared), unchanged
	Secret bool   // it is, or becomes, a secret
	Old    string // the value that is replaced, for a variable that is not a secret
	New    string
}

// envImport reads a .env file, shows what it would change in a service's variables and, once confirmed, applies it in one
// step: one new version of the variables and one redeploy of a running service.
func (e *Env) envImport(args []string) int {
	const usage = "usage: transform env import <service> FILE|-  [--env NAME] [--secret KEY]... [--prune] [--dry-run] [--yes]"
	fs := newFlagSet("transform env import", e.Stderr)
	var c common
	c.register(fs)
	env := fs.String("env", "", "the environment")
	var secretKeys listFlag
	fs.Var(&secretKeys, "secret", "a variable of the file whose value is a secret: never shown again (repeat for several)")
	prune := fs.Bool("prune", false, "also remove the variables that are not in the file")
	dry := fs.Bool("dry-run", false, "only show what would change")
	yes := fs.Bool("yes", false, "apply without asking (needed when the file comes from standard input)")
	pos, code, done := parseFlags(fs, args)
	if done {
		return code
	}
	if len(pos) != 2 {
		_, _ = fmt.Fprintln(e.Stderr, usage)
		return ExitUsage
	}
	src, err := e.readEnvFile(pos[1])
	if err != nil {
		return e.fail(err)
	}
	vars, warnings, err := ParseDotenv(src)
	if err != nil {
		return e.fail(fmt.Errorf("%s: %w", pos[1], err))
	}
	for _, w := range warnings {
		_, _ = fmt.Fprintln(e.Stderr, "transform: warning: "+w)
	}
	if len(vars) == 0 {
		return e.fail(fmt.Errorf("%s has no variables in it", pos[1]))
	}
	inFile := map[string]DotenvVar{}
	var reserved []string
	for _, v := range vars {
		inFile[v.Key] = v
		if v.Key == "PORT" || strings.HasPrefix(strings.ToUpper(v.Key), "TRANSFORM_") {
			reserved = append(reserved, v.Key)
		}
	}
	if len(reserved) > 0 {
		return e.fail(fmt.Errorf("%s are set by the platform (PORT and names starting with TRANSFORM_): take them out of the file", strings.Join(reserved, ", ")))
	}
	wantSecret := map[string]bool{}
	for _, k := range secretKeys {
		if _, ok := inFile[k]; !ok {
			return e.fail(fmt.Errorf("--secret %s: there is no %s in the file", k, k))
		}
		wantSecret[k] = true
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s, se, err := e.openService(ctx, &c, pos[0], *env)
	if err != nil {
		return e.fail(err)
	}
	path := apiclient.Path("/api/v1/orgs/%s/service-envs/%s/env", s.org, se.ID)
	var state EnvState
	if err := s.api.Do(ctx, http.MethodGet, path, nil, &state); err != nil {
		return e.fail(err)
	}
	changes, removed := planImport(vars, state.Vars, wantSecret, *prune)
	var set []map[string]any
	counts := map[string]int{}
	for _, ch := range changes {
		counts[ch.Kind]++
		if ch.Kind != "unchanged" {
			set = append(set, map[string]any{"key": ch.Key, "value": inFile[ch.Key].Value, "secret": ch.Secret})
		}
	}
	kept := 0
	for _, v := range state.Vars {
		if _, ok := inFile[v.Key]; !ok {
			kept++
		}
	}
	if total := len(state.Vars) + counts["added"] - len(removed); total > maxEnvVars {
		return e.fail(fmt.Errorf("that would leave %d variables; a service environment holds at most %d", total, maxEnvVars))
	}
	var plain []string
	for _, ch := range changes {
		if !ch.Secret && ch.Kind != "unchanged" && reSecretish.MatchString(ch.Key) {
			plain = append(plain, ch.Key)
		}
	}

	if !c.json {
		e.printImport(se, changes, removed, kept, *prune, plain)
	}
	if len(set) == 0 && len(removed) == 0 {
		if c.json {
			printJSON(e.Stdout, importResult(changes, removed, false))
		} else {
			_, _ = fmt.Fprintln(e.Stdout, "\nNothing to change.")
		}
		return ExitOK
	}
	if *dry {
		if c.json {
			printJSON(e.Stdout, importResult(changes, removed, false))
		} else {
			_, _ = fmt.Fprintln(e.Stdout, "\nThis was a dry run: nothing was changed.")
		}
		return ExitOK
	}
	prompt := fmt.Sprintf("Apply this to %s (%s)? A running service is redeployed once", clean(se.ServiceName), clean(se.EnvironmentName))
	if err := e.confirm(prompt, *yes); err != nil {
		return e.fail(err)
	}
	body := map[string]any{}
	if len(set) > 0 {
		body["set"] = set
	}
	if len(removed) > 0 {
		body["unset"] = removed
	}
	if err := s.api.Do(ctx, http.MethodPatch, path, body, &state); err != nil {
		return e.fail(err)
	}
	if c.json {
		printJSON(e.Stdout, importResult(changes, removed, true))
		return ExitOK
	}
	_, _ = fmt.Fprintf(e.Stdout, "\nImported into %s (%s): %d set, %d removed. A running service is redeployed once, with all of it.\n",
		clean(se.ServiceName), clean(se.EnvironmentName), len(set), len(removed))
	return ExitOK
}

// readEnvFile reads the file, or standard input for "-".
func (e *Env) readEnvFile(name string) (string, error) {
	var r io.Reader
	if name == "-" {
		if e.Stdin == nil {
			return "", fmt.Errorf("no input to read from")
		}
		r = e.Stdin
	} else {
		path := name
		if !strings.HasPrefix(path, "/") && e.Dir != "" {
			path = e.Dir + "/" + path
		}
		f, err := os.Open(path) //nolint:gosec // the person asked for this file
		if err != nil {
			return "", fmt.Errorf("cannot read %s: %w", name, unwrapPathError(err))
		}
		defer func() { _ = f.Close() }()
		r = f
	}
	b, err := io.ReadAll(io.LimitReader(r, maxEnvFile+1))
	if err != nil {
		return "", err
	}
	if len(b) > maxEnvFile {
		return "", fmt.Errorf("%s is larger than %d KiB: it is not a .env file", name, maxEnvFile>>10)
	}
	return string(b), nil
}

func unwrapPathError(err error) error {
	if pe, ok := err.(*os.PathError); ok { //nolint:errorlint // only the outermost
		return pe.Err
	}
	return err
}

// planImport compares the file with what the service has. A variable that is a secret cannot be compared (its value is never
// returned), so it is always written again, and one that already is a secret stays one.
func planImport(file []DotenvVar, have []EnvVar, wantSecret map[string]bool, prune bool) (changes []importChange, removed []string) {
	cur := map[string]EnvVar{}
	for _, v := range have {
		cur[v.Key] = v
	}
	inFile := map[string]bool{}
	for _, f := range file {
		inFile[f.Key] = true
		ch := importChange{Key: f.Key, New: f.Value}
		old, exists := cur[f.Key]
		ch.Secret = wantSecret[f.Key] || (exists && old.Secret)
		switch {
		case !exists:
			ch.Kind = "added"
		case old.Secret || ch.Secret:
			ch.Kind = "rewritten"
		case deref(old.Value) == f.Value:
			ch.Kind = "unchanged"
		default:
			ch.Kind = "changed"
			ch.Old = deref(old.Value)
		}
		changes = append(changes, ch)
	}
	if prune {
		for _, v := range have {
			if !inFile[v.Key] {
				removed = append(removed, v.Key)
			}
		}
		sort.Strings(removed)
	}
	return changes, removed
}

func (e *Env) printImport(se ServiceEnv, changes []importChange, removed []string, kept int, prune bool, plain []string) {
	_, _ = fmt.Fprintf(e.Stdout, "%s (%s)\n\n", clean(se.ServiceName), clean(se.EnvironmentName))
	show := func(ch importChange, v string) string {
		if ch.Secret {
			return "(secret)"
		}
		if reSecretish.MatchString(ch.Key) {
			return "(hidden here: the name looks like a secret)"
		}
		return `"` + oneLine(v, 50) + `"`
	}
	n := 0
	for _, ch := range changes {
		switch ch.Kind {
		case "added":
			_, _ = fmt.Fprintf(e.Stdout, "  + %s = %s\n", ch.Key, show(ch, ch.New))
		case "changed":
			_, _ = fmt.Fprintf(e.Stdout, "  ~ %s: %s -> %s\n", ch.Key, show(ch, ch.Old), show(ch, ch.New))
		case "rewritten":
			_, _ = fmt.Fprintf(e.Stdout, "  ~ %s = (secret) written again; a secret's value cannot be compared\n", ch.Key)
		default:
			n++
		}
	}
	for _, k := range removed {
		_, _ = fmt.Fprintf(e.Stdout, "  - %s (removed)\n", k)
	}
	if n > 0 {
		_, _ = fmt.Fprintf(e.Stdout, "  = %d unchanged\n", n)
	}
	if kept > 0 && !prune {
		_, _ = fmt.Fprintf(e.Stdout, "  %d variable(s) that are not in the file are kept (--prune removes them)\n", kept)
	}
	if len(plain) > 0 {
		_, _ = fmt.Fprintf(e.Stdout, "\n%s look like secrets but would be stored in the open: add --secret NAME for each to hide the value.\n", strings.Join(plain, ", "))
	}
}

// importResult is what --json prints: names and what became of them, never a secret's value.
func importResult(changes []importChange, removed []string, applied bool) map[string]any {
	out := map[string]any{"applied": applied, "added": []string{}, "changed": []string{}, "rewritten": []string{}, "unchanged": []string{}, "removed": append([]string{}, removed...)}
	for _, ch := range changes {
		list, _ := out[ch.Kind].([]string)
		out[ch.Kind] = append(list, ch.Key)
	}
	return out
}
