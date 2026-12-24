// Package cli implements the commands of the transform command line client.
// Run takes its streams as arguments so the commands can be tested in-process.
package cli

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"

	"transform-deploy/cli/internal/apiclient"
	"transform-deploy/cli/internal/version"
)

const usage = `usage: transform <command> [arguments]

sign in:
  login --server URL       sign in with your browser (--with-token: read a key from standard input)
  logout                   forget the sign-in
  whoami                   who you are signed in as, and your organizations

in a repository:
  link [owner/repo]        connect this checkout to a project
  status                   every service: what is running, and where
  deploy [service...]      deploy the head of the environment's branch (--force: even if unchanged;
                           --sha COMMIT: an older commit; naming services deploys only those)
  deploy-hooks             addresses that start a deploy when called: list, create, revoke
  deploys [service]        recent deployments
  rollback <service>       go back to the last good build
  suspend|resume <service> stop a service (it answers 503) or start it again
  delete|restore <service> take a service out of use, or bring it back (--yes to skip the question)
  environments             the branches that deploy, and add / set / remove them
  metrics <service>        CPU, memory, network, requests and latency over time (--since, --series, --watch)
  shell <service> [-- cmd]  a shell (or one command) inside a running instance; ~. at the start of a line disconnects
  connect <service>        how to reach a service: its address, DNS records to create, deploy hooks, commands to copy
  instances <service>      the copies of a service: size, and each one's host, state, uptime and restarts
  scale <service> <n>      run n copies of a service (a rolling change; the ones that run are not restarted)
  size <service> [type]    the sizes a service may run at, or change it
  disk <service>           a persistent disk: how full it is and where it lives; attach, resize, detach
  logs <service>           what the service printed (-f follow, --since/--until/--grep to search history, --build for the build log)
  env list|set|unset|import  a service's environment variables and secrets (import reads a .env file)
  settings <service>       build and start settings, and where each value comes from; set / unset to override
  domains list|add|verify|remove   custom domains of a service
  why [service]            explain which services a change would build and why
  events [service]         what happened to your services (-f to follow)
  deployment <id>          one deployment: where it ran and what happened
  cancel <deployment-id>   stop a deployment that has not finished
  pushes                   the push timeline, with what was decided for every service
  protection link <host>   a link that lets one person open a protected preview without signing in (--hours, default 24)

organization:
  sandbox create|list|exec|shell|snapshot|stop|...   short-lived machines for code you do not trust yet
  plan                     what your organization's plan includes (--all compares plans)
  plan set <plan>          change an organization's plan (platform administrators)
  org [slug]               an organization and whether it is suspended
  org suspend <slug> --reason TEXT   take an organization offline (platform administrators)
  org resume <slug>        lift the suspension

anywhere:
  config validate [file]   check transform.yaml (default ./transform.yaml)
  config schema            print the JSON Schema for transform.yaml
  hosts                    deploy hosts (platform administrators)
  version                  print the version

Most commands accept --server, --org, --project and --json. TRANSFORM_TOKEN signs in without a
stored login (CI). Run "transform <command> -h" for a command's options.
`

// Exit codes.
const (
	ExitOK      = 0
	ExitFailure = 1 // the command ran and found a problem, or could not complete
	ExitUsage   = 2
)

// Run executes the command line (without the program name) as the real process and returns the exit code.
func Run(args []string, stdout, stderr io.Writer) int {
	return DefaultEnv(stdout, stderr).Run(args)
}

