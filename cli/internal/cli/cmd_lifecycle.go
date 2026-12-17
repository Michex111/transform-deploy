package cli

import (
	"bufio"
	"context"
	"fmt"
	"net/http"
	"os"
	"strings"

	"transform-deploy/cli/internal/apiclient"
)

// interactive reports whether there is a person to ask: standard input is a terminal.
func (e *Env) interactive() bool {
	if e.IsTerminal != nil {
		return e.IsTerminal()
	}
	f, ok := e.Stdin.(*os.File)
	if !ok {
		return false
	}
	st, err := f.Stat()
	return err == nil && st.Mode()&os.ModeCharDevice != 0
}

// confirm asks before something that is hard to undo. --yes answers for the person; without a
// terminal and without --yes it refuses rather than guess.
func (e *Env) confirm(prompt string, yes bool) error {
	if yes {
		return nil
	}
	if !e.interactive() {
		return fmt.Errorf("%s; not continuing without a terminal to ask on: add --yes to confirm", prompt)
	}
	_, _ = fmt.Fprintf(e.Stderr, "%s [y/N] ", prompt)
	line, _ := bufio.NewReader(e.Stdin).ReadString('\n')
	switch strings.ToLower(strings.TrimSpace(line)) {
	case "y", "yes":
		return nil
	}
	return fmt.Errorf("not confirmed; nothing was changed")
}

// lifecycle runs suspend, resume, delete or restore on one service environment.
func (e *Env) lifecycle(verb string, args []string) int {
	fs := newFlagSet("transform "+verb, e.Stderr)
	var c common
	c.register(fs)
	env := fs.String("env", "", "the environment")
	yes := fs.Bool("yes", false, "do not ask for confirmation")
	pos, code, done := parseFlags(fs, args)
	if done {
		return code
	}
	if len(pos) != 1 {
		extra := ""
		if verb == "delete" {
			extra = " [--yes]"
		}
		_, _ = fmt.Fprintf(e.Stderr, "usage: transform %s <service> [--env NAME]%s\n", verb, extra)
		return ExitUsage
	}
	ctx := context.Background()
	s, err := e.open(ctx, &c, true)
	if err != nil {
		return e.fail(err)
	}
	all, err := s.listServiceEnvs(ctx, verb == "restore")
	if err != nil {
		return e.fail(err)
	}
	if verb == "restore" {
		var gone []ServiceEnv
		for _, se := range all {
			if se.Deleted {
				gone = append(gone, se)
			}
		}
		if all = gone; len(all) == 0 {
			return e.fail(fmt.Errorf("nothing is deleted in this project"))
		}
	}
	se, err := pick(all, pos[0], *env)
	if err != nil {
		return e.fail(err)
	}
	label := se.ServiceName + " (" + se.EnvironmentName + ")"
	switch verb {
	case "delete":
		if err := e.confirm("Delete "+label+"? It is stopped and no longer deployed (history is kept and it can be restored)", *yes); err != nil {
			return e.fail(err)
		}
	case "suspend":
		if se.Suspended {
			return e.fail(fmt.Errorf("%s is already suspended", label))
		}
	}
	var out ServiceEnv
	method, path := http.MethodPost, apiclient.Path("/api/v1/orgs/%s/service-envs/%s/"+verb, s.org, se.ID)
	if verb == "delete" {
		method, path = http.MethodDelete, apiclient.Path("/api/v1/orgs/%s/service-envs/%s", s.org, se.ID)
	}
	if err := s.api.Do(ctx, method, path, nil, &out); err != nil {
		return e.fail(err)
	}
	if c.json {
		printJSON(e.Stdout, out)
		return ExitOK
	}
	switch verb {
	case "suspend":
		_, _ = fmt.Fprintf(e.Stdout, "Suspended %s. It is stopped and answers 503; resume it with: transform resume %s --env %s\n", label, se.ServiceName, se.EnvironmentName)
	case "resume":
		_, _ = fmt.Fprintf(e.Stdout, "Resuming %s: the release that was running is being deployed again. Watch with: transform deploys %s --env %s\n", label, se.ServiceName, se.EnvironmentName)
	case "delete":
		_, _ = fmt.Fprintf(e.Stdout, "Deleted %s. It is stopped and pushes will not deploy it; bring it back with: transform restore %s --env %s\n", label, se.ServiceName, se.EnvironmentName)
	case "restore":
		_, _ = fmt.Fprintf(e.Stdout, "Restoring %s: the release that was running is being deployed again. Watch with: transform deploys %s --env %s\n", label, se.ServiceName, se.EnvironmentName)
	}
	return ExitOK
}

