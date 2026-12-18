package api

import (
	"context"
	"math"
	"net"
	"net/http"
	"net/netip"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"transform-deploy/control-plane/internal/auth"
	"transform-deploy/control-plane/internal/config"
	"transform-deploy/control-plane/internal/ratelimit"
)

// Rate-limit classes, as labels of cp_rate_limited_total.
const (
	classAnon     = "anon"
	classAPI      = "api"
	classHeavy    = "heavy"
	classAuthFail = "auth_fail"
)

// Rates is the request limiter of one process: four classes of request, each with its own
// bucket per key. A nil *Rates limits nothing.
//
//   - anon: requests that need no credentials (sign-in, token endpoints, deploy hooks),
//     keyed by client address.
//   - api: every authenticated API request, keyed by user.
//   - heavy: operations that cost real work (deploys, imports, shell tickets), keyed by user,
//     on top of api.
//   - auth_fail: requests that arrive with credentials that fail, keyed by client address. A
//     client that keeps failing is refused before its credentials are even looked at, so
//     guessing API keys or tokens is slow.
type Rates struct {
	anon, api, heavy, authFail *ratelimit.Limiter
	trusted                    []netip.Prefix
	limited                    *prometheus.CounterVec
}

// NewRates builds the limiter from the configuration and registers its counter on m.
func NewRates(l config.Limits, m *Metrics) *Rates {
	r := &Rates{
		anon: ratelimit.New(l.Anon), api: ratelimit.New(l.API),
		heavy: ratelimit.New(l.Heavy), authFail: ratelimit.New(l.AuthFail),
		trusted: l.TrustedProxies,
	}
	if m != nil {
		r.limited = m.rateLimited
	}
	return r
}

// heavyOps are the operations whose cost to the platform is out of proportion to a request,
// by the generated handler's name (the OpenAPI operationId with a capital first letter).
var heavyOps = map[string]bool{
	"DeployProject": true, "CreateDeployment": true, "ImportProject": true,
	"ListGitHubRepos": true, "ListGitHubInstallations": true, "CreateShellTicket": true,
	"UpdateServiceSettings": true, "UpdateEnv": true, "CreateDomain": true, "VerifyDomain": true,
	"CreateEnvironment": true, "CreateDeployHook": true, "CreateOrg": true, "AddMember": true,
}

// HeavyOperations lists the operations the heavy class covers (for tests and docs).
func HeavyOperations() []string {
	out := make([]string, 0, len(heavyOps))
	for k := range heavyOps {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func (r *Rates) count(class string) {
	if r != nil && r.limited != nil {
		r.limited.WithLabelValues(class).Inc()
	}
}

func tooMany(retry time.Duration) *Error {
	secs := max(1, int(math.Ceil(retry.Seconds())))
	e := newErr(http.StatusTooManyRequests, "rate_limited", "Too many requests",
		"too many requests; try again in "+strconv.Itoa(secs)+" seconds")
	e.Headers = map[string]string{"Retry-After": strconv.Itoa(secs)}
	return e
}

// ClientIP is the address the request came from. X-Forwarded-For is believed only when the
// connection itself comes from a trusted proxy, and then only from the right: the first
// address that is not a proxy is the client, so a forged left part cannot pick the key.
func ClientIP(r *http.Request, trusted []netip.Prefix) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	peer, err := netip.ParseAddr(host)
	if err != nil {
		return host
	}
	peer = peer.Unmap()
	if !within(peer, trusted) {
		return peer.String()
	}
	hops := strings.Split(strings.Join(r.Header.Values("X-Forwarded-For"), ","), ",")
	for i := len(hops) - 1; i >= 0; i-- {
		a, err := netip.ParseAddr(strings.TrimSpace(hops[i]))
		if err != nil {
			return peer.String() // a malformed chain is not believed at all
		}
		if a = a.Unmap(); !within(a, trusted) {
			return a.String()
		}
	}
	return peer.String()
}

func within(a netip.Addr, set []netip.Prefix) bool {
	for _, p := range set {
		if p.Contains(a) {
			return true
		}
	}
	return false
}

// anonPaths are the unauthenticated endpoints the anon class covers. Webhooks and the edge
// metrics ingest are left out: they prove themselves with a signature or a token and
// arrive in bursts from a few addresses.
var anonPaths = []string{"/auth/", "/registry/token", "/hooks/", "/api/v1/cli/config"}

// LimitAnon refuses a client address that calls the unauthenticated endpoints too often.
func (r *Rates) LimitAnon(h http.Handler) http.Handler {
	if r == nil || r.anon == nil {
		return h
	}
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		for _, p := range anonPaths {
			if strings.HasPrefix(req.URL.Path, p) {
				if ok, retry := r.anon.Take(ClientIP(req, r.trusted)); !ok {
					r.count(classAnon)
					writeProblem(w, req, tooMany(retry))
					return
				}
				break
			}
		}
		h.ServeHTTP(w, req)
	})
}

// LimitUser refuses a user who makes too many authenticated requests. It runs after
// authentication, so the key is the user, never an address that many users share.
func (r *Rates) LimitUser(h http.Handler) http.Handler {
	if r == nil || r.api == nil {
		return h
	}
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if p, ok := auth.FromContext(req.Context()); ok {
			if ok, retry := r.api.Take(p.UserID.String()); !ok {
				r.count(classAPI)
				writeProblem(w, req, tooMany(retry))
				return
			}
		}
		h.ServeHTTP(w, req)
	})
}

// takeHeavy charges one costly operation to the caller. Handlers of heavyOps call it
// through the strict-handler middleware.
func (r *Rates) takeHeavy(ctx context.Context, operationID string) error {
	if r == nil || r.heavy == nil || !heavyOps[operationID] {
		return nil
	}
	p, ok := auth.FromContext(ctx)
	if !ok {
		return nil
	}
	if ok, retry := r.heavy.Take(p.UserID.String()); !ok {
		r.count(classHeavy)
		return tooMany(retry)
	}
	return nil
}

// authFailed is called when a request's credentials were refused.
func (r *Rates) authFailed(req *http.Request) {
	if r != nil && r.authFail != nil {
		r.authFail.Take(ClientIP(req, r.trusted))
	}
}

// authBlocked reports whether the client address has failed authentication too often.
func (r *Rates) authBlocked(req *http.Request) (bool, time.Duration) {
	if r == nil || r.authFail == nil {
		return false, 0
	}
	return r.authFail.Blocked(ClientIP(req, r.trusted))
}
