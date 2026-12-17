package events_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"transform-deploy/control-plane/internal/api/apigen"
	"transform-deploy/control-plane/internal/events"
	"transform-deploy/control-plane/internal/store/db"
)

type recorder struct {
	got []db.InsertServiceEventParams
	err error
}

func (r *recorder) InsertServiceEvent(_ context.Context, p db.InsertServiceEventParams) (db.ServiceEvent, error) {
	if r.err != nil {
		return db.ServiceEvent{}, r.err
	}
	r.got = append(r.got, p)
	return db.ServiceEvent{ID: int64(len(r.got))}, nil
}

func valid() events.Event {
	return events.Event{OrgID: uuid.New(), Kind: events.DeployStarted, Actor: events.System, Payload: map[string]any{"a": 1}}
}

func TestRecordWritesWhatItWasGiven(t *testing.T) {
	r := &recorder{}
	e := valid()
	e.ServiceEnvID, e.ProjectID = uuid.New(), uuid.New()
	e.Actor = events.Actor{Kind: "user", ID: uuid.New()}
	id, err := events.Record(context.Background(), r, e)
	if err != nil || id != 1 {
		t.Fatalf("%d %v", id, err)
	}
	p := r.got[0]
	if p.OrgID != e.OrgID || p.Kind != "deploy.started" || p.ActorKind != "user" || p.ActorID.UUID != e.Actor.ID || !p.ActorID.Valid ||
		p.ServiceEnvID.UUID != e.ServiceEnvID || p.ProjectID.UUID != e.ProjectID || string(p.Payload) != `{"a":1}` {
		t.Fatalf("%+v", p)
	}
}

func TestOptionalReferencesAreNullNotNilUUIDs(t *testing.T) {
	r := &recorder{}
	e := valid()
	e.Payload = nil
	if _, err := events.Record(context.Background(), r, e); err != nil {
		t.Fatal(err)
	}
	p := r.got[0]
	if p.ServiceEnvID.Valid || p.ProjectID.Valid || p.ActorID.Valid {
		t.Errorf("a zero id must be stored as NULL, not as the nil UUID: %+v", p)
	}
	if string(p.Payload) != "{}" {
		t.Errorf("a missing payload must be an empty object, got %s", p.Payload)
	}
}

func TestRecordRefusesWhatIsNotAnEvent(t *testing.T) {
	for name, tc := range map[string]struct {
		mut  func(*events.Event)
		want error
	}{
		"mistyped kind":   {func(e *events.Event) { e.Kind = "deploy.sucessful" }, events.ErrUnknownKind},
		"no kind":         {func(e *events.Event) { e.Kind = "" }, events.ErrUnknownKind},
		"no organization": {func(e *events.Event) { e.OrgID = uuid.Nil }, events.ErrNoOrg},
		"no actor":        {func(e *events.Event) { e.Actor = events.Actor{} }, events.ErrBadActor},
		"made-up actor":   {func(e *events.Event) { e.Actor.Kind = "admin" }, events.ErrBadActor},
		"huge payload": {func(e *events.Event) {
			e.Payload = map[string]any{"x": strings.Repeat("a", events.MaxPayloadBytes)}
		}, events.ErrPayloadSize},
	} {
		r := &recorder{}
		e := valid()
		tc.mut(&e)
		if _, err := events.Record(context.Background(), r, e); !errors.Is(err, tc.want) {
			t.Errorf("%s: got %v, want %v", name, err, tc.want)
		}
		if len(r.got) != 0 {
			t.Errorf("%s: something was written", name)
		}
	}
	// A payload that cannot be encoded is refused, not stored half-way.
	e := valid()
	e.Payload = map[string]any{"bad": make(chan int)}
	if _, err := events.Record(context.Background(), &recorder{}, e); err == nil {
		t.Error("an unencodable payload was accepted")
	}
}

func TestStorageErrorsReachTheCaller(t *testing.T) {
	boom := errors.New("connection reset")
	if _, err := events.Record(context.Background(), &recorder{err: boom}, valid()); !errors.Is(err, boom) {
		t.Fatalf("got %v", err)
	}
}

// Clients rely on the OpenAPI enum to know every kind; this keeps it from drifting from the code.
func TestEveryKindIsInTheAPIAndTheOtherWayRound(t *testing.T) {
	spec, err := apigen.GetSwagger()
	if err != nil {
		t.Fatal(err)
	}
	enum := spec.Components.Schemas["EventKind"].Value.Enum
	var api []string
	for _, v := range enum {
		api = append(api, v.(string))
	}
	var code []string
	for _, k := range events.Kinds() {
		code = append(code, string(k))
	}
	slices.Sort(api)
	slices.Sort(code)
	if !slices.Equal(api, code) {
		t.Fatalf("api/openapi.yaml EventKind and internal/events disagree:\n api:  %v\n code: %v", api, code)
	}
}

func TestKindsAreWellFormedAndDocumented(t *testing.T) {
	for _, k := range events.Kinds() {
		parts := strings.Split(string(k), ".")
		if len(parts) != 2 || parts[0] == "" || parts[1] == "" || string(k) != strings.ToLower(string(k)) {
			t.Errorf("%q is not <subject>.<what happened> in lower case", k)
		}
		if events.Describe(k) == "" {
			t.Errorf("%q has no description", k)
		}
		if !events.Known(k) {
			t.Errorf("%q is listed but not known", k)
		}
	}
	if events.Known("nope.nothing") || events.Describe("nope.nothing") != "" {
		t.Error("an unregistered kind is known")
	}
}

func TestBusWakesEverySubscriberAndCoalesces(t *testing.T) {
	var b events.Bus
	a, cancelA := b.Subscribe()
	c, cancelC := b.Subscribe()
	defer cancelC()
	if b.Subscribers() != 2 {
		t.Fatal(b.Subscribers())
	}
	// Many wake-ups while nobody reads leave exactly one pending, and never block.
	for range 1000 {
		b.Wake()
	}
	for name, ch := range map[string]<-chan struct{}{"a": a, "c": c} {
		select {
		case <-ch:
		default:
			t.Errorf("%s was not woken", name)
		}
		select {
		case <-ch:
			t.Errorf("%s has a backlog", name)
		default:
		}
	}
	cancelA()
	if b.Subscribers() != 1 {
		t.Errorf("unsubscribe: %d", b.Subscribers())
	}
	b.Wake()
	select {
	case <-a:
		t.Error("an unsubscribed channel was woken")
	default:
	}
	cancelA() // cancelling twice is harmless
}
