package cli_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"transform-deploy/cli/internal/cli"
	"transform-deploy/cli/tests/support"
)

const (
	ticketsPath = "/api/v1/orgs/acme/service-envs/" + apiProd + "/shell-tickets"
	shellPath   = "/api/v1/orgs/acme/service-envs/" + apiProd + "/shell"
	theTicket   = "st_the-one-time-ticket-value"
)

// shellServer plays the control plane's end of a shell connection: it hands out a ticket and answers the
// connection with a script. It records what the command sent.
type shellServer struct {
	mu     sync.Mutex
	start  map[string]any
	input  []byte
	frames []string // the text frames received after the start
	query  string
	auth   string
	proto  string
}

func (s *shellServer) setup(cp *support.ControlPlane, script func(ctx context.Context, c *websocket.Conn)) {
	cp.JSON("POST "+ticketsPath, 201, map[string]any{
		"ticket": theTicket, "expires_at": time.Now().Add(30 * time.Second).UTC().Format(time.RFC3339), "instance": 0, "path": shellPath,
	})
	cp.Mux.HandleFunc("GET "+shellPath, func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		s.query, s.auth = r.URL.RawQuery, r.Header.Get("Authorization")
		s.mu.Unlock()
		c, err := websocket.Accept(w, r, &websocket.AcceptOptions{Subprotocols: []string{"transform.shell.v1"}})
		if err != nil {
			return
		}
		defer func() { _ = c.CloseNow() }()
		s.mu.Lock()
		s.proto = c.Subprotocol()
		s.mu.Unlock()
		ctx := r.Context()
		_, first, err := c.Read(ctx)
		if err != nil {
			return
		}
		s.mu.Lock()
		s.start = nil
		_ = json.Unmarshal(first, &s.start)
		s.mu.Unlock()
		text(ctx, c, `{"type":"started"}`)
		go func() { // what the command sends meanwhile
			for {
				typ, data, err := c.Read(ctx)
				if err != nil {
					return
				}
				s.mu.Lock()
				if typ == websocket.MessageBinary {
					s.input = append(s.input, data...)
				} else {
					s.frames = append(s.frames, string(data))
				}
				s.mu.Unlock()
			}
		}()
		script(ctx, c)
	})
}

func text(ctx context.Context, c *websocket.Conn, s string) {
	_ = c.Write(ctx, websocket.MessageText, []byte(s))
}

func out(ctx context.Context, c *websocket.Conn, stream byte, s string) {
	_ = c.Write(ctx, websocket.MessageBinary, append([]byte{stream}, s...))
}

func (s *shellServer) seen() (start map[string]any, input string, frames []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.start, string(s.input), append([]string(nil), s.frames...)
}

func TestShellRunsACommandAndReturnsItsOutputAndStatus(t *testing.T) {
	r, cp := shop(t)
	var srv shellServer
	srv.setup(cp, func(ctx context.Context, c *websocket.Conn) {
		out(ctx, c, 1, "hi there\n")
		out(ctx, c, 2, "a warning\n")
		text(ctx, c, `{"type":"exit","code":3}`)
		time.Sleep(50 * time.Millisecond)
		_ = c.Close(websocket.StatusNormalClosure, "")
	})
	_, _, _ = r.Run("link")
	code, stdout, stderr := r.Run("shell", "api", "--instance", "2", "--", "echo", "hi", "there")
	if code != 3 || stdout != "hi there\n" || !strings.Contains(stderr, "a warning") {
		t.Fatalf("%d %q %q", code, stdout, stderr)
	}
	start, _, _ := srv.seen()
	if start["type"] != "start" || strings.Join(toStrings(start["command"]), " ") != "echo hi there" || start["tty"] == true {
		t.Fatalf("%v", start)
	}
	if body := cp.Requests("POST", ticketsPath)[0].Body; !strings.Contains(body, `"instance":2`) {
		t.Fatalf("the instance was not asked for: %s", body)
	}
	if srv.proto != "transform.shell.v1" || srv.auth != "Bearer tr_key" || srv.query != "ticket="+theTicket {
		t.Fatalf("%q %q %q", srv.proto, srv.auth, srv.query)
	}
	// The ticket is a credential for 30 seconds: it never reaches what the person sees.
	if strings.Contains(stdout+stderr, theTicket) {
		t.Fatal("the ticket was printed")
	}
}

func toStrings(v any) []string {
	var out []string
	for _, x := range v.([]any) {
		out = append(out, x.(string))
	}
	return out
}

func TestShellSendsWhatIsPipedInAndThenEndOfInput(t *testing.T) {
	r, cp := shop(t)
	var srv shellServer
	srv.setup(cp, func(ctx context.Context, c *websocket.Conn) {
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			if _, in, frames := srv.seen(); in == "line one\nline two\n" && len(frames) > 0 {
				break
			}
			time.Sleep(20 * time.Millisecond)
		}
		text(ctx, c, `{"type":"exit","code":0}`)
		time.Sleep(50 * time.Millisecond)
	})
	_, _, _ = r.Run("link")
	r.Stdin("line one\nline two\n")
	code, _, stderr := r.Run("shell", "api", "--", "cat")
	if code != 0 {
		t.Fatalf("%d %s", code, stderr)
	}
	_, in, frames := srv.seen()
	if in != "line one\nline two\n" || len(frames) != 1 || frames[0] != `{"type":"eof"}` {
		t.Fatalf("%q %v", in, frames)
	}
}

