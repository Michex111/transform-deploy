package ratelimit_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"

	"transform-deploy/control-plane/internal/ratelimit"
)

var t0 = time.Unix(1_700_000_000, 0)

func redisStore(t *testing.T, perMin, burst int) (*ratelimit.Redis, *miniredis.Miniredis) {
	t.Helper()
	mr := miniredis.RunT(t)
	mr.SetTime(t0)
	c := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = c.Close() })
	return ratelimit.NewRedis(c, "rl:test", ratelimit.Rule{PerMinute: perMin, Burst: burst}), mr
}

func TestRedisAllowsABurstThenRefusesWithTheWait(t *testing.T) {
	r, _ := redisStore(t, 60, 3)
	ctx := context.Background()
	for i := range 3 {
		if ok, _, err := r.Take(ctx, "a"); err != nil || !ok {
			t.Fatalf("request %d of the burst: ok=%v err=%v", i+1, ok, err)
		}
	}
	ok, retry, err := r.Take(ctx, "a")
	if err != nil || ok {
		t.Fatalf("the fourth request: ok=%v err=%v", ok, err)
	}
	if retry != time.Second {
		t.Errorf("at 60 a minute the next token is a second away, got %v", retry)
	}
}

func TestRedisRefillsAtTheRateAndStopsAtTheBurst(t *testing.T) {
	r, mr := redisStore(t, 60, 2)
	ctx := context.Background()
	_, _, _ = r.Take(ctx, "a")
	_, _, _ = r.Take(ctx, "a")
	mr.SetTime(t0.Add(500 * time.Millisecond))
	if ok, retry, _ := r.Take(ctx, "a"); ok || retry != 500*time.Millisecond {
		t.Fatalf("half a second in: ok=%v retry=%v", ok, retry)
	}
	mr.SetTime(t0.Add(time.Second))
	if ok, _, _ := r.Take(ctx, "a"); !ok {
		t.Fatal("a full second later there is a token")
	}
	mr.SetTime(t0.Add(time.Hour))
	for i := range 2 {
		if ok, _, _ := r.Take(ctx, "a"); !ok {
			t.Fatalf("request %d after an idle hour", i+1)
		}
	}
	if ok, _, _ := r.Take(ctx, "a"); ok {
		t.Fatal("an idle hour must not bank more than the burst")
	}
}

func TestRedisKeysAreIndependentAndPrefixed(t *testing.T) {
	r, mr := redisStore(t, 60, 1)
	ctx := context.Background()
	_, _, _ = r.Take(ctx, "a")
	if ok, _, _ := r.Take(ctx, "a"); ok {
		t.Fatal("a is spent")
	}
	if ok, _, _ := r.Take(ctx, "b"); !ok {
		t.Fatal("b has its own bucket")
	}
	if !mr.Exists("rl:test:a") || !mr.Exists("rl:test:b") {
		t.Errorf("keys: %v", mr.Keys())
	}
}

func TestRedisBlockedLooksWithoutSpending(t *testing.T) {
	r, _ := redisStore(t, 60, 2)
	ctx := context.Background()
	if b, _, _ := r.Blocked(ctx, "a"); b {
		t.Fatal("an unknown key is not blocked")
	}
	_, _, _ = r.Take(ctx, "a")
	for range 10 {
		if b, _, _ := r.Blocked(ctx, "a"); b {
			t.Fatal("one token is left: not blocked")
		}
	}
	if ok, _, _ := r.Take(ctx, "a"); !ok {
		t.Fatal("looking must not have spent the last token")
	}
	b, retry, _ := r.Blocked(ctx, "a")
	if !b || retry <= 0 {
		t.Fatalf("spent: blocked=%v retry=%v", b, retry)
	}
}

func TestRedisKeysExpireWhenTheBucketIsFullAgain(t *testing.T) {
	r, mr := redisStore(t, 60, 2)
	ctx := context.Background()
	_, _, _ = r.Take(ctx, "a")
	_, _, _ = r.Take(ctx, "a")
	ttl := mr.TTL("rl:test:a")
	if ttl < 2*time.Second || ttl > 4*time.Second {
		t.Errorf("a bucket two tokens down is full in 2 s; the key lives %v", ttl)
	}
	mr.FastForward(10 * time.Second)
	if mr.Exists("rl:test:a") {
		t.Error("an idle key must be gone")
	}
}

