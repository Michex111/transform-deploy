package api

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
	"github.com/google/uuid"

	pb "transform-deploy/control-plane/gen/deployer/v1"
	"transform-deploy/control-plane/internal/agentgw"
	"transform-deploy/control-plane/internal/api/apigen"
	"transform-deploy/control-plane/internal/auth"
	"transform-deploy/control-plane/internal/entitlements"
	"transform-deploy/control-plane/internal/events"
	"transform-deploy/control-plane/internal/store"
	"transform-deploy/control-plane/internal/store/db"
)

// ShellSubprotocol is what a shell connection speaks; see the description of createShellTicket.
const ShellSubprotocol = "transform.shell.v1"

const (
	shellTicketTTL   = 30 * time.Second
	shellStartWithin = 10 * time.Second
	shellPingEvery   = 25 * time.Second
	// shellSuspendCheckEvery is how often an open shell looks at whether its organization was suspended.
	shellSuspendCheckEvery = 5 * time.Second
	shellWriteWithin       = 30 * time.Second
	maxShellArgs           = 64
	maxShellArgLen         = 4096
)

// shellCredential names the credential a ticket is for, so that only it can spend the ticket.
func shellCredential(p *auth.Principal, r *http.Request) string {
	switch p.Method {
	case auth.MethodAPIKey:
		return "key:" + p.KeyID
	case auth.MethodSession:
		return "session:" + p.SessionID.String()
	}
	// A signed-in token carries no id of its own: it is the token that counts.
	h := sha256.Sum256([]byte(r.Header.Get("Authorization")))
	return "bearer:" + hex.EncodeToString(h[:])
}

func hashTicket(t string) []byte {
	h := sha256.Sum256([]byte(t))
	return h[:]
}

// shellTarget finds where an instance runs and checks that a shell can be opened there.
func (s *Server) shellTarget(ctx context.Context, se db.GetServiceEnvDetailRow, instance int32) (db.ListDeploymentTargetsRow, error) {
	var none db.ListDeploymentTargetsRow
	if s.Gateway == nil {
		return none, errUnavailable("the agent gateway is not configured, so a shell cannot be opened")
	}
	if se.ServiceType != "container" {
		return none, errConflict("no_shell", "a static site has no process to open a shell in")
	}
	if !se.CurrentDeploymentID.Valid {
		return none, errConflict("not_deployed", "this service environment has not been deployed yet")
	}
	targets, err := s.Store.ListDeploymentTargets(ctx, se.CurrentDeploymentID.UUID)
	if err != nil {
		return none, err
	}
	for _, t := range targets {
		if t.Instance != instance || t.App == nil || *t.App == "" {
			continue
		}
		host, err := s.Store.GetHost(ctx, t.HostID)
		if err != nil {
			return none, err
		}
		if host.Status != "online" {
			return none, errConflict("host_offline", "the host this instance runs on is not connected right now")
		}
		if !slices.Contains(host.Capabilities, "exec") {
			return none, errConflict("shell_unsupported", "the agent on this instance's host is too old (or has shells turned off)")
		}
		return t, nil
	}
	return none, errNotFound("instance_not_found", "this service has no such instance running")
}

