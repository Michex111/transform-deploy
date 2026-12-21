package agentgw

import (
	"bufio"
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"

	pb "transform-deploy/control-plane/gen/deployer/v1"
)

// The peer API lets replicas reach each other's sessions. It carries no user
// data except log lines, is authenticated by a shared bearer token, and should
// listen on a private network (use an https PeerAdvertise URL if that network
// is not trusted).

type peerRequest struct {
	HostID    uuid.UUID `json:"host_id"`
	RequestID string    `json:"request_id,omitempty"`
	App       string    `json:"app,omitempty"`
	Follow    bool      `json:"follow,omitempty"`
	Tail      uint32    `json:"tail,omitempty"`
	Since     int64     `json:"since_unix,omitempty"`

	// exec: the command to run, then the id of the session this replica holds, and what to feed it.
	Command []string `json:"command,omitempty"`
	TTY     bool     `json:"tty,omitempty"`
	Cols    uint32   `json:"cols,omitempty"`
	Rows    uint32   `json:"rows,omitempty"`
	Env     []string `json:"env,omitempty"`
	Workdir string   `json:"workdir,omitempty"`
	ExecID  string   `json:"exec_id,omitempty"`
	Data    []byte   `json:"data,omitempty"`
	EOF     bool     `json:"eof,omitempty"`
}

type peerLine struct {
	Stream *int32   `json:"stream,omitempty"`
	Data   []byte   `json:"data,omitempty"` // base64 in JSON
	TS     int64    `json:"ts,omitempty"`
	Done   *LogDone `json:"done,omitempty"`
}

func (g *Gateway) isPeer(addr string) bool {
	return addr != "" && addr != g.replicaAddr() && (strings.HasPrefix(addr, "http://") || strings.HasPrefix(addr, "https://"))
}

