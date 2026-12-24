package edge

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httputil"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/google/uuid"

	"transform-deploy/control-plane/internal/cdn"
	"transform-deploy/control-plane/internal/store"
	"transform-deploy/control-plane/internal/webhooks"
)

// The CDN at the router: redirects (the first match wins), routing rules (top to bottom; a rewrite or a redirect ends
// the chain), and the edge cache (internal/cdn). Purges are events: the source applies each one once, in order.

// CdnPolicy is part "cdn" of a service environment's configuration.
type CdnPolicy struct {
	Router *cdn.Router
}

// CdnSource loads redirects and routing rules, and applies new purges to the router's cache.
type CdnSource struct {
	Cache *cdn.Cache

	mu      sync.Mutex
	seq     int64
	started bool
	cache   map[uuid.UUID]compiledCdn
}

type compiledCdn struct {
	sum    [32]byte
	router *cdn.Router
}

// Name implements ConfigSource.
func (*CdnSource) Name() string { return "cdn" }

// Load implements ConfigSource.
func (s *CdnSource) Load(ctx context.Context, st *store.Store) (map[uuid.UUID]any, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.applyPurges(ctx, st); err != nil {
		return nil, err
	}
	rows, err := st.ListCdnConfigs(ctx)
	if err != nil || len(rows) == 0 {
		s.cache = nil
		return nil, err
	}
	next := make(map[uuid.UUID]compiledCdn, len(rows))
	out := make(map[uuid.UUID]any, len(rows))
	for _, r := range rows {
		sum := sha256.Sum256(append(append([]byte{}, r.Redirects...), r.Routes...))
		c, ok := s.cache[r.ServiceEnvID]
		if !ok || c.sum != sum {
			var redirects []cdn.Redirect
			var rules []cdn.Rule
			if err := json.Unmarshal(r.Redirects, &redirects); err != nil {
				return nil, err
			}
			if err := json.Unmarshal(r.Routes, &rules); err != nil {
				return nil, err
			}
			router, err := cdn.Compile(redirects, rules)
			if err != nil {
				return nil, err
			}
			c = compiledCdn{sum: sum, router: router}
		}
		next[r.ServiceEnvID] = c
		out[r.ServiceEnvID] = &CdnPolicy{Router: c.router}
	}
	s.cache = next
	return out, nil
}

// applyPurges applies purges made since the last load. A router that just started has an empty cache, so it starts
// from the newest purge.
func (s *CdnSource) applyPurges(ctx context.Context, st *store.Store) error {
	if !s.started {
		seq, err := st.MaxPurgeSeq(ctx)
		if err != nil {
			return err
		}
		s.seq, s.started = seq, true
		return nil
	}
	rows, err := st.PurgesSince(ctx, s.seq)
	if err != nil {
		return err
	}
	for _, p := range rows {
		kind := p.Kind
		if kind == "all" || p.Layer == "origin" {
			// The static origin is object storage, which keeps no stale copies; what the router kept of it goes.
			kind = "all"
		}
		s.Cache.Purge(p.ServiceEnvID, kind, p.Targets)
		s.seq = p.Seq
	}
	return nil
}

func cdnPolicy(x *Exchange) *CdnPolicy {
	p, _ := x.Route.Env.Part("cdn").(*CdnPolicy)
	return p
}

// RedirectStage answers requests whose path has a redirect.
type RedirectStage struct{}

// Serve implements Stage.
func (RedirectStage) Serve(x *Exchange) bool {
	p := cdnPolicy(x)
	if p == nil {
		return false
	}
	rd, ok := p.Router.Redirect(x.R.URL.Path)
	if !ok {
		return false
	}
	to := rd.Destination
	if x.R.URL.RawQuery != "" && !strings.Contains(to, "?") {
		to += "?" + x.R.URL.RawQuery
	}
	x.RoutePattern = rd.Source
	http.Redirect(x.W, x.R, to, rd.Status)
	return true
}

// RoutingStage applies routing rules.
type RoutingStage struct {
	// AllowPrivateRewrites lets a rewrite to an absolute address reach private addresses (tests); otherwise only
	// public addresses are dialed, as for webhooks.
	AllowPrivateRewrites bool

	once      sync.Once
	transport http.RoundTripper
}

// Serve implements Stage.
func (s *RoutingStage) Serve(x *Exchange) bool {
	p := cdnPolicy(x)
	if p == nil {
		return false
	}
	r := x.R
	q := r.URL.Query()
	out := p.Router.Route(cdn.Request{Path: r.URL.Path, Host: x.Route.Host, Method: r.Method, Header: r.Header.Get, Query: q.Get,
		Cookie: func(name string) string {
			if c, err := r.Cookie(name); err == nil {
				return c.Value
			}
			return ""
		}})
	if len(out.Rules) == 0 {
		return false
	}
	for _, h := range out.ResponseHeaders {
		x.SetResponseHeader(h[0], h[1])
	}
	for _, h := range out.RequestHeaders {
		r.Header.Set(h[0], h[1])
	}
	if len(out.Query) > 0 {
		for _, kv := range out.Query {
			q.Set(kv[0], kv[1])
		}
		r.URL.RawQuery = q.Encode()
	}
	switch {
	case out.Redirect != "":
		http.Redirect(x.W, r, out.Redirect, out.RedirectStatus)
		return true
	case out.Status != 0:
		x.W.Header().Set("Content-Type", "text/plain; charset=utf-8")
		x.W.WriteHeader(out.Status)
		if out.Status >= 200 && out.Status != http.StatusNoContent && out.Status != http.StatusNotModified {
			_, _ = x.W.Write([]byte(http.StatusText(out.Status) + "\n"))
		}
		return true
	case strings.HasPrefix(out.Rewrite, "http://") || strings.HasPrefix(out.Rewrite, "https://"):
		s.external(x, out.Rewrite)
		return true
	case out.Rewrite != "":
		u, err := url.Parse(out.Rewrite)
		if err != nil {
			return false
		}
		r.URL.Path, r.URL.RawPath = u.Path, ""
		if u.RawQuery != "" {
			merged := r.URL.Query()
			for k, vs := range u.Query() {
				merged[k] = vs
			}
			r.URL.RawQuery = merged.Encode()
		}
	}
	return false
}

