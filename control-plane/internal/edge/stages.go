package edge

import (
	"net/http"
	"time"

	"transform-deploy/control-plane/internal/requestlog"
)

// The order a request passes through the router. The dashboard draws it (web/src/lib/firewall.ts EXEC_ORDER and
// web/src/lib/cdn.ts ROUTING_ORDER), so it has to be true:
//
//  1. system hosts (OTLP, blob, sandbox ports), before the route table
//  2. route lookup: no route is 404, a suspended service 503
//  3. Reserved: paths under /_transform/ that must answer before the firewall (a challenge's answer, the protection
//     login and its callback)
//  4. Firewall: system bypasses, Attack Mode, IP blocks, custom rules, bot management, managed rulesets
//  5. the organization's plan rate and the per-client limit
//  6. Protection: deployment protection of non-production deployments
//  7. Beacons: /_transform/insights.js and the vitals beacon
//  8. Redirects (first match), then Routing rules (top to bottom; a rewrite or a redirect ends the chain)
//  9. Cache (a hit is served here)
// 10. Sleep: a sleeping service holds the request and is woken
// 11. the static site or the service
//
// Each stage is one platform area's, in its own file; a nil stage is that area turned off.

// Exchange is one request on its way through the stages.
type Exchange struct {
	// W is where a stage answers; what is written there is counted and logged like any answer.
	W http.ResponseWriter
	R *http.Request
	// Route is the hostname's route; Facts is who sent the request.
	Route *Route
	Facts Facts
	ID    string
	Start time.Time

	// Kind says what answered, for metrics and logs; a stage that answers sets it ("firewall", "redirect", ...).
	Kind string
	// Cache is the cache result (HIT, MISS or BYPASS, the default).
	Cache string
	// FirewallAction and FirewallRule are the firewall's decision (allowed unless a stage says otherwise).
	FirewallAction, FirewallRule string
	// RoutePattern names the route the request matched, when a stage knows better than the router's guess.
	RoutePattern string
	// SkipClientLimit is set by a system bypass: the request is not counted against the per-client rate limit (the
	// organization's plan rate still applies).
	SkipClientLimit bool

	rec  *recorder
	done []func()
}

// OnDone runs f once the request has been answered (the cache keeps a response this way).
func (x *Exchange) OnDone(f func()) { x.done = append(x.done, f) }

// SetResponseHeader sets a header on whatever answers the request, the service's own response included (a routing
// rule's response_header action).
func (x *Exchange) SetResponseHeader(name, value string) {
	if x.rec.extra == nil {
		x.rec.extra = http.Header{}
	}
	x.rec.extra.Set(name, value)
}

// Stage is one platform area's step. Serve returns true when it answered the request, which ends it.
type Stage interface {
	Serve(x *Exchange) bool
}

// StageFunc is a function as a Stage.
type StageFunc func(x *Exchange) bool

// Serve implements Stage.
func (f StageFunc) Serve(x *Exchange) bool { return f(x) }

// SystemHosts answers hostnames that are the platform's own (the OTLP endpoint, blob stores, sandbox ports) before
// the route table is consulted; it returns nil for a hostname that is not one of them.
type SystemHosts func(host string) http.Handler

func (h *Handler) stage(s Stage, x *Exchange) bool { return s != nil && s.Serve(x) }

// counted reports whether an answer of this kind is the tenant's: in its metrics and its request log. Requests for
// no site and for a suspended service are nobody's.
func counted(kind string) bool { return kind != "unknown" && kind != "suspended" && kind != "system" }

// recordOf is what the request log keeps of x.
func (h *Handler) recordOf(x *Exchange, elapsed time.Duration, in int64) requestlog.Record {
	r := h.record(x.R, x.rec, x.Route, x.Start, elapsed, in, x.Facts)
	if x.Cache != "" {
		r.Cache = x.Cache
	}
	if x.FirewallAction != "" {
		r.FirewallAction, r.FirewallRule = x.FirewallAction, x.FirewallRule
	}
	if x.RoutePattern != "" {
		r.Route = x.RoutePattern
	}
	return r
}
