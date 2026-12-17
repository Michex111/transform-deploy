package api_test

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"transform-deploy/control-plane/internal/events"
)

// eventWorld is the two-organization world with one service environment in each.
type eventWorld struct {
	*world
	alphaOrg, bravoOrg uuid.UUID
	alphaEnv, bravoEnv uuid.UUID
	alphaProj, bravoPr uuid.UUID
}

func newEventWorld(t *testing.T) *eventWorld {
	t.Helper()
	w := newWorld(t)
	ew := &eventWorld{world: w, alphaProj: w.alphaProject, bravoPr: w.bravoProject}
	ctx := context.Background()
	for slug, dst := range map[string]*[2]uuid.UUID{"alpha": {}, "bravo": {}} {
		var org, env uuid.UUID
		err := w.app.Store.Pool.QueryRow(ctx, `
			insert into service_envs (org_id, project_id, service_id, environment_id)
			select s.org_id, s.project_id, s.id, e.id from services s
			join environments e on e.project_id = s.project_id
			join orgs o on o.id = s.org_id where o.slug = $1
			returning org_id, id`, slug).Scan(&org, &env)
		if err != nil {
			t.Fatal(err)
		}
		dst[0], dst[1] = org, env
		if slug == "alpha" {
			ew.alphaOrg, ew.alphaEnv = org, env
		} else {
			ew.bravoOrg, ew.bravoEnv = org, env
		}
	}
	return ew
}

func (w *eventWorld) record(t *testing.T, org, env uuid.UUID, kind events.Kind, payload map[string]any) int64 {
	t.Helper()
	id, err := events.Record(context.Background(), w.app.Store.Queries, events.Event{
		OrgID: org, ServiceEnvID: env, Kind: kind, Actor: events.System, Payload: payload,
	})
	if err != nil {
		t.Fatal(err)
	}
	return id
}

type eventItem struct {
	ID           int64          `json:"id"`
	Kind         string         `json:"kind"`
	ProjectID    *uuid.UUID     `json:"project_id"`
	ServiceEnvID *uuid.UUID     `json:"service_env_id"`
	ActorKind    string         `json:"actor_kind"`
	Payload      map[string]any `json:"payload"`
}

type eventPage struct {
	Items      []eventItem `json:"items"`
	NextCursor *string     `json:"next_cursor"`
}

func (w *eventWorld) list(t *testing.T, a *actor, query string) eventPage {
	t.Helper()
	r := a.Do("GET", "/api/v1/orgs/alpha/events"+query, nil)
	if r.Status != 200 {
		t.Fatalf("GET events%s: %d %s", query, r.Status, r.Body)
	}
	var p eventPage
	r.JSON(&p)
	return p
}

func TestEventsAreListedNewestFirstWithFiltersAndPaging(t *testing.T) {
	w := newEventWorld(t)
	var ids []int64
	for i, k := range []events.Kind{events.DeployStarted, events.DeployFailed, events.DeployStarted, events.DeploySucceeded, events.DeployFailed} {
		ids = append(ids, w.record(t, w.alphaOrg, w.alphaEnv, k, map[string]any{"n": i}))
	}
	w.record(t, w.bravoOrg, w.bravoEnv, events.DeployFailed, map[string]any{"secret": "bravo's business"})

	all := w.list(t, w.viewer, "")
	if len(all.Items) != 5 {
		t.Fatalf("alpha sees %d events", len(all.Items))
	}
	for i, e := range all.Items {
		if e.ID != ids[len(ids)-1-i] {
			t.Errorf("position %d: id %d, want %d (newest first)", i, e.ID, ids[len(ids)-1-i])
		}
		if e.ServiceEnvID == nil || *e.ServiceEnvID != w.alphaEnv || e.ProjectID == nil || *e.ProjectID != w.alphaProj {
			t.Errorf("event %d does not point at alpha's environment and project: %+v", e.ID, e)
		}
		if e.ActorKind != "system" {
			t.Errorf("actor %q", e.ActorKind)
		}
	}
	if strings.Contains(fmt.Sprint(all), "bravo's business") {
		t.Fatal("another organization's event is visible")
	}

	// Paging walks the whole list once, with no repeats and no gaps.
	var seen []int64
	q := "?limit=2"
	for pages := 0; ; pages++ {
		if pages > 5 {
			t.Fatal("paging does not end")
		}
		p := w.list(t, w.viewer, q)
		for _, e := range p.Items {
			seen = append(seen, e.ID)
		}
		if p.NextCursor == nil {
			break
		}
		q = "?limit=2&cursor=" + *p.NextCursor
	}
	if len(seen) != 5 {
		t.Fatalf("paged through %v", seen)
	}
	for i := 1; i < len(seen); i++ {
		if seen[i] >= seen[i-1] {
			t.Fatalf("pages are not strictly descending: %v", seen)
		}
	}

	// Filters.
	if p := w.list(t, w.viewer, "?kind=deploy.failed"); len(p.Items) != 2 {
		t.Errorf("kind filter: %d", len(p.Items))
	}
	if p := w.list(t, w.viewer, "?kind=deploy.failed&kind=deploy.succeeded"); len(p.Items) != 3 {
		t.Errorf("two kinds: %d", len(p.Items))
	}
	if p := w.list(t, w.viewer, "?service_env="+w.alphaEnv.String()); len(p.Items) != 5 {
		t.Errorf("service_env filter: %d", len(p.Items))
	}
	if p := w.list(t, w.viewer, "?project="+w.alphaProj.String()); len(p.Items) != 5 {
		t.Errorf("project filter: %d", len(p.Items))
	}
	// Naming another organization's ids finds nothing instead of finding their events.
	if p := w.list(t, w.viewer, "?service_env="+w.bravoEnv.String()); len(p.Items) != 0 {
		t.Errorf("alpha reads bravo's environment through a filter: %+v", p.Items)
	}
	if p := w.list(t, w.viewer, "?project="+w.bravoPr.String()); len(p.Items) != 0 {
		t.Errorf("alpha reads bravo's project through a filter: %+v", p.Items)
	}
	if r := w.viewer.Do("GET", "/api/v1/orgs/alpha/events?kind=not.a.kind", nil); r.Status != 400 {
		t.Errorf("unknown kind: %d", r.Status)
	}
	if r := w.viewer.Do("GET", "/api/v1/orgs/alpha/events?cursor=!!!", nil); r.Status != 400 {
		t.Errorf("bad cursor: %d", r.Status)
	}
}

