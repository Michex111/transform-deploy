package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	"golang.org/x/term"

	"transform-deploy/cli/internal/apiclient"
)

const shellSubprotocol = "transform.shell.v1"

// ShellTicket is the right to open one shell connection.
type ShellTicket struct {
	Ticket    string    `json:"ticket"`
	ExpiresAt time.Time `json:"expires_at"`
	Instance  int       `json:"instance"`
	Path      string    `json:"path"`
}

type shellFrame struct {
	Type    string          `json:"type"`
	Code    json.RawMessage `json:"code,omitempty"`
	Message string          `json:"message,omitempty"`
	Command []string        `json:"command,omitempty"`
	TTY     bool            `json:"tty,omitempty"`
	Cols    uint32          `json:"cols,omitempty"`
	Rows    uint32          `json:"rows,omitempty"`
}

// shellCmd opens a shell, or runs one command, in a running instance of a service. The exit status is the
// command's own.
func (e *Env) shellCmd(args []string) int {
	const usage = "usage: transform shell <service> [--env NAME] [--instance N] [-t | -T] [-- command [args...]]"
	var command []string
	for i, a := range args {
		if a == "--" {
			args, command = args[:i], args[i+1:]
			break
		}
	}
	fs := newFlagSet("transform shell", e.Stderr)
	var c common
	c.register(fs)
	env := fs.String("env", "", "the environment")
	instance := fs.Int("instance", 0, "which copy of the service (see transform instances)")
	forceTTY := fs.Bool("t", false, "use a terminal even when standard input or output is not one")
	noTTY := fs.Bool("T", false, "do not use a terminal")
	pos, code, done := parseFlags(fs, args)
	if done {
		return code
	}
	if len(pos) != 1 || *instance < 0 || *instance > 999 || (*forceTTY && *noTTY) {
		_, _ = fmt.Fprintln(e.Stderr, usage)
		return ExitUsage
	}
	ctx, cancel := e.interrupt()
	defer cancel()
	s, se, err := e.openService(ctx, &c, pos[0], *env)
	if err != nil {
		return e.fail(err)
	}
	if se.ServiceType == "static" {
		return e.fail(fmt.Errorf("%s is a static site: there is no process to open a shell in", clean(se.ServiceName)))
	}

	var ticket ShellTicket
	tpath := apiclient.Path("/api/v1/orgs/%s/service-envs/%s/shell-tickets", s.org, se.ID)
	if err := s.api.Do(ctx, http.MethodPost, tpath, map[string]any{"instance": *instance}, &ticket); err != nil {
		return e.fail(err)
	}
	banner := fmt.Sprintf("Connected to %s (%s), instance %d.", clean(se.ServiceName), clean(se.EnvironmentName), ticket.Instance)
	return e.runShell(ctx, s, ticket, command, *forceTTY, *noTTY, banner)
}

