package cli

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"transform-deploy/cli/internal/apiclient"
)

// Sandbox is a sandbox as the API shows it.
type Sandbox struct {
	ID            string     `json:"id"`
	Name          string     `json:"name"`
	Runtime       string     `json:"runtime"`
	Vcpu          int        `json:"vcpu"`
	MemoryGb      int        `json:"memory_gb"`
	TimeoutMin    int        `json:"timeout_min"`
	Status        string     `json:"status"`
	StoppedReason *string    `json:"stopped_reason"`
	CreatedAt     time.Time  `json:"created_at"`
	CreatedBy     string     `json:"created_by"`
	ExpiresAt     time.Time  `json:"expires_at"`
	StoppedAt     *time.Time `json:"stopped_at"`
	RepoURL       *string    `json:"repo_url"`
	Ref           *string    `json:"ref"`
	SnapshotID    *string    `json:"snapshot_id"`
	Ports         []struct {
		Port int    `json:"port"`
		URL  string `json:"url"`
	} `json:"ports"`
	Env []struct {
		Key    string  `json:"key"`
		Value  *string `json:"value,omitempty"`
		Secret bool    `json:"secret"`
	} `json:"env"`
}

// Snapshot is a sandbox's kept filesystem.
type Snapshot struct {
	ID          string    `json:"id"`
	Name        string    `json:"name"`
	SandboxID   string    `json:"sandbox_id"`
	SandboxName string    `json:"sandbox_name"`
	SizeBytes   int64     `json:"size_bytes"`
	CreatedAt   time.Time `json:"created_at"`
}

const sandboxUsage = `usage: transform sandbox <command>

  create                   start one (--runtime node22|python312|ubuntu, --vcpu, --memory GB, --timeout 15m|1h|...,
                           --repo URL, --ref REF, --port N, --env KEY=VALUE, --secret KEY=VALUE, --snapshot ID,
                           --name NAME, --no-wait); prints its id
  list                     every sandbox, and how long each has left
  get <sandbox>            one sandbox: its size, ports and variables
  exec <sandbox> -- cmd    run one command in /workspace; the exit status is the command's
  shell <sandbox>          a terminal in /workspace; ~. at the start of a line disconnects
  logs <sandbox>           what happened in it
  extend <sandbox> 15m|30m|1h   more time
  snapshot <sandbox>       keep its files for a later sandbox (--name NAME); prints the snapshot's id
  snapshots                the snapshots kept
  delete-snapshot <id>     delete a snapshot
  stop <sandbox>           stop it (its record and log stay)
  delete <sandbox>         stop it if it runs, and delete it

A sandbox is named by its id or, while it runs, its name.
`

// sandboxCmd is "transform sandbox": short-lived hardened machines for code you do not trust yet.
func (e *Env) sandboxCmd(args []string) int {
	if len(args) == 0 {
		_, _ = fmt.Fprint(e.Stderr, sandboxUsage)
		return ExitUsage
	}
	sub, rest := args[0], args[1:]
	switch sub {
	case "create":
		return e.sandboxCreate(rest)
	case "list", "ls":
		return e.sandboxList(rest)
	case "snapshots":
		return e.sandboxSnapshots(rest)
	case "exec", "shell":
		return e.sandboxShell(sub, rest)
	case "get", "logs", "extend", "snapshot", "stop", "delete", "delete-snapshot":
		return e.sandboxOne(sub, rest)
	}
	_, _ = fmt.Fprint(e.Stderr, sandboxUsage)
	return ExitUsage
}

// parseMinutes reads a timeout or an extension: 15m, 1h, 90 (minutes).
func parseMinutes(s string) (int, error) {
	s = strings.TrimSpace(s)
	if n, err := strconv.Atoi(s); err == nil && n > 0 {
		return n, nil
	}
	d, err := time.ParseDuration(s)
	if err != nil || d < time.Minute || d%time.Minute != 0 {
		return 0, fmt.Errorf("%q is not a number of minutes (like 15m, 1h or 90)", s)
	}
	return int(d / time.Minute), nil
}