// CreateShellTicket implements apigen.StrictServerInterface.
func (s *Server) CreateShellTicket(ctx context.Context, req apigen.CreateShellTicketRequestObject) (apigen.CreateShellTicketResponseObject, error) {
	a, err := s.requireOrg(ctx, req.Org, auth.RoleDeveloper)
	if err != nil {
		return nil, err
	}
	se, err := s.detail(ctx, a.Org.ID, req.ServiceEnvId)
	if err != nil {
		return nil, err
	}
	if err := s.plans().Require(ctx, a.Org.ID, entitlements.FeatureShell); err != nil {
		return nil, err
	}
	r, _ := ctx.Value(requestKey{}).(*http.Request)
	if r == nil {
		return nil, errors.New("request is not available")
	}
	var instance int32
	if req.Body != nil && req.Body.Instance != nil {
		instance = int32(*req.Body.Instance) //nolint:gosec // the schema bounds it to 0..999
	}
	if _, err := s.shellTarget(ctx, se, instance); err != nil {
		return nil, err
	}
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return nil, err
	}
	ticket := "st_" + base64.RawURLEncoding.EncodeToString(raw[:])
	expires := time.Now().Add(shellTicketTTL)
	if err := s.Store.DeleteOldShellTickets(ctx); err != nil {
		return nil, err
	}
	if err := s.Store.InsertShellTicket(ctx, db.InsertShellTicketParams{
		OrgID: a.Org.ID, ServiceEnvID: uuid.NullUUID{UUID: se.ID, Valid: true}, UserID: a.P.UserID, Credential: shellCredential(a.P, r),
		Instance: instance, TokenHash: hashTicket(ticket), ExpiresAt: expires,
	}); err != nil {
		return nil, err
	}
	return apigen.CreateShellTicket201JSONResponse(apigen.ShellTicket{
		Ticket: ticket, ExpiresAt: expires, Instance: int(instance),
		Path: "/api/v1/orgs/" + a.Org.Slug + "/service-envs/" + se.ID.String() + "/shell",
	}), nil
}

// shellMessage is a text frame in either direction.
type shellMessage struct {
	Type    string   `json:"type"`
	Command []string `json:"command,omitempty"`
	TTY     bool     `json:"tty,omitempty"`
	Cols    uint32   `json:"cols,omitempty"`
	Rows    uint32   `json:"rows,omitempty"`
	Code    any      `json:"code,omitempty"`
	Message string   `json:"message,omitempty"`
}

// ShellSocket is GET .../service-envs/{id}/shell: the terminal connection that a ticket opens. The caller is
// authenticated as for the rest of the API, and the ticket must have been made by the same credential.
func (s *Server) ShellSocket(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	fail := func(err error) { s.WriteError(w, r, err) }
	setRoute(ctx, "shellSocket")
	a, err := s.requireOrg(ctx, r.PathValue("org"), auth.RoleDeveloper)
	if err != nil {
		fail(err)
		return
	}
	id, err := uuid.Parse(r.PathValue("service_env_id"))
	if err != nil {
		fail(errNotFound("service_env_not_found", "no such service environment"))
		return
	}
	se, err := s.detail(ctx, a.Org.ID, id)
	if err != nil {
		fail(err)
		return
	}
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
	if t.OrgID != a.Org.ID || t.ServiceEnvID.UUID != se.ID || t.UserID != a.P.UserID || t.Credential != shellCredential(a.P, r) {
		fail(errForbidden("ticket_mismatch", "this ticket was made for another service or another login"))
		return
	}
	if err := s.plans().Require(ctx, a.Org.ID, entitlements.FeatureShell); err != nil {
		fail(err)
		return
	}
	target, err := s.shellTarget(ctx, se, t.Instance)
	if err != nil {
		fail(err)
		return
	}

	c, err := acceptShell(w, r, s.Cfg.PublicURL.Host)
	if err != nil {
		return // Accept has answered
	}
	instance := target.Instance
	s.shell(ctx, c, a, shellSession{
		host: target.HostID, app: *target.App,
		opened: func(ctx context.Context) {
			s.shellRecord(ctx, a, se, instance, events.ShellOpened, "shell.open", map[string]any{"instance": instance})
		},
		closed: func(opened time.Time, reason string, exit *int32) {
			s.shellClosed(a, se, instance, opened, reason, exit)
		},
	})
}

// shellSession is where a shell runs (a container on a host, with the variables and directory it starts with) and
// how its opening and closing are recorded.
type shellSession struct {
	host    uuid.UUID
	app     string
	env     []string
	workdir string
	opened  func(ctx context.Context)
	closed  func(opened time.Time, reason string, exit *int32)
}

// acceptShell upgrades a shell connection: the shell subprotocol, from the dashboard's origin (or no browser).
func acceptShell(w http.ResponseWriter, r *http.Request, origin string) (*websocket.Conn, error) {
	c, err := websocket.Accept(w, r, &websocket.AcceptOptions{Subprotocols: []string{ShellSubprotocol}, OriginPatterns: []string{origin}})
	if err != nil {
		return nil, err
	}
	c.SetReadLimit(256 << 10)
	return c, nil
}

