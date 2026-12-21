package edge

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"sync"
	"time"

	"github.com/google/uuid"
)

// A sleeping service at the router: its names stay in the table; a request for it asks the control plane to wake it
// (once for all the requests that arrive together) and waits until the table says it is awake, then goes on to the
// service. A request that waits too long is told to try again.

// SleepStage holds requests for sleeping services.
type SleepStage struct {
	// Table is the current route table (the handler's).
	Table func() *Table
	// Wake asks the control plane to wake a service environment; nil means a sleeping service cannot be woken by a
	// request here.
	Wake func(serviceEnv uuid.UUID)
	// Hold is how long a request waits for its service to wake (30 s when zero).
	Hold time.Duration

	mu    sync.Mutex
	asked map[uuid.UUID]time.Time
}

// askAgain is how soon a router asks again for the same service, if it is still asleep.
const askAgain = 10 * time.Second

// Serve implements Stage.
func (s *SleepStage) Serve(x *Exchange) bool {
	if !x.Route.Sleeping || x.Route.Static {
		return false
	}
	if s.Wake == nil {
		x.W.Header().Set("Retry-After", "5")
		http.Error(x.W, "this service is asleep and cannot be woken from here; try again shortly", http.StatusServiceUnavailable)
		return true
	}
	se := x.Route.ServiceEnvID
	s.mu.Lock()
	if s.asked == nil {
		s.asked = map[uuid.UUID]time.Time{}
	}
	if time.Since(s.asked[se]) > askAgain {
		s.asked[se] = time.Now()
		go s.Wake(se)
	}
	s.mu.Unlock()
	hold := s.Hold
	if hold <= 0 {
		hold = 30 * time.Second
	}
	deadline := time.NewTimer(hold)
	defer deadline.Stop()
	tick := time.NewTicker(50 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-x.R.Context().Done():
			x.W.WriteHeader(499)
			return true
		case <-deadline.C:
			x.W.Header().Set("Retry-After", "5")
			http.Error(x.W, "this service is waking up; try again in a moment", http.StatusServiceUnavailable)
			return true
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

// PostWake is Wake's usual implementation: it asks the control plane through the router's telemetry channel.
func (t *Telemetry) PostWake(se uuid.UUID) {
	body, err := json.Marshal(map[string]uuid.UUID{"service_env_id": se})
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := t.post(ctx, "/internal/edge/wake", bytes.Clone(body), false); err != nil && t.Log != nil {
		t.Log.Warn("ask to wake a service", "service_env_id", se, "err", err)
	}
}
