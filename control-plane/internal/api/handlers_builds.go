package api

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"transform-deploy/control-plane/internal/api/apigen"
	"transform-deploy/control-plane/internal/auth"
	"transform-deploy/control-plane/internal/build"
	"transform-deploy/control-plane/internal/registry"
	"transform-deploy/control-plane/internal/store"
	"transform-deploy/control-plane/internal/store/db"
)

type requestKey struct{}

func (s *Server) toBuild(b db.Build) apigen.Build {
	out := apigen.Build{
		Id: b.ID, ServiceId: b.ServiceID, Status: apigen.BuildStatus(b.Status), Sha: b.Sha, ContentKey: b.ContentKey,
		ImageDigest: b.ImageDigest, ImageSize: b.ImageSize, ArtifactSha256: b.ArtifactSha256, ArtifactSize: b.ArtifactSize,
		Error: b.Error, Attempts: int(b.Attempts), CancelRequested: b.CancelRequestedAt != nil,
		LogBytes: b.LogBytes, LogTruncated: b.LogTruncated, CreatedAt: b.CreatedAt, StartedAt: b.StartedAt, FinishedAt: b.FinishedAt,
	}
	if b.Failure != nil {
		f := apigen.BuildFailure(*b.Failure)
		out.Failure = &f
	}
	if b.ImageDigest != nil && s.Cfg.Registry.Addr != "" {
		ref := s.Cfg.Registry.Addr + "/" + registry.RepoName(b.OrgID, b.ServiceID) + "@" + *b.ImageDigest
		out.Image = &ref
	}
	return out
}

func (s *Server) build(ctx context.Context, org, id uuid.UUID) (db.Build, error) {
	b, err := s.Store.GetBuildForOrg(ctx, db.GetBuildForOrgParams{OrgID: org, ID: id})
	if err != nil {
		if errors.Is(store.NotFound(err), store.ErrNotFound) {
			return b, errNotFound("build_not_found", "no such build")
		}
		return b, err
	}
	return b, nil
}

func (s *Server) ListServiceBuilds(ctx context.Context, req apigen.ListServiceBuildsRequestObject) (apigen.ListServiceBuildsResponseObject, error) {
	a, err := s.requireOrg(ctx, req.Org, auth.RoleViewer)
	if err != nil {
		return nil, err
	}
	limit := pageLimit(req.Params.Limit)
	rows, err := s.Store.ListServiceBuilds(ctx, db.ListServiceBuildsParams{OrgID: a.Org.ID, ServiceID: req.ServiceId, Limit: limit})
	if err != nil {
		return nil, err
	}
	out := apigen.BuildList{Items: make([]apigen.Build, 0, len(rows))}
	for _, b := range rows {
		out.Items = append(out.Items, s.toBuild(b))
	}
	return apigen.ListServiceBuilds200JSONResponse(out), nil
}

func (s *Server) GetBuild(ctx context.Context, req apigen.GetBuildRequestObject) (apigen.GetBuildResponseObject, error) {
	a, err := s.requireOrg(ctx, req.Org, auth.RoleViewer)
	if err != nil {
		return nil, err
	}
	b, err := s.build(ctx, a.Org.ID, req.BuildId)
	if err != nil {
		return nil, err
	}
	return apigen.GetBuild200JSONResponse(s.toBuild(b)), nil
}

func (s *Server) CancelBuild(ctx context.Context, req apigen.CancelBuildRequestObject) (apigen.CancelBuildResponseObject, error) {
	a, err := s.requireOrg(ctx, req.Org, auth.RoleDeveloper)
	if err != nil {
		return nil, err
	}
	var out db.Build
	err = s.Store.WithTx(ctx, func(q *db.Queries) error {
		b, err := q.RequestBuildCancel(ctx, db.RequestBuildCancelParams{OrgID: a.Org.ID, ID: req.BuildId})
		if err != nil {
			if !errors.Is(store.NotFound(err), store.ErrNotFound) {
				return err
			}
			// Either there is no such build, or it already ended.
			cur, gerr := q.GetBuildForOrg(ctx, db.GetBuildForOrgParams{OrgID: a.Org.ID, ID: req.BuildId})
			if gerr != nil {
				if errors.Is(store.NotFound(gerr), store.ErrNotFound) {
					return errNotFound("build_not_found", "no such build")
				}
				return gerr
			}
			return errConflict("build_finished", "the build already "+cur.Status)
		}
		out = b
		return s.audit(ctx, q, a.Org.ID, a.P, "build.cancel", "build", b.ID.String(), map[string]any{"service_id": b.ServiceID.String()})
	})
	if err != nil {
		return nil, err
	}
	return apigen.CancelBuild200JSONResponse(s.toBuild(out)), nil
}

// logStream is the response of GetBuildLogs: it streams from Visit.
type logStream struct {
	s      *Server
	r      *http.Request
	org    uuid.UUID
	build  uuid.UUID
	after  int64
	sse    bool
	follow bool
}

