package edge

import (
	"errors"
	"net"
	"sync"
	"syscall"
	"time"
)

// Breakers is passive health checking for upstreams: nothing probes them. Requests that cannot reach
// an upstream count against it, and after enough in a row the router stops sending it traffic for a
// short while (answering 503 at once instead of making every client wait for a dial timeout), then
// lets one request through to see whether it came back.
type Breakers struct {
	// Threshold is how many consecutive failures open the breaker.
	Threshold int
	// Cooldown is how long an open breaker refuses traffic.
	Cooldown time.Duration
	Now      func() time.Time

	mu sync.Mutex
	m  map[string]*breaker
}

type breaker struct {
	failures  int
	openUntil time.Time
	trial     bool // a request is testing an open breaker
}

func (b *Breakers) now() time.Time {
	if b.Now != nil {
		return b.Now()
	}
	return time.Now()
}

// Allow says whether a request may go to upstream. When it returns true for a breaker that was open,
// the caller is the single trial and must report the outcome.
func (b *Breakers) Allow(upstream string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	br := b.m[upstream]
	if br == nil || br.failures < b.threshold() {
		return true
	}
	if b.now().Before(br.openUntil) || br.trial {
		return false
	}
	br.trial = true
	return true
}

// Success records that the upstream answered.
func (b *Breakers) Success(upstream string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.m, upstream)
}

// Release gives up a trial that ended without telling anything about the upstream (the client left,
// or the answer was only slow), so the next request can try.
func (b *Breakers) Release(upstream string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if br := b.m[upstream]; br != nil {
		br.trial = false
	}
}

// Failure records that the upstream could not be reached.
func (b *Breakers) Failure(upstream string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.m == nil {
		b.m = map[string]*breaker{}
	}
	br := b.m[upstream]
	if br == nil {
		br = &breaker{}
		b.m[upstream] = br
	}
	br.failures++
	br.trial = false
	if br.failures >= b.threshold() {
		br.openUntil = b.now().Add(b.cooldown())
	}
}

// Open lists the upstreams whose breaker is open.
func (b *Breakers) Open() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	var out []string
	for u, br := range b.m {
		if br.failures >= b.threshold() {
			out = append(out, u)
		}
	}
	return out
}

// Forget drops breakers of upstreams that are no longer routed to.
func (b *Breakers) Forget(live map[string]bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for u := range b.m {
		if !live[u] {
			delete(b.m, u)
		}
	}
}

func (b *Breakers) threshold() int {
	if b.Threshold > 0 {
		return b.Threshold
	}
	return 5
}

func (b *Breakers) cooldown() time.Duration {
	if b.Cooldown > 0 {
		return b.Cooldown
	}
	return 5 * time.Second
}

// Unreachable reports whether err means the upstream could not be reached at all (as opposed to
// being slow, or the client giving up): a refused or failed connection, or one reset before any
// response.
func Unreachable(err error) bool {
	if err == nil {
		return false
	}
	var op *net.OpError
	if errors.As(err, &op) && op.Op == "dial" {
		return true
	}
	return errors.Is(err, syscall.ECONNREFUSED) || errors.Is(err, syscall.ECONNRESET) || errors.Is(err, syscall.EHOSTUNREACH) || errors.Is(err, syscall.ENETUNREACH)
}