func sendShell(ctx context.Context, c *websocket.Conn, m shellMessage) error {
	raw, _ := json.Marshal(m)
	wctx, cancel := context.WithTimeout(ctx, shellWriteWithin)
	defer cancel()
	return c.Write(wctx, websocket.MessageText, raw)
}

func validShellStart(m shellMessage) string {
	if m.Type != "start" {
		return `the first message must be {"type":"start",...}`
	}
	if len(m.Command) > maxShellArgs {
		return "a command has at most 64 arguments"
	}
	for _, a := range m.Command {
		if len(a) > maxShellArgLen || strings.ContainsRune(a, 0) {
			return "an argument is too long or holds a NUL byte"
		}
	}
	return ""
}

func clampSize(v uint32) uint32 { return max(1, min(v, 1000)) }

// shell runs one terminal session over an accepted connection. It never records or logs what is typed or printed.
func (s *Server) shell(parent context.Context, c *websocket.Conn, a *orgAccess, ss shellSession) {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	closeWith := func(code websocket.StatusCode, reason string) { _ = c.Close(code, reason) }

	sctx, scancel := context.WithTimeout(ctx, shellStartWithin)
	_, first, err := c.Read(sctx)
	scancel()
	if err != nil {
		closeWith(websocket.StatusPolicyViolation, "no start message")
		return
	}
	var start shellMessage
	if json.Unmarshal(first, &start) != nil {
		start.Type = ""
	}
	if why := validShellStart(start); why != "" {
		_ = sendShell(ctx, c, shellMessage{Type: "error", Code: "bad_start", Message: why})
		closeWith(websocket.StatusPolicyViolation, "bad start")
		return
	}
	cols, rows := uint32(80), uint32(24)
	if start.Cols > 0 {
		cols = clampSize(start.Cols)
	}
	if start.Rows > 0 {
		rows = clampSize(start.Rows)
	}

	es, err := s.Gateway.OpenExec(ctx, ss.host, &pb.ExecStart{App: ss.app, Command: start.Command, Tty: start.TTY, Cols: cols, Rows: rows, Env: ss.env, Workdir: ss.workdir})
	if err != nil {
		msg := "the shell could not be opened"
		if errors.Is(err, agentgw.ErrHostOffline) {
			msg = "the host it runs on is not connected right now"
		}
		_ = sendShell(ctx, c, shellMessage{Type: "error", Code: "unavailable", Message: msg})
		closeWith(websocket.StatusInternalError, "unavailable")
		return
	}
	defer es.Close()
	opened := time.Now()
	ss.opened(ctx)
	if err := sendShell(ctx, c, shellMessage{Type: "started"}); err != nil {
		ss.closed(opened, "client_closed", nil)
		return
	}

	// What the person types reaches the command; a gone client ends it.
	var gone sync.Once
	clientGone := func() { gone.Do(func() { es.Close(); cancel() }) }
	go func() {
		defer clientGone()
		for {
			typ, data, err := c.Read(ctx)
			if err != nil {
				return
			}
			if typ == websocket.MessageBinary {
				for len(data) > 0 {
					n := min(len(data), agentgw.MaxExecInput)
					if es.Input(ctx, data[:n], false) != nil {
						return
					}
					data = data[n:]
				}
				continue
			}
			var m shellMessage
			if json.Unmarshal(data, &m) != nil {
				continue
			}
			switch m.Type {
			case "resize":
				_ = es.Resize(ctx, clampSize(m.Cols), clampSize(m.Rows))
			case "eof":
				_ = es.Input(ctx, nil, true)
			}
		}
	}()
	// A client that vanished without saying so is found by asking.
	go func() {
		tick := time.NewTicker(shellPingEvery)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				pctx, pcancel := context.WithTimeout(ctx, 10*time.Second)
				err := c.Ping(pctx)
				pcancel()
				if err != nil {
					clientGone()
					return
				}
			}
		}
	}()

	// A shell does not outlive the organization's suspension: it is looked for, so that it works whichever
	// api replica suspended the organization.
	var suspended atomic.Bool
	go func() {
		tick := time.NewTicker(shellSuspendCheckEvery)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				if sus, err := s.Store.OrgSuspension(ctx, a.Org.ID); err == nil && sus.SuspendedAt != nil {
					suspended.Store(true)
					// Say so before winding down: stopping the reader (clientGone) would close the connection.
					_ = sendShell(parent, c, shellMessage{Type: "error", Code: "org_suspended", Message: "the organization was suspended, so the shell was closed"})
					closeWith(websocket.StatusPolicyViolation, "suspended")
					clientGone()
					return
				}
			}
		}
	}()

	var done *agentgw.ExecDone