func (s *Server) GetBuildLogs(ctx context.Context, req apigen.GetBuildLogsRequestObject) (apigen.GetBuildLogsResponseObject, error) {
	a, err := s.requireOrg(ctx, req.Org, auth.RoleViewer)
	if err != nil {
		return nil, err
	}
	if _, err := s.build(ctx, a.Org.ID, req.BuildId); err != nil {
		return nil, err
	}
	r, _ := ctx.Value(requestKey{}).(*http.Request)
	if r == nil {
		return nil, errors.New("request is not available")
	}
	ls := &logStream{s: s, r: r, org: a.Org.ID, build: req.BuildId, sse: strings.Contains(r.Header.Get("Accept"), "text/event-stream")}
	if req.Params.After != nil {
		ls.after = *req.Params.After
	}
	if v := r.Header.Get("Last-Event-ID"); v != "" {
		if n, perr := strconv.ParseInt(v, 10, 64); perr == nil && n > ls.after {
			ls.after = n
		}
	}
	ls.follow = ls.sse || (req.Params.Follow != nil && *req.Params.Follow)
	return ls, nil
}

// VisitGetBuildLogsResponse implements apigen.GetBuildLogsResponseObject.
func (l *logStream) VisitGetBuildLogsResponse(w http.ResponseWriter) error {
	h := w.Header()
	if l.sse {
		h.Set("Content-Type", "text/event-stream")
	} else {
		h.Set("Content-Type", "application/x-ndjson")
	}
	h.Set("Cache-Control", "no-store")
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	// The response may be wrapped (metrics, status recording); the controller finds the real writer.
	rc := http.NewResponseController(w)
	flush := func() { _ = rc.Flush() }
	flush()
	bw := bufio.NewWriter(w)
	emit := func(e build.Entry) error {
		b, _ := json.Marshal(e)
		if l.sse {
			if _, err := fmt.Fprintf(bw, "id: %d\nevent: log\ndata: %s\n\n", e.Seq, b); err != nil {
				return err
			}
		} else if _, err := bw.Write(append(b, '\n')); err != nil {
			return err
		}
		return nil
	}
	ctx := l.r.Context()
	deadline := time.Now().Add(2 * time.Hour)
	lastBeat := time.Now()
	for {
		entries, done, err := l.s.readLogs(ctx, l.org, l.build, l.after)
		if err != nil {
			if ctx.Err() == nil {
				l.s.Log.ErrorContext(ctx, "read build log", "build", l.build, "err", err)
			}
			return nil // the stream is already open: end it
		}
		for _, e := range entries {
			if err := emit(e); err != nil {
				return nil
			}
			l.after = e.Seq
		}
		if len(entries) > 0 {
			lastBeat = time.Now()
		}
		if done || !l.follow || time.Now().After(deadline) {
			if l.sse {
				b, _ := json.Marshal(map[string]any{"done": done, "after": l.after})
				_, _ = fmt.Fprintf(bw, "event: end\ndata: %s\n\n", b)
			}
			_ = bw.Flush()
			flush()
			return nil
		}
		if l.sse && time.Since(lastBeat) > 15*time.Second {
			_, _ = bw.WriteString(": keep-alive\n\n")
			lastBeat = time.Now()
		}
		if err := bw.Flush(); err != nil {
			return nil
		}
		flush()
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(700 * time.Millisecond):
		}
	}
}

func finalStatus(st string) bool { return st == "succeeded" || st == "failed" || st == "canceled" }

// readLogs returns the lines after `after` and whether the log is complete (the
// build ended and nothing more will arrive). It reads the database while the
// build runs and the archive afterwards.
func (s *Server) readLogs(ctx context.Context, org, id uuid.UUID, after int64) ([]build.Entry, bool, error) {
	for range 3 {
		b, err := s.Store.GetBuildForOrg(ctx, db.GetBuildForOrgParams{OrgID: org, ID: id})
		if err != nil {
			return nil, false, err
		}
		if b.LogKey != nil {
			if s.Blob == nil {
				return nil, true, errors.New("the log is archived but no object storage is configured")
			}
			rc, err := s.Blob.Get(ctx, *b.LogKey)
			if err != nil {
				return nil, false, err
			}
			defer func() { _ = rc.Close() }()
			var out []build.Entry
			dec := json.NewDecoder(io.LimitReader(rc, 64<<20))
			for dec.More() {
				var e build.Entry
				if err := dec.Decode(&e); err != nil {
					return nil, false, err
				}
				if e.Seq > after {
					out = append(out, e)
				}
				if len(out) >= 5000 {
					return out, false, nil
				}
			}
			return out, true, nil
		}
		rows, err := s.Store.ListBuildLogs(ctx, db.ListBuildLogsParams{BuildID: id, Seq: after, Limit: 1000})
		if err != nil {
			return nil, false, err
		}
		out := make([]build.Entry, 0, len(rows))
		for _, r := range rows {
			out = append(out, build.Entry{Seq: r.Seq, At: r.At, Stream: r.Stream, Line: r.Line})
		}
		if len(out) > 0 {
			return out, false, nil
		}
		if !finalStatus(b.Status) {
			return nil, false, nil
		}
		// Finished with nothing left in the table: either complete, or the worker
		// is moving the log to the archive right now. The finished flag below is
		// only trusted once the log's size has been recorded.
		if b.LogBytes > 0 || b.LogKey == nil && b.FinishedAt != nil && time.Since(*b.FinishedAt) > 30*time.Second {
			return nil, true, nil
		}
		select {
		case <-ctx.Done():
			return nil, false, ctx.Err()
		case <-time.After(300 * time.Millisecond):
		}
	}
	return nil, true, nil
}
