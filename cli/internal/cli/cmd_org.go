package cli

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	"transform-deploy/cli/internal/apiclient"
)

// orgCmd shows an organization, or (platform administrators) suspends and resumes one.
func (e *Env) orgCmd(args []string) int {
	const usage = "usage: transform org [slug] [--json]   |   transform org suspend <slug> --reason TEXT [--yes]   |   transform org resume <slug>"
	verb := ""
	if len(args) > 0 && (args[0] == "suspend" || args[0] == "resume") {
		verb, args = args[0], args[1:]
	}
	fs := newFlagSet("transform org", e.Stderr)
	var c common
	c.register(fs)
	reason := fs.String("reason", "", "why (suspend only); the organization's members see it")
	yes := fs.Bool("yes", false, "do not ask for confirmation")
	pos, code, done := parseFlags(fs, args)
	if done {
		return code
	}
	if (verb != "" && len(pos) != 1) || (verb == "" && len(pos) > 1) || (verb != "suspend" && *reason != "") {
		_, _ = fmt.Fprintln(e.Stderr, usage)
		return ExitUsage
	}
	if len(pos) == 1 {
		c.org = pos[0]
	}
	if verb == "suspend" && strings.TrimSpace(*reason) == "" {
		_, _ = fmt.Fprintln(e.Stderr, "transform: say why with --reason; the organization's members see it\n"+usage)
		return ExitUsage
	}
	ctx := context.Background()
	s, err := e.open(ctx, &c, false)
	if err != nil {
		return e.fail(err)
	}
	path := apiclient.Path("/api/v1/orgs/%s", s.org)
	switch verb {
	case "suspend":
		if err := e.confirm("Suspend organization "+clean(s.org)+"? Its sites go offline and nothing in it can be changed until you resume it; its containers keep running", *yes); err != nil {
			return e.fail(err)
		}
		var org Org
		if err := s.api.Do(ctx, http.MethodPost, path+"/suspend", map[string]string{"reason": strings.TrimSpace(*reason)}, &org); err != nil {
			return e.fail(adminOnly(err))
		}
		if c.json {
			printJSON(e.Stdout, org)
			return ExitOK
		}
		_, _ = fmt.Fprintf(e.Stdout, "Organization %s is suspended: its sites answer 503 and nothing in it can be changed. Resume it with: transform org resume %s\n", clean(s.org), clean(s.org))
		return ExitOK
	case "resume":
		var org Org
		if err := s.api.Do(ctx, http.MethodPost, path+"/resume", nil, &org); err != nil {
			return e.fail(adminOnly(err))
		}
		if c.json {
			printJSON(e.Stdout, org)
			return ExitOK
		}
		_, _ = fmt.Fprintf(e.Stdout, "Organization %s is running again.\n", clean(s.org))
		return ExitOK
	}
	var m struct {
		Org  Org    `json:"org"`
		Role string `json:"role"`
	}
	if err := s.api.Do(ctx, http.MethodGet, path, nil, &m); err != nil {
		return e.fail(err)
	}
	if c.json {
		printJSON(e.Stdout, m)
		return ExitOK
	}
	_, _ = fmt.Fprintf(e.Stdout, "Organization %s (%s), your role: %s\n", clean(m.Org.Slug), clean(m.Org.Name), m.Role)
	if m.Org.SuspendedAt != nil {
		_, _ = fmt.Fprintf(e.Stdout, "SUSPENDED since %s", *m.Org.SuspendedAt)
		if m.Org.SuspendedReason != nil {
			_, _ = fmt.Fprintf(e.Stdout, ": %s", clean(*m.Org.SuspendedReason))
		}
		_, _ = fmt.Fprintln(e.Stdout, "\nSites answer 503 and nothing can be changed or started. Ask the platform operator to resume it.")
	} else {
		_, _ = fmt.Fprintln(e.Stdout, "Running.")
	}
	return ExitOK
}

func adminOnly(err error) error {
	if apiclient.IsStatus(err, http.StatusForbidden) {
		return fmt.Errorf("only platform administrators can do this (%w)", err)
	}
	return err
}
