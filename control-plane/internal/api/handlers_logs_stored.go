package api

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"time"

	"github.com/google/uuid"

	"transform-deploy/control-plane/internal/api/apigen"
	"transform-deploy/control-plane/internal/logstore"
	"transform-deploy/control-plane/internal/store"
	"transform-deploy/control-plane/internal/store/db"
)

const (
	defaultStoredPage = 1000
	followEvery       = time.Second
	// followWindow bounds how far back a follower looks for lines it has not seen, so that the
	// database only reads recent partitions.
	followWindow = time.Hour
	maxSearchLen = 200
)

// narrowsLogs reports whether a request asks for something only the store can answer.
func narrowsLogs(p apigen.GetServiceEnvLogsParams) bool {
	return p.Until != nil || p.Q != nil || p.Stream != nil || p.Instance != nil || p.DeploymentId != nil || p.Cursor != nil || p.Limit != nil
}

// wantStoredLogs decides where a request is answered: from the store, or live from the host.
func (s *Server) wantStoredLogs(ctx context.Context, se db.ServiceEnv, p apigen.GetServiceEnvLogsParams) (bool, error) {
	if p.Source != nil && string(*p.Source) == "live" {
		if narrowsLogs(p) {
			return false, errBadRequest("live_logs_cannot_filter", "live logs have no search, range, stream, instance or paging: leave out source=live to read what is stored")
		}
		return false, nil
	}
	explicit := p.Source != nil && string(*p.Source) == "stored"
	if s.Logs == nil {
		if explicit || narrowsLogs(p) {
			return false, errUnavailable("stored logs are not available on this server")
		}
		return false, nil
	}
	if explicit || narrowsLogs(p) {
		return true, nil
	}
	if !se.CurrentDeploymentID.Valid {
		return false, nil
	}
	target, err := s.Store.GetDeploymentTarget(ctx, se.CurrentDeploymentID.UUID)
	if err != nil {
		return false, nil //nolint:nilerr // the live path explains what is missing
	}
	host, err := s.Store.GetHost(ctx, target.HostID)
	if err != nil {
		return false, nil //nolint:nilerr // as above
	}
	return slices.Contains(host.Capabilities, "log_ship"), nil
}

// storedLine is one line of a stored-logs response.
type storedLine struct {
	ID       int64  `json:"id"`
	TS       string `json:"ts"`
	Stream   string `json:"stream"`
	Instance int32  `json:"instance"`
	Data     string `json:"data"`
}

// storedEnd is the last line of a stored-logs response.
type storedEnd struct {
	Done    bool   `json:"done"`
	OK      bool   `json:"ok"`
	Next    string `json:"next,omitempty"`
	Search  string `json:"search,omitempty"`
	Message string `json:"message,omitempty"`
}

type storedLogsResponse struct {
	r      *http.Request
	store  *logstore.Store
	q      logstore.Query
	tail   int
	page   int
	follow bool
	search bool
}

// deploymentWindow is the span of time during which a deployment was the newest of its service.
func (s *Server) deploymentWindow(ctx context.Context, org uuid.UUID, se db.ServiceEnv, id uuid.UUID) (from, to time.Time, err error) {
	d, err := s.deployment(ctx, org, id)
	if err != nil {
		return from, to, err
	}
	if d.ServiceEnvID != se.ID {
		return from, to, errNotFound("deployment_not_found", "no such deployment for this service")
	}
	from = d.CreatedAt
	if d.StartedAt != nil {
		from = *d.StartedAt
	}
	var next *time.Time
	err = s.Store.Pool.QueryRow(ctx, `select min(created_at) from deployments where service_env_id = $1 and created_at > $2`, se.ID, d.CreatedAt).Scan(&next)
	if err != nil && !errors.Is(store.NotFound(err), store.ErrNotFound) {
		return from, to, err
	}
	if next != nil {
		to = *next
	}
	return from, to, nil
}

