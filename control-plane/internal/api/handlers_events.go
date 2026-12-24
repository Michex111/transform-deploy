package api

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	openapi_types "github.com/oapi-codegen/runtime/types"

	"transform-deploy/control-plane/internal/api/apigen"
	"transform-deploy/control-plane/internal/auth"
	"transform-deploy/control-plane/internal/store/db"
)

const (
	eventStreamMax       = 2 * time.Hour
	eventStreamBatch     = 200
	eventStreamKeepAlive = 15 * time.Second
	// With a Bus, polling is only the safety net for a lost notification; without one it is the mechanism.
	eventPollWithBus    = 5 * time.Second
	eventPollWithoutBus = 700 * time.Millisecond
)

func toEvent(r db.ServiceEvent) apigen.Event {
	e := apigen.Event{
		Id: r.ID, Kind: apigen.EventKind(r.Kind), ActorKind: apigen.EventActorKind(r.ActorKind),
		CreatedAt: r.CreatedAt, Payload: map[string]any{},
	}
	if r.ProjectID.Valid {
		id := openapi_types.UUID(r.ProjectID.UUID)
		e.ProjectId = &id
	}
	if r.ServiceEnvID.Valid {
		id := openapi_types.UUID(r.ServiceEnvID.UUID)
		e.ServiceEnvId = &id
	}
	if r.ActorID.Valid {
		id := openapi_types.UUID(r.ActorID.UUID)
		e.ActorId = &id
	}
	_ = json.Unmarshal(r.Payload, &e.Payload)
	return e
}

type eventFilter struct {
	org      uuid.UUID
	project  uuid.NullUUID
	env      uuid.NullUUID
	kinds    []string
	actor    uuid.NullUUID
	from, to *time.Time
}

func filterOf(org uuid.UUID, p apigen.ListEventsParams) eventFilter {
	f := eventFilter{org: org, kinds: []string{}}
	if p.Project != nil {
		f.project = uuid.NullUUID{UUID: *p.Project, Valid: true}
	}
	if p.ServiceEnv != nil {
		f.env = uuid.NullUUID{UUID: *p.ServiceEnv, Valid: true}
	}
	if p.Kind != nil {
		for _, k := range *p.Kind {
			f.kinds = append(f.kinds, string(k))
		}
	}
	if p.Actor != nil {
		f.actor = uuid.NullUUID{UUID: *p.Actor, Valid: true}
	}
	f.from, f.to = p.From, p.To
	return f
}

// ListEvents lists the timeline, or follows it when the client asks for an event stream.
func (s *Server) ListEvents(ctx context.Context, req apigen.ListEventsRequestObject) (apigen.ListEventsResponseObject, error) {
	a, err := s.requireOrg(ctx, req.Org, auth.RoleViewer)
	if err != nil {
		return nil, err
	}
	f := filterOf(a.Org.ID, req.Params)
	r, _ := ctx.Value(requestKey{}).(*http.Request)
	if r != nil && strings.Contains(r.Header.Get("Accept"), "text/event-stream") {
		return s.followEvents(ctx, r, f, req.Params.After)
	}

	before, ce := decodeIntCursor(req.Params.Cursor)
	if ce != nil {
		return nil, ce
	}
	limit := pageLimit(req.Params.Limit)
	rows, err := s.Store.ListServiceEvents(ctx, db.ListServiceEventsParams{
		OrgID: f.org, ProjectID: f.project, ServiceEnvID: f.env, Kinds: f.kinds, ActorID: f.actor, FromTime: f.from, ToTime: f.to, Before: before, Lim: limit + 1,
	})
	if err != nil {
		return nil, err
	}
	var next *string
	if len(rows) > int(limit) {
		rows = rows[:limit]
		next = encodeCursor(strconv.FormatInt(rows[limit-1].ID, 10))
	}
	items := make([]apigen.Event, 0, len(rows))
	for _, row := range rows {
		items = append(items, toEvent(row))
	}
	if err := s.nameActors(ctx, items); err != nil {
		return nil, err
	}
	return apigen.ListEvents200JSONResponse{Items: items, NextCursor: next}, nil
}

// eventStream is the response of a followed timeline.
type eventStream struct {
	s     *Server
	r     *http.Request
	f     eventFilter
	after int64
}

