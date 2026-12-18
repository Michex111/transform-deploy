package deploy_test

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	pb "transform-deploy/control-plane/gen/deployer/v1"
	"transform-deploy/control-plane/tests/support"
	"transform-deploy/control-plane/tests/support/fakeoidc"
)

const (
	typedMarker   = "TYPED-MARKER-7f3a91"
	printedMarker = "PRINTED-MARKER-2c5e08"
)

type shellTicketView struct {
	Ticket    string `json:"ticket"`
	ExpiresAt string `json:"expires_at"`
	Instance  int    `json:"instance"`
	Path      string `json:"path"`
}

func (w *world) shellTicket(who *actor, serviceEnv string, instance int) (shellTicketView, int, string) {
	w.t.Helper()
	r := who.Do("POST", "/api/v1/orgs/acme/service-envs/"+serviceEnv+"/shell-tickets", map[string]any{"instance": instance})
	var v shellTicketView
	if r.Status == 201 {
		r.JSON(&v)
	}
	return v, r.Status, r.Body
}

// dialShell connects with a ticket as `token` (or without credentials when it is empty).
func (w *world) dialShell(token, path, ticket string, header ...string) (*websocket.Conn, int, error) {
	w.t.Helper()
	h := http.Header{}
	if token != "" {
		h.Set("Authorization", "Bearer "+token)
	}
	for i := 0; i+1 < len(header); i += 2 {
		h.Set(header[i], header[i+1])
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	u := "ws" + strings.TrimPrefix(w.app.URL, "http") + path + "?ticket=" + ticket
	c, resp, err := websocket.Dial(ctx, u, &websocket.DialOptions{HTTPHeader: h, Subprotocols: []string{"transform.shell.v1"}})
	status := 0
	if resp != nil {
		status = resp.StatusCode
		if resp.Body != nil { // a handshake that worked has none
			_ = resp.Body.Close()
		}
	}
	if err == nil {
		c.SetReadLimit(1 << 20)
		w.t.Cleanup(func() { _ = c.CloseNow() })
	}
	return c, status, err
}

func wsSend(t *testing.T, c *websocket.Conn, v any) {
	t.Helper()
	raw, _ := json.Marshal(v)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := c.Write(ctx, websocket.MessageText, raw); err != nil {
		t.Fatal(err)
	}
}

type wsFrame struct {
	binary bool
	data   []byte
}

func wsRead(t *testing.T, c *websocket.Conn) (wsFrame, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	typ, data, err := c.Read(ctx)
	return wsFrame{binary: typ == websocket.MessageBinary, data: data}, err
}

// wsText reads the next text frame (output frames in between are returned to the caller's count).
func wsText(t *testing.T, c *websocket.Conn) map[string]any {
	t.Helper()
	for {
		f, err := wsRead(t, c)
		if err != nil {
			t.Fatalf("reading a message: %v", err)
		}
		if f.binary {
			continue
		}
		var m map[string]any
		if json.Unmarshal(f.data, &m) != nil {
			t.Fatalf("not JSON: %s", f.data)
		}
		return m
	}
}

// shellWorld is a service running on one host, with a plan that has shells.
func shellWorld(t *testing.T, opts ...support.AppOption) (*world, *host, string) {
	t.Helper()
	w := newWorld(t, opts...)
	h := w.addHost("host-1", capacity(8, 16384))
	w.apiRunning(h)
	w.setPlan("starter")
	return w, h, w.serviceEnv("api").ID.String()
}

func TestAShellIsOfferedToDevelopersOnPlansThatIncludeIt(t *testing.T) {
	w, h, se := shellWorld(t)

	for who, want := range map[*actor]int{w.viewer: 403, w.outsider: 404, w.dev: 201, w.owner: 201} {
		if _, status, body := w.shellTicket(who, se, 0); status != want {
			t.Errorf("%s: %d %s", who.Name, status, body)
		}
	}
	tk, _, _ := w.shellTicket(w.dev, se, 0)
	if !strings.HasPrefix(tk.Ticket, "st_") || tk.Path != "/api/v1/orgs/acme/service-envs/"+se+"/shell" || tk.Instance != 0 {
		t.Fatalf("%+v", tk)
	}
	// Only a hash is kept.
	var n int
	_ = w.app.Store.Pool.QueryRow(context.Background(), `select count(*) from shell_tickets where position($1 in token_hash::text) > 0 or token_hash = $2`, tk.Ticket, []byte(tk.Ticket)).Scan(&n)
	if n != 0 {
		t.Fatal("a ticket is stored as it is")
	}

	// The free plan has none, and the answer says which plan does.
	w.setPlan("free")
	_, status, body := w.shellTicket(w.dev, se, 0)
	if status != 402 || !strings.Contains(body, `"code":"plan_required"`) || !strings.Contains(body, `"required_plan":"starter"`) || !strings.Contains(body, `"feature":"shell"`) {
		t.Fatalf("%d %s", status, body)
	}
	w.setPlan("starter")

	// Where it cannot be: an instance that is not running, an agent that cannot, a host that is away, a static site.
	if _, status, body := w.shellTicket(w.dev, se, 1); status != 404 || !strings.Contains(body, "instance_not_found") {
		t.Fatalf("%d %s", status, body)
	}
	exec := func(q string) {
		_, err := w.app.Store.Pool.Exec(context.Background(), q, h.Host.ID)
		must(t, err)
	}
	exec(`update hosts set capabilities = array_remove(capabilities, 'exec') where id = $1`)
	if _, status, body := w.shellTicket(w.dev, se, 0); status != 409 || !strings.Contains(body, "shell_unsupported") {
		t.Fatalf("%d %s", status, body)
	}
	exec(`update hosts set capabilities = array_append(capabilities, 'exec') where id = $1`)
	exec(`update hosts set status = 'offline' where id = $1`)
	if _, status, body := w.shellTicket(w.dev, se, 0); status != 409 || !strings.Contains(body, "host_offline") {
		t.Fatalf("%d %s", status, body)
	}
	exec(`update hosts set status = 'online' where id = $1`)
	if _, status, _ := w.shellTicket(w.dev, se, 0); status != 201 {
		t.Fatalf("%d", status)
	}
	if r := w.dev.Do("POST", "/api/v1/orgs/acme/service-envs/"+se+"/shell-tickets", map[string]any{"instance": 1000}); r.Status != 400 {
		t.Fatalf("an instance out of range: %d %s", r.Status, r.Body)
	}
	if web := w.serviceEnv("web"); web.ID.String() != "" {
		if _, status, body := w.shellTicket(w.dev, web.ID.String(), 0); status != 409 || !strings.Contains(body, "no_shell") {
			t.Fatalf("a static site: %d %s", status, body)
		}
	}
}

func TestATicketIsSpentOnceExpiresAndBelongsToTheLoginThatAskedForIt(t *testing.T) {
	w, _, se := shellWorld(t)
	path := "/api/v1/orgs/acme/service-envs/" + se + "/shell"

	// Once.
	tk, _, _ := w.shellTicket(w.dev, se, 0)
	c, status, err := w.dialShell(w.dev.Token, tk.Path, tk.Ticket)
	if err != nil {
		t.Fatalf("%v (%d)", err, status)
	}
	_ = c.CloseNow()
	if _, status, err := w.dialShell(w.dev.Token, path, tk.Ticket); err == nil || status != 401 {
		t.Fatalf("a spent ticket was accepted again: %v %d", err, status)
	}

	// It runs out.
	tk, _, _ = w.shellTicket(w.dev, se, 0)
	_, err = w.app.Store.Pool.Exec(context.Background(), `update shell_tickets set expires_at = now() - interval '1 second'`)
	must(t, err)
	if _, status, err := w.dialShell(w.dev.Token, path, tk.Ticket); err == nil || status != 401 {
		t.Fatalf("an expired ticket was accepted: %v %d", err, status)
	}

	// Another person's ticket, or the same person's from another login, is no good: and it is burnt by the attempt.
	for name, token := range map[string]string{
		"another person":                   w.owner.Token,
		"another login of the same person": w.app.IDP.Access("sub-"+w.dev.Name, fakeoidc.Claims{"username": w.dev.Name, "email": w.dev.Email, "nonce": randomHex()}),
	} {
		tk, _, _ = w.shellTicket(w.dev, se, 0)
		if _, status, err := w.dialShell(token, path, tk.Ticket); err == nil || status != 403 {
			t.Errorf("%s: %v %d", name, err, status)
		}
		if _, status, err := w.dialShell(w.dev.Token, path, tk.Ticket); err == nil || status != 401 {
			t.Errorf("%s: the ticket survived a refused attempt: %v %d", name, err, status)
		}
	}

	// Without credentials, without a ticket, from another site, and for another service: nothing opens.
	tk, _, _ = w.shellTicket(w.dev, se, 0)
	if _, status, err := w.dialShell("", path, tk.Ticket); err == nil || status != 401 {
		t.Errorf("no credentials: %v %d", err, status)
	}
	if _, status, err := w.dialShell(w.dev.Token, path, ""); err == nil || status != 401 {
		t.Errorf("no ticket: %v %d", err, status)
	}
	tk, _, _ = w.shellTicket(w.dev, se, 0)
	if _, status, err := w.dialShell(w.dev.Token, path, tk.Ticket, "Origin", "https://evil.example"); err == nil || status != 403 {
		t.Errorf("another site: %v %d", err, status)
	}
	tk, _, _ = w.shellTicket(w.dev, se, 0)
	if _, status, err := w.dialShell(w.dev.Token, "/api/v1/orgs/acme/service-envs/"+w.serviceEnv("web").ID.String()+"/shell", tk.Ticket); err == nil || status != 403 {
		t.Errorf("another service: %v %d", err, status)
	}
	// A viewer cannot use a ticket even if one reached them: the role is checked again.
	if _, status, err := w.dialShell(w.viewer.Token, path, "st_made-up"); err == nil || status != 403 {
		t.Errorf("a viewer: %v %d", err, status)
	}
	// And the plan is checked again at the door.
	tk, _, _ = w.shellTicket(w.dev, se, 0)
	w.setPlan("free")
	if _, status, err := w.dialShell(w.dev.Token, path, tk.Ticket); err == nil || status != 402 {
		t.Errorf("a plan that changed in between: %v %d", err, status)
	}
}

func randomHex() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

func TestAShellCarriesInputOutputResizesAndTheExitStatusAndKeepsNoRecordOfThem(t *testing.T) {
	w, h, se := shellWorld(t)
	target := w.targetsOf(w.serviceEnv("api").CurrentDeploymentID.UUID)[0]

	tk, _, _ := w.shellTicket(w.dev, se, 0)
	c, status, err := w.dialShell(w.dev.Token, tk.Path, tk.Ticket)
	if err != nil {
		t.Fatalf("%v %d", err, status)
	}
	if c.Subprotocol() != "transform.shell.v1" {
		t.Fatalf("subprotocol %q", c.Subprotocol())
	}
	wsSend(t, c, map[string]any{"type": "start", "command": []string{"bash", "-l"}, "tty": true, "cols": 132, "rows": 43})
	req := h.next()
	st := req.GetExecStart()
	if st.GetApp() != *target.App || strings.Join(st.GetCommand(), " ") != "bash -l" || !st.GetTty() || st.GetCols() != 132 || st.GetRows() != 43 {
		t.Fatalf("%v", req)
	}
	if m := wsText(t, c); m["type"] != "started" {
		t.Fatalf("%v", m)
	}

	// Output, tagged by stream.
	h.Agent.Reply(req.RequestId, &pb.ExecOutput{Stream: pb.LogChunk_STDOUT, Data: []byte(printedMarker + "\r\n")})
	h.Agent.Reply(req.RequestId, &pb.ExecOutput{Stream: pb.LogChunk_STDERR, Data: []byte("warn")})
	var got []string
	for len(got) < 2 {
		f, err := wsRead(t, c)
		if err != nil || !f.binary {
			t.Fatalf("%v %+v", err, f)
		}
		got = append(got, string(f.data[:1])+"|"+string(f.data[1:]))
	}
	if got[0] != "\x01|"+printedMarker+"\r\n" || got[1] != "\x02|warn" {
		t.Fatalf("%q", got)
	}

	// Input, a resize and the end of input, in order.
	ctx := context.Background()
	if err := c.Write(ctx, websocket.MessageBinary, []byte(typedMarker+"\n")); err != nil {
		t.Fatal(err)
	}
	wsSend(t, c, map[string]any{"type": "resize", "cols": 90, "rows": 20})
	wsSend(t, c, map[string]any{"type": "eof"})
	if in := h.next(); string(in.GetExecInput().GetData()) != typedMarker+"\n" || in.GetExecInput().GetTargetRequestId() != req.RequestId {
		t.Fatalf("%v", in)
	}
	if rs := h.next(); rs.GetExecResize().GetCols() != 90 || rs.GetExecResize().GetRows() != 20 {
		t.Fatalf("%v", rs)
	}
	if eof := h.next(); !eof.GetExecInput().GetEof() {
		t.Fatalf("%v", eof)
	}

	h.Agent.Reply(req.RequestId, &pb.CommandResult{Summary: "exited with status 7", Detail: &pb.CommandResult_Exec{Exec: &pb.ExecResult{ExitCode: 7}}})
	if m := wsText(t, c); m["type"] != "exit" || m["code"] != float64(7) {
		t.Fatalf("%v", m)
	}
	if _, err := wsRead(t, c); websocket.CloseStatus(err) != websocket.StatusNormalClosure {
		t.Fatalf("the connection should close normally: %v", err)
	}

	// Opened and closed are recorded with who, which instance and for how long: and nothing else.
	eventually(t, 5*time.Second, "the closing event", func() bool {
		return w.count(`select count(*) from service_events where kind = 'shell.closed'`) == 1
	})
	rows, err := w.app.Store.Pool.Query(ctx, `select kind, actor_kind, actor_id, payload::text from service_events where kind like 'shell.%' order by id`)
	must(t, err)
	defer rows.Close()
	var kinds []string
	for rows.Next() {
		var kind, actor, payload string
		var id *[16]byte
		must(t, rows.Scan(&kind, &actor, &id, &payload))
		kinds = append(kinds, kind)
		if actor != "user" || !strings.Contains(payload, `"instance": 0`) {
			t.Fatalf("%s %s %s", kind, actor, payload)
		}
		if kind == "shell.closed" && (!strings.Contains(payload, `"exit_code": 7`) || !strings.Contains(payload, `"reason": "exited"`) || !strings.Contains(payload, `"seconds"`)) {
			t.Fatalf("%s", payload)
		}
	}
	if strings.Join(kinds, ",") != "shell.opened,shell.closed" {
		t.Fatalf("%v", kinds)
	}
	if n := w.count(`select count(*) from audit_log where action in ('shell.open', 'shell.close') and actor_user_id = $1`, w.dev.ID); n != 2 {
		t.Fatalf("%d audit entries", n)
	}

	// What was typed and printed is in no table and in no log line.
	tables, err := w.app.Store.Pool.Query(ctx, `select table_name from information_schema.tables where table_schema = 'public' and table_type = 'BASE TABLE'`)
	must(t, err)
	var names []string
	for tables.Next() {
		var n string
		must(t, tables.Scan(&n))
		names = append(names, n)
	}
	tables.Close()
	for _, name := range names {
		for _, marker := range []string{typedMarker, printedMarker, tk.Ticket} {
			if n := w.count(`select count(*) from "`+name+`" t where t::text like $1`, "%"+marker+"%"); n != 0 {
				t.Errorf("%q is in %s", marker, name)
			}
		}
	}
	logs := w.app.Logs.String()
	for _, marker := range []string{typedMarker, printedMarker, tk.Ticket} {
		if strings.Contains(logs, marker) {
			t.Errorf("%q is in the logs", marker)
		}
	}
}

func TestAShellEndsWhenThePersonLeavesWhenTheAgentRefusesAndWhenItTimesOut(t *testing.T) {
	w, h, se := shellWorld(t)
	open := func() (*websocket.Conn, *pb.ControlMessage) {
		tk, _, _ := w.shellTicket(w.dev, se, 0)
		c, status, err := w.dialShell(w.dev.Token, tk.Path, tk.Ticket)
		if err != nil {
			t.Fatalf("%v %d", err, status)
		}
		wsSend(t, c, map[string]any{"type": "start", "tty": false, "command": []string{"sleep", "60"}})
		return c, h.next()
	}

	// Leaving kills the command.
	c, req := open()
	_ = wsText(t, c) // started
	_ = c.Close(websocket.StatusNormalClosure, "")
	if m := h.next(); m.GetCancel().GetTargetRequestId() != req.RequestId {
		t.Fatalf("%v", m)
	}
	eventually(t, 5*time.Second, "the closing event", func() bool {
		return w.count(`select count(*) from service_events where kind = 'shell.closed' and payload->>'reason' = 'client_closed'`) == 1
	})

	// The agent refuses.
	c, req = open()
	_ = wsText(t, c)
	h.Agent.Reply(req.RequestId, &pb.CommandError{Code: pb.ErrorCode_INVALID_ARGUMENT, Message: "this app already has 4 shells open; close one first"})
	if m := wsText(t, c); m["type"] != "error" || m["code"] != "invalid_argument" || !strings.Contains(m["message"].(string), "4 shells") {
		t.Fatalf("%v", m)
	}

	// The agent ends an idle one.
	c, req = open()
	_ = wsText(t, c)
	h.Agent.Reply(req.RequestId, &pb.CommandError{Code: pb.ErrorCode_TIMED_OUT, Message: "timed out: nothing was typed or printed for 30 min"})
	if m := wsText(t, c); m["code"] != "timed_out" {
		t.Fatalf("%v", m)
	}
	eventually(t, 5*time.Second, "the closing events", func() bool {
		return w.count(`select count(*) from service_events where kind = 'shell.closed' and payload->>'reason' in ('invalid_argument', 'timed_out')`) == 2
	})

	// A first message that is not a start, or asks for the impossible, opens nothing on the host.
	for _, start := range []any{map[string]any{"type": "resize"}, map[string]any{"type": "start", "command": []string{"a\x00b"}}} {
		tk, _, _ := w.shellTicket(w.dev, se, 0)
		c, _, err := w.dialShell(w.dev.Token, tk.Path, tk.Ticket)
		must(t, err)
		wsSend(t, c, start)
		if m := wsText(t, c); m["type"] != "error" || m["code"] != "bad_start" {
			t.Fatalf("%v", m)
		}
	}
	h.nothing(300 * time.Millisecond)

	// A host that went away between the ticket and the connection is said so.
	tk, _, _ := w.shellTicket(w.dev, se, 0)
	h.disconnect()
	if _, status, err := w.dialShell(w.dev.Token, tk.Path, tk.Ticket); err == nil || status != 409 {
		t.Fatalf("%v %d", err, status)
	}
}