func (e *Env) sandboxCreate(args []string) int {
	fs := newFlagSet("transform sandbox create", e.Stderr)
	var c common
	c.register(fs)
	name := fs.String("name", "", "a name (default: one is made up)")
	runtime := fs.String("runtime", "", "node22, python312 or ubuntu (default node22, or the snapshot's)")
	vcpu := fs.Int("vcpu", 0, "1, 2, 4 or 8 (default 2)")
	memory := fs.Int("memory", 0, "memory in GB: 1, 2, 4, 8 or 16 (default 4)")
	timeout := fs.String("timeout", "", "how long it may run: 5m, 15m, 30m, 1h, 3h or 5h (default 30m)")
	repo := fs.String("repo", "", "an https repository to clone into /workspace")
	ref := fs.String("ref", "", "the branch, tag or commit to check out")
	snapshot := fs.String("snapshot", "", "start from this snapshot")
	noWait := fs.Bool("no-wait", false, "return once it is asked for, without waiting for it to be ready")
	var ports, env, secrets listFlag
	fs.Var(&ports, "port", "a port to expose (repeatable, at most 4)")
	fs.Var(&env, "env", "a variable, KEY=VALUE (repeatable)")
	fs.Var(&secrets, "secret", "a secret variable, KEY=VALUE, never shown again (repeatable)")
	pos, code, done := parseFlags(fs, args)
	if done {
		return code
	}
	if len(pos) != 0 {
		_, _ = fmt.Fprintln(e.Stderr, "usage: transform sandbox create [--runtime R] [--vcpu N] [--memory GB] [--timeout 30m] [--repo URL] [--port N]...")
		return ExitUsage
	}
	body := map[string]any{}
	for k, v := range map[string]string{"name": *name, "runtime": *runtime, "repo_url": *repo, "ref": *ref, "snapshot_id": *snapshot} {
		if v != "" {
			body[k] = v
		}
	}
	if *vcpu > 0 {
		body["vcpu"] = *vcpu
	}
	if *memory > 0 {
		body["memory_gb"] = *memory
	}
	if *timeout != "" {
		m, err := parseMinutes(*timeout)
		if err != nil {
			return e.fail(err)
		}
		body["timeout_min"] = m
	}
	var portList []int
	for _, p := range ports {
		n, err := strconv.Atoi(p)
		if err != nil {
			return e.fail(fmt.Errorf("--port %q is not a number", p))
		}
		portList = append(portList, n)
	}
	if len(portList) > 0 {
		body["ports"] = portList
	}
	var vars []map[string]any
	for _, list := range []struct {
		items  []string
		secret bool
	}{{env, false}, {secrets, true}} {
		for _, kv := range list.items {
			k, v, ok := strings.Cut(kv, "=")
			if !ok {
				return e.fail(fmt.Errorf("%q is not KEY=VALUE", k))
			}
			vars = append(vars, map[string]any{"key": k, "value": v, "secret": list.secret})
		}
	}
	if len(vars) > 0 {
		body["env"] = vars
	}
	ctx, cancel := e.interrupt()
	defer cancel()
	s, err := e.open(ctx, &c, false)
	if err != nil {
		return e.fail(err)
	}
	var sb Sandbox
	if err := s.api.Do(ctx, http.MethodPost, apiclient.Path("/api/v1/orgs/%s/sandboxes", s.org), body, &sb); err != nil {
		return e.fail(err)
	}
	if !*noWait {
		if err := s.waitSandbox(ctx, sb.ID); err != nil {
			return e.fail(err)
		}
	}
	if c.json {
		printJSON(e.Stdout, sb)
		return ExitOK
	}
	_, _ = fmt.Fprintln(e.Stdout, sb.ID)
	_, _ = fmt.Fprintf(e.Stderr, "Sandbox %s: %s, %d vCPU, %d GB; it stops at %s.\n", clean(sb.Name), clean(sb.Runtime), sb.Vcpu, sb.MemoryGb, sb.ExpiresAt.Local().Format("15:04"))
	for _, p := range sb.Ports {
		if p.URL != "" {
			_, _ = fmt.Fprintf(e.Stderr, "Port %d: %s\n", p.Port, clean(p.URL))
		}
	}
	return ExitOK
}

