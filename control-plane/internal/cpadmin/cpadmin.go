// Package cpadmin implements the operator subcommands of transform-cp:
// `ca init` and `hosts enroll|list|disable|enable`.
package cpadmin

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"text/tabwriter"
	"time"

	"transform-deploy/control-plane/internal/config"
	"transform-deploy/control-plane/internal/hostadmin"
	"transform-deploy/control-plane/internal/pki"
	"transform-deploy/control-plane/internal/store"
	"transform-deploy/control-plane/internal/store/db"
)

// Usage is shown for the operator subcommands.
const Usage = `  ca init --dir DIR --server-name NAME...        create the agent CA and the gateway's certificate
  hosts enroll NAME [--agent-id ID] [--out DIR]   register a host and write its agent.pem, agent.key, ca.pem
  hosts enroll NAME --rotate [--out DIR]          issue a new certificate (the old one stops working)
  hosts list                                      show hosts
  hosts disable NAME | hosts enable NAME          refuse / allow a host
`

type multi []string

func (m *multi) String() string     { return strings.Join(*m, ",") }
func (m *multi) Set(v string) error { *m = append(*m, v); return nil }

// CA runs `ca ...`.
func CA(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 || args[0] != "init" {
		_, _ = fmt.Fprint(stderr, "usage: transform-cp ca init --dir DIR --server-name NAME [--server-name NAME...]\n")
		return 2
	}
	fs := flag.NewFlagSet("ca init", flag.ContinueOnError)
	fs.SetOutput(stderr)
	dir := fs.String("dir", "", "directory for the CA (created with mode 0700)")
	var names multi
	fs.Var(&names, "server-name", "DNS name or IP agents will use to reach the gateway (repeatable)")
	if err := fs.Parse(args[1:]); err != nil {
		return 2
	}
	if *dir == "" || len(names) == 0 {
		_, _ = fmt.Fprintln(stderr, "transform-cp ca init: --dir and at least one --server-name are required")
		return 2
	}
	var dns []string
	var ips []net.IP
	for _, n := range names {
		if ip := net.ParseIP(n); ip != nil {
			ips = append(ips, ip)
		} else {
			dns = append(dns, n)
		}
	}
	ca, err := pki.Init(*dir, time.Now())
	if err != nil {
		_, _ = fmt.Fprintln(stderr, "transform-cp ca init:", err)
		return 1
	}
	srv, err := ca.IssueServer(dns, ips)
	if err != nil {
		_, _ = fmt.Fprintln(stderr, "transform-cp ca init:", err)
		return 1
	}
	for _, f := range []struct {
		name string
		data []byte
		mode os.FileMode
	}{{pki.ServerKeyFile, srv.KeyPEM, 0o600}, {pki.ServerCertFile, srv.CertPEM, 0o644}} {
		if err := pki.WriteNew(filepath.Join(*dir, f.name), f.data, f.mode); err != nil {
			_, _ = fmt.Fprintln(stderr, "transform-cp ca init:", err)
			return 1
		}
	}
	_, _ = fmt.Fprintf(stdout, "created the agent CA and a gateway certificate for %s in %s\nset CP_AGENT_CA_DIR=%s and CP_AGENT_ADDR\n", strings.Join(names, ", "), *dir, *dir)
	return 0
}

// Hosts runs `hosts ...`. getenv supplies CP_DATABASE_URL and CP_AGENT_CA_DIR.
func Hosts(ctx context.Context, args []string, getenv config.Getenv, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		_, _ = fmt.Fprint(stderr, "usage:\n"+Usage)
		return 2
	}
	dsn, err := config.DatabaseURL(getenv)
	if err != nil {
		_, _ = fmt.Fprintln(stderr, "transform-cp hosts:", err)
		return 2
	}
	st, err := store.Open(ctx, dsn)
	if err != nil {
		_, _ = fmt.Fprintln(stderr, "transform-cp hosts: database:", err)
		return 1
	}
	defer st.Close()

	switch args[0] {
	case "list":
		return list(ctx, st, stdout, stderr)
	case "enable", "disable":
		if len(args) != 2 {
			_, _ = fmt.Fprintf(stderr, "usage: transform-cp hosts %s NAME\n", args[0])
			return 2
		}
		return setDisabled(ctx, st, args[1], args[0] == "disable", stdout, stderr)
	case "enroll":
		return enroll(ctx, st, args[1:], getenv, stdout, stderr)
	}
	_, _ = fmt.Fprintf(stderr, "transform-cp hosts: unknown command %q\n", args[0])
	return 2
}

