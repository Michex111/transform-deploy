package config

import (
	"strings"
	"time"
)

// Sandboxes is how organizations' sandboxes are run.
type Sandboxes struct {
	// Runtimes is CP_SANDBOX_RUNTIMES, id=image pairs (sandbox.ParseRuntimes reads it).
	Runtimes string
	// Domain is where a sandbox's ports are served: https://<id>-<port>.<Domain> (CP_SANDBOX_DOMAIN, default
	// sandbox.<CP_EDGE_DOMAIN>). Empty when neither is set: ports are then reachable only on the hosts.
	Domain string
	// StartTimeout is how long a host may take to start one, pulling its image included.
	StartTimeout time.Duration
}

func (r *reader) loadSandboxes(edgeDomain string) Sandboxes {
	s := Sandboxes{
		Runtimes:     r.str("CP_SANDBOX_RUNTIMES", "node22=node:22-bookworm,python312=python:3.12-bookworm,ubuntu=buildpack-deps:noble"),
		Domain:       strings.ToLower(strings.TrimSuffix(r.str("CP_SANDBOX_DOMAIN", ""), ".")),
		StartTimeout: r.dur("CP_SANDBOX_START_TIMEOUT", 10*time.Minute),
	}
	if s.Domain == "" && edgeDomain != "" {
		s.Domain = "sandbox." + edgeDomain
	}
	return s
}