// runShell opens the connection a ticket is for and runs a terminal session, or one command, through it. The exit
// status is the command's own. banner is said when a terminal session starts.
func (e *Env) runShell(ctx context.Context, s *session, ticket ShellTicket, command []string, forceTTY, noTTY bool, banner string) int {
	stdin, _ := e.Stdin.(*os.File)
	stdout, _ := e.Stdout.(*os.File)
	stdinTerm := stdin != nil && term.IsTerminal(int(stdin.Fd()))
	stdoutTerm := stdout != nil && term.IsTerminal(int(stdout.Fd()))
	useTTY := (stdinTerm && stdoutTerm) || forceTTY
	if noTTY {
		useTTY = false
	}
	cols, rows := 80, 24
	if stdoutTerm {
		if w, h, err := term.GetSize(int(stdout.Fd())); err == nil && w > 0 && h > 0 {
			cols, rows = w, h
		}
	}

	conn, err := s.api.DialWebSocket(ctx, ticket.Path+"?ticket="+url.QueryEscape(ticket.Ticket), shellSubprotocol)
	if err != nil {
		return e.fail(err)
	}
	conn.SetReadLimit(4 << 20)
	defer func() { _ = conn.CloseNow() }()
	ticket.Ticket = "" // it is spent; nothing below needs it, and nothing prints it

	write := func(m shellFrame) error {
		raw, _ := json.Marshal(m)
		return conn.Write(ctx, websocket.MessageText, raw)
	}
	if err := write(shellFrame{Type: "start", Command: command, TTY: useTTY, Cols: uint32(cols), Rows: uint32(rows)}); err != nil { //nolint:gosec // a terminal's size
		return e.fail(fmt.Errorf("the shell did not open: %w", err))
	}

	var restore func()
	if useTTY && stdinTerm {
		old, err := term.MakeRaw(int(stdin.Fd()))
		if err != nil {
			return e.fail(fmt.Errorf("cannot put the terminal in raw mode: %w", err))
		}
		var once sync.Once
		restore = func() { once.Do(func() { _ = term.Restore(int(stdin.Fd()), old) }) }
		defer restore()
		_, _ = fmt.Fprintf(e.Stderr, "%s Type ~. at the start of a line to disconnect.\r\n", banner)
		watchResize(ctx, func() {
			if w, h, err := term.GetSize(int(stdout.Fd())); err == nil && w > 0 && h > 0 {
				_ = write(shellFrame{Type: "resize", Cols: uint32(w), Rows: uint32(h)}) //nolint:gosec // a terminal's size
			}
		})
	}

	// What is typed goes to the command. Reading standard input cannot be interrupted, so this goroutine
	// is simply left behind when the session ends.
	disconnect := make(chan struct{})
	if e.Stdin != nil {
		go func() {
			var esc Escaper
			buf := make([]byte, 4096)
			for {
				n, err := e.Stdin.Read(buf)
				if n > 0 {
					data := buf[:n]
					if useTTY {
						var off bool
						if data, off = esc.Feed(data); off {
							close(disconnect)
							return
						}
					}
					if len(data) > 0 && conn.Write(ctx, websocket.MessageBinary, data) != nil {
						return
					}
				}
				if err != nil {
					if !useTTY || !stdinTerm {
						_ = write(shellFrame{Type: "eof"})
					}
					return
				}
			}
		}()
	}

	type result struct {
		code int
		err  error
	}
	end := make(chan result, 1)
	go func() {
		for {
			typ, data, err := conn.Read(ctx)
			if err != nil {
				end <- result{err: err}
				return
			}
			if typ == websocket.MessageBinary {
				if len(data) < 2 {
					continue
				}
				w := e.Stdout
				if data[0] == 2 {
					w = e.Stderr
				}
				_, _ = w.Write(data[1:])
				continue
			}
			var m shellFrame
			if json.Unmarshal(data, &m) != nil {
				continue
			}
			switch m.Type {
			case "exit":
				var code int
				_ = json.Unmarshal(m.Code, &code)
				end <- result{code: code}
				return
			case "error":
				end <- result{err: errors.New(shellProblem(m))}
				return
			}
		}
	}()

	select {
	case r := <-end:
		if restore != nil {
			restore()
		}
		if r.err != nil {
			if websocket.CloseStatus(r.err) == websocket.StatusNormalClosure || errors.Is(r.err, io.EOF) {
				return ExitOK
			}
			if ctx.Err() != nil {
				return 130
			}
			return e.fail(r.err)
		}
		return r.code
	case <-disconnect:
		if restore != nil {
			restore()
		}
		_ = conn.Close(websocket.StatusNormalClosure, "")
		_, _ = fmt.Fprintln(e.Stderr, "Disconnected.")
		return ExitOK
	case <-ctx.Done():
		if restore != nil {
			restore()
		}
		_ = conn.Close(websocket.StatusGoingAway, "")
		return 130
	}
}

// shellProblem says in words what an error from the shell connection means.
func shellProblem(m shellFrame) string {
	var code string
	_ = json.Unmarshal(m.Code, &code)
	msg := clean(m.Message)
	switch code {
	case "timed_out":
		return "the shell was closed: " + strings.TrimPrefix(msg, "timed out: ")
	case "disconnected":
		return "the host disconnected"
	case "internal":
		return "the command could not be run in the container: " + msg
	case "":
		return msg
	}
	if msg == "" {
		return code
	}
	return msg
}