func (g *Gateway) startPeer(ctx context.Context) error {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /internal/v1/wake", g.peerAuth(func(w http.ResponseWriter, r *http.Request, req peerRequest) {
		if s := g.local(req.HostID); s != nil {
			s.poke()
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	mux.HandleFunc("POST /internal/v1/kick", g.peerAuth(func(w http.ResponseWriter, r *http.Request, req peerRequest) {
		if s := g.local(req.HostID); s != nil {
			s.cancel(errKicked)
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	mux.HandleFunc("POST /internal/v1/cancel", g.peerAuth(func(w http.ResponseWriter, r *http.Request, req peerRequest) {
		s := g.local(req.HostID)
		if s == nil {
			http.Error(w, "host not connected here", http.StatusNotFound)
			return
		}
		err := s.sendDirect(r.Context(), &pb.ControlMessage{
			RequestId: "x-" + uuid.NewString(),
			Payload:   &pb.ControlMessage_Cancel{Cancel: &pb.Cancel{TargetRequestId: req.RequestID}},
		})
		if err != nil {
			http.Error(w, "unavailable", http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	mux.HandleFunc("POST /internal/v1/logs", g.peerAuth(g.peerServeLogs))
	mux.HandleFunc("POST /internal/v1/exec", g.peerAuthLimit(4<<10, g.peerServeExec))
	mux.HandleFunc("POST /internal/v1/exec/input", g.peerAuthLimit(256<<10, g.peerExecInput))
	mux.HandleFunc("POST /internal/v1/exec/resize", g.peerAuthLimit(4<<10, g.peerExecResize))

	ln, err := (&net.ListenConfig{}).Listen(ctx, "tcp", g.Cfg.PeerAddr)
	if err != nil {
		return fmt.Errorf("peer listen: %w", err)
	}
	g.peerSrv = &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second, MaxHeaderBytes: 16 << 10}
	g.PeerAddrBound = ln.Addr().String()
	g.wg.Add(1)
	go func() {
		defer g.wg.Done()
		if err := g.peerSrv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			g.Log.ErrorContext(ctx, "agent gateway: peer api stopped", "err", err)
		}
	}()
	return nil
}

// peerAuth checks the bearer token and decodes the (small) request.
func (g *Gateway) peerAuth(h func(http.ResponseWriter, *http.Request, peerRequest)) http.HandlerFunc {
	return g.peerAuthLimit(4<<10, h)
}

// peerAuthLimit is peerAuth for a request that may be larger than a few lines.
func (g *Gateway) peerAuthLimit(limit int64, h func(http.ResponseWriter, *http.Request, peerRequest)) http.HandlerFunc {
	want := []byte("Bearer " + g.Cfg.PeerToken)
	return func(w http.ResponseWriter, r *http.Request) {
		if subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), want) != 1 {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		var req peerRequest
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, limit)).Decode(&req); err != nil {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		h(w, r, req)
	}
}

func (g *Gateway) peerNew(ctx context.Context, replica, path string, body peerRequest) (*http.Request, error) {
	raw, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, replica+path, bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+g.Cfg.PeerToken)
	req.Header.Set("Content-Type", "application/json")
	return req, nil
}

func (g *Gateway) peerPost(ctx context.Context, replica, path string, body peerRequest) error {
	if !g.isPeer(replica) {
		return errors.New("no peer address")
	}
	req, err := g.peerNew(ctx, replica, path, body)
	if err != nil {
		return err
	}
	resp, err := g.peerHTTP.Do(req)
	if err != nil {
		return err
	}
	_ = resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("peer answered %d", resp.StatusCode)
	}
	return nil
}

func (g *Gateway) peerCancel(ctx context.Context, hostID uuid.UUID, requestID string) error {
	row, err := g.Store.GetAgentSession(ctx, hostID)
	if err != nil {
		return ErrHostOffline
	}
	return g.peerPost(ctx, row.ReplicaAddr, "/internal/v1/cancel", peerRequest{HostID: hostID, RequestID: requestID})
}

// peerServeLogs streams a local log stream to another replica as JSON lines.
func (g *Gateway) peerServeLogs(w http.ResponseWriter, r *http.Request, req peerRequest) {
	s := g.local(req.HostID)
	if s == nil {
		http.Error(w, "host not connected here", http.StatusNotFound)
		return
	}
	ls, err := s.openLogs(r.Context(), &pb.StreamLogs{App: req.App, Follow: req.Follow, Tail: req.Tail, SinceUnix: req.Since})
	if err != nil {
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
		return
	}
	defer ls.Close()
	w.Header().Set("Content-Type", "application/x-ndjson")
	w.WriteHeader(http.StatusOK)
	fl, _ := w.(http.Flusher)
	if fl != nil {
		fl.Flush() // the caller is waiting for the headers, not for the first log line
	}
	enc := json.NewEncoder(w)
	for {
		var ev LogEvent
		select {
		case e, ok := <-ls.C:
			if !ok {
				return
			}
			ev = e
		case <-r.Context().Done():
			return // the other replica hung up: the deferred Close cancels the stream on the agent
		}
		var line peerLine
		if ev.Chunk != nil {
			st := int32(ev.Chunk.GetStream())
			line = peerLine{Stream: &st, Data: ev.Chunk.GetData(), TS: ev.Chunk.GetTsUnixNanos()}
		} else {
			line = peerLine{Done: ev.Done}
		}
		if enc.Encode(line) != nil {
			return
		}
		if fl != nil {
			fl.Flush()
		}
	}
}

func (g *Gateway) peerLogs(ctx context.Context, replica string, hostID uuid.UUID, req *pb.StreamLogs) (*LogStream, error) {
	pctx, cancel := context.WithCancel(ctx)
	hreq, err := g.peerNew(pctx, replica, "/internal/v1/logs", peerRequest{
		HostID: hostID, App: req.GetApp(), Follow: req.GetFollow(), Tail: req.GetTail(), Since: req.GetSinceUnix()})
	if err != nil {
		cancel()
		return nil, err
	}
	// No overall timeout: a followed stream lives as long as its reader.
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
	ch := make(chan LogEvent, logBuffer)
	go func() {
		defer close(ch)
		defer resp.Body.Close() //nolint:errcheck // nothing to do about it
		sc := bufio.NewScanner(resp.Body)
		sc.Buffer(make([]byte, 0, 64<<10), 4<<20)
		for sc.Scan() {
			var line peerLine
			if json.Unmarshal(sc.Bytes(), &line) != nil {
				return
			}
			var ev LogEvent
			if line.Done != nil {
				ev.Done = line.Done
			} else {
				st := pb.LogChunk_Stream(0)
				if line.Stream != nil {
					st = pb.LogChunk_Stream(*line.Stream)
				}
				ev.Chunk = &pb.LogChunk{Stream: st, Data: line.Data, TsUnixNanos: line.TS}
			}
			select {
			case ch <- ev:
			case <-pctx.Done():
				return
			}
		}
	}()
	return &LogStream{C: ch, close: cancel}, nil
}