func TestEventsAreOnlyForMembers(t *testing.T) {
	w := newEventWorld(t)
	w.record(t, w.alphaOrg, w.alphaEnv, events.DeployStarted, nil)
	for name, c := range map[string]*actor{"owner": w.owner, "admin": w.admin, "developer": w.dev, "viewer": w.viewer} {
		if r := c.Do("GET", "/api/v1/orgs/alpha/events", nil); r.Status != 200 {
			t.Errorf("%s: %d", name, r.Status)
		}
	}
	missing := w.outsider.Do("GET", "/api/v1/orgs/nosuchorg/events", nil)
	for name, c := range map[string]*actor{"outsider": w.outsider, "other organization's owner": w.otherOwner} {
		r := c.Do("GET", "/api/v1/orgs/alpha/events", nil)
		if r.Status != 404 || r.Status != missing.Status {
			t.Errorf("%s: %d %s", name, r.Status, r.Body)
		}
	}
	if r := w.app.Anonymous("GET", "/api/v1/orgs/alpha/events", nil); r.Status != 401 {
		t.Errorf("anonymous: %d", r.Status)
	}
	// The stream is subject to the same rules.
	res, _ := streamApp(t, w.app, w.outsider, "/api/v1/orgs/alpha/events", "Accept", "text/event-stream")
	if res.Status != 404 {
		t.Errorf("outsider opened the stream: %d", res.Status)
	}
}

// The database itself keeps an event from pointing into another organization.
func TestAnEventCannotReferenceAnotherOrganization(t *testing.T) {
	w := newEventWorld(t)
	ctx := context.Background()
	id := w.record(t, w.alphaOrg, w.bravoEnv, events.DeployStarted, nil)
	var env, project *uuid.UUID
	if err := w.app.Store.Pool.QueryRow(ctx, `select service_env_id, project_id from service_events where id = $1`, id).Scan(&env, &project); err != nil {
		t.Fatal(err)
	}
	if env != nil || project != nil {
		t.Fatalf("an event of alpha was tied to bravo's rows: env %v project %v", env, project)
	}
	_, err := events.Record(ctx, w.app.Store.Queries, events.Event{
		OrgID: w.alphaOrg, ProjectID: w.bravoPr, Kind: events.DeployStarted, Actor: events.System})
	if err == nil {
		t.Fatal("an event of alpha was stored against bravo's project")
	}
	// Deleting the service environment keeps its history, minus the pointer.
	own := w.record(t, w.alphaOrg, w.alphaEnv, events.DeployFailed, nil)
	if _, err := w.app.Store.Pool.Exec(ctx, `delete from service_envs where id = $1`, w.alphaEnv); err != nil {
		t.Fatal(err)
	}
	var left int
	if err := w.app.Store.Pool.QueryRow(ctx, `select count(*) from service_events where id = $1 and service_env_id is null and project_id is not null`, own).Scan(&left); err != nil || left != 1 {
		t.Fatalf("history after deleting the environment: %d %v", left, err)
	}
}

type sseEvent struct{ ID, Name, Data string }

