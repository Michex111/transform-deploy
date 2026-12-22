package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"log/slog"
	"math"
	"net"
	"net/http"
	"net/netip"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/redis/go-redis/v9"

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
	classLogin    = "login"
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
	anon, api, heavy, authFail ratelimit.Store
	login                      ratelimit.Store
	// edgeIngest limits each router's reports; a router reports every few seconds.
	edgeIngest ratelimit.Store
	// edgeWake limits each router's asks to wake services: one per sleeping service it has a visitor for (the router
	// shares an ask between the requests that arrive together), so many more than its reports.
	edgeWake ratelimit.Store
	trusted  []netip.Prefix
	limited  *prometheus.CounterVec
	client   *redis.Client
}

// NewRates builds the limiter from the configuration and registers its counters on m. With
// CP_REDIS_URL the buckets are shared by every replica through Redis (and a failing Redis is
// logged and counted, never a refusal); without it each process limits on its own.
func NewRates(l config.Limits, m *Metrics, log *slog.Logger) (*Rates, error) {
	r := &Rates{trusted: l.TrustedProxies}
	r.edgeIngest = ratelimit.Local(ratelimit.New(ratelimit.Rule{PerMinute: 120, Burst: 10}))
	r.edgeWake = ratelimit.Local(ratelimit.New(ratelimit.Rule{PerMinute: 1200, Burst: 100}))
	if m != nil {
		r.limited = m.rateLimited
	}
	var shared func(class string, rule ratelimit.Rule) ratelimit.Store
	if l.RedisURL != "" {
		opt, err := redis.ParseURL(l.RedisURL)
		if err != nil {
			return nil, errors.New("CP_REDIS_URL is not a valid Redis URL") // the text may hold the password
		}
		opt.DialTimeout, opt.ReadTimeout, opt.WriteTimeout = l.RedisTimeout, l.RedisTimeout, l.RedisTimeout
		opt.MaxRetries = -1 // a slow limiter must fail open, not retry
		r.client = redis.NewClient(opt)
		quiet := ratelimit.Throttle(30 * time.Second)
		failed := func(err error) {
			if m != nil {
				m.limiterErrors.Inc()
			}
			if log != nil && quiet() {
				log.Warn("rate limiter: the shared store failed; limiting per process until it answers", "err", err)
			}
		}
		shared = func(class string, rule ratelimit.Rule) ratelimit.Store {
			loc := ratelimit.New(rule)
			if loc == nil {
				return nil
			}
			return &ratelimit.Tiered{Local: loc, Remote: ratelimit.NewRedis(r.client, "rl:"+class, rule), OnError: failed}
		}
	} else {
		shared = func(_ string, rule ratelimit.Rule) ratelimit.Store { return ratelimit.Local(ratelimit.New(rule)) }
	}
	r.anon, r.api = shared(classAnon, l.Anon), shared(classAPI, l.API)
	r.heavy, r.authFail = shared(classHeavy, l.Heavy), shared(classAuthFail, l.AuthFail)
	r.login = shared(classLogin, l.Login)
	return r, nil
}

// Close releases the connection to Redis, if any.
func (r *Rates) Close() error {
	if r == nil || r.client == nil {
		return nil
	}
	return r.client.Close()
}

// take spends a token and turns a refusal into the error to answer with. The store's errors never
// reach here as errors: Tiered has already allowed the request.
func take(ctx context.Context, s ratelimit.Store, key string) (bool, time.Duration) {
	if s == nil {
		return true, 0
	}
	ok, retry, err := s.Take(ctx, key)
	if err != nil {
		return true, 0 // a bare store that cannot answer must not refuse
	}
	return ok, retry
}

func blocked(ctx context.Context, s ratelimit.Store, key string) (bool, time.Duration) {
	if s == nil {
		return false, 0
	}
	b, retry, err := s.Blocked(ctx, key)
	if err != nil {
		return false, 0
	}
	return b, retry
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

// takeLogin limits password and email attempts, both from one address and against one account. The
// account is hashed: a limiter shared through Redis must not collect addresses.
func (r *Rates) takeLogin(req *http.Request, account string) error {
	if r == nil || r.login == nil {
		return nil
	}
	keys := []string{"ip:" + ClientIP(req, r.trusted)}
	if account != "" {
		sum := sha256.Sum256([]byte(strings.ToLower(account)))
		keys = append(keys, "account:"+hex.EncodeToString(sum[:16]))
	}
	for _, key := range keys {
		if ok, retry := take(req.Context(), r.login, key); !ok {
			r.count(classLogin)
			return tooMany(retry)
		}
	}
	return nil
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
var anonPaths = []string{"/auth/", "/api/v1/auth/", "/registry/token", "/hooks/", "/api/v1/cli/config"}

// LimitAnon refuses a client address that calls the unauthenticated endpoints too often.
func (r *Rates) LimitAnon(h http.Handler) http.Handler {
	if r == nil || r.anon == nil {
		return h
	}
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		for _, p := range anonPaths {
			if strings.HasPrefix(req.URL.Path, p) {
				if ok, retry := take(req.Context(), r.anon, ClientIP(req, r.trusted)); !ok {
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
			if ok, retry := take(req.Context(), r.api, p.UserID.String()); !ok {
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
	if ok, retry := take(ctx, r.heavy, p.UserID.String()); !ok {
		r.count(classHeavy)
		return tooMany(retry)
	}
	return nil
}

// authFailed is called when a request's credentials were refused.
func (r *Rates) authFailed(req *http.Request) {
	if r != nil && r.authFail != nil {
		take(req.Context(), r.authFail, ClientIP(req, r.trusted))
	}
}

// authBlocked reports whether the client address has failed authentication too often.
func (r *Rates) authBlocked(req *http.Request) (bool, time.Duration) {
	if r == nil || r.authFail == nil {
		return false, 0
	}
	return blocked(req.Context(), r.authFail, ClientIP(req, r.trusted))
}
