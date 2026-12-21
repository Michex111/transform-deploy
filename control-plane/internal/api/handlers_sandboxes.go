package api

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"transform-deploy/control-plane/internal/api/apigen"
	"transform-deploy/control-plane/internal/auth"
	"transform-deploy/control-plane/internal/background"
	"transform-deploy/control-plane/internal/sandbox"
	"transform-deploy/control-plane/internal/store"
	"transform-deploy/control-plane/internal/store/db"
)

// Sandboxes: short-lived hardened containers on the hosts (sandbox.Runtime). A sandbox runs until it is stopped or
// its time is up; the "sandboxes" task stops the ones whose time is up, finishes starts and snapshots that nobody
// waited for, and its record and log stay until it is deleted.

const (
	maxSandboxLogLines  = 500
	maxCloneLogLines    = 200
	snapshotWaitInline  = 60 * time.Second
	sandboxCloneTimeout = 10 * time.Minute
)

func errSandboxNotFound() *Error {
	return titled(errNotFound("sandbox_not_found", "No such sandbox."), "Sandbox not found")
}
func errSnapshotNotFound() *Error {
	return titled(errNotFound("snapshot_not_found", "No such snapshot."), "Snapshot not found")
}

func (s *Server) sandboxRuntime() (sandbox.Runtime, error) {
	if s.Sandboxes == nil {
		return nil, errUnavailable("sandboxes need the agent gateway, which is not configured on this control plane")
	}
	return s.Sandboxes, nil
}

func (s *Server) sandboxRuntimes() sandbox.Runtimes {
	r, err := sandbox.ParseRuntimes(s.Cfg.Sandboxes.Runtimes)
	if err != nil {
		r, _ = sandbox.ParseRuntimes(sandbox.DefaultRuntimes)
	}
	return r
}

// sandboxURL is where a sandbox's port is served; empty when no sandbox domain is configured.
func (s *Server) sandboxURL(id uuid.UUID, port int32) string {
	if s.Cfg.Sandboxes.Domain == "" {
		return ""
	}
	return "https://" + strings.ReplaceAll(id.String(), "-", "") + "-" + strconv.Itoa(int(port)) + "." + s.Cfg.Sandboxes.Domain
}

// sandboxRunning is whether a sandbox runs now: a running one past its time reads as stopped (the task stops it soon).
func sandboxRunning(sb db.Sandbox, now time.Time) bool {
	return sb.Status == "running" && sb.ExpiresAt.After(now)
}

func (s *Server) toSandbox(sb db.Sandbox, creator string) apigen.Sandbox {
	out := apigen.Sandbox{
		Id: sb.ID.String(), Name: sb.Name, Runtime: sb.Runtime, Vcpu: int(sb.Vcpu), MemoryGb: int(sb.MemoryGb), TimeoutMin: int(sb.TimeoutMin),
		Status: apigen.SandboxStatus(sb.Status), CreatedAt: sb.CreatedAt, CreatedBy: creator, ExpiresAt: sb.ExpiresAt, StoppedAt: sb.StoppedAt,
		RepoUrl: sb.RepoUrl, Ref: sb.Ref, Env: []apigen.SandboxEnvVar{},
	}
	if out.CreatedBy == "" {
		out.CreatedBy = "Someone"
	}
	if sb.StoppedReason != nil && *sb.StoppedReason != "failed" {
		r := apigen.SandboxStoppedReason(*sb.StoppedReason)
		out.StoppedReason = &r
	}
	if sb.Status == "running" && !sb.ExpiresAt.After(time.Now()) {
		r := apigen.SandboxStoppedReason("timeout")
		out.Status, out.StoppedReason, out.StoppedAt = "stopped", &r, &sb.ExpiresAt
	}
	if sb.SnapshotID.Valid {
		id := sb.SnapshotID.UUID.String()
		out.SnapshotId = &id
	}
	for _, p := range sb.Ports {
		out.Ports = append(out.Ports, struct {
			Port int    `json:"port"`
			Url  string `json:"url"`
		}{int(p), s.sandboxURL(sb.ID, p)})
	}
	if out.Ports == nil {
		out.Ports = []struct {
			Port int    `json:"port"`
			Url  string `json:"url"`
		}{}
	}
	for _, v := range sandbox.ParseEnv(sb.Env) {
		e := apigen.SandboxEnvVar{Key: v.Key, Secret: v.Secret}
		if !v.Secret {
			e.Value = &v.Value
		}
		out.Env = append(out.Env, e)
	}
	return out
}

func (s *Server) findSandbox(ctx context.Context, org uuid.UUID, id string) (db.GetSandboxRow, error) {
	sid, err := uuid.Parse(id)
	if err != nil {
		return db.GetSandboxRow{}, errSandboxNotFound()
	}
	row, err := s.Store.GetSandbox(ctx, db.GetSandboxParams{OrgID: org, ID: sid})
	if errors.Is(store.NotFound(err), store.ErrNotFound) {
		return row, errSandboxNotFound()
	}
	return row, err
}

func (s *Server) sandboxLog(ctx context.Context, q *db.Queries, id uuid.UUID, stream, text string) {
	if err := q.InsertSandboxLog(ctx, db.InsertSandboxLogParams{SandboxID: id, Stream: stream, Text: text}); err != nil {
		s.Log.ErrorContext(ctx, "sandbox log", "sandbox", id, "err", err)
	}
}

func badSandbox(detail string) *Error {
	return titled(errBadRequest("bad_sandbox", detail), "Bad sandbox")
}

func envInputs(in []apigen.SandboxEnvInput) []sandbox.EnvInput {
	out := make([]sandbox.EnvInput, len(in))
	for i, v := range in {
		out[i] = sandbox.EnvInput{Key: v.Key, Value: v.Value, Secret: v.Secret != nil && *v.Secret}
	}
	return out
}

// sealEnv turns what was sent into what is kept, sealing secrets for the sandbox.
func (s *Server) sealEnv(ctx context.Context, org, id uuid.UUID, had []sandbox.EnvVar, in []sandbox.EnvInput) ([]byte, error) {
	if slices.ContainsFunc(in, func(v sandbox.EnvInput) bool { return v.Secret }) {
		if err := s.needVault(); err != nil {
			return nil, err
		}
	}
	kept, err := sandbox.Keep(had, in, func(key string, value []byte) ([]byte, error) { return s.Vault.Seal(ctx, org, id, key, value) })
	if err != nil {
		return nil, err
	}
	return jsonBytes(kept), nil
}