// external serves a rewrite to another origin: the router fetches the address and answers with what it says.
func (s *RoutingStage) external(x *Exchange, to string) {
	u, err := url.Parse(to)
	if err != nil {
		http.Error(x.W, "bad rewrite", http.StatusBadGateway)
		return
	}
	s.once.Do(func() {
		d := &net.Dialer{Timeout: 5 * time.Second}
		if !s.AllowPrivateRewrites {
			d.Control = func(_, address string, _ syscall.RawConn) error {
				host, _, err := net.SplitHostPort(address)
				if err != nil {
					return err
				}
				ip, err := netip.ParseAddr(host)
				if err != nil || !webhooks.Public(ip) {
					return errors.New("rewrites reach public addresses only")
				}
				return nil
			}
		}
		s.transport = &http.Transport{Proxy: nil, DialContext: d.DialContext, ResponseHeaderTimeout: 30 * time.Second, DisableCompression: true}
	})
	rp := &httputil.ReverseProxy{
		Transport: s.transport,
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.Out.URL.Scheme, pr.Out.URL.Host, pr.Out.Host = u.Scheme, u.Host, u.Host
			pr.Out.URL.Path, pr.Out.URL.RawPath = u.Path, ""
			if u.RawQuery != "" {
				pr.Out.URL.RawQuery = u.RawQuery
			}
			pr.Out.Header.Del("Cookie") // the visitor's cookies for this site are not another origin's
			pr.Out.Header.Del("Authorization")
		},
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, _ error) {
			http.Error(w, "the rewrite's destination did not answer", http.StatusBadGateway)
		},
	}
	rp.ServeHTTP(x.W, x.R)
}

// CacheStage answers from the edge cache, and keeps what the service allows to be kept.
type CacheStage struct {
	Cache *cdn.Cache
	Now   func() time.Time
}

func (c *CacheStage) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

// Serve implements Stage.
func (c *CacheStage) Serve(x *Exchange) bool {
	r := x.R
	if c.Cache == nil || !cdn.Cacheable(r) || x.Route.Suspended {
		return false
	}
	key := cdn.Key(x.Route.ServiceEnvID, x.Route.Host, r.URL.RequestURI(), r.Header.Get("Accept-Encoding"))
	now := c.now()
	if e, ok := c.Cache.Get(key, now); ok {
		x.Cache = "HIT"
		h := x.W.Header()
		for k, vs := range e.Header {
			h[k] = vs
		}
		h.Set("Age", strconv.Itoa(int(now.Sub(e.Stored).Seconds())))
		h.Set("X-Transform-Cache", "HIT")
		x.W.WriteHeader(e.Status)
		if r.Method != http.MethodHead {
			_, _ = x.W.Write(e.Body)
		}
		return true
	}
	x.Cache = "MISS"
	cw := &captureWriter{ResponseWriter: x.W}
	x.W = cw
	x.OnDone(func() {
		if cw.overflow || cw.status == 0 || r.Method != http.MethodGet {
			return
		}
		ttl, ok := cdn.Storable(cw.status, cw.header)
		if !ok {
			return
		}
		h := cw.header.Clone()
		h.Del("Date")
		h.Del("X-Request-Id")
		c.Cache.Put(key, &cdn.Entry{Status: cw.status, Header: h, Body: cw.body.Bytes(), Stored: now, Expires: now.Add(ttl),
			Tags: cw.tags, Env: x.Route.ServiceEnvID, Path: r.URL.Path})
	})
	return false
}

// captureWriter passes a response on and keeps a copy (up to the cache's limit), without the Cache-Tag header.
type captureWriter struct {
	http.ResponseWriter
	status   int
	header   http.Header
	tags     []string
	body     bytes.Buffer
	overflow bool
}

func (w *captureWriter) WriteHeader(code int) {
	if w.status == 0 {
		w.status = code
		h := w.Header()
		w.tags = cdn.Tags(h)
		h.Del(cdn.CacheTagHeader)
		h.Set("X-Transform-Cache", "MISS")
		w.header = h.Clone()
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *captureWriter) Write(p []byte) (int, error) {
	if w.status == 0 {
		w.WriteHeader(http.StatusOK)
	}
	if !w.overflow {
		if w.body.Len()+len(p) > cdn.MaxEntryBytes {
			w.overflow = true
			w.body = bytes.Buffer{}
		} else {
			w.body.Write(p)
		}
	}
	return w.ResponseWriter.Write(p)
}

// Flush passes flushes on (streamed responses are not kept: a flush before the end means the response streams).
func (w *captureWriter) Flush() {
	w.overflow = true
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}