type sandboxLogLine struct {
	T      time.Time `json:"t"`
	Stream string    `json:"stream"`
	Text   string    `json:"text"`
}

// waitSandbox waits until a sandbox is ready (its log says so), and fails when it stopped first.
func (s *session) waitSandbox(ctx context.Context, id string) error {
	deadline := time.Now().Add(15 * time.Minute)
	for {
		var logs struct {
			Items []sandboxLogLine `json:"items"`
		}
		if err := s.api.Do(ctx, http.MethodGet, apiclient.Path("/api/v1/orgs/%s/sandboxes/%s/logs", s.org, id), nil, &logs); err != nil {
			return err
		}
		for _, l := range logs.Items {
			if l.Text == "Sandbox ready." {
				return nil
			}
			if strings.HasPrefix(l.Text, "Could not start: ") {
				return errors.New("the sandbox " + clean(strings.ToLower(l.Text[:1])+l.Text[1:]))
			}
		}
		if time.Now().After(deadline) {
			return errors.New("the sandbox was not ready after 15 minutes; see transform sandbox logs " + id)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(500 * time.Millisecond):
		}
	}
}

// findSandbox resolves an id, or the name of a running sandbox.
func (s *session) findSandbox(ctx context.Context, ref string) (Sandbox, error) {
	var sb Sandbox
	if reUUID.MatchString(ref) {
		err := s.api.Do(ctx, http.MethodGet, apiclient.Path("/api/v1/orgs/%s/sandboxes/%s", s.org, ref), nil, &sb)
		return sb, err
	}
	var list struct {
		Items []Sandbox `json:"items"`
	}
	if err := s.api.Do(ctx, http.MethodGet, apiclient.Path("/api/v1/orgs/%s/sandboxes", s.org), nil, &list); err != nil {
		return sb, err
	}
	var stopped *Sandbox
	for i, x := range list.Items {
		if !strings.EqualFold(x.Name, ref) {
			continue
		}
		if x.Status == "running" {
			return x, nil
		}
		if stopped == nil {
			stopped = &list.Items[i]
		}
	}
	if stopped != nil {
		return *stopped, nil
	}
	return sb, fmt.Errorf("no sandbox called %s", clean(ref))
}

func timeLeft(sb Sandbox, now time.Time) string {
	if sb.Status != "running" {
		return "stopped"
	}
	m := max(0, int(sb.ExpiresAt.Sub(now)/time.Minute))
	if m >= 60 {
		if m%60 == 0 {
			return fmt.Sprintf("%d h", m/60)
		}
		return fmt.Sprintf("%d h %d min", m/60, m%60)
	}
	return fmt.Sprintf("%d min", m)
}

func (e *Env) sandboxList(args []string) int {
	fs := newFlagSet("transform sandbox list", e.Stderr)
	var c common
	c.register(fs)
	if _, code, done := parseFlags(fs, args); done {
		return code
	}
	ctx := context.Background()
	s, err := e.open(ctx, &c, false)
	if err != nil {
		return e.fail(err)
	}
	var list struct {
		Items   []Sandbox `json:"items"`
		Limit   int       `json:"limit"`
		Running int       `json:"running"`
	}
	if err := s.api.Do(ctx, http.MethodGet, apiclient.Path("/api/v1/orgs/%s/sandboxes", s.org), nil, &list); err != nil {
		return e.fail(err)
	}
	if c.json {
		printJSON(e.Stdout, list)
		return ExitOK
	}
	if len(list.Items) == 0 {
		_, _ = fmt.Fprintln(e.Stdout, "No sandboxes. Start one: transform sandbox create")
		return ExitOK
	}
	now := time.Now()
	rows := make([][]string, 0, len(list.Items))
	for _, sb := range list.Items {
		rows = append(rows, []string{sb.ID, clean(sb.Name), sb.Status, clean(sb.Runtime), fmt.Sprintf("%d vCPU, %d GB", sb.Vcpu, sb.MemoryGb), timeLeft(sb, now)})
	}
	table(e.Stdout, []string{"ID", "NAME", "STATUS", "RUNTIME", "SIZE", "LEFT"}, rows)
	_, _ = fmt.Fprintf(e.Stdout, "\n%d of %d running.\n", list.Running, list.Limit)
	return ExitOK
}

