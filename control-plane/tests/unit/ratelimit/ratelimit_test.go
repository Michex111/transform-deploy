package ratelimit_test

import (
	"fmt"
	"testing"
	"time"

	"transform-deploy/control-plane/internal/ratelimit"
)

type clock struct{ t time.Time }

func (c *clock) now() time.Time          { return c.t }
func (c *clock) advance(d time.Duration) { c.t = c.t.Add(d) }

func limiter(perMin, burst int) (*ratelimit.Limiter, *clock) {
	c := &clock{t: time.Unix(1_700_000_000, 0)}
	l := ratelimit.New(ratelimit.Rule{PerMinute: perMin, Burst: burst})
	l.Now = c.now
	return l, c
}

func TestABurstIsAllowedThenRefused(t *testing.T) {
	l, _ := limiter(60, 3)
	for i := range 3 {
		if ok, _ := l.Take("a"); !ok {
			t.Fatalf("request %d of the burst was refused", i+1)
		}
	}
	ok, retry := l.Take("a")
	if ok {
		t.Fatal("the fourth request should be refused")
	}
	if retry != time.Second {
		t.Errorf("at 60 a minute the next token is a second away, got %v", retry)
	}
}

func TestTokensComeBackAtTheRate(t *testing.T) {
	l, c := limiter(60, 2)
	l.Take("a")
	l.Take("a")
	c.advance(500 * time.Millisecond)
	if ok, retry := l.Take("a"); ok || retry != 500*time.Millisecond {
		t.Fatalf("half a second in, still refused with 500ms to go: ok=%v retry=%v", ok, retry)
	}
	c.advance(500 * time.Millisecond)
	if ok, _ := l.Take("a"); !ok {
		t.Fatal("a full second later there is a token")
	}
	c.advance(time.Hour)
	for i := range 2 {
		if ok, _ := l.Take("a"); !ok {
			t.Fatalf("refilling stops at the burst, not before: %d", i)
		}
	}
	if ok, _ := l.Take("a"); ok {
		t.Fatal("an hour of idleness must not bank more than the burst")
	}
}

func TestKeysDoNotShareABucket(t *testing.T) {
	l, _ := limiter(60, 1)
	if ok, _ := l.Take("a"); !ok {
		t.Fatal("first")
	}
	if ok, _ := l.Take("a"); ok {
		t.Fatal("a is spent")
	}
	if ok, _ := l.Take("b"); !ok {
		t.Fatal("b has its own bucket")
	}
}

func TestBlockedLooksWithoutSpending(t *testing.T) {
	l, _ := limiter(60, 1)
	if b, _ := l.Blocked("a"); b {
		t.Fatal("an unknown key is not blocked")
	}
	if l.Len() != 0 {
		t.Fatal("looking must not create a bucket")
	}
	l.Take("a")
	b, retry := l.Blocked("a")
	if !b || retry <= 0 {
		t.Fatalf("spent bucket: blocked=%v retry=%v", b, retry)
	}
}

func TestBlockedDoesNotConsume(t *testing.T) {
	l, clk := limiter(60, 2)
	l.Take("a")
	for range 10 {
		if b, _ := l.Blocked("a"); b {
			t.Fatal("one token is left: not blocked")
		}
	}
	if ok, _ := l.Take("a"); !ok {
		t.Fatal("the token Blocked looked at is still there")
	}
	clk.advance(0)
	if b, _ := l.Blocked("a"); !b {
		t.Fatal("now it is spent")
	}
}

func TestANilLimiterAllowsEverything(t *testing.T) {
	var l *ratelimit.Limiter
	if ok, _ := l.Take("a"); !ok {
		t.Fatal("nil Take")
	}
	if b, _ := l.Blocked("a"); b {
		t.Fatal("nil Blocked")
	}
	if l.Len() != 0 {
		t.Fatal("nil Len")
	}
	l.SetMaxKeys(1)
	if ratelimit.New(ratelimit.Rule{PerMinute: 0, Burst: 5}) != nil {
		t.Fatal("PerMinute 0 means no limiter")
	}
}

func TestIdleBucketsAreSweptAndBusyOnesKept(t *testing.T) {
	l, c := limiter(60, 2)
	l.Take("idle")
	l.Take("busy")
	l.Take("busy")
	c.advance(90 * time.Second) // idle and busy are both full again... after a sweep triggered by a new key
	l.Take("busy")
	l.Take("busy") // busy is empty again
	l.Take("new")  // adding a key runs the sweep
	if l.Len() != 2 {
		t.Fatalf("idle was full again and carries no state: want busy and new, tracked %d", l.Len())
	}
	if ok, _ := l.Take("busy"); ok {
		t.Fatal("sweeping must not refill a bucket that is empty")
	}
}

func TestAFloodOfKeysCannotGrowMemory(t *testing.T) {
	l, _ := limiter(60, 1)
	l.SetMaxKeys(50)
	for i := range 5000 {
		l.Take(fmt.Sprintf("k%d", i))
	}
	if n := l.Len(); n > 50 {
		t.Fatalf("tracked %d keys with a cap of 50", n)
	}
}
