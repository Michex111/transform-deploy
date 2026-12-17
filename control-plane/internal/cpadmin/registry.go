package cpadmin

import (
	"flag"
	"fmt"
	"io"
	"path/filepath"

	"transform-deploy/control-plane/internal/registry"
)

// Registry runs `registry init --dir DIR`: it creates the key the control plane
// signs registry tokens with, and prints how to point the registry at it.
func Registry(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 || args[0] != "init" {
		_, _ = fmt.Fprintln(stderr, "usage: transform-cp registry init --dir DIR [--realm URL]")
		return 2
	}
	fs := flag.NewFlagSet("registry init", flag.ContinueOnError)
	fs.SetOutput(stderr)
	dir := fs.String("dir", "", "directory for token.key and jwks.json")
	realm := fs.String("realm", "https://cp.example.com/registry/token", "the public URL of the token endpoint")
	if err := fs.Parse(args[1:]); err != nil {
		return 2
	}
	if *dir == "" {
		_, _ = fmt.Fprintln(stderr, "registry init: --dir is required")
		return 2
	}
	if _, err := registry.InitKey(*dir); err != nil {
		_, _ = fmt.Fprintln(stderr, "registry init:", err)
		return 1
	}
	jwks, _ := filepath.Abs(filepath.Join(*dir, registry.JWKSFile))
	_, _ = fmt.Fprintf(stdout, `registry signing key written to %s (token.key is private, mode 0600)

Configure the registry (distribution v3) to trust it:

  auth:
    token:
      realm: %s
      service: transform-registry
      issuer: transform-cp
      jwks: %s
      signingalgorithms: [ES256]

and set on the api role:  CP_REGISTRY_KEY_DIR=%s  CP_REGISTRY_ADDR=<registry host:port>
`, *dir, *realm, jwks, *dir)
	return 0
}