func TestShellAsksForATerminalOnlyWhenToldOrWhenThereIsOne(t *testing.T) {
	r, cp := shop(t)
	var srv shellServer
	srv.setup(cp, func(ctx context.Context, c *websocket.Conn) {
		text(ctx, c, `{"type":"exit","code":0}`)
		time.Sleep(50 * time.Millisecond)
	})
	_, _, _ = r.Run("link")
	if code, _, e := r.Run("shell", "api", "-t"); code != 0 {
		t.Fatalf("%d %s", code, e)
	}
	if start, _, _ := srv.seen(); start["tty"] != true || start["cols"] == nil {
		t.Fatalf("a terminal was asked for: %v", start)
	}
	if code, _, e := r.Run("shell", "api"); code != 0 {
		t.Fatalf("%d %s", code, e)
	}
	if start, _, _ := srv.seen(); start["tty"] == true {
		t.Fatalf("without a terminal there is none: %v", start)
	}
	if code, _, _ := r.Run("shell", "api", "-t", "-T"); code != 2 {
		t.Fatalf("-t and -T together: %d", code)
	}
}

func TestShellSaysWhyItWasClosedAndWhatIsRefused(t *testing.T) {
	r, cp := shop(t)
	var srv shellServer
	srv.setup(cp, func(ctx context.Context, c *websocket.Conn) {
		text(ctx, c, `{"type":"error","code":"timed_out","message":"timed out: nothing was typed or printed for 30 min"}`)
		time.Sleep(50 * time.Millisecond)
	})
	_, _, _ = r.Run("link")
	code, _, stderr := r.Run("shell", "api")
	if code != 1 || !strings.Contains(stderr, "the shell was closed: nothing was typed or printed for 30 min") {
		t.Fatalf("%d %s", code, stderr)
	}

	for name, args := range map[string][]string{"no service": {"shell"}, "two services": {"shell", "api", "web"}, "a negative instance": {"shell", "api", "--instance", "-1"}} {
		if code, _, _ := r.Run(args...); code != 2 {
			t.Errorf("%s: %d", name, code)
		}
	}
	code, _, stderr = r.Run("shell", "web")
	if code != 1 || !strings.Contains(stderr, "static site") {
		t.Fatalf("%d %s", code, stderr)
	}
}

func TestShellNamesThePlanThatAllowsIt(t *testing.T) {
	r, cp := shop(t)
	cp.Mux.HandleFunc("POST "+ticketsPath, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/problem+json")
		w.WriteHeader(402)
		_, _ = w.Write([]byte(`{"title":"Plan upgrade required","detail":"shell is not part of the free plan; the starter plan includes it","code":"plan_required","feature":"shell","required_plan":"starter"}`))
	})
	_, _, _ = r.Run("link")
	code, _, stderr := r.Run("shell", "api")
	if code != 1 || !strings.Contains(stderr, "the starter plan includes it") || !strings.Contains(stderr, "transform plan --all") {
		t.Fatalf("%d %s", code, stderr)
	}
}

func TestTheEscapeSequenceEndsASessionOnlyAtTheStartOfALine(t *testing.T) {
	type step struct {
		in   string
		out  string
		stop bool
	}
	for name, steps := range map[string][]step{
		"at the very start":                {{in: "~.", stop: true}},
		"after a newline":                  {{in: "ls\r~.", out: "ls\r", stop: true}},
		"in the middle of text":            {{in: "echo ~.\r", out: "echo ~.\r"}},
		"doubled":                          {{in: "~~", out: "~"}, {in: "x~.", out: "x~."}},
		"split across reads":               {{in: "ls\n~", out: "ls\n"}, {in: ".", stop: true}},
		"a tilde and a letter":             {{in: "~a", out: "~a"}},
		"tilde at line start then newline": {{in: "~\r~.", out: "~\r", stop: true}},
	} {
		var e cli.Escaper
		for i, s := range steps {
			out, stop := e.Feed([]byte(s.in))
			if string(out) != s.out || stop != s.stop {
				t.Errorf("%s step %d: got %q %v, want %q %v", name, i, out, stop, s.out, s.stop)
			}
		}
	}
}

func TestEventsDescribeWhoOpenedAShellAndHowItEnded(t *testing.T) {
	r, cp := shop(t)
	cp.JSON("GET /api/v1/orgs/acme/events", 200, map[string]any{"items": []any{
		ev(2, "shell.closed", apiProd, time.Minute, map[string]any{"instance": float64(1), "seconds": float64(95), "reason": "client_closed"}),
		ev(1, "shell.closed", apiProd, time.Hour, map[string]any{"instance": float64(0), "seconds": float64(3), "reason": "exited", "exit_code": float64(7)}),
		ev(0, "shell.opened", apiProd, 2*time.Hour, map[string]any{"instance": float64(0)}),
	}})
	_, _, _ = r.Run("link")
	code, out, _ := r.Run("events")
	if code != 0 {
		t.Fatal(out)
	}
	mustContain(t, "events", out, "a shell was opened in instance 0",
		"the shell in instance 0 ended after 3 s (exited), exit status 7",
		"the shell in instance 1 ended after 95 s (client closed)")
}