func jsonBytes(v []sandbox.EnvVar) []byte {
	if v == nil {
		v = []sandbox.EnvVar{}
	}
	b, _ := json.Marshal(v)
	return b
}

// sandboxEnviron is KEY=VALUE of a sandbox's variables, secrets opened, for a command in it.
func (s *Server) sandboxEnviron(ctx context.Context, sb db.Sandbox) ([]string, error) {
	env := sandbox.ParseEnv(sb.Env)
	return sandbox.Environ(env, func(key string, sealed []byte) ([]byte, error) {
		if s.Vault == nil {
			return nil, errors.New("secrets are not configured")
		}
		return s.Vault.Open(ctx, sb.OrgID, sb.ID, key, sealed)
	})
}

// ListSandboxes implements apigen.StrictServerInterface.
func (s *Server) ListSandboxes(ctx context.Context, req apigen.ListSandboxesRequestObject) (apigen.ListSandboxesResponseObject, error) {
	a, err := s.requireOrg(ctx, req.Org, auth.RoleViewer)
	if err != nil {
		return nil, err
	}
	rows, err := s.Store.ListSandboxes(ctx, a.Org.ID)
	if err != nil {
		return nil, err
	}
	p, err := s.plans().PlanOf(ctx, a.Org.ID)
	if err != nil {
		return nil, err
	}
	out := apigen.ListSandboxes200JSONResponse{Items: []apigen.Sandbox{}, Limit: p.Limits.Sandboxes}
	now := time.Now()
	for _, r := range rows {
		out.Items = append(out.Items, s.toSandbox(r.Sandbox, r.Creator))
		if sandboxRunning(r.Sandbox, now) {
			out.Running++
		}
	}
	return out, nil
}

// GetSandbox implements apigen.StrictServerInterface.
func (s *Server) GetSandbox(ctx context.Context, req apigen.GetSandboxRequestObject) (apigen.GetSandboxResponseObject, error) {
	a, err := s.requireOrg(ctx, req.Org, auth.RoleViewer)
	if err != nil {
		return nil, err
	}
	row, err := s.findSandbox(ctx, a.Org.ID, req.SandboxId)
	if err != nil {
		return nil, err
	}
	return apigen.GetSandbox200JSONResponse(s.toSandbox(row.Sandbox, row.Creator)), nil
}

// sandboxName is the name a sandbox gets when it asks for none: sbx- and six random characters.
func sandboxName() string {
	var b [4]byte
	_, _ = rand.Read(b[:])
	return "sbx-" + strings.ToLower(base64.RawURLEncoding.EncodeToString(b[:]))[:6]
}

