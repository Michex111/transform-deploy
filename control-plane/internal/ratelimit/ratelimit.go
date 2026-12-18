// Package ratelimit is a keyed token-bucket limiter with bounded memory.
//
// Each key (a client address, a user id) owns a bucket that refills at a steady rate up
// to a burst. The limiter lives in one process: with several API replicas a client gets
// the limit once per replica, which is the price of needing no shared store. The
// Limiter methods are the seam where a shared one (Redis, Postgres) would go.
//
// Memory is bounded two ways: a bucket that has been idle long enough to be full again
// carries no information and is dropped by a sweep, and a hard cap on the number of keys
// evicts an arbitrary bucket when a flood of distinct keys fills the table.
package ratelimit

import (
	"sync"
	"time"
)

// Rule is one limit: PerMinute tokens refill every minute up to Burst. PerMinute 0
// means "no limit", and a nil *Limiter allows everything.
type Rule struct {
	PerMinute int
	Burst     int
}

// DefaultMaxKeys is the cap on distinct keys one Limiter tracks.
const DefaultMaxKeys = 100_000

// Limiter is safe for concurrent use. A nil Limiter allows every request.
type Limiter struct {
	// Now is the clock; tests set it.
	Now func() time.Time

	rate   float64 // tokens per second
	burst  float64
	maxKey int

	mu        sync.Mutex
	buckets   map[string]*bucket
	lastSweep time.Time
}

type bucket struct {
	tokens float64
	at     time.Time
}

// New returns the Limiter for a rule, or nil when the rule is "no limit".
func New(r Rule) *Limiter {
	if r.PerMinute <= 0 {
		return nil
	}
	burst := r.Burst
	if burst < 1 {
		burst = 1
	}
	return &Limiter{
		Now: time.Now, rate: float64(r.PerMinute) / 60, burst: float64(burst),
		maxKey: DefaultMaxKeys, buckets: map[string]*bucket{},
	}
}

// SetMaxKeys changes the cap on tracked keys (tests and tuning).
func (l *Limiter) SetMaxKeys(n int) {
	if l == nil {
		return
	}
	l.mu.Lock()
	l.maxKey = max(n, 1)
	l.mu.Unlock()
}

// Take spends one token from key's bucket. When the bucket is empty it reports false
// and how long until a token is available.
func (l *Limiter) Take(key string) (ok bool, retryAfter time.Duration) {
	if l == nil {
		return true, 0
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.Now()
	b := l.bucketAt(key, now)
	if b.tokens >= 1 {
		b.tokens--
		return true, 0
	}
	return false, l.wait(b)
}

// Blocked reports whether key has no token left, without spending one.
func (l *Limiter) Blocked(key string) (blocked bool, retryAfter time.Duration) {
	if l == nil {
		return false, 0
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	b, ok := l.buckets[key]
	if !ok {
		return false, 0
	}
	l.refill(b, l.Now())
	if b.tokens >= 1 {
		return false, 0
	}
	return true, l.wait(b)
}

// Len is the number of keys tracked.
func (l *Limiter) Len() int {
	if l == nil {
		return 0
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.buckets)
}

func (l *Limiter) wait(b *bucket) time.Duration {
	need := 1 - b.tokens
	return time.Duration(need / l.rate * float64(time.Second))
}

func (l *Limiter) refill(b *bucket, now time.Time) {
	if d := now.Sub(b.at).Seconds(); d > 0 {
		b.tokens = min(l.burst, b.tokens+d*l.rate)
		b.at = now
	}
}

// bucketAt returns key's bucket, refilled to now, creating it full. The caller holds mu.
func (l *Limiter) bucketAt(key string, now time.Time) *bucket {
	if b, ok := l.buckets[key]; ok {
		l.refill(b, now)
		return b
	}
	l.sweep(now)
	for len(l.buckets) >= l.maxKey {
		for k := range l.buckets { // an arbitrary victim: a flood cannot choose whom it evicts
			delete(l.buckets, k)
			break
		}
	}
	b := &bucket{tokens: l.burst, at: now}
	l.buckets[key] = b
	return b
}

// sweep drops buckets that have been idle long enough to be full. It runs at most
// once a minute, from the path that adds a key, so an idle limiter costs nothing.
func (l *Limiter) sweep(now time.Time) {
	if now.Sub(l.lastSweep) < time.Minute {
		return
	}
	l.lastSweep = now
	for k, b := range l.buckets {
		if b.tokens+now.Sub(b.at).Seconds()*l.rate >= l.burst {
			delete(l.buckets, k)
		}
	}
}
