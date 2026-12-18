package cli

import (
	"fmt"
	"net/http"
	"strings"

	"transform-deploy/cli/internal/apiclient"
)

// connectCmd says how to reach a service and what to do next: its address, the DNS records still to create for domains of its
// own, the port it listens on, its deploy hooks, and commands to copy.
func (e *Env) connectCmd(args []string) int {
	const usage = "usage: transform connect <service> [--env NAME] [--json]"
	fs := newFlagSet("transform connect", e.Stderr)
	var c common
	c.register(fs)
	env := fs.String("env", "", "the environment")
	pos, code, done := parseFlags(fs, args)
	if done {
		return code
	}
	if len(pos) != 1 {
		_, _ = fmt.Fprintln(e.Stderr, usage)
		return ExitUsage
	}
	ctx, cancel := e.interrupt()
	defer cancel()
	s, se, err := e.openService(ctx, &c, pos[0], *env)
	if err != nil {
		return e.fail(err)
	}
	var info ConnectInfo
	if err := s.api.Do(ctx, http.MethodGet, apiclient.Path("/api/v1/orgs/%s/service-envs/%s/connect", s.org, se.ID), nil, &info); err != nil {
		return e.fail(err)
	}
	if c.json {
		printJSON(e.Stdout, info)
		return ExitOK
	}
	e.printConnect(info)
	return ExitOK
}

func (e *Env) printConnect(info ConnectInfo) {
	w := e.Stdout
	_, _ = fmt.Fprintf(w, "%s (%s)\n\n", clean(info.Service), clean(info.Environment))
	switch {
	case info.URL != nil:
		_, _ = fmt.Fprintf(w, "Address:   %s\n", clean(*info.URL))
	case !info.Deployed:
		_, _ = fmt.Fprintln(w, "Address:   none yet: nothing is deployed")
	default:
		_, _ = fmt.Fprintln(w, "Address:   none: this installation does not name services (CP_EDGE_DOMAIN is not set), or no verified domain points at it")
	}
	if info.Port != nil {
		proto := "http"
		if info.Protocol != nil {
			proto = clean(*info.Protocol)
		}
		_, _ = fmt.Fprintf(w, "Listens:   port %d (%s), inside its container\n", *info.Port, proto)
	}

	var own []Domain
	for _, d := range info.Domains {
		if d.Kind != "platform" {
			own = append(own, d)
		}
	}
	if len(own) > 0 {
		_, _ = fmt.Fprintln(w, "\nDomains of its own:")
		var rows [][]string
		for _, d := range own {
			state := "verified"
			if !d.Verified {
				state = "waiting for DNS"
			}
			rows = append(rows, []string{clean(d.Hostname), state})
		}
		table(w, nil, rows)
		for _, d := range own {
			if d.Verified || d.DNS == nil {
				continue
			}
			_, _ = fmt.Fprintf(w, "\nTo verify %s, add in its DNS:\n\n  TXT    %s    %s\n  CNAME  %s    %s\n",
				clean(d.Hostname), clean(d.DNS.TxtName), clean(d.DNS.TxtValue), clean(d.Hostname), clean(d.DNS.CNAMETarget))
			_, _ = fmt.Fprintf(w, "\nThen run: transform domains verify %s %s --env %s\n", clean(info.Service), clean(d.Hostname), clean(info.Environment))
		}
	}

	if info.DeployHooks != nil {
		_, _ = fmt.Fprintln(w, "\nDeploy hooks (an address that starts a deploy of this environment):")
		if len(*info.DeployHooks) == 0 {
			_, _ = fmt.Fprintf(w, "  none. Create one with: transform deploy-hooks create NAME --env %s\n", clean(info.Environment))
		}
		var rows [][]string
		for _, h := range *info.DeployHooks {
			used := "never used"
			if h.LastUsedAt != nil {
				used = "last used " + ago(e.now(), *h.LastUsedAt)
			}
			rows = append(rows, []string{clean(h.Name), "…" + clean(h.Hint), used})
		}
		if len(rows) > 0 {
			table(w, nil, rows)
			if info.DeployHookURL != nil {
				_, _ = fmt.Fprintf(w, "  Its address is %s: the token was shown once, when the hook was created.\n", clean(*info.DeployHookURL))
			}
		}
	}

	if len(info.Snippets) > 0 {
		_, _ = fmt.Fprintln(w, "\nCommands:")
		for _, sn := range info.Snippets {
			_, _ = fmt.Fprintf(w, "\n  # %s\n  %s\n", clean(strings.TrimSpace(sn.Title)), clean(sn.Command))
		}
	}
}
