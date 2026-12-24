package edge_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"transform-deploy/control-plane/internal/edge"
)

type sleepRig struct {
	se    uuid.UUID
	table atomic.Pointer[edge.Table]
	stage *edge.SleepStage
	asks  atomic.Int32
}

func newSleepRig(wake func(context.Context, uuid.UUID) (bool, error)) *sleepRig {
	r := &sleepRig{se: uuid.New()}
	r.setTable(true)
	r.stage = &edge.SleepStage{Table: r.table.Load, Hold: 2 * time.Second}
	if wake != nil {
		r.stage.Wake = func(ctx context.Context, se uuid.UUID) (bool, error) { r.asks.Add(1); return wake(ctx, se) }
	}
	return r
}

func (r *sleepRig) setTable(sleeping bool) {
	r.table.Store(edge.NewTable(edge.Route{Host: "a.example.org", ServiceEnvID: r.se, Upstream: "127.0.0.1:1", Upstreams: []string{"127.0.0.1:1"}, Sleeping: sleeping}))
}

// serve runs the stage for one request on the current table and says whether it answered (and with what status).
func (r *sleepRig) serve() (answered bool, status int) {
	rt, _ := r.table.Load().Lookup("a.example.org")
	rec := httptest.NewRecorder()
	req := httptest.NewRequestWithContext(context.Background(), "GET", "http://a.example.org/", nil)
	answered = r.stage.Serve(&edge.Exchange{W: rec, R: req, Route: rt})
	return answered, rec.Code
}

// The requests that arrive while a service is asleep share one ask, and all go on to the service when the control
// plane answers that it is awake; later requests do not ask while the table is older than that answer.
func TestHeldRequestsShareOneWakeAndGoOnWhenTheControlPlaneAnswers(t *testing.T) {
	release := make(chan struct{})
	r := newSleepRig(func(context.Context, uuid.UUID) (bool, error) { <-release; return true, nil })
	var wg sync.WaitGroup
	results := make(chan bool, 5)
	for range 5 {
		wg.Go(func() { a, _ := r.serve(); results <- a })
	}
	time.Sleep(100 * time.Millisecond)
	close(release)
	wg.Wait()
	close(results)
	for a := range results {
		if a {
			t.Fatal("a held request was answered by the router instead of going on to the service")
		}
	}
	if n := r.asks.Load(); n != 1 {
		t.Fatalf("%d asks for one sleep", n)
	}
	if a, _ := r.serve(); a || r.asks.Load() != 1 {
		t.Fatalf("a request after the wake, on the old table: answered=%v asks=%d", a, r.asks.Load())
	}
}

// A service put to sleep again right after a wake is woken again by its next request: there is no quiet period.
func TestAServiceThatFallsAsleepAgainIsWokenAgainAtOnce(t *testing.T) {
	r := newSleepRig(func(context.Context, uuid.UUID) (bool, error) { return true, nil })
	if a, _ := r.serve(); a {
		t.Fatal("first wake")
	}
	time.Sleep(5 * time.Millisecond)
	r.setTable(true) // a table read after the wake that says asleep: it slept again
	start := time.Now()
	if a, _ := r.serve(); a || r.asks.Load() != 2 {
		t.Fatalf("answered=%v asks=%d", a, r.asks.Load())
	}
	if d := time.Since(start); d > time.Second {
		t.Fatalf("the second wake took %v", d)
	}
}

// A control plane that only says it will wake the service leaves the request waiting for the table to say so.
func TestAnAnswerThatOnlyPromisesAWakeWaitsForTheTable(t *testing.T) {
	r := newSleepRig(func(context.Context, uuid.UUID) (bool, error) { return false, nil })
	go func() { time.Sleep(150 * time.Millisecond); r.setTable(false) }()
	start := time.Now()
	if a, _ := r.serve(); a {
		t.Fatal("the request should go on once the table says awake")
	}
	if d := time.Since(start); d < 100*time.Millisecond {
		t.Fatalf("went on after %v, before the table said awake", d)
	}
}

// A wake that fails is a 503 with Retry-After; so is no way to wake from here.
func TestAWakeThatFailsIsTryAgain(t *testing.T) {
	r := newSleepRig(func(context.Context, uuid.UUID) (bool, error) {
		return false, errors.New("the control plane answered 503")
	})
	if a, status := r.serve(); !a || status != http.StatusServiceUnavailable {
		t.Fatalf("answered=%v status=%d", a, status)
	}
	r = newSleepRig(nil)
	if a, status := r.serve(); !a || status != http.StatusServiceUnavailable {
		t.Fatalf("no waker: answered=%v status=%d", a, status)
	}
}