// CreateSandbox implements apigen.StrictServerInterface.
func (s *Server) CreateSandbox(ctx context.Context, req apigen.CreateSandboxRequestObject) (apigen.CreateSandboxResponseObject, error) {
	a, err := s.requireOrg(ctx, req.Org, auth.RoleDeveloper)
	if err != nil {
		return nil, err
	}
	rt, err := s.sandboxRuntime()
	if err != nil {
		return nil, err
	}
	b := req.Body
	str := func(p *string) string {
		if p == nil {
			return ""
		}
		return strings.TrimSpace(*p)
	}
	in := struct {
		name, runtime, repo, ref string
		vcpu, memory, timeout    int
	}{name: str(b.Name), runtime: str(b.Runtime), repo: str(b.RepoUrl), ref: str(b.Ref), vcpu: sandbox.DefaultVCPU, memory: sandbox.DefaultMemoryGB, timeout: sandbox.DefaultTimeout}

	// From a snapshot: its runtime and size unless others are asked for, and its image.
	var snap *db.SandboxSnapshot
	if id := str(b.SnapshotId); id != "" {
		sid, err := uuid.Parse(id)
		if err != nil {
			return nil, errSnapshotNotFound()
		}
		sn, err := s.Store.GetSnapshot(ctx, db.GetSnapshotParams{OrgID: a.Org.ID, ID: sid})
		if errors.Is(store.NotFound(err), store.ErrNotFound) || (err == nil && sn.Status == "failed") {
			return nil, errSnapshotNotFound()
		}
		if err != nil {
			return nil, err
		}
		if sn.Status != "ready" {
			return nil, titled(errConflict("snapshot_pending", "The snapshot is still being saved. Try again in a moment."), "Snapshot not ready")
		}
		snap = &sn
		in.vcpu, in.memory = int(sn.Vcpu), int(sn.MemoryGb)
		if in.runtime == "" {
			in.runtime = sn.Runtime
		}
	}
	if in.runtime == "" {
		in.runtime = sandbox.DefaultRuntime
	}
	if b.Vcpu != nil {
		in.vcpu = *b.Vcpu
	}
	if b.MemoryGb != nil {
		in.memory = *b.MemoryGb
	}
	if b.TimeoutMin != nil {
		in.timeout = *b.TimeoutMin
	}
	if in.name == "" {
		in.name = sandboxName()
	}
	var ports []int
	if b.Ports != nil {
		ports = *b.Ports
	}
	var env []sandbox.EnvInput
	if b.Env != nil {
		env = envInputs(*b.Env)
	}
	plan, err := s.plans().PlanOf(ctx, a.Org.ID)
	if err != nil {
		return nil, err
	}
	image, known := s.sandboxRuntimes().Image(in.runtime)
	if snap != nil {
		image = snap.Image
	}
	bad := sandbox.NameError(in.name)
	if bad == "" && !known {
		bad = "Pick one of the runtimes offered."
	}
	if bad == "" {
		bad = sandbox.Size(in.vcpu, in.memory)
	}
	if bad == "" && !slices.Contains(sandbox.Timeouts, in.timeout) {
		bad = "Pick one of the timeouts offered."
	}
	if bad == "" && in.timeout > plan.Limits.SandboxMaxMin {
		bad = "Your plan allows sandboxes of up to " + strconv.Itoa(plan.Limits.SandboxMaxMin) + " minutes."
	}
	for _, check := range []func() string{
		func() string { return sandbox.EnvError(env) },
		func() string { return sandbox.RepoError(in.repo) },
		func() string { return sandbox.RefError(in.ref) },
		func() string { return sandbox.PortsError(ports) },
	} {
		if bad == "" {
			bad = check()
		}
	}
	if bad != "" {
		return nil, badSandbox(bad)
	}

	id := uuid.New()
	sealed, err := s.sealEnv(ctx, a.Org.ID, id, nil, env)
	if err != nil {
		return nil, err
	}
	nullable := func(v string) *string {
		if v == "" {
			return nil
		}
		return &v
	}
	ports32 := make([]int32, len(ports))
	for i, p := range ports {
		ports32[i] = int32(p) //nolint:gosec // 1..65535
	}
	slices.Sort(ports32)
	var sb db.Sandbox
	err = s.Store.WithTx(ctx, func(q *db.Queries) error {
		// One creation at a time per organization, so that the running count and the name are checked against
		// every other creation.
		if err := q.LockOrgSandboxes(ctx, a.Org.ID.String()); err != nil {
			return err
		}
		taken, err := q.SandboxNameRunning(ctx, db.SandboxNameRunningParams{OrgID: a.Org.ID, Column2: in.name})
		if err != nil {
			return err
		}
		if taken {
			return titled(errConflict("name_taken", "A running sandbox called "+in.name+" already exists."), "Name taken")
		}
		running, err := q.CountRunningSandboxes(ctx, a.Org.ID)
		if err != nil {
			return err
		}
		if int(running) >= plan.Limits.Sandboxes {
			n := plan.Limits.Sandboxes
			noun := "sandboxes"
			if n == 1 {
				noun = "sandbox"
			}
			return titled(errConflict("limit_reached", "Your plan allows "+strconv.Itoa(n)+" running "+noun+". Stop one first."), "Limit reached")
		}
		p := InsertParams(a, id, in.name, in.runtime, image, in.vcpu, in.memory, in.timeout, nullable(in.repo), nullable(in.ref), snap, ports32, sealed)
		sb, err = q.InsertSandbox(ctx, p)
		if err != nil {
			if isUniqueViolation(err, "sandboxes_running_name") {
				return titled(errConflict("name_taken", "A running sandbox called "+in.name+" already exists."), "Name taken")
			}
			return err
		}
		if sb, err = rt.Place(ctx, q, sb); err != nil {
			var nh *sandbox.ErrNoHost
			if errors.As(err, &nh) {
				return titled(errUnavailable(nh.Error()), "No room for the sandbox")
			}
			return err
		}
		line := "Sandbox " + in.name + " created: " + strconv.Itoa(in.vcpu) + " vCPU, " + strconv.Itoa(in.memory) + " GB, " + in.runtime
		s.sandboxLog(ctx, q, id, "stdout", line)
		if snap != nil {
			s.sandboxLog(ctx, q, id, "stdout", "Restored filesystem from "+snap.Name)
		}
		return s.audit(ctx, q, a.Org.ID, a.P, "sandbox.create", "sandbox", id.String(), map[string]any{"name": in.name})
	})
	if err != nil {
		return nil, err
	}
	if err := rt.Start(ctx, sb); err != nil {
		// The record says it was asked for; it failed before any host heard of it.
		s.failSandbox(context.WithoutCancel(ctx), sb, "Could not start: "+err.Error())
		return nil, errUnavailable("the sandbox could not be started: " + err.Error())
	}
	go s.waitSandboxStart(context.WithoutCancel(ctx), sb.ID)
	row, err := s.Store.GetSandbox(ctx, db.GetSandboxParams{OrgID: a.Org.ID, ID: id})
	if err != nil {
		return nil, err
	}
	return apigen.CreateSandbox201JSONResponse(s.toSandbox(row.Sandbox, row.Creator)), nil
}

// InsertParams is the row of a new sandbox.
func InsertParams(a *orgAccess, id uuid.UUID, name, runtime, image string, vcpu, memory, timeout int, repo, ref *string,
	snap *db.SandboxSnapshot, ports []int32, env []byte) db.InsertSandboxParams {
	p := db.InsertSandboxParams{
		ID: id, OrgID: a.Org.ID, Name: name, Runtime: runtime, Image: image,
		Vcpu: int32(vcpu), MemoryGb: int32(memory), TimeoutMin: int32(timeout), //nolint:gosec // validated
		CreatedBy: uuid.NullUUID{UUID: a.P.UserID, Valid: a.P.UserID != uuid.Nil},
		ExpiresAt: time.Now().Add(time.Duration(timeout) * time.Minute), RepoUrl: repo, Ref: ref, Ports: ports, Env: env,
	}
	if snap != nil {
		p.SnapshotID = uuid.NullUUID{UUID: snap.ID, Valid: true}
	}
	return p
}

// failSandbox stops a sandbox that could not start, with why in its log.
func (s *Server) failSandbox(ctx context.Context, sb db.Sandbox, why string) {
	reason := "failed"
	err := s.Store.WithTx(ctx, func(q *db.Queries) error {
		if _, err := q.StopSandbox(ctx, db.StopSandboxParams{OrgID: sb.OrgID, ID: sb.ID, StoppedReason: &reason}); err != nil {
			return err
		}
		return q.FreeSandboxPorts(ctx, sb.ID)
	})
	if err != nil {
		if !errors.Is(store.NotFound(err), store.ErrNotFound) {
			s.Log.ErrorContext(ctx, "stop a sandbox that failed", "sandbox", sb.ID, "err", err)
		}
		return
	}
	s.sandboxLog(ctx, s.Store.Queries, sb.ID, "stderr", why)
	if s.Sandboxes != nil {
		_ = s.Sandboxes.Stop(ctx, sb)
	}
}