// Run executes the command line (without the program name) in this environment.
func (e *Env) Run(args []string) int {
	stdout, stderr := e.Stdout, e.Stderr
	if len(args) == 0 {
		_, _ = fmt.Fprint(stderr, usage)
		return ExitUsage
	}
	rest := args[1:]
	switch args[0] {
	case "version", "--version":
		_, _ = fmt.Fprintln(stdout, "transform", version.Version)
		return ExitOK
	case "help", "-h", "--help":
		_, _ = fmt.Fprint(stdout, usage)
		return ExitOK
	case "config":
		return runConfig(rest, stdout, stderr)
	case "why":
		return runWhy(rest, stdout, stderr)
	case "login":
		return e.login(rest)
	case "logout":
		return e.logout(rest)
	case "whoami":
		return e.whoami(rest)
	case "link":
		return e.link(rest)
	case "status":
		return e.status(rest)
	case "deploys":
		return e.deploys(rest)
	case "deploy":
		return e.deploy(rest)
	case "rollback":
		return e.rollback(rest)
	case "logs":
		return e.logs(rest)
	case "env":
		return e.envCmd(rest)
	case "hosts":
		return e.hostsCmd(rest)
	case "domains":
		return e.domainsCmd(rest)
	case "suspend", "resume", "delete", "restore":
		return e.lifecycle(args[0], rest)
	case "deploy-hooks", "hooks":
		return e.deployHooksCmd(rest)
	case "environments", "envs":
		return e.environmentsCmd(rest)
	case "settings":
		return e.settingsCmd(rest)
	case "plan":
		return e.planCmd(rest)
	case "org":
		return e.orgCmd(rest)
	case "events":
		return e.eventsCmd(rest)
	case "deployment":
		return e.deploymentCmd(rest)
	case "cancel":
		return e.cancelCmd(rest)
	case "pushes":
		return e.pushesCmd(rest)
	case "metrics":
		return e.metricsCmd(rest)
	case "shell":
		return e.shellCmd(rest)
	case "connect":
		return e.connectCmd(rest)
	case "instances":
		return e.instancesCmd(rest)
	case "scale":
		return e.scaleCmd(rest)
	case "size":
		return e.sizeCmd(rest)
	case "disk":
		return e.diskCmd(rest)
	case "protection":
		return e.protectionCmd(rest)
	case "sandbox", "sandboxes":
		return e.sandboxCmd(rest)
	default:
		_, _ = fmt.Fprintf(stderr, "transform: unknown command %q\n\n%s", args[0], usage)
		return ExitUsage
	}
}

// fail prints an error the way every command does and returns the exit code.
func (e *Env) fail(err error) int {
	var ae *apiclient.Error
	msg := clean(err.Error())
	if errors.As(err, &ae) {
		if ae.RequestID != "" && ae.Status >= 500 {
			msg += " (request " + ae.RequestID + ")"
		}
		if ae.Status == http.StatusPaymentRequired && ae.Code == "plan_required" {
			msg += " (transform plan --all compares the plans)"
		}
	}
	_, _ = fmt.Fprintf(e.Stderr, "transform: %s\n", msg)
	return ExitFailure
}

func removeFile(p string) error {
	if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

func runConfig(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		_, _ = fmt.Fprint(stderr, "usage: transform config validate [file] | transform config schema\n")
		return ExitUsage
	}
	switch args[0] {
	case "validate":
		return runValidate(args[1:], stdout, stderr)
	case "schema":
		return runSchema(stdout)
	default:
		_, _ = fmt.Fprintf(stderr, "transform config: unknown subcommand %q\n", args[0])
		return ExitUsage
	}
}

// parseFlags parses flags that may appear before or after positional arguments.
func parseFlags(fs *flag.FlagSet, args []string) (positional []string, code int, done bool) {
	for {
		if err := fs.Parse(args); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return nil, ExitOK, true
			}
			return nil, ExitUsage, true
		}
		args = fs.Args()
		if len(args) == 0 {
			return positional, 0, false
		}
		positional = append(positional, args[0])
		args = args[1:]
	}
}

func newFlagSet(name string, stderr io.Writer) *flag.FlagSet {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(stderr)
	return fs
}

func plural(n int, one, many string) string {
	if n == 1 {
		return fmt.Sprintf("%d %s", n, one)
	}
	return fmt.Sprintf("%d %s", n, many)
}

func short(sha string) string {
	if len(sha) > 12 {
		return sha[:12]
	}
	return sha
}
