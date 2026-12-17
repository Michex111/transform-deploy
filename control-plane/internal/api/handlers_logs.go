package api

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	pb "transform-deploy/control-plane/gen/deployer/v1"
	"transform-deploy/control-plane/internal/agentgw"
	"transform-deploy/control-plane/internal/api/apigen"
	"transform-deploy/control-plane/internal/auth"
	"transform-deploy/control-plane/internal/store"
)

const (
	defaultLogTail = 100
	maxLogTail     = 5000
	maxLogFollow   = 2 * time.Hour
)

// runtimeLogs is the response of GetServiceEnvLogs: it streams from Visit.
type runtimeLogs struct {
	r      *http.Request
	stream *agentgw.LogStream
}

// GetServiceEnvLogs streams what the service's container wrote: from the store when its host ships logs
// (history, search, ranges), otherwise read live from the host's agent, where a host that is not
// connected cannot be read, and says so.
func (s *Server) GetServiceEnvLogs(ctx context.Context, req apigen.GetServiceEnvLogsRequestObject) (apigen.GetServiceEnvLogsResponseObject, error) {
	a, err := s.requireOrg(ctx, req.Org, auth.RoleViewer)
	if err != nil {
		return nil, err
	}
	se, err := s.serviceEnv(ctx, a.Org.ID, req.ServiceEnvId)
	if err != nil {
		return nil, err
	}
	stored, err := s.wantStoredLogs(ctx, se, req.Params)
	if err != nil {
		return nil, err
	}
	if stored {
		return s.storedLogs(ctx, a.Org.ID, se, req.Params)
	}
	if s.Gateway == nil {
		return nil, errUnavailable("the agent gateway is not configured, so logs cannot be read")
	}
	if !se.CurrentDeploymentID.Valid {
		return nil, errConflict("not_deployed", "this service environment has not been deployed yet")
	}
	dep, err := s.deployment(ctx, a.Org.ID, se.CurrentDeploymentID.UUID)
	if err != nil {
		return nil, err
	}
	if dep.ServiceType == "static" {
		return nil, errConflict("no_logs", "a static site has no process to read logs from")
	}
	target, err := s.Store.GetDeploymentTarget(ctx, dep.ID)
	if err != nil {
		if errors.Is(store.NotFound(err), store.ErrNotFound) {
			return nil, errConflict("not_deployed", "this service environment has not been deployed yet")
		}
		return nil, err
	}
	r, _ := ctx.Value(requestKey{}).(*http.Request)
	if r == nil {
		return nil, errors.New("request is not available")
	}
	tail := uint32(defaultLogTail)
	if req.Params.Tail != nil {
		tail = uint32(max(0, min(*req.Params.Tail, maxLogTail))) //nolint:gosec // clamped
	}
	if target.App == nil || *target.App == "" {
		return nil, errConflict("no_logs", "this deployment has no container to read logs from")
	}
	cmd := &pb.StreamLogs{App: *target.App, Follow: req.Params.Follow != nil && *req.Params.Follow, Tail: tail}
	if req.Params.Since != nil {
		cmd.SinceUnix = *req.Params.Since
	}
	ls, err := s.Gateway.OpenLogs(ctx, target.HostID, cmd)
	switch {
	case errors.Is(err, agentgw.ErrHostOffline):
		return nil, errConflict("host_offline", "the host this service runs on is not connected right now")
	case err != nil:
		return nil, err
	}
	return &runtimeLogs{r: r, stream: ls}, nil
}

// logLine is one line of the response.
type logLine struct {
	TS     string `json:"ts,omitempty"`
	Stream string `json:"stream,omitempty"`
	Data   string `json:"data,omitempty"`
	// The last line, when the agent ended the stream.
	Done    bool   `json:"done,omitempty"`
	OK      bool   `json:"ok,omitempty"`
	Code    string `json:"code,omitempty"`
	Message string `json:"message,omitempty"`
}

// VisitGetServiceEnvLogsResponse implements apigen.GetServiceEnvLogsResponseObject.
func (l *runtimeLogs) VisitGetServiceEnvLogsResponse(w http.ResponseWriter) error {
	defer l.stream.Close()
	h := w.Header()
	h.Set("Content-Type", "application/x-ndjson")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	rc := http.NewResponseController(w)
	bw := bufio.NewWriter(w)
	write := func(v logLine) bool {
		b, _ := json.Marshal(v)
		if _, err := bw.Write(append(b, '\n')); err != nil {
			return false
		}
		if bw.Flush() != nil {
			return false
		}
		_ = rc.Flush() // a response that cannot flush still works, only later
		return true
	}
	ctx := l.r.Context()
	timeout := time.NewTimer(maxLogFollow)
	defer timeout.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-timeout.C:
			write(logLine{Done: true, OK: true, Message: "stopped after " + maxLogFollow.String() + "; reconnect to keep following"})
			return nil
		case ev, ok := <-l.stream.C:
			if !ok {
				return nil
			}
			switch {
			case ev.Chunk != nil:
				data := strings.ToValidUTF8(string(ev.Chunk.Data), "\uFFFD")
				stream := "stdout"
				if ev.Chunk.Stream == pb.LogChunk_STDERR {
					stream = "stderr"
				}
				line := logLine{Stream: stream, Data: data}
				if ev.Chunk.TsUnixNanos > 0 {
					line.TS = time.Unix(0, ev.Chunk.TsUnixNanos).UTC().Format(time.RFC3339Nano)
				}
				if !write(line) {
					return nil
				}
			case ev.Done != nil:
				write(logLine{Done: true, OK: ev.Done.OK, Code: ev.Done.Code, Message: ev.Done.Message})
				return nil
			}
		}
	}
}
