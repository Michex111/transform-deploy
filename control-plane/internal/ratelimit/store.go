package ratelimit

import (
	"context"
	"sync/atomic"
	"time"
)

// Store is what the API asks of a limiter. Implementations are the in-process Limiter (through
// Local), Redis, and Tiered, which puts the first in front of the second. A nil Store allows
// everything.
//
// An error means the store could not answer. Callers must not treat it as a refusal: a limiter
// that is down must not take the API with it (Tiered turns it into "allowed by the local limit").
type Store interface {
	// Take spends one token of key's bucket.
	Take(ctx context.Context, key string) (ok bool, retryAfter time.Duration, err error)
	// Blocked reports whether key has no token left, without spending one.
	Blocked(ctx context.Context, key string) (blocked bool, retryAfter time.Duration, err error)
}

// Local adapts an in-process Limiter to a Store. A nil Limiter gives a nil Store.
func Local(l *Limiter) Store {
	if l == nil {
		return nil
	}
	return local{l}
}

type local struct{ l *Limiter }

func (s local) Take(_ context.Context, key string) (bool, time.Duration, error) {
	ok, retry := s.l.Take(key)
	return ok, retry, nil
}

func (s local) Blocked(_ context.Context, key string) (bool, time.Duration, error) {
	b, retry := s.l.Blocked(key)
	return b, retry, nil
}

// Tiered asks a Local limiter first and the shared Remote store second.
//
// The local bucket has the same rule as the shared one, so a flood is refused here without a
// round trip and the remote store only sees traffic that one replica alone would have allowed.
// The shared store is what makes the limit hold across replicas. When it cannot be reached,
// requests are allowed under the local limit alone (and OnError is told): availability of the API
// matters more than the exactness of a limit, and the local limit still bounds each replica.
type Tiered struct {
	Local  *Limiter
	Remote Store
	// OnError is called for every failure of Remote. It may be nil.
	OnError func(error)
}

func (t *Tiered) failed(err error) {
	if t.OnError != nil {
		t.OnError(err)
	}
}

// Take implements Store.
func (t *Tiered) Take(ctx context.Context, key string) (bool, time.Duration, error) {
	if ok, retry := t.Local.Take(key); !ok {
		return false, retry, nil
	}
	if t.Remote == nil {
		return true, 0, nil
	}
	ok, retry, err := t.Remote.Take(ctx, key)
	if err != nil {
		t.failed(err)
		return true, 0, nil
	}
	return ok, retry, nil
}

// Blocked implements Store.
func (t *Tiered) Blocked(ctx context.Context, key string) (bool, time.Duration, error) {
	if b, retry := t.Local.Blocked(key); b {
		return true, retry, nil
	}
	if t.Remote == nil {
		return false, 0, nil
	}
	b, retry, err := t.Remote.Blocked(ctx, key)
	if err != nil {
		t.failed(err)
		return false, 0, nil
	}
	return b, retry, nil
}

// Throttle returns a function that lets through at most one call per every, however often it is
// called. It is for logging a failure that repeats on every request.
func Throttle(every time.Duration) func() bool {
	var last atomic.Int64
	return func() bool {
		now := time.Now().UnixNano()
		prev := last.Load()
		return now-prev >= every.Nanoseconds() && last.CompareAndSwap(prev, now)
	}
}