// waitSandboxStart follows a start this replica asked for, so that the sandbox is ready as soon as it can be; the
// "sandboxes" task does the same for one whose replica went away.
func (s *Server) waitSandboxStart(ctx context.Context, id uuid.UUID) {
	timeout := s.Cfg.Sandboxes.StartTimeout
	if timeout <= 0 {
		timeout = 10 * time.Minute
	}
	ctx, cancel := context.WithTimeout(ctx, timeout+time.Minute)
	defer cancel()
	for ctx.Err() == nil {
		sb, err := s.Store.GetSandboxByID(ctx, id)
		if err != nil || sb.Status != "running" || sb.ReadyAt != nil {
			return
		}
		if done := s.checkSandboxStart(ctx, sb); done {
			return
		}
		select {
		case <-ctx.Done():
		case <-time.After(200 * time.Millisecond):
		}
	}
}

// checkSandboxStart looks at a start once and finishes it when it is over. It returns whether it is.
func (s *Server) checkSandboxStart(ctx context.Context, sb db.Sandbox) bool {
	done, err := s.Sandboxes.Started(ctx, sb)
	if !done {
		return false
	}
	if err != nil {
		s.failSandbox(ctx, sb, "Could not start: "+err.Error())
		return true
	}
	ready, err := s.Store.MarkSandboxReady(ctx, sb.ID)
	if err != nil {
		// Someone else finished it (another replica, or the task), or it was stopped meanwhile.
		return true
	}
	s.sandboxReady(ctx, ready)
	return true
}

// sandboxReady is what follows a start: the ports said, the repository cloned, and "ready".
func (s *Server) sandboxReady(ctx context.Context, sb db.Sandbox) {
	q := s.Store.Queries
	for _, p := range sb.Ports {
		if u := s.sandboxURL(sb.ID, p); u != "" {
			s.sandboxLog(ctx, q, sb.ID, "stdout", "Port "+strconv.Itoa(int(p))+" is exposed at "+u)
		}
	}
	if sb.RepoUrl != nil && *sb.RepoUrl != "" {
		s.cloneIntoSandbox(ctx, sb)
	}
	s.sandboxLog(ctx, q, sb.ID, "stdout", "Sandbox ready.")
}

// cloneIntoSandbox clones the sandbox's repository into its work directory, with the sandbox's own variables (a
// token for a private repository is the person's to give). What git prints is kept in the log, with any
// credentials in the address masked.
func (s *Server) cloneIntoSandbox(ctx context.Context, sb db.Sandbox) {
	q := s.Store.Queries
	url := *sb.RepoUrl
	s.sandboxLog(ctx, q, sb.ID, "stdout", "Cloning "+sandbox.MaskURL(url)+" into "+sandbox.Workdir+"…")
	env, err := s.sandboxEnviron(ctx, sb)
	if err != nil {
		s.sandboxLog(ctx, q, sb.ID, "stderr", "The sandbox's variables could not be read, so the repository was not cloned.")
		return
	}
	env = append(env, "GIT_TERMINAL_PROMPT=0")
	cctx, cancel := context.WithTimeout(ctx, sandboxCloneTimeout)
	defer cancel()
	lines := 0
	secret := sandbox.Userinfo(url)
	logOut := func(stderr bool, data []byte) {
		for _, l := range bytes.FieldsFunc(data, func(r rune) bool { return r == '\n' || r == '\r' }) {
			text := strings.TrimSpace(string(l))
			if text == "" || lines >= maxCloneLogLines {
				continue
			}
			if secret != "" {
				text = strings.ReplaceAll(text, secret, "***")
			}
			lines++
			stream := "stdout"
			if stderr {
				stream = "stderr"
			}
			s.sandboxLog(ctx, q, sb.ID, stream, text)
		}
	}
	clone := []string{"git", "clone", "--", url, sandbox.Workdir}
	if sb.Ref == nil {
		clone = []string{"git", "clone", "--depth", "1", "--", url, sandbox.Workdir}
	}
	code, err := s.Sandboxes.Exec(cctx, sb, clone, env, logOut)
	switch {
	case err != nil:
		s.sandboxLog(ctx, q, sb.ID, "stderr", "The repository could not be cloned: "+err.Error())
		return
	case code == 127:
		s.sandboxLog(ctx, q, sb.ID, "stderr", "git is not installed in this runtime, so the repository was not cloned.")
		return
	case code != 0:
		s.sandboxLog(ctx, q, sb.ID, "stderr", "git clone failed (exit status "+strconv.Itoa(int(code))+").")
		return
	}
	if sb.Ref == nil {
		s.sandboxLog(ctx, q, sb.ID, "stdout", "Checked out the default branch")
		return
	}
	code, err = s.Sandboxes.Exec(cctx, sb, []string{"git", "-C", sandbox.Workdir, "checkout", *sb.Ref}, env, logOut)
	if err != nil || code != 0 {
		s.sandboxLog(ctx, q, sb.ID, "stderr", "Could not check out "+*sb.Ref+".")
		return
	}
	s.sandboxLog(ctx, q, sb.ID, "stdout", "Checked out "+*sb.Ref)
}

// StopSandbox implements apigen.StrictServerInterface.
func (s *Server) StopSandbox(ctx context.Context, req apigen.StopSandboxRequestObject) (apigen.StopSandboxResponseObject, error) {
	a, err := s.requireOrg(ctx, req.Org, auth.RoleDeveloper)
	if err != nil {
		return nil, err
	}
	row, err := s.findSandbox(ctx, a.Org.ID, req.SandboxId)
	if err != nil {
		return nil, err
	}
	if !sandboxRunning(row.Sandbox, time.Now()) {
		return nil, titled(errConflict("already_stopped", row.Sandbox.Name+" is not running."), "Already stopped")
	}
	if err := s.stopSandbox(ctx, a, row.Sandbox, "requested"); err != nil {
		return nil, err
	}
	row, err = s.findSandbox(ctx, a.Org.ID, req.SandboxId)
	if err != nil {
		return nil, err
	}
	return apigen.StopSandbox200JSONResponse(s.toSandbox(row.Sandbox, row.Creator)), nil
}

