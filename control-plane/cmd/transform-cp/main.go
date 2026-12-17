// Command transform-cp is the control plane server. One binary, several roles.
package main

import (
	"fmt"
	"os"

	"transform-deploy/control-plane/internal/version"
)

const usage = `usage: transform-cp <role>

roles:
  api       REST API, webhooks, agent gateway, scheduler   (not implemented yet)
  worker    build worker                                    (not implemented yet)
  edge      HTTP router                                     (not implemented yet)
  migrate   apply database migrations                       (not implemented yet)
  version   print the version
`

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr *os.File) int {
	if len(args) == 0 {
		_, _ = fmt.Fprint(stderr, usage)
		return 2
	}
	switch args[0] {
	case "version", "--version":
		_, _ = fmt.Fprintln(stdout, "transform-cp", version.Version)
		return 0
	case "api", "worker", "edge", "migrate":
		_, _ = fmt.Fprintf(stderr, "transform-cp %s: not implemented yet\n", args[0])
		return 1
	default:
		_, _ = fmt.Fprintf(stderr, "transform-cp: unknown role %q\n\n%s", args[0], usage)
		return 2
	}
}
