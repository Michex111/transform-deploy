// Command transform is the command line client for the control plane.
package main

import (
	"fmt"
	"os"

	"transform-deploy/control-plane/internal/version"
)

func main() {
	if len(os.Args) > 1 && (os.Args[1] == "version" || os.Args[1] == "--version") {
		fmt.Println("transform", version.Version)
		return
	}
	fmt.Fprintln(os.Stderr, "transform: no commands implemented yet (see control-plane/PLAN.md)")
	os.Exit(1)
}
