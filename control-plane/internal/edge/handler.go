package edge

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httputil"
	"regexp"
	"strconv"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"transform-deploy/control-plane/internal/requestlog"
)

// Handler routes requests by Host: to a container service's upstream, or to a static site's files.
type Handler struct {
	Table func() *Table
	Log   *slog.Logger
	// Sites serves static sites; nil answers 503 for them.
	Sites SiteStore
	// Transport carries proxied requests.
	Transport http.RoundTripper
	Breakers  *Breakers
	// TrustForwarded keeps a client-supplied X-Forwarded-For (a trusted load balancer set it).
	TrustForwarded bool
	Metrics        *Metrics
	// Telemetry counts requests per service for the control plane; nil counts nothing.
	Telemetry *Telemetry
	// Limits refuses requests past an organization's plan or one client's share; nil limits nothing.
	Limits *Limits
	// Geo says where clients are; nil knows nothing (every country is unknown).
	Geo Geo
	// Bots classifies user agents; nil uses KnownBots.
	Bots Bots
	// RequestLog, when true, reports every request served for a tenant to the control plane's request log (through
	// Telemetry); off, only the counters are reported.
	RequestLog bool
}

// Metrics are the router's counters.
type Metrics struct {
	requests *prometheus.CounterVec
	duration *prometheus.HistogramVec
	routes   prometheus.Gauge
	open     prometheus.Gauge
}

// NewMetrics registers the router's metrics on reg.
func NewMetrics(reg prometheus.Registerer) *Metrics {
	m := &Metrics{
		requests: prometheus.NewCounterVec(prometheus.CounterOpts{Name: "edge_requests_total", Help: "Requests by kind of target and status class."}, []string{"kind", "class"}),
		duration: prometheus.NewHistogramVec(prometheus.HistogramOpts{Name: "edge_request_seconds", Help: "Time to answer.", Buckets: prometheus.ExponentialBuckets(0.005, 2.5, 10)}, []string{"kind"}),
		routes:   prometheus.NewGauge(prometheus.GaugeOpts{Name: "edge_routes", Help: "Hostnames in the route table."}),
		open:     prometheus.NewGauge(prometheus.GaugeOpts{Name: "edge_open_breakers", Help: "Upstreams the router has stopped sending traffic to."}),
	}
	reg.MustRegister(m.requests, m.duration, m.routes, m.open)
	return m
}

// SetRoutes records the size of the route table.
func (m *Metrics) SetRoutes(n int) {
	if m != nil {
		m.routes.Set(float64(n))
	}
}

var reRequestID = regexp.MustCompile(`^[A-Za-z0-9._-]{8,64}$`)

