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
	// Login is sign-in, sign-up and password requests, per client address and per account.
	Login ratelimit.Rule
	// TrustedProxies are the addresses whose X-Forwarded-For is believed. Empty means the
	// connection's own address is the client.
	TrustedProxies []netip.Prefix
	// RedisURL is where the rate limits are shared between api replicas (redis:// or rediss://).
	// Empty keeps every limit in the process. It may hold a password, so it is a secret.
	RedisURL string
	// RedisTimeout bounds one call to Redis; past it the request is allowed under the local limit.
	RedisTimeout time.Duration
	// AuditRetention is how long the audit log is kept before it is archived and deleted (CP_AUDIT_RETENTION,
	// default 400 days); 0 keeps it forever. HostEventRetention is the same for hosts' own events
	// (CP_HOST_EVENT_RETENTION, 90 days). The timeline and deployment history follow the plan instead.
	AuditRetention, HostEventRetention time.Duration
	// RetentionInterval is how often old rows are looked for (CP_RETENTION_INTERVAL, hourly); 0 turns retention off.
	RetentionInterval time.Duration
	// RetentionWithoutArchive allows deleting expired rows when no object storage is configured to keep a copy
	// (CP_RETENTION_WITHOUT_ARCHIVE). Without it, nothing is deleted unless it could be archived first.
	RetentionWithoutArchive bool
	// MaxOwnedOrgs is how many organizations one user may own.
	MaxOwnedOrgs int
	// MaxDeployHooks is how many live deploy hooks one project may have.
	MaxDeployHooks int
}

func (r *reader) loadLimits() Limits {
	l := Limits{
		Anon:                    r.rate("CP_RATE_ANON", 120, 30),
		API:                     r.rate("CP_RATE_API", 1200, 200),
		Heavy:                   r.rate("CP_RATE_HEAVY", 60, 20),
		AuthFail:                r.rate("CP_RATE_AUTH_FAIL", 30, 10),
		Login:                   r.rate("CP_RATE_LOGIN", 10, 10),
		TrustedProxies:          r.prefixes("CP_TRUSTED_PROXIES"),
		RedisURL:                r.secret("CP_REDIS_URL"),
		RedisTimeout:            r.dur("CP_RATE_REDIS_TIMEOUT", 50*time.Millisecond),
		AuditRetention:          r.durOrZero("CP_AUDIT_RETENTION", 400*24*time.Hour),
		HostEventRetention:      r.durOrZero("CP_HOST_EVENT_RETENTION", 90*24*time.Hour),
		RetentionInterval:       r.durOrZero("CP_RETENTION_INTERVAL", time.Hour),
		RetentionWithoutArchive: r.boolean("CP_RETENTION_WITHOUT_ARCHIVE", false),
		MaxOwnedOrgs:            r.integer("CP_MAX_OWNED_ORGS", 10),
		MaxDeployHooks:          r.integer("CP_MAX_DEPLOY_HOOKS", 20),
	}
	for _, d := range []struct {
		name string
		v    time.Duration
	}{{"CP_AUDIT_RETENTION", l.AuditRetention}, {"CP_HOST_EVENT_RETENTION", l.HostEventRetention}, {"CP_RETENTION_INTERVAL", l.RetentionInterval}} {
		if d.v < 0 {
			r.errs = append(r.errs, errors.New(d.name+" must not be negative (0 turns it off)"))
		}
	}
	if l.RetentionInterval > 0 && l.RetentionInterval < time.Minute {
		r.errs = append(r.errs, errors.New("CP_RETENTION_INTERVAL must be at least 1m"))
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

// durOrZero reads a duration where a plain 0 is allowed and means "off" (negative values are refused by the caller).
func (r *reader) durOrZero(name string, def time.Duration) time.Duration {
	if strings.TrimSpace(r.str(name, "")) == "0" {
		return 0
	}
	return r.dur(name, def)
}