func TestNoRuleMeansNoStore(t *testing.T) {
	if ratelimit.NewRedis(nil, "p", ratelimit.Rule{PerMinute: 0}) != nil {
		t.Fatal("PerMinute 0 means no limit")
	}
	var r *ratelimit.Redis
	if ok, _, err := r.Take(context.Background(), "a"); !ok || err != nil {
		t.Fatal("a nil store allows")
	}
}

// failing is a Store that cannot answer.
type failing struct{ calls int }

func (f *failing) Take(context.Context, string) (bool, time.Duration, error) {
	f.calls++
	return false, 0, errors.New("connection refused")
}

func (f *failing) Blocked(context.Context, string) (bool, time.Duration, error) {
	f.calls++
	return true, 0, errors.New("connection refused")
}

func TestTieredFallsBackToTheLocalLimitWhenRedisFails(t *testing.T) {
	local, _ := limiter(60, 2)
	remote := &failing{}
	var errs int
	s := &ratelimit.Tiered{Local: local, Remote: remote, OnError: func(error) { errs++ }}
	ctx := context.Background()
	for i := range 2 {
		if ok, _, err := s.Take(ctx, "a"); !ok || err != nil {
			t.Fatalf("request %d with Redis down must be allowed: ok=%v err=%v", i+1, ok, err)
		}
	}
	if ok, retry, _ := s.Take(ctx, "a"); ok || retry <= 0 {
		t.Fatal("the local limit still applies with Redis down")
	}
	if errs != 2 {
		t.Errorf("each Redis failure is reported: %d", errs)
	}
	if remote.calls != 2 {
		t.Errorf("a refusal by the local limit must not reach Redis: %d calls", remote.calls)
	}
	if b, _, err := s.Blocked(ctx, "b"); b || err != nil {
		t.Errorf("Blocked with Redis down says not blocked: %v %v", b, err)
	}
}

func TestTieredShareTheRemoteBucketBetweenReplicas(t *testing.T) {
	mr := miniredis.RunT(t)
	mr.SetTime(t0)
	c := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = c.Close() })
	rule := ratelimit.Rule{PerMinute: 6, Burst: 4}
	replica := func() *ratelimit.Tiered {
		l := ratelimit.New(rule)
		l.Now = func() time.Time { return t0 }
		return &ratelimit.Tiered{Local: l, Remote: ratelimit.NewRedis(c, "rl:x", rule)}
	}
	a, b := replica(), replica()
	ctx := context.Background()
	allowed := 0
	for i := range 8 { // alternate replicas: each alone would allow 4
		s := a
		if i%2 == 1 {
			s = b
		}
		if ok, _, _ := s.Take(ctx, "user"); ok {
			allowed++
		}
	}
	if allowed != 4 {
		t.Fatalf("two replicas together allowed %d, want the one burst of 4", allowed)
	}
}

func TestTieredBlockedSeesTheSharedBucket(t *testing.T) {
	mr := miniredis.RunT(t)
	mr.SetTime(t0)
	c := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = c.Close() })
	rule := ratelimit.Rule{PerMinute: 6, Burst: 1}
	mk := func() *ratelimit.Tiered {
		l := ratelimit.New(rule)
		l.Now = func() time.Time { return t0 }
		return &ratelimit.Tiered{Local: l, Remote: ratelimit.NewRedis(c, "rl:y", rule)}
	}
	a, b := mk(), mk()
	ctx := context.Background()
	_, _, _ = a.Take(ctx, "ip")
	if blocked, _, _ := b.Blocked(ctx, "ip"); !blocked {
		t.Fatal("replica b must see that replica a spent the bucket")
	}
}

func TestThrottleLetsOneThrough(t *testing.T) {
	f := ratelimit.Throttle(time.Hour)
	if !f() {
		t.Fatal("the first call passes")
	}
	for range 5 {
		if f() {
			t.Fatal("later calls within the period do not")
		}
	}
}
