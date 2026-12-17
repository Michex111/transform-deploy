package cli

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	"transform-deploy/cli/internal/apiclient"
)

// deployHooksCmd lists, makes and revokes deploy hooks: addresses that start a deploy when called.
func (e *Env) deployHooksCmd(args []string) int {
	const usage = "usage: transform deploy-hooks [list]   |   create <name> [--env NAME]   |   revoke <name or id> [--yes]"
	sub := "list"
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		sub, args = args[0], args[1:]
	}
	fs := newFlagSet("transform deploy-hooks "+sub, e.Stderr)
	var c common
	c.register(fs)
	env := fs.String("env", "production", "create: the environment the hook deploys")
	yes := fs.Bool("yes", false, "revoke: do not ask for confirmation")
	pos, code, done := parseFlags(fs, args)
	if done {
		return code
	}
	want := map[string]int{"list": 0, "create": 1, "revoke": 1}
	n, known := want[sub]
	if !known || len(pos) != n {
		_, _ = fmt.Fprintln(e.Stderr, usage)
		return ExitUsage
	}
	ctx := context.Background()
	s, err := e.open(ctx, &c, true)
	if err != nil {
		return e.fail(err)
	}
	base := apiclient.Path("/api/v1/orgs/%s/projects/%s/deploy-hooks", s.org, s.proj.ProjectID)
	list := func() ([]DeployHook, error) {
		var out struct {
			Items []DeployHook `json:"items"`
		}
		err := s.api.Do(ctx, http.MethodGet, base, nil, &out)
		return out.Items, err
	}
	switch sub {
	case "list":
		hooks, err := list()
		if err != nil {
			return e.fail(err)
		}
		if c.json {
			printJSON(e.Stdout, hooks)
			return ExitOK
		}
		if len(hooks) == 0 {
			_, _ = fmt.Fprintln(e.Stdout, "No deploy hooks. Make one with: transform deploy-hooks create <name>")
			return ExitOK
		}
		var rows [][]string
		for _, h := range hooks {
			used := "never"
			if h.LastUsedAt != nil {
				used = ago(e.now(), *h.LastUsedAt)
			}
			rows = append(rows, []string{clean(h.Name), h.Environment, "…" + clean(h.Hint), used, ago(e.now(), h.CreatedAt)})
		}
		table(e.Stdout, []string{"NAME", "ENV", "ADDRESS ENDS", "LAST USED", "CREATED"}, rows)
		return ExitOK
	case "create":
		var out struct {
			Hook DeployHook `json:"hook"`
			URL  string     `json:"url"`
		}
		if err := s.api.Do(ctx, http.MethodPost, base, map[string]string{"name": pos[0], "environment": *env}, &out); err != nil {
			return e.fail(err)
		}
		if c.json {
			printJSON(e.Stdout, out)
			return ExitOK
		}
		_, _ = fmt.Fprintf(e.Stdout, "Made deploy hook %s for %s. Calling this address deploys it; it is shown only now, so keep it secret:\n\n  %s\n\n", clean(out.Hook.Name), out.Hook.Environment, out.URL)
		_, _ = fmt.Fprintf(e.Stdout, "  curl -X POST '%s'\n\nAdd ?sha=COMMIT to deploy an older commit, or ?service=NAME (repeatable) to deploy only some services.\n", out.URL)
		return ExitOK
	}
	// revoke: by name, or by the start of an id.
	hooks, err := list()
	if err != nil {
		return e.fail(err)
	}
	var found []DeployHook
	for _, h := range hooks {
		if h.Name == pos[0] || (len(pos[0]) >= 4 && strings.HasPrefix(h.ID, pos[0])) {
			found = append(found, h)
		}
	}
	switch len(found) {
	case 0:
		return e.fail(fmt.Errorf("no deploy hook %q in this project (see: transform deploy-hooks)", pos[0]))
	case 1:
	default:
		return e.fail(fmt.Errorf("%q matches %d hooks; use the id from --json", pos[0], len(found)))
	}
	if err := e.confirm("Revoke deploy hook "+clean(found[0].Name)+"? Its address stops working for good", *yes); err != nil {
		return e.fail(err)
	}
	if err := s.api.Do(ctx, http.MethodDelete, base+"/"+apiclient.Path("%s", found[0].ID), nil, nil); err != nil {
		return e.fail(err)
	}
	if !c.json {
		_, _ = fmt.Fprintf(e.Stdout, "Revoked deploy hook %s.\n", clean(found[0].Name))
	}
	return ExitOK
}