func (e *Env) sandboxSnapshots(args []string) int {
	fs := newFlagSet("transform sandbox snapshots", e.Stderr)
	var c common
	c.register(fs)
	if _, code, done := parseFlags(fs, args); done {
		return code
	}
	ctx := context.Background()
	s, err := e.open(ctx, &c, false)
	if err != nil {
		return e.fail(err)
	}
	var list struct {
		Items []Snapshot `json:"items"`
	}
	if err := s.api.Do(ctx, http.MethodGet, apiclient.Path("/api/v1/orgs/%s/snapshots", s.org), nil, &list); err != nil {
		return e.fail(err)
	}
	if c.json {
		printJSON(e.Stdout, list)
		return ExitOK
	}
	if len(list.Items) == 0 {
		_, _ = fmt.Fprintln(e.Stdout, "No snapshots. Keep a sandbox's files: transform sandbox snapshot <sandbox>")
		return ExitOK
	}
	now := time.Now()
	rows := make([][]string, 0, len(list.Items))
	for _, sn := range list.Items {
		rows = append(rows, []string{sn.ID, clean(sn.Name), clean(sn.SandboxName), fmt.Sprintf("%.1f MB", float64(sn.SizeBytes)/1e6), ago(now, sn.CreatedAt)})
	}
	table(e.Stdout, []string{"ID", "NAME", "FROM", "SIZE", "TAKEN"}, rows)
	return ExitOK
}

func (e *Env) sandboxShell(sub string, args []string) int {
	var command []string
	for i, a := range args {
		if a == "--" {
			args, command = args[:i], args[i+1:]
			break
		}
	}
	fs := newFlagSet("transform sandbox "+sub, e.Stderr)
	var c common
	c.register(fs)
	forceTTY := fs.Bool("t", false, "use a terminal even when standard input or output is not one")
	noTTY := fs.Bool("T", false, "do not use a terminal")
	pos, code, done := parseFlags(fs, args)
	if done {
		return code
	}
	if len(pos) != 1 || (sub == "exec" && len(command) == 0) || (*forceTTY && *noTTY) {
		if sub == "exec" {
			_, _ = fmt.Fprintln(e.Stderr, "usage: transform sandbox exec <sandbox> [-t] -- command [args...]")
		} else {
			_, _ = fmt.Fprintln(e.Stderr, "usage: transform sandbox shell <sandbox>")
		}
		return ExitUsage
	}
	ctx, cancel := e.interrupt()
	defer cancel()
	s, err := e.open(ctx, &c, false)
	if err != nil {
		return e.fail(err)
	}
	sb, err := s.findSandbox(ctx, pos[0])
	if err != nil {
		return e.fail(err)
	}
	var ticket ShellTicket
	if err := s.api.Do(ctx, http.MethodPost, apiclient.Path("/api/v1/orgs/%s/sandboxes/%s/shell-tickets", s.org, sb.ID), nil, &ticket); err != nil {
		return e.fail(err)
	}
	noTerm := *noTTY || (sub == "exec" && !*forceTTY)
	return e.runShell(ctx, s, ticket, command, *forceTTY, noTerm, "Connected to sandbox "+clean(sb.Name)+".")
}