// stopSandbox marks a sandbox stopped, frees its ports, says so in its log and asks its host to remove it. a is
// nil when the platform stops it (its time is up).
func (s *Server) stopSandbox(ctx context.Context, a *orgAccess, sb db.Sandbox, reason string) error {
	stopped := false
	err := s.Store.WithTx(ctx, func(q *db.Queries) error {
		var err error
		sb, err = q.StopSandbox(ctx, db.StopSandboxParams{OrgID: sb.OrgID, ID: sb.ID, StoppedReason: &reason})
		if errors.Is(store.NotFound(err), store.ErrNotFound) {
			return nil // stopped meanwhile
		}
		if err != nil {
			return err
		}
		stopped = true
		if err := q.FreeSandboxPorts(ctx, sb.ID); err != nil {
			return err
		}
		line := "Stopped on request."
		if reason == "timeout" {
			line = "Stopped: the " + strconv.Itoa(int(sb.TimeoutMin)) + " minute timeout passed."
		}
		if err := q.InsertSandboxLog(ctx, db.InsertSandboxLogParams{SandboxID: sb.ID, Stream: "stderr", Text: line}); err != nil {
			return err
		}
		if a == nil {
			return nil
		}
		return s.audit(ctx, q, a.Org.ID, a.P, "sandbox.stop", "sandbox", sb.ID.String(), map[string]any{"name": sb.Name})
	})
	if err != nil || !stopped || s.Sandboxes == nil {
		return err
	}
	if err := s.Sandboxes.Stop(ctx, sb); err != nil {
		s.Log.ErrorContext(ctx, "remove a stopped sandbox's container", "sandbox", sb.ID, "err", err)
	}
	return nil
}

// DeleteSandbox implements apigen.StrictServerInterface.
func (s *Server) DeleteSandbox(ctx context.Context, req apigen.DeleteSandboxRequestObject) (apigen.DeleteSandboxResponseObject, error) {
	a, err := s.requireOrg(ctx, req.Org, auth.RoleDeveloper)
	if err != nil {
		return nil, err
	}
	row, err := s.findSandbox(ctx, a.Org.ID, req.SandboxId)
	if err != nil {
		return nil, err
	}
	sb := row.Sandbox
	if sb.Status == "running" {
		if err := s.stopSandbox(ctx, nil, sb, "requested"); err != nil {
			return nil, err
		}
	}
	err = s.Store.WithTx(ctx, func(q *db.Queries) error {
		if err := q.DeleteSandbox(ctx, db.DeleteSandboxParams{OrgID: a.Org.ID, ID: sb.ID}); err != nil {
			return err
		}
		return s.audit(ctx, q, a.Org.ID, a.P, "sandbox.delete", "sandbox", sb.ID.String(), map[string]any{"name": sb.Name})
	})
	if err != nil {
		return nil, err
	}
	return apigen.DeleteSandbox204Response{}, nil
}

// SetSandboxEnv implements apigen.StrictServerInterface.
func (s *Server) SetSandboxEnv(ctx context.Context, req apigen.SetSandboxEnvRequestObject) (apigen.SetSandboxEnvResponseObject, error) {
	a, err := s.requireOrg(ctx, req.Org, auth.RoleDeveloper)
	if err != nil {
		return nil, err
	}
	row, err := s.findSandbox(ctx, a.Org.ID, req.SandboxId)
	if err != nil {
		return nil, err
	}
	if req.Body.Env == nil {
		return nil, titled(errBadRequest("bad_variables", "env must be a list."), "Bad variables")
	}
	env := envInputs(req.Body.Env)
	if bad := sandbox.EnvError(env); bad != "" {
		return nil, titled(errBadRequest("bad_variables", bad), "Bad variables")
	}
	sealed, err := s.sealEnv(ctx, a.Org.ID, row.Sandbox.ID, sandbox.ParseEnv(row.Sandbox.Env), env)
	if err != nil {
		return nil, err
	}
	err = s.Store.WithTx(ctx, func(q *db.Queries) error {
		if _, err := q.SetSandboxEnv(ctx, db.SetSandboxEnvParams{OrgID: a.Org.ID, ID: row.Sandbox.ID, Env: sealed}); err != nil {
			return err
		}
		return s.audit(ctx, q, a.Org.ID, a.P, "sandbox.env", "sandbox", row.Sandbox.ID.String(), map[string]any{"name": row.Sandbox.Name, "count": len(env)})
	})
	if err != nil {
		return nil, err
	}
	row, err = s.findSandbox(ctx, a.Org.ID, req.SandboxId)
	if err != nil {
		return nil, err
	}
	return apigen.SetSandboxEnv200JSONResponse(s.toSandbox(row.Sandbox, row.Creator)), nil
}

// ExtendSandbox implements apigen.StrictServerInterface.
func (s *Server) ExtendSandbox(ctx context.Context, req apigen.ExtendSandboxRequestObject) (apigen.ExtendSandboxResponseObject, error) {
	a, err := s.requireOrg(ctx, req.Org, auth.RoleDeveloper)
	if err != nil {
		return nil, err
	}
	row, err := s.findSandbox(ctx, a.Org.ID, req.SandboxId)
	if err != nil {
		return nil, err
	}
	minutes := int(req.Body.Minutes)
	if !slices.Contains(sandbox.Extensions, minutes) {
		return nil, titled(errBadRequest("bad_extension", "minutes must be 15, 30 or 60."), "Bad extension")
	}
	sb := row.Sandbox
	now := time.Now()
	if !sandboxRunning(sb, now) {
		return nil, titled(errConflict("not_running", sb.Name+" is stopped; start a new one."), "Not running")
	}
	plan, err := s.plans().PlanOf(ctx, a.Org.ID)
	if err != nil {
		return nil, err
	}
	left := int((sb.ExpiresAt.Sub(now) + time.Minute - 1) / time.Minute)
	if max := plan.Limits.SandboxMaxMin; left+minutes > max {
		return nil, titled(errConflict("over_limit", "A sandbox may run for at most "+strconv.Itoa(max)+" minutes on your plan, and "+sb.Name+" has "+strconv.Itoa(left)+" left."),
			"Over your plan's limit")
	}
	err = s.Store.WithTx(ctx, func(q *db.Queries) error {
		_, err := q.ExtendSandbox(ctx, db.ExtendSandboxParams{OrgID: a.Org.ID, ID: sb.ID, Minutes: int32(minutes)}) //nolint:gosec // 15..60
		if errors.Is(store.NotFound(err), store.ErrNotFound) {
			return titled(errConflict("not_running", sb.Name+" is stopped; start a new one."), "Not running")
		}
		if err != nil {
			return err
		}
		return s.audit(ctx, q, a.Org.ID, a.P, "sandbox.extend", "sandbox", sb.ID.String(), map[string]any{"name": sb.Name, "minutes": minutes})
	})
	if err != nil {
		return nil, err
	}
	row, err = s.findSandbox(ctx, a.Org.ID, req.SandboxId)
	if err != nil {
		return nil, err
	}
	return apigen.ExtendSandbox200JSONResponse(s.toSandbox(row.Sandbox, row.Creator)), nil
}