func (s *Server) storedLogs(ctx context.Context, org uuid.UUID, se db.ServiceEnv, p apigen.GetServiceEnvLogsParams) (apigen.GetServiceEnvLogsResponseObject, error) {
	r, _ := ctx.Value(requestKey{}).(*http.Request)
	if r == nil {
		return nil, errors.New("request is not available")
	}
	if p.Q != nil && len(*p.Q) > maxSearchLen {
		return nil, errBadRequest("search_too_long", "the search text is too long")
	}
	q := logstore.Query{OrgID: org, ServiceEnvID: se.ID}
	if p.Q != nil {
		q.Contains = *p.Q
	}
	if p.Stream != nil {
		st := logstore.Stdout
		if string(*p.Stream) == "stderr" {
			st = logstore.Stderr
		}
		q.Stream = &st
	}
	if p.Instance != nil {
		i := int32(*p.Instance) //nolint:gosec // bounded by the API schema
		q.Instance = &i
	}
	if p.Since != nil {
		q.Since = time.Unix(*p.Since, 0).UTC()
	}
	if p.Until != nil {
		q.Until = time.Unix(*p.Until, 0).UTC()
	}
	if p.DeploymentId != nil {
		from, to, err := s.deploymentWindow(ctx, org, se, *p.DeploymentId)
		if err != nil {
			return nil, err
		}
		if q.Since.Before(from) {
			q.Since = from
		}
		if !to.IsZero() && (q.Until.IsZero() || to.Before(q.Until)) {
			q.Until = to
		}
	}
	// Nobody reads further back than their plan keeps.
	plan, err := s.plans().PlanOf(ctx, org)
	if err != nil {
		return nil, err
	}
	if days := plan.Limits.LogRetentionDays; days > 0 {
		if floor := time.Now().UTC().Add(-time.Duration(days) * 24 * time.Hour); q.Since.Before(floor) {
			q.Since = floor
		}
	}
	if p.Cursor != nil {
		c, err := logstore.ParseCursor(*p.Cursor)
		if err != nil {
			return nil, errBadRequest("bad_cursor", "that cursor is not one this server gave")
		}
		q.After = &c
	}
	tail := defaultLogTail
	switch {
	case p.Tail != nil:
		tail = max(0, min(*p.Tail, maxLogTail))
	case narrowsLogs(p) || p.Since != nil:
		tail = 0
	}
	page := defaultStoredPage
	if p.Limit != nil {
		page = max(1, min(*p.Limit, logstore.MaxQueryLimit))
	}
	return &storedLogsResponse{r: r, store: s.Logs, q: q, tail: tail, page: page, follow: p.Follow != nil && *p.Follow, search: p.Q != nil && *p.Q != ""}, nil
}

// VisitGetServiceEnvLogsResponse implements apigen.GetServiceEnvLogsResponseObject.
func (l *storedLogsResponse) VisitGetServiceEnvLogsResponse(w http.ResponseWriter) error {
	h := w.Header()
	h.Set("Content-Type", "application/x-ndjson")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Accel-Buffering", "no")
	rc := http.NewResponseController(w)
	bw := bufio.NewWriter(w)
	started := false
	emit := func(v any) bool {
		if !started {
			w.WriteHeader(http.StatusOK)
			started = true
		}
		b, _ := json.Marshal(v)
		if _, err := bw.Write(append(b, '\n')); err != nil {
			return false
		}
		return true
	}
	flush := func() bool {
		if bw.Flush() != nil {
			return false
		}
		_ = rc.Flush()
		return true
	}
	ctx := l.r.Context()
	search := ""
	if l.search {
		search = "substring"
	}
	fail := func(err error) error {
		if ctx.Err() != nil {
			return nil
		}
		if !started {
			return err // nothing sent yet: the usual error response
		}
		emit(storedEnd{Done: true, Message: "the log store could not be read"})
		flush()
		return nil
	}
	lines := func(rows []logstore.Line) bool {
		for _, r := range rows {
			if !emit(storedLine{ID: r.ID, TS: r.TS.Format(time.RFC3339Nano), Stream: r.Stream.String(), Instance: r.Instance, Data: r.Text + "\n"}) {
				return false
			}
		}
		return flush()
	}

	// Where a follower picks up: whatever has arrived by now.
	latest, err := l.store.LatestID(ctx, l.q.OrgID, l.q.ServiceEnvID)
	if err != nil {
		return fail(err)
	}
	lastID := latest

	switch {
	case l.tail > 0:
		q := l.q
		q.Newest, q.After, q.Limit = true, nil, l.tail
		rows, err := l.store.Query(ctx, q)
		if err != nil {
			return fail(err)
		}
		if !lines(rows) {
			return nil
		}
		for _, r := range rows {
			lastID = max(lastID, r.ID)
		}
	default:
		q := l.q
		q.Limit = l.page
		for {
			rows, err := l.store.Query(ctx, q)
			if err != nil {
				return fail(err)
			}
			if !lines(rows) {
				return nil
			}
			for _, r := range rows {
				lastID = max(lastID, r.ID)
			}
			if len(rows) < l.page {
				break
			}
			c := logstore.CursorOf(rows[len(rows)-1])
			if !l.follow {
				emit(storedEnd{Done: true, OK: true, Next: c.String(), Search: search})
				flush()
				return nil
			}
			q.After = &c
		}
	}
	if !l.follow {
		emit(storedEnd{Done: true, OK: true, Search: search})
		flush()
		return nil
	}

	deadline := time.NewTimer(maxLogFollow)
	defer deadline.Stop()
	tick := time.NewTicker(followEvery)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-deadline.C:
			emit(storedEnd{Done: true, OK: true, Search: search, Message: "stopped after " + maxLogFollow.String() + "; reconnect to keep following"})
			flush()
			return nil
		case <-tick.C:
		}
		for {
			q := l.q
			q.Newest, q.After, q.AfterID, q.Limit = false, nil, lastID, l.page
			if floor := time.Now().UTC().Add(-followWindow); q.Since.Before(floor) {
				q.Since = floor
			}
			q.Until = l.q.Until
			rows, err := l.store.Query(ctx, q)
			if err != nil {
				return fail(err)
			}
			if len(rows) == 0 {
				break
			}
			if !lines(rows) {
				return nil
			}
			for _, r := range rows {
				lastID = max(lastID, r.ID)
			}
			if len(rows) < l.page {
				break
			}
		}
	}
}
