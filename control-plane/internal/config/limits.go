package config

import (
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"

	"transform-deploy/control-plane/internal/ratelimit"
)

// Limits holds the abuse limits that do not depend on the plan: request rates and the
// caps that keep one account from filling the platform. Plan-dependent limits live in
// the plans table (internal/entitlements).
type Limits struct {
	// Rate limits, one per class of request (see internal/api/ratelimit.go). A zero
	// PerMinute turns that class off.
	Anon     ratelimit.Rule // unauthenticated endpoints, per client address
	API      ratelimit.Rule // every authenticated request, per user
	Heavy    ratelimit.Rule // costly operations (deploys, imports, shell tickets), per user
	AuthFail ratelimit.Rule // requests that arrive with bad credentials, per client address
	// TrustedProxies are the addresses whose X-Forwarded-For is believed. Empty means the
	// connection's own address is the client.
	TrustedProxies []netip.Prefix
	// RedisURL is where the rate limits are shared between api replicas (redis:// or rediss://).
	// Empty keeps every limit in the process. It may hold a password, so it is a secret.
	RedisURL string
	// RedisTimeout bounds one call to Redis; past it the request is allowed under the local limit.
	RedisTimeout time.Duration
	// MaxOwnedOrgs is how many organizations one user may own.
	MaxOwnedOrgs int
	// MaxDeployHooks is how many live deploy hooks one project may have.
	MaxDeployHooks int
}

func (r *reader) loadLimits() Limits {
	l := Limits{
		Anon:           r.rate("CP_RATE_ANON", 120, 30),
		API:            r.rate("CP_RATE_API", 1200, 200),
		Heavy:          r.rate("CP_RATE_HEAVY", 60, 20),
		AuthFail:       r.rate("CP_RATE_AUTH_FAIL", 30, 10),
		TrustedProxies: r.prefixes("CP_TRUSTED_PROXIES"),
		RedisURL:       r.secret("CP_REDIS_URL"),
		RedisTimeout:   r.dur("CP_RATE_REDIS_TIMEOUT", 50*time.Millisecond),
		MaxOwnedOrgs:   r.integer("CP_MAX_OWNED_ORGS", 10),
		MaxDeployHooks: r.integer("CP_MAX_DEPLOY_HOOKS", 20),
	}
	if l.RedisURL != "" {
		// The value is not echoed: it may carry the password.
		if u, err := url.Parse(l.RedisURL); err != nil || (u.Scheme != "redis" && u.Scheme != "rediss") || u.Host == "" {
			r.errs = append(r.errs, errors.New("CP_REDIS_URL must be a redis:// or rediss:// URL"))
		}
	}
	return l
}

// rate reads NAME_PER_MIN and NAME_BURST. PER_MIN=0 turns the class off.
func (r *reader) rate(name string, perMin, burst int) ratelimit.Rule {
	rule := ratelimit.Rule{PerMinute: perMin, Burst: burst}
	if v := r.str(name+"_PER_MIN", ""); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			r.errs = append(r.errs, fmt.Errorf("%s_PER_MIN: %q is not zero or a positive integer", name, v))
		} else {
			rule.PerMinute = n
		}
	}
	rule.Burst = r.integer(name+"_BURST", burst)
	return rule
}

// prefixes reads a comma-separated list of CIDRs or single addresses.
func (r *reader) prefixes(name string) []netip.Prefix {
	var out []netip.Prefix
	for _, s := range r.list(name, "") {
		if p, err := netip.ParsePrefix(s); err == nil {
			out = append(out, p.Masked())
		} else if a, err := netip.ParseAddr(s); err == nil {
			out = append(out, netip.PrefixFrom(a, a.BitLen()))
		} else {
			r.errs = append(r.errs, fmt.Errorf("%s: %q is not an address or a CIDR", name, strings.TrimSpace(s)))
		}
	}
	return out
}

// nonNegative reads an integer that may be zero (zero turns the thing off).
func (r *reader) nonNegative(name string, def int) int {
	v := r.str(name, "")
	if v == "" {
		return def
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 0 {
		r.errs = append(r.errs, fmt.Errorf("%s: %q is not zero or a positive integer", name, v))
		return def
	}
	return n
}
