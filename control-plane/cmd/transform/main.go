// Command transform is the command line client for the control plane.
package main

import (
	"os"

	"transform-deploy/control-plane/internal/cli"
)

func main() {
	os.Exit(cli.Run(os.Args[1:], os.Stdout, os.Stderr))
}