// environmentsCmd lists a project's environments, and adds, changes and removes them.
func (e *Env) environmentsCmd(args []string) int {
	const usage = "usage: transform environments [list]   |   add <name> --branch BRANCH   |   set <name> [--rename NAME] [--branch BRANCH] [--auto-deploy on|off]   |   remove <name> [--yes]"
	sub := "list"
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		sub, args = args[0], args[1:]
	}
	fs := newFlagSet("transform environments "+sub, e.Stderr)
	var c common
	c.register(fs)
	branch := fs.String("branch", "", "add, set: the branch this environment deploys")
	rename := fs.String("rename", "", "set: the new name")
	auto := fs.String("auto-deploy", "", "set: on deploys what is pushed to the branch; off holds it back until you deploy by hand")
	yes := fs.Bool("yes", false, "remove: do not ask for confirmation")
	pos, code, done := parseFlags(fs, args)
	if done {
		return code
	}
	need := map[string]int{"list": 0, "add": 1, "set": 1, "remove": 1}
	n, known := need[sub]
	if !known || len(pos) != n || (sub == "add" && *branch == "") || (sub == "set" && *branch == "" && *rename == "" && *auto == "") || (*auto != "" && *auto != "on" && *auto != "off") {
		_, _ = fmt.Fprintln(e.Stderr, usage)
		return ExitUsage
	}
	ctx := context.Background()
	s, err := e.open(ctx, &c, true)
	if err != nil {
		return e.fail(err)
	}
	base := apiclient.Path("/api/v1/orgs/%s/projects/%s/environments", s.org, s.proj.ProjectID)
	if sub == "add" {
		var env Environment
		if err := s.api.Do(ctx, http.MethodPost, base, map[string]string{"name": pos[0], "branch": *branch}, &env); err != nil {
			return e.fail(err)
		}
		if c.json {
			printJSON(e.Stdout, env)
		} else {
			_, _ = fmt.Fprintf(e.Stdout, "Added environment %s, which deploys branch %s.\n", env.Name, env.Branch)
		}
		return ExitOK
	}
	var detail struct {
		Environments []Environment `json:"environments"`
	}
	if err := s.api.Do(ctx, http.MethodGet, apiclient.Path("/api/v1/orgs/%s/projects/%s", s.org, s.proj.ProjectID), nil, &detail); err != nil {
		return e.fail(err)
	}
	if sub == "list" {
		if c.json {
			printJSON(e.Stdout, detail.Environments)
			return ExitOK
		}
		var rows [][]string
		for _, env := range detail.Environments {
			rows = append(rows, []string{env.Name, env.Branch, map[bool]string{true: "on", false: "off (deploy by hand)"}[env.AutoDeploy]})
		}
		table(e.Stdout, []string{"ENVIRONMENT", "BRANCH", "AUTO-DEPLOY"}, rows)
		return ExitOK
	}
	var target *Environment
	for i := range detail.Environments {
		if detail.Environments[i].Name == pos[0] {
			target = &detail.Environments[i]
		}
	}
	if target == nil {
		return e.fail(fmt.Errorf("this project has no environment %q", pos[0]))
	}
	path := base + "/" + apiclient.Path("%s", target.ID)
	if sub == "remove" {
		if err := e.confirm("Remove environment "+target.Name+"?", *yes); err != nil {
			return e.fail(err)
		}
		if err := s.api.Do(ctx, http.MethodDelete, path, nil, nil); err != nil {
			return e.fail(err)
		}
		if !c.json {
			_, _ = fmt.Fprintf(e.Stdout, "Removed environment %s.\n", target.Name)
		}
		return ExitOK
	}
	body := map[string]any{}
	if *rename != "" {
		body["name"] = *rename
	}
	if *branch != "" {
		body["branch"] = *branch
	}
	if *auto != "" {
		body["auto_deploy"] = *auto == "on"
	}
	var env Environment
	if err := s.api.Do(ctx, http.MethodPatch, path, body, &env); err != nil {
		return e.fail(err)
	}
	if c.json {
		printJSON(e.Stdout, env)
		return ExitOK
	}
	_, _ = fmt.Fprintf(e.Stdout, "Environment %s deploys branch %s; auto-deploy is %s.\n", env.Name, env.Branch, map[bool]string{true: "on", false: "off"}[env.AutoDeploy])
	return ExitOK
}