// GetSandboxLogs implements apigen.StrictServerInterface.
func (s *Server) GetSandboxLogs(ctx context.Context, req apigen.GetSandboxLogsRequestObject) (apigen.GetSandboxLogsResponseObject, error) {
	a, err := s.requireOrg(ctx, req.Org, auth.RoleViewer)
	if err != nil {
		return nil, err
	}
	row, err := s.findSandbox(ctx, a.Org.ID, req.SandboxId)
	if err != nil {
		return nil, err
	}
	lines, err := s.Store.ListSandboxLogs(ctx, db.ListSandboxLogsParams{SandboxID: row.Sandbox.ID, Limit: maxSandboxLogLines})
	if err != nil {
		return nil, err
	}
	out := apigen.GetSandboxLogs200JSONResponse{Items: []apigen.SandboxLogLine{}}
	for _, l := range lines {
		out.Items = append(out.Items, apigen.SandboxLogLine{T: l.T, Stream: apigen.SandboxLogLineStream(l.Stream), Text: l.Text})
	}
	// A sandbox whose time is up but that the task has not stopped yet already reads as stopped.
	if sb := row.Sandbox; sb.Status == "running" && !sb.ExpiresAt.After(time.Now()) {
		out.Items = append(out.Items, apigen.SandboxLogLine{T: sb.ExpiresAt, Stream: "stderr", Text: "Stopped: the " + strconv.Itoa(int(sb.TimeoutMin)) + " minute timeout passed."})
	}
	return out, nil
}

// sandboxShellReady checks that a shell can be opened in a sandbox now.
func (s *Server) sandboxShellReady(sb db.Sandbox) error {
	if !sandboxRunning(sb, time.Now()) {
		return titled(errConflict("not_running", "Start a new sandbox, or one from a snapshot, to open a shell."), "Not running")
	}
	if sb.ReadyAt == nil {
		return titled(errConflict("starting", "The sandbox is still starting. Try again in a moment."), "Starting")
	}
	return nil
}

// CreateSandboxShellTicket implements apigen.StrictServerInterface.
func (s *Server) CreateSandboxShellTicket(ctx context.Context, req apigen.CreateSandboxShellTicketRequestObject) (apigen.CreateSandboxShellTicketResponseObject, error) {
	a, err := s.requireOrg(ctx, req.Org, auth.RoleDeveloper)
	if err != nil {
		return nil, err
	}
	if _, err := s.sandboxRuntime(); err != nil {
		return nil, err
	}
	row, err := s.findSandbox(ctx, a.Org.ID, req.SandboxId)
	if err != nil {
		return nil, err
	}
	if err := s.sandboxShellReady(row.Sandbox); err != nil {
		return nil, err
	}
	r, _ := ctx.Value(requestKey{}).(*http.Request)
	if r == nil {
		return nil, errors.New("request is not available")
	}
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return nil, err
	}
	ticket := "st_" + base64.RawURLEncoding.EncodeToString(raw[:])
	expires := time.Now().Add(shellTicketTTL)
	err = s.Store.WithTx(ctx, func(q *db.Queries) error {
		if err := q.DeleteOldShellTickets(ctx); err != nil {
			return err
		}
		if err := q.InsertSandboxShellTicket(ctx, db.InsertSandboxShellTicketParams{
			OrgID: a.Org.ID, SandboxID: uuid.NullUUID{UUID: row.Sandbox.ID, Valid: true}, UserID: a.P.UserID,
			Credential: shellCredential(a.P, r), TokenHash: hashTicket(ticket), ExpiresAt: expires,
		}); err != nil {
			return err
		}
		return s.audit(ctx, q, a.Org.ID, a.P, "sandbox.shell", "sandbox", row.Sandbox.ID.String(), map[string]any{})
	})
	if err != nil {
		return nil, err
	}
	return apigen.CreateSandboxShellTicket201JSONResponse(apigen.ShellTicket{
		Ticket: ticket, ExpiresAt: expires, Instance: 0,
		Path: "/api/v1/orgs/" + a.Org.Slug + "/sandboxes/" + row.Sandbox.ID.String() + "/shell",
	}), nil
}

// SandboxShellSocket is GET .../sandboxes/{id}/shell: the terminal connection a sandbox's ticket opens. Shells start
// in the work directory with the sandbox's variables as they are when the shell opens.
func (s *Server) SandboxShellSocket(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	fail := func(err error) { s.WriteError(w, r, err) }
	setRoute(ctx, "sandboxShellSocket")
	a, err := s.requireOrg(ctx, r.PathValue("org"), auth.RoleDeveloper)
	if err != nil {
		fail(err)
		return
	}
	rt, err := s.sandboxRuntime()
	if err != nil {
		fail(err)
		return
	}
	row, err := s.findSandbox(ctx, a.Org.ID, r.PathValue("sandbox_id"))
	if err != nil {
		fail(err)
		return
	}
	sb := row.Sandbox
	ticket := r.URL.Query().Get("ticket")
	if ticket == "" {
		fail(errUnauthorized("a ticket is required: ask for one with POST .../shell-tickets"))
		return
	}
	t, err := s.Store.UseShellTicket(ctx, hashTicket(ticket))
	if err != nil {
		if errors.Is(store.NotFound(err), store.ErrNotFound) {
			fail(errUnauthorized("the ticket is not valid: it was used, it expired, or it never existed"))
			return
		}
		fail(err)
		return
	}
	if t.OrgID != a.Org.ID || t.SandboxID.UUID != sb.ID || t.UserID != a.P.UserID || t.Credential != shellCredential(a.P, r) {
		fail(errForbidden("ticket_mismatch", "this ticket was made for another sandbox or another login"))
		return
	}
	if err := s.sandboxShellReady(sb); err != nil {
		fail(err)
		return
	}
	host, app, err := rt.Shell(sb)
	if err != nil {
		fail(err)
		return
	}
	env, err := s.sandboxEnviron(ctx, sb)
	if err != nil {
		fail(err)
		return
	}
	c, err := acceptShell(w, r, s.Cfg.PublicURL.Host)
	if err != nil {
		return // Accept has answered
	}
	record := func(ctx context.Context, action string, meta map[string]any) {
		if err := s.audit(context.WithoutCancel(ctx), s.Store.Queries, a.Org.ID, a.P, action, "sandbox", sb.ID.String(), meta); err != nil {
			s.Log.ErrorContext(ctx, "record a sandbox shell", "err", err)
		}
	}
	s.shell(ctx, c, a, shellSession{
		host: host, app: app, env: env, workdir: sandbox.Workdir,
		opened: func(ctx context.Context) { record(ctx, "sandbox.shell_open", map[string]any{}) },
		closed: func(opened time.Time, reason string, exit *int32) {
			meta := map[string]any{"seconds": int(time.Since(opened).Seconds()), "reason": reason}
			if exit != nil {
				meta["exit_code"] = *exit
			}
			record(context.Background(), "sandbox.shell_close", meta)
		},
	})
}