// requestID keeps a well-formed id the client (or a proxy before us) sent, so a request can be
// followed across systems, and makes one otherwise. Anything else is replaced: the id goes into logs.
func requestID(r *http.Request) string {
	if id := r.Header.Get("X-Request-Id"); reRequestID.MatchString(id) {
		return id
	}
	var b [12]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

type recorder struct {
	http.ResponseWriter
	status int
	bytes  int64
	// start is when the request arrived and first when the response began (time to first byte).
	start time.Time
	first time.Duration
}

func (r *recorder) began() {
	if r.first == 0 && !r.start.IsZero() {
		r.first = max(time.Since(r.start), time.Nanosecond)
	}
}

func (r *recorder) WriteHeader(code int) {
	if r.status == 0 {
		r.status = code
		r.began()
	}
	r.ResponseWriter.WriteHeader(code)
}

func (r *recorder) Write(p []byte) (int, error) {
	if r.status == 0 {
		r.status = http.StatusOK
		r.began()
	}
	n, err := r.ResponseWriter.Write(p)
	r.bytes += int64(n)
	return n, err
}

// Unwrap lets http.ResponseController reach the real writer: flushing and connection upgrades
// (websockets) depend on it.
func (r *recorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	id := requestID(r)
	w.Header().Set("X-Request-Id", id)
	rec := &recorder{ResponseWriter: w, start: start}
	var body *countingBody
	if r.Body != nil && r.Body != http.NoBody {
		body = &countingBody{ReadCloser: r.Body}
		r.Body = body
	}

	kind, route, upstream := "unknown", (*Route)(nil), ""
	if host, ok := NormalizeHost(r.Host); ok {
		if rt, found := h.Table().Lookup(host); found {
			route = rt
		}
	}
	switch {
	case route == nil:
		http.Error(rec, "no site is served at this address", http.StatusNotFound)
	case route.Suspended:
		kind = "suspended"
		w.Header().Set("Retry-After", "300")
		msg := "this service is suspended"
		if route.OrgSuspended {
			msg = "this site is unavailable" // the platform, not the owner, stopped it
		}
		http.Error(rec, msg, http.StatusServiceUnavailable)
	case h.refused(rec, r, route):
		kind = "limited"
	case route.Static:
		kind = "static"
		h.serveSite(rec, r, route)
	default:
		kind, upstream = "container", route.Upstream
		h.proxy(rec, r, route, id)
	}
	if rec.status == 0 {
		rec.status = http.StatusOK
	}
	elapsed := time.Since(start)
	if h.Metrics != nil {
		h.Metrics.requests.WithLabelValues(kind, strconv.Itoa(rec.status/100)+"xx").Inc()
		h.Metrics.duration.WithLabelValues(kind).Observe(elapsed.Seconds())
	}
	if h.Telemetry != nil && route != nil && (kind == "container" || kind == "static" || kind == "limited") {
		in := r.ContentLength
		if body != nil {
			in = max(in, body.n)
		}
		h.Telemetry.Record(route.ServiceEnvID, rec.status, in, rec.bytes, elapsed)
		if h.RequestLog {
			h.Telemetry.AddRecord(h.record(r, rec, route, start, elapsed, in))
		}
	}
	h.access(r, rec, route, id, kind, upstream, elapsed)
}

// refused answers 429 and says so when a limit refuses the request.
func (h *Handler) refused(w http.ResponseWriter, r *http.Request, rt *Route) bool {
	ok, retry, scope := h.Limits.Allow(rt, r)
	if ok {
		return false
	}
	refuse(w, retry, scope)
	return true
}

// access writes the access log: one line per request. Query strings, headers, cookies and bodies are
// never logged (they carry tokens).
func (h *Handler) access(r *http.Request, rec *recorder, rt *Route, id, kind, upstream string, d time.Duration) {
	level := slog.LevelInfo
	if rec.status >= 500 {
		level = slog.LevelWarn
	}
	attrs := []any{
		"request_id", id, "kind", kind, "host", clip(r.Host, 253), "method", r.Method, "path", clip(r.URL.Path, 512),
		"status", rec.status, "bytes", rec.bytes, "ms", d.Milliseconds(), "remote", remoteIP(r), "user_agent", clip(r.UserAgent(), 200),
	}
	if rt != nil {
		attrs = append(attrs, "org", rt.Org, "service", rt.Service, "service_env_id", rt.ServiceEnvID.String())
	}
	if upstream != "" {
		attrs = append(attrs, "upstream", upstream)
	}
	h.Log.Log(r.Context(), level, "request", attrs...)
}

func clip(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

func remoteIP(r *http.Request) string {
	if host, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
		return host
	}
	return r.RemoteAddr
}

func (h *Handler) proxy(w http.ResponseWriter, r *http.Request, rt *Route, id string) {
	h.forward(w, r, rt, id, rt.candidates())
}

// forward sends the request to the first of the candidate upstreams whose breaker lets it through. When
// that one cannot be reached at all and the request can be sent again (it has no body that was already
// read), the next candidate is tried: an instance that died must not fail requests while others run.
func (h *Handler) forward(w http.ResponseWriter, r *http.Request, rt *Route, id string, cands []string) {
	var up string
	for len(cands) > 0 {
		cand := cands[0]
		cands = cands[1:]
		if h.Breakers.Allow(cand) {
			up = cand
			break
		}
	}
	if up == "" {
		w.Header().Set("Retry-After", "5")
		http.Error(w, "this service is not answering; try again shortly", http.StatusServiceUnavailable)
		return
	}
	// What the client used: the connection itself, or what a load balancer we trust says it terminated.
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	} else if p := r.Header.Get("X-Forwarded-Proto"); h.TrustForwarded && (p == "https" || p == "http") {
		scheme = p
	}
	rp := &httputil.ReverseProxy{
		Transport: h.Transport,
		ErrorLog:  slog.NewLogLogger(h.Log.Handler(), slog.LevelWarn),
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.Out.URL.Scheme, pr.Out.URL.Host = "http", up
			pr.Out.Host = pr.In.Host // the application sees the name the client used
			if h.TrustForwarded {
				if xff := pr.In.Header["X-Forwarded-For"]; len(xff) > 0 {
					pr.Out.Header["X-Forwarded-For"] = xff
				}
			}
			pr.SetXForwarded()
			pr.Out.Header.Set("X-Forwarded-Proto", scheme)
			pr.Out.Header.Set("X-Request-Id", id)
		},
		ModifyResponse: func(resp *http.Response) error {
			h.Breakers.Success(up)
			resp.Header.Set("X-Request-Id", id)
			return nil
		},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			switch {
			case errors.Is(err, context.Canceled):
				// The client went away; nothing is wrong with the upstream.
				h.Breakers.Release(up)
				w.WriteHeader(499)
				return
			case Unreachable(err):
				h.Breakers.Failure(up)
				if len(cands) > 0 && (r.Body == nil || r.Body == http.NoBody) {
					h.forward(w, r, rt, id, cands)
					return
				}
				http.Error(w, "this service is not reachable", http.StatusBadGateway)
			case errors.Is(err, context.DeadlineExceeded) || isTimeout(err):
				h.Breakers.Release(up)
				http.Error(w, "this service took too long to answer", http.StatusGatewayTimeout)
			default:
				h.Breakers.Release(up)
				h.Log.WarnContext(r.Context(), "edge: proxy error", "request_id", id, "upstream", up, "err", err)
				http.Error(w, "bad gateway", http.StatusBadGateway)
			}
		},
	}
	rp.ServeHTTP(w, r)
}

