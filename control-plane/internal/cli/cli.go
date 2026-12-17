// Package cli implements the commands of the transform command line client.
// Run takes its streams as arguments so the commands can be tested in-process.
package cli

import (
	"errors"
	"flag"
	"fmt"
	"io"

	"transform-deploy/control-plane/internal/version"
)

const usage = `usage: transform <command> [arguments]

commands:
  config validate [file]   check transform.yaml (default ./transform.yaml)
  config schema            print the JSON Schema for transform.yaml
  why [service]            explain which services a change would build and why
  version                  print the version

Run "transform <command> -h" for a command's options.
`

// Exit codes.
const (
	ExitOK      = 0
	ExitFailure = 1 // the command ran and found a problem, or could not complete
	ExitUsage   = 2
)

// Run executes the command line (without the program name) and returns the exit code.
func Run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		_, _ = fmt.Fprint(stderr, usage)
		return ExitUsage
	}
	switch args[0] {
	case "version", "--version":
		_, _ = fmt.Fprintln(stdout, "transform", version.Version)
		return ExitOK
	case "help", "-h", "--help":
		_, _ = fmt.Fprint(stdout, usage)
		return ExitOK
	case "config":
		return runConfig(args[1:], stdout, stderr)
	case "why":
		return runWhy(args[1:], stdout, stderr)
	default:
		_, _ = fmt.Fprintf(stderr, "transform: unknown command %q\n\n%s", args[0], usage)
		return ExitUsage
	}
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