// SnapshotSandbox implements apigen.StrictServerInterface.
func (s *Server) SnapshotSandbox(ctx context.Context, req apigen.SnapshotSandboxRequestObject) (apigen.SnapshotSandboxResponseObject, error) {
	a, err := s.requireOrg(ctx, req.Org, auth.RoleDeveloper)
	if err != nil {
		return nil, err
	}
	rt, err := s.sandboxRuntime()
	if err != nil {
		return nil, err
	}
	row, err := s.findSandbox(ctx, a.Org.ID, req.SandboxId)
	if err != nil {
		return nil, err
	}
	sb := row.Sandbox
	name := ""
	if req.Body != nil && req.Body.Name != nil {
		name = strings.TrimSpace(*req.Body.Name)
	}
	if name == "" {
		name = sb.Name + "-" + time.Now().UTC().Format("2006-01-02")
		if len(name) > 32 {
			name = name[:32]
		}
	}
	if bad := sandbox.NameError(name); bad != "" {
		return nil, titled(errBadRequest("bad_name", bad), "Bad name")
	}
	if !sandboxRunning(sb, time.Now()) {
		return nil, titled(errConflict("not_running", "Only a running sandbox can be snapshotted; "+sb.Name+" is stopped."), "Not running")
	}
	if sb.ReadyAt == nil {
		return nil, titled(errConflict("starting", "The sandbox is still starting. Try again in a moment."), "Starting")
	}
	id := uuid.New()
	image, err := rt.SnapshotImage(sb.OrgID, id)
	if err != nil {
		return nil, errUnavailable(err.Error())
	}
	var snap db.SandboxSnapshot
	err = s.Store.WithTx(ctx, func(q *db.Queries) error {
		snap, err = q.InsertSnapshot(ctx, db.InsertSnapshotParams{
			ID: id, OrgID: a.Org.ID, Name: name, SandboxID: sb.ID, SandboxName: sb.Name, Runtime: sb.Runtime, Vcpu: sb.Vcpu, MemoryGb: sb.MemoryGb, Image: image,
		})
		if err != nil {
			return err
		}
		return s.audit(ctx, q, a.Org.ID, a.P, "sandbox.snapshot", "sandbox", sb.ID.String(), map[string]any{"name": name})
	})
	if err != nil {
		return nil, err
	}
	if err := rt.Snapshot(ctx, sb, snap); err != nil {
		_, _ = s.finishSnapshot(context.WithoutCancel(ctx), snap, 0, "", err)
		return nil, errUnavailable("the snapshot could not be taken: " + err.Error())
	}
	// Most snapshots are saved in seconds: wait for that, so the answer has the size. A large one is finished by
	// the "sandboxes" task, and reads as 0 bytes until then.
	deadline := time.Now().Add(snapshotWaitInline)
	for time.Now().Before(deadline) {
		done, size, digest, err := rt.Snapshotted(ctx, snap)
		if done {
			if snap, err = s.finishSnapshot(ctx, snap, size, digest, err); err != nil {
				return nil, err
			}
			break
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(250 * time.Millisecond):
		}
	}
	return apigen.SnapshotSandbox201JSONResponse(toSnapshot(snap)), nil
}

// finishSnapshot records how a snapshot ended. A failed one is said in the sandbox's log, and answered as an error.
func (s *Server) finishSnapshot(ctx context.Context, snap db.SandboxSnapshot, size int64, digest string, failed error) (db.SandboxSnapshot, error) {
	status := "ready"
	var dig *string
	if failed != nil {
		status = "failed"
	} else if digest != "" {
		dig = &digest
	}
	out, err := s.Store.FinishSnapshot(ctx, db.FinishSnapshotParams{ID: snap.ID, Status: status, Digest: dig, SizeBytes: size})
	if err != nil {
		return snap, err
	}
	if failed != nil {
		s.sandboxLog(ctx, s.Store.Queries, snap.SandboxID, "stderr", "The snapshot "+snap.Name+" could not be saved: "+failed.Error())
		return out, errUnavailable("the snapshot could not be saved: " + failed.Error())
	}
	s.sandboxLog(ctx, s.Store.Queries, snap.SandboxID, "stdout", "Snapshot "+snap.Name+" saved.")
	return out, nil
}

func toSnapshot(sn db.SandboxSnapshot) apigen.Snapshot {
	return apigen.Snapshot{Id: sn.ID.String(), Name: sn.Name, SandboxId: sn.SandboxID.String(), SandboxName: sn.SandboxName, SizeBytes: sn.SizeBytes, CreatedAt: sn.CreatedAt}
}

// ListSnapshots implements apigen.StrictServerInterface.
func (s *Server) ListSnapshots(ctx context.Context, req apigen.ListSnapshotsRequestObject) (apigen.ListSnapshotsResponseObject, error) {
	a, err := s.requireOrg(ctx, req.Org, auth.RoleViewer)
	if err != nil {
		return nil, err
	}
	rows, err := s.Store.ListSnapshots(ctx, a.Org.ID)
	if err != nil {
		return nil, err
	}
	out := apigen.ListSnapshots200JSONResponse{Items: []apigen.Snapshot{}}
	for _, r := range rows {
		out.Items = append(out.Items, toSnapshot(r))
	}
	return out, nil
}

