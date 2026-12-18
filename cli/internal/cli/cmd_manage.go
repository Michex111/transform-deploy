package cli

import (
	"context"
	"fmt"
	"net/http"
	"regexp"
	"strings"

	"transform-deploy/cli/internal/apiclient"
)

var reEnvKey = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,127}$`)

// envCmd lists, sets and unsets a service's environment variables.
func (e *Env) envCmd(args []string) int {
	const usage = "usage: transform env list <service> | set <service> KEY=VALUE... [--secret] | set <service> KEY --secret (value from standard input) | unset <service> KEY... | import <service> FILE|-"
	if len(args) == 0 {
		_, _ = fmt.Fprintln(e.Stderr, usage)
		return ExitUsage
	}
	sub := args[0]
	if sub == "import" {
		return e.envImport(args[1:])
	}
	fs := newFlagSet("transform env "+sub, e.Stderr)
	var c common
	c.register(fs)
	env := fs.String("env", "", "the environment")
	secret := fs.Bool("secret", false, "set: the value is a secret (never shown again)")
	pos, code, done := parseFlags(fs, args[1:])
	if done {
		return code
	}
	if len(pos) < 1 || (sub == "list" && len(pos) != 1) || (sub != "list" && len(pos) < 2) || (sub != "list" && sub != "set" && sub != "unset") {
		_, _ = fmt.Fprintln(e.Stderr, usage)
		return ExitUsage
	}
	ctx := context.Background()
	s, err := e.open(ctx, &c, true)
	if err != nil {
		return e.fail(err)
	}
	all, err := s.serviceEnvs(ctx)
	if err != nil {
		return e.fail(err)
	}
	se, err := pick(all, pos[0], *env)
	if err != nil {
		return e.fail(err)
	}
	path := apiclient.Path("/api/v1/orgs/%s/service-envs/%s/env", s.org, se.ID)
	var state EnvState
	switch sub {
	case "list":
		if err := s.api.Do(ctx, http.MethodGet, path, nil, &state); err != nil {
			return e.fail(err)
		}
	case "set":
		var sets []map[string]any
		for _, kv := range pos[1:] {
			k, v, hasValue := strings.Cut(kv, "=")
			if !reEnvKey.MatchString(k) {
				return e.fail(fmt.Errorf("%q is not a valid variable name (letters, digits and underscores, not starting with a digit)", k))
			}
			if !hasValue {
				if !*secret {
					return e.fail(fmt.Errorf("%s has no value: write KEY=VALUE, or add --secret to type the value in", k))
				}
				// The value comes from standard input so it stays out of shell history and process lists.
				var err error
				if v, err = e.readSecretLine("Value for " + k + ": "); err != nil {
					return e.fail(err)
				}
			}
			sets = append(sets, map[string]any{"key": k, "value": v, "secret": *secret})
		}
		if err := s.api.Do(ctx, http.MethodPatch, path, map[string]any{"set": sets}, &state); err != nil {
			return e.fail(err)
		}
		if !c.json {
			_, _ = fmt.Fprintf(e.Stdout, "Set %d variable(s) on %s (%s). A running service is redeployed with them.\n", len(sets), se.ServiceName, se.EnvironmentName)
		}
	case "unset":
		for _, k := range pos[1:] {
			if !reEnvKey.MatchString(k) {
				return e.fail(fmt.Errorf("%q is not a valid variable name", k))
			}
		}
		if err := s.api.Do(ctx, http.MethodPatch, path, map[string]any{"unset": pos[1:]}, &state); err != nil {
			return e.fail(err)
		}
		if !c.json {
			_, _ = fmt.Fprintf(e.Stdout, "Removed %d variable(s) from %s (%s).\n", len(pos)-1, se.ServiceName, se.EnvironmentName)
		}
	}
	if c.json {
		printJSON(e.Stdout, state)
		return ExitOK
	}
	if sub == "list" {
		var rows [][]string
		for _, v := range state.Vars {
			val := "(secret)"
			if !v.Secret {
				val = clean(deref(v.Value))
			}
			rows = append(rows, []string{v.Key, val, ago(e.now(), v.UpdatedAt)})
		}
		if len(rows) == 0 {
			_, _ = fmt.Fprintf(e.Stdout, "%s (%s) has no variables.\n", se.ServiceName, se.EnvironmentName)
			return ExitOK
		}
		table(e.Stdout, []string{"KEY", "VALUE", "CHANGED"}, rows)
		if state.DeployedVersion != nil && *state.DeployedVersion < state.Version {
			_, _ = fmt.Fprintf(e.Stdout, "\nThe running service was started with an older version of these variables (it has %d, these are %d): a redeploy is needed, or under way.\n", *state.DeployedVersion, state.Version)
		}
	}
	return ExitOK
}

// hostsCmd lists the deploy hosts and enables or disables one (platform administrators).
func (e *Env) hostsCmd(args []string) int {
	sub := "list"
	if len(args) > 0 && (args[0] == "list" || args[0] == "enable" || args[0] == "disable") {
		sub, args = args[0], args[1:]
	}
	fs := newFlagSet("transform hosts "+sub, e.Stderr)
	var c common
	c.register(fs)
	pos, code, done := parseFlags(fs, args)
	if done {
		return code
	}
	if (sub == "list" && len(pos) != 0) || ((sub == "enable" || sub == "disable") && len(pos) != 1) || (sub != "list" && sub != "enable" && sub != "disable") {
		_, _ = fmt.Fprintln(e.Stderr, "usage: transform hosts [list] | enable <name> | disable <name>")
		return ExitUsage
	}
	ctx := context.Background()
	s, err := e.openServerOnly(&c)
	if err != nil {
		return e.fail(err)
	}
	var list struct {
		Items []Host `json:"items"`
	}
	if err := s.api.Do(ctx, http.MethodGet, "/api/v1/hosts", nil, &list); err != nil {
		return e.fail(err)
	}
	if sub != "list" {
		var host *Host
		for i := range list.Items {
			if list.Items[i].Name == pos[0] || list.Items[i].ID == pos[0] {
				host = &list.Items[i]
			}
		}
		if host == nil {
			return e.fail(fmt.Errorf("no host called %q", pos[0]))
		}
		if err := s.api.Do(ctx, http.MethodPost, apiclient.Path("/api/v1/hosts/%s/", host.ID)+sub, nil, nil); err != nil {
			return e.fail(err)
		}
		_, _ = fmt.Fprintf(e.Stdout, "Host %s %sd.\n", host.Name, sub)
		return ExitOK
	}
	if c.json {
		printJSON(e.Stdout, list.Items)
		return ExitOK
	}
	var rows [][]string
	for _, h := range list.Items {
		cpus, mem, seen := "-", "-", "-"
		if h.CPUs != nil {
			cpus = fmt.Sprint(*h.CPUs)
		}
		if h.MemTotal != nil {
			mem = fmt.Sprintf("%d GiB", (*h.MemTotal+(1<<29))>>30)
		}
		if h.LastSeen != nil {
			seen = ago(e.now(), *h.LastSeen)
		}
		rows = append(rows, []string{h.Name, h.Status, cpus, mem, dash(deref(h.PrivateIP)), dash(h.Version), seen})
	}
	table(e.Stdout, []string{"HOST", "STATUS", "CPUS", "MEMORY", "PRIVATE IP", "AGENT", "LAST SEEN"}, rows)
	return ExitOK
}

// domainsCmd lists, adds, verifies and removes custom domains of a service.
func (e *Env) domainsCmd(args []string) int {
	const usage = "usage: transform domains list <service> | add <service> HOSTNAME | verify <service> HOSTNAME | remove <service> HOSTNAME"
	sub := "list"
	if len(args) > 0 && (args[0] == "list" || args[0] == "add" || args[0] == "verify" || args[0] == "remove") {
		sub, args = args[0], args[1:]
	}
	fs := newFlagSet("transform domains "+sub, e.Stderr)
	var c common
	c.register(fs)
	env := fs.String("env", "", "the environment")
	pos, code, done := parseFlags(fs, args)
	if done {
		return code
	}
	need := 2
	if sub == "list" {
		need = 1
	}
	if len(pos) != need || (sub != "list" && sub != "add" && sub != "verify" && sub != "remove") {
		_, _ = fmt.Fprintln(e.Stderr, usage)
		return ExitUsage
	}
	ctx := context.Background()
	s, err := e.open(ctx, &c, true)
	if err != nil {
		return e.fail(err)
	}
	all, err := s.serviceEnvs(ctx)
	if err != nil {
		return e.fail(err)
	}
	se, err := pick(all, pos[0], *env)
	if err != nil {
		return e.fail(err)
	}
	base := apiclient.Path("/api/v1/orgs/%s/service-envs/%s/domains", s.org, se.ID)
	var d Domain
	switch sub {
	case "add":
		if err := s.api.Do(ctx, http.MethodPost, base, map[string]string{"hostname": pos[1]}, &d); err != nil {
			return e.fail(err)
		}
	case "verify", "remove":
		list, err := s.domains(ctx, se)
		if err != nil {
			return e.fail(err)
		}
		host := strings.ToLower(strings.TrimSuffix(pos[1], "."))
		found := false
		for _, x := range list {
			if x.Hostname == host && x.Kind == "custom" {
				d, found = x, true
			}
		}
		if !found {
			return e.fail(fmt.Errorf("%s has no custom domain %q", se.ServiceName, pos[1]))
		}
		if sub == "verify" {
			if err := s.api.Do(ctx, http.MethodPost, apiclient.Path("/api/v1/orgs/%s/domains/%s/verify", s.org, d.ID), nil, &d); err != nil {
				return e.fail(err)
			}
		} else {
			if err := s.api.Do(ctx, http.MethodDelete, apiclient.Path("/api/v1/orgs/%s/domains/%s", s.org, d.ID), nil, nil); err != nil {
				return e.fail(err)
			}
			_, _ = fmt.Fprintf(e.Stdout, "Removed %s.\n", d.Hostname)
			return ExitOK
		}
	default:
		list, err := s.domains(ctx, se)
		if err != nil {
			return e.fail(err)
		}
		if c.json {
			printJSON(e.Stdout, list)
			return ExitOK
		}
		var rows [][]string
		for _, x := range list {
			state := "pending DNS check"
			if x.Verified {
				state = "verified"
			}
			rows = append(rows, []string{x.Hostname, x.Kind, state})
		}
		table(e.Stdout, []string{"HOSTNAME", "KIND", "STATE"}, rows)
		return ExitOK
	}
	if c.json {
		printJSON(e.Stdout, d)
		return ExitOK
	}
	if d.Verified {
		_, _ = fmt.Fprintf(e.Stdout, "%s is verified and serves %s at %s.\n", d.Hostname, se.ServiceName, d.URL)
		return ExitOK
	}
	_, _ = fmt.Fprintf(e.Stdout, "%s is not verified yet. In your DNS, add:\n\n  TXT    %s    %s\n  CNAME  %s    %s\n\nThen run: transform domains verify %s %s\n",
		d.Hostname, d.DNS.TxtName, d.DNS.TxtValue, d.Hostname, d.DNS.CNAMETarget, se.ServiceName, d.Hostname)
	return ExitOK
}