func list(ctx context.Context, st *store.Store, stdout, stderr io.Writer) int {
	hosts, err := st.ListHosts(ctx)
	if err != nil {
		_, _ = fmt.Fprintln(stderr, "transform-cp hosts list:", err)
		return 1
	}
	tw := tabwriter.NewWriter(stdout, 0, 8, 2, ' ', 0)
	_, _ = fmt.Fprintln(tw, "NAME\tAGENT ID\tSTATUS\tVERSION\tLAST SEEN")
	for _, h := range hosts {
		seen := "never"
		if h.LastSeenAt != nil {
			seen = h.LastSeenAt.Format(time.RFC3339)
		}
		_, _ = fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", h.Name, h.AgentID, h.Status, h.AgentVersion, seen)
	}
	_ = tw.Flush()
	return 0
}

func setDisabled(ctx context.Context, st *store.Store, name string, disable bool, stdout, stderr io.Writer) int {
	h, err := st.GetHostByName(ctx, name)
	if err != nil {
		if errors.Is(store.NotFound(err), store.ErrNotFound) {
			_, _ = fmt.Fprintf(stderr, "transform-cp hosts: no host named %q\n", name)
			return 1
		}
		_, _ = fmt.Fprintln(stderr, "transform-cp hosts:", err)
		return 1
	}
	if _, err := st.SetHostDisabled(ctx, db.SetHostDisabledParams{ID: h.ID, Column2: disable}); err != nil {
		_, _ = fmt.Fprintln(stderr, "transform-cp hosts:", err)
		return 1
	}
	verb := "enabled"
	if disable {
		verb = "disabled (a connected agent is dropped within seconds)"
	}
	_, _ = fmt.Fprintf(stdout, "%s %s\n", name, verb)
	return 0
}

func enroll(ctx context.Context, st *store.Store, args []string, getenv config.Getenv, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("hosts enroll", flag.ContinueOnError)
	fs.SetOutput(stderr)
	agentID := fs.String("agent-id", "", "agent id (certificate CN); defaults to the name")
	out := fs.String("out", "", "directory to write agent.pem, agent.key and ca.pem into (must not contain them)")
	rotate := fs.Bool("rotate", false, "issue a new certificate for an existing host")
	var labels multi
	fs.Var(&labels, "label", "key=value label (repeatable)")
	// The name comes first; flags may follow it.
	if len(args) == 0 || strings.HasPrefix(args[0], "-") {
		_, _ = fmt.Fprint(stderr, "usage: transform-cp hosts enroll NAME [flags]\n")
		return 2
	}
	name := args[0]
	if err := fs.Parse(args[1:]); err != nil {
		return 2
	}
	if *out == "" {
		_, _ = fmt.Fprintln(stderr, "transform-cp hosts enroll: --out is required")
		return 2
	}
	caDir := getenv("CP_AGENT_CA_DIR")
	if caDir == "" {
		_, _ = fmt.Fprintln(stderr, "transform-cp hosts enroll: CP_AGENT_CA_DIR is required")
		return 2
	}
	ca, err := pki.Load(caDir)
	if err != nil {
		_, _ = fmt.Fprintln(stderr, "transform-cp hosts enroll:", err)
		return 1
	}
	lm := map[string]string{}
	for _, l := range labels {
		k, v, ok := strings.Cut(l, "=")
		if !ok || k == "" {
			_, _ = fmt.Fprintf(stderr, "transform-cp hosts enroll: label %q is not key=value\n", l)
			return 2
		}
		lm[k] = v
	}
	// Refuse before issuing anything if the bundle cannot be written.
	for _, f := range []string{"agent.pem", "agent.key", "ca.pem"} {
		if _, err := os.Stat(filepath.Join(*out, f)); err == nil {
			_, _ = fmt.Fprintf(stderr, "transform-cp hosts enroll: %s already exists in %s; pick another --out directory\n", f, *out)
			return 1
		}
	}
	var e *hostadmin.Enrolled
	if *rotate {
		e, err = hostadmin.Rotate(ctx, st, ca, name)
	} else {
		e, err = hostadmin.Enroll(ctx, st, ca, name, *agentID, lm)
	}
	if err != nil {
		_, _ = fmt.Fprintln(stderr, "transform-cp hosts enroll:", err)
		return 1
	}
	if err := hostadmin.WriteBundle(*out, e, ca); err != nil {
		_, _ = fmt.Fprintln(stderr, "transform-cp hosts enroll:", err)
		return 1
	}
	_, _ = fmt.Fprintf(stdout, "host %q (agent id %q) enrolled; credentials written to %s (expire %s)\nrun the agent with AGENT_ID=%s\n",
		e.Host.Name, e.Host.AgentID, *out, e.Cert.NotAfter.Format("2006-01-02"), e.Host.AgentID)
	return 0
}
