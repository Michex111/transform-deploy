package agentgw

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/google/uuid"

	pb "transform-deploy/control-plane/gen/deployer/v1"
)

// A command run for another replica: that replica asks, this one (which holds the host's session)
// opens it and streams what it prints as JSON lines. The first line names the session; input and
// resizes arrive as separate small requests that name it, one at a time and in order.

type peerExecLine struct {
	ID     string      `json:"id,omitempty"`
	Stream *int32      `json:"stream,omitempty"`
	Data   []byte      `json:"data,omitempty"`
	Done   *peerExecDn `json:"done,omitempty"`
}

type peerExecDn struct {
	OK       bool   `json:"ok,omitempty"`
	ExitCode int32  `json:"exit_code,omitempty"`
	Code     string `json:"code,omitempty"`
	Message  string `json:"message,omitempty"`
}

// peerServeExec opens the command here and streams it to the other replica until either side ends.
func (g *Gateway) peerServeExec(w http.ResponseWriter, r *http.Request, req peerRequest) {
	s := g.local(req.HostID)
	if s == nil {
		http.Error(w, "host not connected here", http.StatusNotFound)
		return
	}
	es, err := s.openExec(r.Context(), &pb.ExecStart{App: req.App, Command: req.Command, Tty: req.TTY, Cols: req.Cols, Rows: req.Rows, Env: req.Env, Workdir: req.Workdir})
	if err != nil {
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
		return
	}
	id := uuid.NewString()
	g.mu.Lock()
	g.peerExecs[id] = es
	g.mu.Unlock()
	defer func() {
		g.mu.Lock()
		delete(g.peerExecs, id)
		g.mu.Unlock()
		es.Close()
	}()

	w.Header().Set("Content-Type", "application/x-ndjson")
	w.WriteHeader(http.StatusOK)
	fl, _ := w.(http.Flusher)
	enc := json.NewEncoder(w)
	send := func(l peerExecLine) bool {
		if enc.Encode(l) != nil {
			return false
		}
		if fl != nil {
			fl.Flush()
		}
		return true
	}
	if !send(peerExecLine{ID: id}) {
		return
	}
	for {
		select {
		case ev, ok := <-es.C:
			if !ok {
				return
			}
			var line peerExecLine
			if ev.Output != nil {
				st := int32(ev.Output.GetStream())
				line = peerExecLine{Stream: &st, Data: ev.Output.GetData()}
			} else if ev.Done != nil {
				line = peerExecLine{Done: &peerExecDn{OK: ev.Done.OK, ExitCode: ev.Done.ExitCode, Code: ev.Done.Code, Message: ev.Done.Message}}
			}
			if !send(line) {
				return
			}
		case <-r.Context().Done():
			return // the other replica hung up: the deferred Close kills the command
		}
	}
}

func (g *Gateway) peerExecOf(id string) *ExecSession {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.peerExecs[id]
}

func (g *Gateway) peerExecInput(w http.ResponseWriter, r *http.Request, req peerRequest) {
	es := g.peerExecOf(req.ExecID)
	if es == nil {
		http.Error(w, "no such session", http.StatusNotFound)
		return
	}
	if len(req.Data) > MaxExecInput {
		http.Error(w, "too much input", http.StatusRequestEntityTooLarge)
		return
	}
	if err := es.Input(r.Context(), req.Data, req.EOF); err != nil {
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (g *Gateway) peerExecResize(w http.ResponseWriter, r *http.Request, req peerRequest) {
	es := g.peerExecOf(req.ExecID)
	if es == nil {
		http.Error(w, "no such session", http.StatusNotFound)
		return
	}
	if err := es.Resize(r.Context(), req.Cols, req.Rows); err != nil {
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// peerExecOpen runs the command on the replica that holds the host.
func (g *Gateway) peerExecOpen(ctx context.Context, replica string, hostID uuid.UUID, req *pb.ExecStart) (*ExecSession, error) {
	pctx, cancel := context.WithCancel(ctx)
	hreq, err := g.peerNew(pctx, replica, "/internal/v1/exec", peerRequest{
		HostID: hostID, App: req.GetApp(), Command: req.GetCommand(), TTY: req.GetTty(), Cols: req.GetCols(), Rows: req.GetRows(),
		Env: req.GetEnv(), Workdir: req.GetWorkdir()})
	if err != nil {
		cancel()
		return nil, err
	}
	client := *g.peerHTTP
	client.Timeout = 0
	resp, err := client.Do(hreq) //nolint:bodyclose // closed by the reader goroutine below, or here on every early return
	if err != nil {
		cancel()
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		_ = resp.Body.Close()
		cancel()
		if resp.StatusCode == http.StatusNotFound {
			return nil, ErrHostOffline
		}
		return nil, fmt.Errorf("peer answered %d", resp.StatusCode)
	}
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 0, 64<<10), 4<<20)
	var first peerExecLine
	if !sc.Scan() || json.Unmarshal(sc.Bytes(), &first) != nil || first.ID == "" {
		_ = resp.Body.Close()
		cancel()
		return nil, fmt.Errorf("peer did not open the session")
	}
	execID := first.ID
	ch := make(chan ExecEvent, execBuffer)
	go func() {
		defer close(ch)
		defer resp.Body.Close() //nolint:errcheck // nothing to do about it
		for sc.Scan() {
			var line peerExecLine
			if json.Unmarshal(sc.Bytes(), &line) != nil {
				return
			}
			var ev ExecEvent
			switch {
			case line.Done != nil:
				ev.Done = &ExecDone{OK: line.Done.OK, ExitCode: line.Done.ExitCode, Code: line.Done.Code, Message: line.Done.Message}
			case line.Stream != nil:
				ev.Output = &pb.ExecOutput{Stream: pb.LogChunk_Stream(*line.Stream), Data: line.Data}
			default:
				continue
			}
			select {
			case ch <- ev:
			case <-pctx.Done():
				return
			}
		}
	}()
	post := func(ctx context.Context, path string, body peerRequest) error {
		body.HostID, body.ExecID = hostID, execID
		return g.peerPost(ctx, replica, path, body)
	}
	return &ExecSession{
		C: ch,
		input: func(ctx context.Context, data []byte, eof bool) error {
			return post(ctx, "/internal/v1/exec/input", peerRequest{Data: data, EOF: eof})
		},
		resize: func(ctx context.Context, cols, rows uint32) error {
			return post(ctx, "/internal/v1/exec/resize", peerRequest{Cols: cols, Rows: rows})
		},
		close: cancel,
	}, nil
}