func (e *Env) sandboxOne(sub string, args []string) int {
	fs := newFlagSet("transform sandbox "+sub, e.Stderr)
	var c common
	c.register(fs)
	name := fs.String("name", "", "the snapshot's name (snapshot)")
	pos, code, done := parseFlags(fs, args)
	if done {
		return code
	}
	want := 1
	if sub == "extend" {
		want = 2
	}
	if len(pos) != want {
		_, _ = fmt.Fprint(e.Stderr, sandboxUsage)
		return ExitUsage
	}
	ctx, cancel := e.interrupt()
	defer cancel()
	s, err := e.open(ctx, &c, false)
	if err != nil {
		return e.fail(err)
	}
	if sub == "delete-snapshot" {
		if err := s.api.Do(ctx, http.MethodDelete, apiclient.Path("/api/v1/orgs/%s/snapshots/%s", s.org, pos[0]), nil, nil); err != nil {
			return e.fail(err)
		}
		_, _ = fmt.Fprintln(e.Stdout, "Snapshot deleted.")
		return ExitOK
	}
	sb, err := s.findSandbox(ctx, pos[0])
	if err != nil {
		return e.fail(err)
	}
	path := apiclient.Path("/api/v1/orgs/%s/sandboxes/%s", s.org, sb.ID)
	switch sub {
	case "get":
		return e.printSandbox(sb, c.json)
	case "logs":
		var logs struct {
			Items []sandboxLogLine `json:"items"`
		}
		if err := s.api.Do(ctx, http.MethodGet, path+"/logs", nil, &logs); err != nil {
			return e.fail(err)
		}
		if c.json {
			printJSON(e.Stdout, logs)
			return ExitOK
		}
		for _, l := range logs.Items {
			w := e.Stdout
			if l.Stream == "stderr" {
				w = e.Stderr
			}
			_, _ = fmt.Fprintf(w, "%s  %s\n", l.T.Local().Format("15:04:05"), clean(l.Text))
		}
		return ExitOK
	case "extend":
		m, err := parseMinutes(pos[1])
		if err != nil {
			return e.fail(err)
		}
		if err := s.api.Do(ctx, http.MethodPost, path+"/extend", map[string]any{"minutes": m}, &sb); err != nil {
			return e.fail(err)
		}
		_, _ = fmt.Fprintf(e.Stdout, "%s now stops at %s.\n", clean(sb.Name), sb.ExpiresAt.Local().Format("15:04"))
		return ExitOK
	case "snapshot":
		body := map[string]any{}
		if *name != "" {
			body["name"] = *name
		}
		var sn Snapshot
		if err := s.api.Do(ctx, http.MethodPost, path+"/snapshots", body, &sn); err != nil {
			return e.fail(err)
		}
		if c.json {
			printJSON(e.Stdout, sn)
			return ExitOK
		}
		_, _ = fmt.Fprintln(e.Stdout, sn.ID)
		_, _ = fmt.Fprintf(e.Stderr, "Snapshot %s of %s. Start from it: transform sandbox create --snapshot %s\n", clean(sn.Name), clean(sb.Name), sn.ID)
		return ExitOK
	case "stop":
		if err := s.api.Do(ctx, http.MethodPost, path+"/stop", nil, &sb); err != nil {
			return e.fail(err)
		}
		_, _ = fmt.Fprintf(e.Stdout, "Stopped %s.\n", clean(sb.Name))
		return ExitOK
	case "delete":
		if err := s.api.Do(ctx, http.MethodDelete, path, nil, nil); err != nil {
			return e.fail(err)
		}
		_, _ = fmt.Fprintf(e.Stdout, "Deleted %s.\n", clean(sb.Name))
		return ExitOK
	}
	return ExitUsage
}

func (e *Env) printSandbox(sb Sandbox, asJSON bool) int {
	if asJSON {
		printJSON(e.Stdout, sb)
		return ExitOK
	}
	w := e.Stdout
	_, _ = fmt.Fprintf(w, "%s (%s)\n", clean(sb.Name), sb.ID)
	_, _ = fmt.Fprintf(w, "  status   %s, %s left\n", sb.Status, timeLeft(sb, time.Now()))
	_, _ = fmt.Fprintf(w, "  size     %s, %d vCPU, %d GB, up to %d minutes\n", clean(sb.Runtime), sb.Vcpu, sb.MemoryGb, sb.TimeoutMin)
	if sb.RepoURL != nil {
		_, _ = fmt.Fprintf(w, "  repo     %s %s\n", clean(*sb.RepoURL), clean(deref(sb.Ref)))
	}
	for _, p := range sb.Ports {
		_, _ = fmt.Fprintf(w, "  port     %d %s\n", p.Port, clean(p.URL))
	}
	for _, v := range sb.Env {
		val := "(secret)"
		if !v.Secret && v.Value != nil {
			val = *v.Value
		}
		_, _ = fmt.Fprintf(w, "  env      %s=%s\n", clean(v.Key), clean(val))
	}
	return ExitOK
}
