package edge

import (
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"time"

	"transform-deploy/control-plane/internal/ratelimit"
)

// Limits keeps one tenant's traffic from crowding the others out of a shared router.
//
// Two checks run before a request is proxied:
//   - the organization's plan says how many requests a second the routers together serve for it. Each
//     router takes its share: the plan's rate divided by the routers alive (the control plane says how many
//     in its reply to each report), which is exact when a balancer spreads load evenly and errs towards
//     refusing a little early on one router that gets more than its share;
//   - a client address may not send more than ClientPerSec requests a second to one hostname, so one
//     scraper cannot use up a tenant's whole allowance.
//
// A refusal is a 429 with Retry-After. Both limits live in this process; with several routers the
// organization's limit is the division above, and a client's is per router.
type Limits struct {
	// ClientPerSec is the most requests a second one address may send to one hostname; 0 turns it off.
	ClientPerSec int
	// Live says how many routers are alive (at least 1). Nil means one.
	Live func() int
	// TrustForwarded reads the client from X-Forwarded-For (the last entry, which our balancer wrote).
	TrustForwarded bool

	mu     sync.Mutex
	byRate map[int]*ratelimit.Limiter // organization buckets, one limiter per per-router rate
	client *ratelimit.Limiter
}

// Allow decides whether a request to rt from the client is let through. When it is not, scope says
// which limit refused it ("organization" or "client") and retry how long to wait.
func (l *Limits) Allow(rt *Route, r *http.Request) (ok bool, retry time.Duration, scope string) {
	if l == nil {
		return true, 0, ""
	}
	if rt.OrgRate > 0 {
		perRouter := (rt.OrgRate + l.live() - 1) / l.live() // rounded up: every router can serve something
		if ok, retry := l.orgLimiter(perRouter).Take(rt.OrgID.String()); !ok {
			return false, retry, "organization"
		}
	}
	if l.ClientPerSec > 0 {
		if cl := l.clientLimiter(); cl != nil {
			if ok, retry := cl.Take(clip(rt.Host, 253) + "|" + l.clientIP(r)); !ok {
				return false, retry, "client"
			}
		}
	}
	return true, 0, ""
}

func (l *Limits) live() int {
	if l.Live == nil {
		return 1
	}
	return max(l.Live(), 1)
}

// orgLimiter is the limiter for buckets refilling at perSec a second. An organization whose rate
// changes (a new plan, a router joining) moves to another limiter and starts with a full bucket.
func (l *Limits) orgLimiter(perSec int) *ratelimit.Limiter {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.byRate == nil {
		l.byRate = map[int]*ratelimit.Limiter{}
	}
	lim := l.byRate[perSec]
	if lim == nil {
		lim = ratelimit.New(ratelimit.Rule{PerMinute: perSec * 60, Burst: perSec * 2})
		l.byRate[perSec] = lim
	}
	return lim
}

func (l *Limits) clientLimiter() *ratelimit.Limiter {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.client == nil {
		l.client = ratelimit.New(ratelimit.Rule{PerMinute: l.ClientPerSec * 60, Burst: l.ClientPerSec * 2})
	}
	return l.client
}

// clientIP is the address the request came from. Behind a balancer we trust, it is the last entry of
// X-Forwarded-For (what the balancer saw), never the first (what the client claims).
func (l *Limits) clientIP(r *http.Request) string {
	if l.TrustForwarded {
		parts := strings.Split(strings.Join(r.Header.Values("X-Forwarded-For"), ","), ",")
		if a, err := netip.ParseAddr(strings.TrimSpace(parts[len(parts)-1])); err == nil {
			return a.Unmap().String()
		}
	}
	if host, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
		return host
	}
	return r.RemoteAddr
}

// refuse answers a request that a limit refused.
func refuse(w http.ResponseWriter, retry time.Duration, scope string) {
	secs := max(1, int((retry+time.Second-1)/time.Second))
	w.Header().Set("Retry-After", strconv.Itoa(secs))
	msg := "too many requests; try again shortly"
	if scope == "organization" {
		msg = "this service is receiving more requests than its plan allows; try again shortly"
	}
	http.Error(w, msg, http.StatusTooManyRequests)
}
