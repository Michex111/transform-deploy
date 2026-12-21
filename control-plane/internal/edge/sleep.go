package edge

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"sync"
	"time"

	"github.com/google/uuid"
)

// A sleeping service at the router: its names stay in the table; a request for it asks the control plane to wake it
// and waits. One ask is in flight per service at a time, shared by every request that arrives meanwhile; the next
// request after it ends may ask again. The control plane answers when the hosts have resumed the service, and the
// held requests go on at once to the route they were held on (a paused container keeps its address and port). The
// router trusts that answer over a table loaded before it; a table loaded after it is believed (the service may be
// asleep again). That needs a service not to fall asleep again before the router's next reload after a wake, which the
// control plane guarantees: a wake makes the service busy, and the idle check sleeps a service after minutes (the least
// of SleepAfterChoices), not milliseconds. A control plane that only says it will wake the service (an older one) leaves the router waiting for
// its table to say so. A request that waits too long is told to try again.

// SleepStage holds requests for sleeping services.
type SleepStage struct {
	// Table is the current route table (the handler's).
	Table func() *Table
	// Wake asks the control plane to wake a service environment. It returns true when the answer is that the service
	// is awake, false when the answer is only that it will be woken. nil means a sleeping service cannot be woken by a
	// request here.
	Wake func(ctx context.Context, serviceEnv uuid.UUID) (bool, error)
	// Hold is how long a request waits for its service to wake (30 s when zero).
	Hold time.Duration

	mu    sync.Mutex
	calls map[uuid.UUID]*wakeAsk
	woke  map[uuid.UUID]time.Time // when the control plane last said the service was awake
}

type wakeAsk struct {
	done  chan struct{}
	awake bool
	err   error
}

func (s *SleepStage) hold() time.Duration {
	if s.Hold <= 0 {
		return 30 * time.Second
	}
	return s.Hold
}

// awake says whether the control plane said se was awake after table t was loaded.
func (s *SleepStage) awake(se uuid.UUID, t *Table) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	at, ok := s.woke[se]
	if !ok {
		return false
	}
	if t != nil && !at.After(t.At) {
		delete(s.woke, se) // the table knows better now
		return false
	}
	return true
}

// ask starts a wake for se, or joins the one in flight.
func (s *SleepStage) ask(se uuid.UUID) *wakeAsk {
	s.mu.Lock()
	defer s.mu.Unlock()
	if c, ok := s.calls[se]; ok {
		return c
	}
	if s.calls == nil {
		s.calls, s.woke = map[uuid.UUID]*wakeAsk{}, map[uuid.UUID]time.Time{}
	}
	c := &wakeAsk{done: make(chan struct{})}
	s.calls[se] = c
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), s.hold())
		defer cancel()
		awake, err := s.Wake(ctx, se)
		s.mu.Lock()
		c.awake, c.err = awake && err == nil, err
		if c.awake {
			s.woke[se] = time.Now()
		}
		delete(s.calls, se)
		s.mu.Unlock()
		close(c.done)
	}()
	return c
}

// Serve implements Stage.
func (s *SleepStage) Serve(x *Exchange) bool {
	if !x.Route.Sleeping || x.Route.Static {
		return false
	}
	se := x.Route.ServiceEnvID
	if s.awake(se, s.Table()) {
		return false // woken since this table was loaded
	}
	if s.Wake == nil {
		x.W.Header().Set("Retry-After", "5")
		http.Error(x.W, "this service is asleep and cannot be woken from here; try again shortly", http.StatusServiceUnavailable)
		return true
	}
	deadline := time.NewTimer(s.hold())
	defer deadline.Stop()
	c := s.ask(se)
	select {
	case <-x.R.Context().Done():
		x.W.WriteHeader(499)
		return true
	case <-deadline.C:
		return s.tooLong(x)
	case <-c.done:
	}
	if c.awake {
		return false // on to the service, on the route it was held on
	}
	if c.err != nil && !errors.Is(c.err, errWakeLater) {
		x.W.Header().Set("Retry-After", "5")
		http.Error(x.W, "this service could not be woken; try again in a moment", http.StatusServiceUnavailable)
		return true
	}
	// Only told it will be woken: wait for the table to say so.
	tick := time.NewTicker(50 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-x.R.Context().Done():
			x.W.WriteHeader(499)
			return true
		case <-deadline.C:
			return s.tooLong(x)
		case <-tick.C:
		}
		if t := s.Table(); t != nil {
			if rt, ok := t.Lookup(x.Route.Host); ok && !rt.Sleeping {
				x.Route = rt // awake: on to the service with its current upstreams
				return false
			}
		}
	}
}

func (s *SleepStage) tooLong(x *Exchange) bool {
	x.W.Header().Set("Retry-After", "5")
	http.Error(x.W, "this service is waking up; try again in a moment", http.StatusServiceUnavailable)
	return true
}

// errWakeLater is a control plane that took the ask but did not wait for the wake (it answers 202).
var errWakeLater = errors.New("the control plane will wake it")

// PostWake is Wake's usual implementation: it asks the control plane through the router's telemetry channel and waits
// for its answer.
func (t *Telemetry) PostWake(ctx context.Context, se uuid.UUID) (bool, error) {
	body, err := json.Marshal(map[string]any{"service_env_id": se, "wait": true})
	if err != nil {
		return false, err
	}
	c := t.WakeClient
	if c == nil {
		c = wakeClient
	}
	answer, err := t.call(ctx, "/internal/edge/wake", bytes.Clone(body), false, c)
	if err != nil {
		if t.Log != nil {
			t.Log.WarnContext(ctx, "ask to wake a service", "service_env_id", se, "err", err)
		}
		return false, err
	}
	var reply struct {
		Awake bool `json:"awake"`
	}
	if json.Unmarshal(answer, &reply) != nil || !reply.Awake {
		return false, errWakeLater
	}
	return true, nil
}

// wakeClient keeps its connections to the control plane open, so an ask does not pay for a new one; the ask's context
// bounds how long it waits.
var wakeClient = &http.Client{
	Transport:     &http.Transport{Proxy: http.ProxyFromEnvironment, MaxIdleConnsPerHost: 8, IdleConnTimeout: 90 * time.Second, ForceAttemptHTTP2: true},
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}