// DeleteSnapshot implements apigen.StrictServerInterface. The image stays in the registry until the operator's
// registry garbage collection, as an old build's does; nothing can start from it any more.
func (s *Server) DeleteSnapshot(ctx context.Context, req apigen.DeleteSnapshotRequestObject) (apigen.DeleteSnapshotResponseObject, error) {
	a, err := s.requireOrg(ctx, req.Org, auth.RoleDeveloper)
	if err != nil {
		return nil, err
	}
	id, err := uuid.Parse(req.SnapshotId)
	if err != nil {
		return nil, errSnapshotNotFound()
	}
	err = s.Store.WithTx(ctx, func(q *db.Queries) error {
		sn, err := q.DeleteSnapshot(ctx, db.DeleteSnapshotParams{OrgID: a.Org.ID, ID: id})
		if errors.Is(store.NotFound(err), store.ErrNotFound) {
			return errSnapshotNotFound()
		}
		if err != nil {
			return err
		}
		return s.audit(ctx, q, a.Org.ID, a.P, "sandbox.snapshot_delete", "snapshot", sn.ID.String(), map[string]any{"name": sn.Name})
	})
	if err != nil {
		return nil, err
	}
	return apigen.DeleteSnapshot204Response{}, nil
}

// GetSandboxUsage implements apigen.StrictServerInterface.
func (s *Server) GetSandboxUsage(ctx context.Context, req apigen.GetSandboxUsageRequestObject) (apigen.GetSandboxUsageResponseObject, error) {
	a, err := s.requireOrg(ctx, req.Org, auth.RoleViewer)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	to := now
	if req.Params.To != nil {
		to = time.Unix(*req.Params.To, 0)
	}
	from := to.Add(-12 * time.Hour)
	if req.Params.From != nil {
		from = time.Unix(*req.Params.From, 0)
	}
	if !to.After(from) {
		return nil, titled(errBadRequest("bad_range", "to must be after from"), "Bad range")
	}
	rows, err := s.Store.ListSandboxUsage(ctx, db.ListSandboxUsageParams{OrgID: a.Org.ID, From: from, To: to})
	if err != nil {
		return nil, err
	}
	out := apigen.GetSandboxUsage200JSONResponse{From: from.Unix(), To: to.Unix()}
	// The end of a sandbox: when it stopped, when its time is up, or not yet.
	end := func(r db.ListSandboxUsageRow) time.Time {
		switch {
		case r.StoppedAt != nil:
			return *r.StoppedAt
		case r.ExpiresAt.Before(now):
			return r.ExpiresAt
		}
		return time.Date(9999, 1, 1, 0, 0, 0, 0, time.UTC)
	}
	const n = 24
	step := to.Sub(from) / n
	for i := range n {
		a := from.Add(time.Duration(i) * step)
		b := a.Add(step)
		point := struct {
			Created int   `json:"created"`
			Running int   `json:"running"`
			T       int64 `json:"t"`
		}{T: a.Unix()}
		for _, r := range rows {
			if !r.CreatedAt.Before(a) && r.CreatedAt.Before(b) {
				point.Created++
			}
			if r.CreatedAt.Before(b) && end(r).After(a) {
				point.Running++
			}
		}
		out.Series = append(out.Series, point)
	}
	out.Sandboxes = []struct {
		CpuSeconds  int64                              `json:"cpu_seconds"`
		Id          string                             `json:"id"`
		MemoryGb    int                                `json:"memory_gb"`
		Name        string                             `json:"name"`
		Status      apigen.SandboxUsageSandboxesStatus `json:"status"`
		TransferIn  int64                              `json:"transfer_in"`
		TransferOut int64                              `json:"transfer_out"`
	}{}
	for _, r := range rows {
		status := "stopped"
		if r.Status == "running" && r.ExpiresAt.After(now) {
			status = "running"
		}
		out.Sandboxes = append(out.Sandboxes, struct {
			CpuSeconds  int64                              `json:"cpu_seconds"`
			Id          string                             `json:"id"`
			MemoryGb    int                                `json:"memory_gb"`
			Name        string                             `json:"name"`
			Status      apigen.SandboxUsageSandboxesStatus `json:"status"`
			TransferIn  int64                              `json:"transfer_in"`
			TransferOut int64                              `json:"transfer_out"`
		}{int64(r.CpuSeconds), r.ID.String(), int(r.MemoryGb), r.Name, apigen.SandboxUsageSandboxesStatus(status), r.TransferIn, r.TransferOut})
	}
	return out, nil
}

// RegisterSandboxTasks adds the "sandboxes" task: it stops sandboxes whose time is up, finishes starts and
// snapshots that the replica that asked for them did not see through.
func (s *Server) RegisterSandboxTasks(r *background.Runner) {
	r.Add(background.Task{Name: "sandboxes", Every: 15 * time.Second, Run: s.sandboxTick})
}

func (s *Server) sandboxTick(ctx context.Context) error {
	expired, err := s.Store.ListExpiredSandboxes(ctx)
	if err != nil {
		return err
	}
	for _, sb := range expired {
		if err := s.stopSandbox(ctx, nil, sb, "timeout"); err != nil {
			return err
		}
	}
	if s.Sandboxes == nil {
		return nil
	}
	starting, err := s.Store.ListStartingSandboxes(ctx)
	if err != nil {
		return err
	}
	for _, sb := range starting {
		s.checkSandboxStart(ctx, sb)
	}
	pending, err := s.Store.ListPendingSnapshots(ctx)
	if err != nil {
		return err
	}
	for _, sn := range pending {
		done, size, digest, ferr := s.Sandboxes.Snapshotted(ctx, sn)
		if errors.Is(store.NotFound(ferr), store.ErrNotFound) {
			done, ferr = true, errors.New("the request never reached a host")
		}
		if done {
			if _, err := s.finishSnapshot(ctx, sn, size, digest, ferr); err != nil && ferr == nil {
				return err
			}
		}
	}
	return nil
}