// nextSSE reads one event from lines, skipping comments (the open marker and keep-alives).
func nextSSE(t *testing.T, lines <-chan string, within time.Duration) (sseEvent, bool) {
	t.Helper()
	var e sseEvent
	timeout := time.After(within)
	for {
		select {
		case l, ok := <-lines:
			if !ok {
				return e, false
			}
			switch {
			case l == "":
				if e.Name != "" || e.ID != "" {
					return e, true
				}
			case strings.HasPrefix(l, "id: "):
				e.ID = strings.TrimPrefix(l, "id: ")
			case strings.HasPrefix(l, "event: "):
				e.Name = strings.TrimPrefix(l, "event: ")
			case strings.HasPrefix(l, "data: "):
				e.Data = strings.TrimPrefix(l, "data: ")
			}
		case <-timeout:
			return e, false
		}
	}
}

func TestFollowingTheTimelineLive(t *testing.T) {
	w := newEventWorld(t)
	old := w.record(t, w.alphaOrg, w.alphaEnv, events.DeployStarted, map[string]any{"when": "before"})

	res, lines := streamApp(t, w.app, w.viewer, "/api/v1/orgs/alpha/events", "Accept", "text/event-stream")
	if res.Status != 200 || !strings.HasPrefix(res.Header.Get("Content-Type"), "text/event-stream") {
		t.Fatalf("%d %v", res.Status, res.Header)
	}
	// Without a cursor the stream starts from now: the old event is not replayed.
	if e, ok := nextSSE(t, lines, 700*time.Millisecond); ok {
		t.Fatalf("an event written before the stream opened was sent: %+v", e)
	}

	// Wait for the replica's listener to be subscribed, then write: the event must arrive
	// well inside the 5 s polling interval, which proves the notification path works.
	deadline := time.Now().Add(5 * time.Second)
	for w.app.App.Events.Subscribers() == 0 && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	start := time.Now()
	fresh := w.record(t, w.alphaOrg, w.alphaEnv, events.DeployFailed, map[string]any{"when": "live"})
	// Another organization's event, and a filtered-out kind, must not arrive.
	w.record(t, w.bravoOrg, w.bravoEnv, events.DeployFailed, map[string]any{"when": "bravo"})
	e, ok := nextSSE(t, lines, 4*time.Second)
	if !ok {
		t.Fatal("the live event never arrived")
	}
	if took := time.Since(start); took > 3*time.Second {
		t.Errorf("the event took %s; notifications are not waking the stream", took)
	}
	var got eventItem
	if err := json.Unmarshal([]byte(e.Data), &got); err != nil {
		t.Fatal(err)
	}
	if e.Name != "event" || e.ID != fmt.Sprint(fresh) || got.ID != fresh || got.Kind != "deploy.failed" || got.Payload["when"] != "live" {
		t.Fatalf("%+v %+v", e, got)
	}
	if e, ok := nextSSE(t, lines, 600*time.Millisecond); ok {
		t.Fatalf("a second event arrived: %+v", e)
	}

	// A client that reconnects with Last-Event-ID gets exactly what it missed.
	missed := []int64{
		w.record(t, w.alphaOrg, w.alphaEnv, events.DeploySucceeded, nil),
		w.record(t, w.alphaOrg, w.alphaEnv, events.DeployCanceled, nil),
	}
	_, resumed := streamApp(t, w.app, w.viewer, "/api/v1/orgs/alpha/events", "Accept", "text/event-stream", "Last-Event-ID", fmt.Sprint(fresh))
	for _, want := range missed {
		e, ok := nextSSE(t, resumed, 4*time.Second)
		if !ok || e.ID != fmt.Sprint(want) {
			t.Fatalf("resumed stream: got %+v (ok=%v), want id %d", e, ok, want)
		}
	}
	// ?after= does the same for clients that cannot set headers (EventSource cannot).
	_, byQuery := streamApp(t, w.app, w.viewer, fmt.Sprintf("/api/v1/orgs/alpha/events?after=%d", old), "Accept", "text/event-stream")
	var ids []string
	for range 3 {
		e, ok := nextSSE(t, byQuery, 4*time.Second)
		if !ok {
			t.Fatalf("after=: only %v", ids)
		}
		ids = append(ids, e.ID)
	}
	if want := []string{fmt.Sprint(fresh), fmt.Sprint(missed[0]), fmt.Sprint(missed[1])}; fmt.Sprint(ids) != fmt.Sprint(want) {
		t.Fatalf("after=%d: %v", old, ids)
	}
}

func TestTheStreamHonorsFilters(t *testing.T) {
	w := newEventWorld(t)
	_, lines := streamApp(t, w.app, w.viewer, "/api/v1/orgs/alpha/events?kind=deploy.failed", "Accept", "text/event-stream")
	time.Sleep(300 * time.Millisecond)
	w.record(t, w.alphaOrg, w.alphaEnv, events.DeployStarted, nil)
	want := w.record(t, w.alphaOrg, w.alphaEnv, events.DeployFailed, nil)
	e, ok := nextSSE(t, lines, 4*time.Second)
	if !ok || e.ID != fmt.Sprint(want) {
		t.Fatalf("got %+v, want only the failed one (%d)", e, want)
	}
}