func isTimeout(err error) bool {
	var ne net.Error
	return errors.As(err, &ne) && ne.Timeout()
}

// countingBody counts the bytes of a request body as the upstream reads them.
type countingBody struct {
	io.ReadCloser
	n int64
}

func (c *countingBody) Read(p []byte) (int, error) {
	n, err := c.ReadCloser.Read(p)
	c.n += int64(n)
	return n, err
}

// record is what the request log keeps of one request. Of the query string only the five utm_* parameters are kept;
// no header but the user agent and the referrer, no cookie, no body.
func (h *Handler) record(r *http.Request, rec *recorder, rt *Route, start time.Time, elapsed time.Duration, in int64) requestlog.Record {
	f := h.facts(r)
	q := r.URL.Query()
	host, _ := NormalizeHost(r.Host)
	route := r.URL.Path
	if !rt.Static {
		route = RoutePattern(r.URL.Path)
	}
	out := requestlog.Record{
		TS: start.UnixMilli(), ServiceEnvID: rt.ServiceEnvID, Host: host, Path: clip(r.URL.Path, 512), Route: route,
		Method: r.Method, Status: rec.status, MS: int(elapsed.Milliseconds()), TTFBMS: int(rec.first.Milliseconds()),
		BytesIn: max(in, 0), BytesOut: rec.bytes, Cache: requestlog.CacheBypass,
		IP: f.IPText(), Country: f.Country, ASN: f.ASN, ASName: f.ASName, UA: clip(r.UserAgent(), 300),
		BotName: f.Bot.Name, BotCategory: f.Bot.Category, BotVerified: f.Bot.Verified, Referrer: clip(r.Referer(), 512),
		UTMSource: clip(q.Get("utm_source"), 200), UTMMedium: clip(q.Get("utm_medium"), 200), UTMCampaign: clip(q.Get("utm_campaign"), 200),
		UTMTerm: clip(q.Get("utm_term"), 200), UTMContent: clip(q.Get("utm_content"), 200),
	}
	if rec.first == 0 {
		out.TTFBMS = out.MS
	}
	return out
}