loop:
	for {
		select {
		case <-ctx.Done():
			break loop
		case ev, ok := <-es.C:
			if !ok {
				break loop
			}
			if ev.Done != nil {
				done = ev.Done
				break loop
			}
			out := ev.Output
			frame := make([]byte, 0, len(out.GetData())+1)
			tag := byte(1)
			if out.GetStream() == pb.LogChunk_STDERR {
				tag = 2
			}
			frame = append(append(frame, tag), out.GetData()...)
			wctx, wcancel := context.WithTimeout(ctx, shellWriteWithin)
			err := c.Write(wctx, websocket.MessageBinary, frame)
			wcancel()
			if err != nil {
				clientGone()
				break loop
			}
		}
	}

	reason := "client_closed"
	var exit *int32
	switch {
	case suspended.Load():
		reason = "org_suspended" // the client was told and the connection closed when it was noticed
	case done == nil && ctx.Err() == nil:
		// The gateway closed the session without an answer: the reader could not keep up.
		reason = "too_slow"
		_ = sendShell(parent, c, shellMessage{Type: "error", Code: "too_slow", Message: "the connection could not keep up with the output, so the shell was closed"})
		closeWith(websocket.StatusPolicyViolation, "too slow")
	case done != nil && done.OK:
		reason, exit = "exited", &done.ExitCode
		_ = sendShell(parent, c, shellMessage{Type: "exit", Code: done.ExitCode})
		closeWith(websocket.StatusNormalClosure, "")
	case done != nil:
		reason = strings.ToLower(done.Code)
		_ = sendShell(parent, c, shellMessage{Type: "error", Code: strings.ToLower(done.Code), Message: done.Message})
		closeWith(websocket.StatusNormalClosure, "")
	default:
		closeWith(websocket.StatusGoingAway, "")
	}
	ss.closed(opened, reason, exit)
}

func (s *Server) shellClosed(a *orgAccess, se db.GetServiceEnvDetailRow, instance int32, opened time.Time, reason string, exit *int32) {
	meta := map[string]any{"instance": instance, "seconds": int(time.Since(opened).Seconds()), "reason": reason}
	if exit != nil {
		meta["exit_code"] = *exit
	}
	bg, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	s.shellRecord(bg, a, se, instance, events.ShellClosed, "shell.close", meta)
}

// shellRecord writes the event and the audit entry. Neither holds anything that was typed or printed.
func (s *Server) shellRecord(ctx context.Context, a *orgAccess, se db.GetServiceEnvDetailRow, instance int32, kind events.Kind, action string, meta map[string]any) {
	ctx = context.WithoutCancel(ctx)
	err := s.Store.WithTx(ctx, func(q *db.Queries) error {
		payload := map[string]any{}
		for k, v := range meta {
			payload[k] = v
		}
		if _, err := events.Record(ctx, q, events.Event{
			OrgID: a.Org.ID, ServiceEnvID: se.ID, Kind: kind, Actor: eventActor(a.P), Payload: payload,
		}); err != nil {
			return err
		}
		return s.audit(ctx, q, a.Org.ID, a.P, action, "service_env", se.ID.String(), meta)
	})
	if err != nil {
		s.Log.ErrorContext(ctx, "record a shell", "kind", string(kind), "err", err)
	}
}