// followEvents decides where the stream starts: after the client's last event if it says so,
// otherwise from now.
func (s *Server) followEvents(ctx context.Context, r *http.Request, f eventFilter, after *int64) (apigen.ListEventsResponseObject, error) {
	start := int64(-1)
	if after != nil {
		start = *after
	}
	if v := r.Header.Get("Last-Event-ID"); v != "" {
		if n, err := strconv.ParseInt(v, 10, 64); err == nil && n >= 0 && n > start {
			start = n
		}
	}
	if start < 0 {
		latest, err := s.Store.LatestServiceEventID(ctx, f.org)
		if err != nil {
			return nil, err
		}
		start = latest
	}
	return &eventStream{s: s, r: r, f: f, after: start}, nil
}

// VisitListEventsResponse implements apigen.ListEventsResponseObject.
func (e *eventStream) VisitListEventsResponse(w http.ResponseWriter) error {
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	rc := http.NewResponseController(w)
	bw := bufio.NewWriter(w)
	flush := func() bool {
		if bw.Flush() != nil {
			return false
		}
		_ = rc.Flush() // a response that cannot flush still works, only later
		return true
	}
	// Tell the client the stream is open, and where it starts, before anything else.
	if _, err := fmt.Fprintf(bw, "retry: 3000\n: open after %d\n\n", e.after); err != nil || !flush() {
		return nil
	}

	ctx := e.r.Context()
	poll := eventPollWithoutBus
	var wake <-chan struct{}
	if bus := e.s.Events; bus != nil {
		ch, cancel := bus.Subscribe()
		defer cancel()
		wake, poll = ch, eventPollWithBus
	}
	deadline := time.NewTimer(eventStreamMax)
	defer deadline.Stop()
	tick := time.NewTicker(poll)
	defer tick.Stop()
	lastWrite := time.Now()
	for {
		rows, err := e.s.Store.ListServiceEventsAfter(ctx, db.ListServiceEventsAfterParams{
			OrgID: e.f.org, After: e.after, ProjectID: e.f.project, ServiceEnvID: e.f.env, Kinds: e.f.kinds, Lim: eventStreamBatch,
		})
		if err != nil {
			if ctx.Err() == nil {
				e.s.Log.ErrorContext(ctx, "follow events", "err", err)
			}
			return nil // the stream is already open: end it, and the client reconnects with Last-Event-ID
		}
		for _, row := range rows {
			b, _ := json.Marshal(toEvent(row))
			if _, err := fmt.Fprintf(bw, "id: %d\nevent: event\ndata: %s\n\n", row.ID, b); err != nil {
				return nil
			}
			e.after = row.ID
			lastWrite = time.Now()
		}
		if len(rows) > 0 && !flush() {
			return nil
		}
		if len(rows) == eventStreamBatch {
			continue // more are waiting
		}
		select {
		case <-ctx.Done():
			return nil
		case <-deadline.C:
			b, _ := json.Marshal(map[string]any{"after": e.after})
			_, _ = fmt.Fprintf(bw, "event: end\ndata: %s\n\n", b)
			flush()
			return nil
		case <-wake:
		case <-tick.C:
			if time.Since(lastWrite) > eventStreamKeepAlive {
				if _, err := bw.WriteString(": keep-alive\n\n"); err != nil || !flush() {
					return nil
				}
				lastWrite = time.Now()
			}
		}
	}
}

// userNames looks up display names for the people among ids.
func (s *Server) userNames(ctx context.Context, ids []uuid.UUID) (map[uuid.UUID]string, error) {
	out := map[uuid.UUID]string{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := s.Store.UserNames(ctx, ids)
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		out[r.ID] = r.Name
	}
	return out, nil
}

func (s *Server) nameActors(ctx context.Context, items []apigen.Event) error {
	var ids []uuid.UUID
	for _, e := range items {
		if e.ActorId != nil && e.ActorKind == apigen.EventActorKindUser {
			ids = append(ids, *e.ActorId)
		}
	}
	names, err := s.userNames(ctx, ids)
	if err != nil {
		return err
	}
	for i := range items {
		if items[i].ActorId != nil {
			if n := names[*items[i].ActorId]; n != "" {
				items[i].ActorName = &n
			}
		}
	}
	return nil
}
