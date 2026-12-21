package edge

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"time"

	"github.com/caddyserver/certmagic"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"golang.org/x/sync/errgroup"

	"transform-deploy/control-plane/internal/cdn"
	"transform-deploy/control-plane/internal/config"
	"transform-deploy/control-plane/internal/store"
)

// Server is the router role.
type Server struct {
	Cfg     *config.EdgeRole
	Log     *slog.Logger
	Store   *store.Store
	Loader  *Loader
	Handler *Handler
	Metrics *prometheus.Registry

	openGauge func()

	// Sites is where static sites are read from; New sets it from the configuration and tests may replace it before Serve.
	Sites SiteStore
	// Issuer and WildcardIssuer replace ACME (tests).
	Issuer, WildcardIssuer certmagic.Issuer
}

// New wires the router. It contacts nothing.
func New(cfg *config.EdgeRole, log *slog.Logger, st *store.Store) (*Server, error) {
	s := &Server{Cfg: cfg, Log: log, Store: st, Metrics: prometheus.NewRegistry()}
	s.Metrics.MustRegister(collectors.NewGoCollector(), collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}))
	if cfg.Blob.S3Endpoint != "" && cfg.SitesBucket != "" {
		sites, err := NewS3Sites(S3Config{
			Endpoint: cfg.Blob.S3Endpoint, Bucket: cfg.SitesBucket, AccessKey: cfg.Blob.S3AccessKey, SecretKey: cfg.Blob.S3SecretKey,
			Region: cfg.Blob.S3Region, Secure: cfg.Blob.S3Secure,
		})
		if err != nil {
			return nil, err
		}
		s.Sites = sites
	}
	s.build()
	return s, nil
}

func (s *Server) build() {
	e := s.Cfg.Edge
	cache := cdn.NewCache(int64(e.CacheMB) << 20)
	s.Loader = &Loader{Pool: s.Store.Pool, Store: s.Store, Log: s.Log, SitesPrefix: s.Cfg.SitesPrefix, Every: e.ReloadEvery, SandboxDomain: s.Cfg.SandboxDomain,
		Sources: []ConfigSource{ProtectionSource{APIOrigin: e.APIOrigin}, &FirewallSource{}, &CdnSource{Cache: cache}, WebSource{}}}
	br := &Breakers{}
	m := NewMetrics(s.Metrics)
	s.Loader.OnLoad(func(t *Table) {
		m.SetRoutes(t.Len())
		live := map[string]bool{}
		for _, h := range t.Hosts() {
			if r, ok := t.Lookup(h); ok && !r.Static {
				live[r.Upstream] = true
			}
		}
		br.Forget(live)
	})
	s.Handler = &Handler{
		Table: s.Loader.Table, Log: s.Log, Sites: s.Sites, Breakers: br, Metrics: m,
		TrustForwarded: e.TrustForwarded,
		Reserved:       &ChallengeStage{},
		Firewall:       &FirewallStage{},
		Protection:     &ProtectionStage{},
		Beacons:        &BeaconStage{},
		Redirects:      RedirectStage{},
		Routing:        &RoutingStage{},
		Cache:          &CacheStage{Cache: cache},
		Sleep:          &SleepStage{Table: s.Loader.Table},
		Transport: &http.Transport{
			DialContext:           (&net.Dialer{Timeout: 3 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
			MaxIdleConns:          512,
			MaxIdleConnsPerHost:   64,
			IdleConnTimeout:       90 * time.Second,
			ResponseHeaderTimeout: e.ResponseWait,
			ExpectContinueTimeout: time.Second,
			DisableCompression:    true, // the application's bytes go through unchanged
		},
	}
	s.openGauge = func() { m.open.Set(float64(len(br.Open()))) }
	if e.IngestURL != "" && e.IngestToken != "" {
		s.Handler.Telemetry = &Telemetry{URL: e.IngestURL, Token: e.IngestToken, Log: s.Log, Every: e.MetricsFlush}
		s.Handler.RequestLog = e.RequestLog
	}
	if e.TrustForwarded && (e.GeoCountryHeader != "" || e.GeoASNHeader != "" || e.GeoASNameHeader != "") {
		s.Handler.Geo = HeaderGeo{Country: e.GeoCountryHeader, ASN: e.GeoASNHeader, ASName: e.GeoASNameHeader}
	}
	s.Handler.Limits = &Limits{ClientPerSec: e.ClientPerSec, TrustForwarded: e.TrustForwarded}
	if tel := s.Handler.Telemetry; tel != nil {
		s.Handler.Limits.Live = tel.Live // a router that reports learns how many others there are
		fw := s.Handler.Firewall.(*FirewallStage)
		fw.Live, fw.Report = tel.Live, tel.PostPersistent
		s.Handler.Beacons.(*BeaconStage).Report = tel.AddVital
		s.Handler.Sleep.(*SleepStage).Wake = tel.PostWake
	}
}

// Run listens on the configured addresses and serves until ctx ends.
func (s *Server) Run(ctx context.Context) error {
	e := s.Cfg.Edge
	var lns Listeners
	var lc net.ListenConfig
	var err error
	if lns.HTTP, err = lc.Listen(ctx, "tcp", e.HTTPAddr); err != nil {
		return err
	}
	if e.TLS != "off" {
		if lns.HTTPS, err = lc.Listen(ctx, "tcp", e.HTTPSAddr); err != nil {
			return err
		}
	}
	if e.MetricsAddr != "" {
		if lns.Admin, err = lc.Listen(ctx, "tcp", e.MetricsAddr); err != nil {
			return err
		}
	}
	return s.Serve(ctx, lns)
}

// Listeners are the sockets the router serves on. HTTPS and Admin may be nil.
type Listeners struct{ HTTP, HTTPS, Admin net.Listener }

// Serve serves on the given listeners until ctx ends, then drains for the shutdown grace period.
func (s *Server) Serve(ctx context.Context, lns Listeners) error {
	e := s.Cfg.Edge
	s.Handler.Sites = s.Sites // tests may have replaced the store since New
	h := http.Handler(s.Handler)

	challenges := func(h http.Handler) http.Handler { return h }
	var tlsCfg *TLS
	if e.TLS != "off" {
		var err error
		tlsCfg, err = NewTLS(ctx, TLSOptions{
			Mode: e.TLS, CertFile: e.CertFile, KeyFile: e.KeyFile, Domain: e.Domain, SandboxDomain: s.Cfg.SandboxDomain,
			Allowed: func(host string) bool { _, ok := s.Loader.Table().Lookup(host); return ok },
			Email:   e.ACMEEmail, CA: e.ACMECA, Dir: e.ACMEDir, DNSProvider: e.DNSProvider, DNSToken: e.DNSToken,
			Issuer: s.Issuer, WildcardIssuer: s.WildcardIssuer, Log: s.Log,
		})
		if err != nil {
			return fmt.Errorf("tls: %w", err)
		}
		challenges = tlsCfg.Challenges
	}

	newServer := func(h http.Handler) *http.Server {
		return &http.Server{
			Handler: h, ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 2 * time.Minute, MaxHeaderBytes: e.MaxHeaderSize,
			ErrorLog: slog.NewLogLogger(s.Log.Handler(), slog.LevelWarn),
		}
	}
	plain := h
	if tlsCfg != nil {
		plain = challenges(s.redirectToHTTPS(lns.HTTPS))
	}
	servers := []*http.Server{newServer(plain)}
	g, gctx := errgroup.WithContext(ctx)
	g.Go(func() error { return s.Loader.Run(gctx) })
	if tel := s.Handler.Telemetry; tel != nil {
		g.Go(func() error { tel.Run(gctx); return nil })
	}
	g.Go(func() error {
		t := time.NewTicker(5 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-gctx.Done():
				return nil
			case <-t.C:
				s.openGauge()
			}
		}
	})
	serve := func(srv *http.Server, ln net.Listener, secure bool) {
		g.Go(func() error {
			var err error
			if secure {
				srv.TLSConfig = tlsCfg.Config
				err = srv.ServeTLS(ln, "", "")
			} else {
				err = srv.Serve(ln)
			}
			if errors.Is(err, http.ErrServerClosed) {
				return nil
			}
			return err
		})
	}
	serve(servers[0], lns.HTTP, false)
	if tlsCfg != nil {
		sec := newServer(h)
		servers = append(servers, sec)
		serve(sec, lns.HTTPS, true)
	}
	if lns.Admin != nil {
		adm := newServer(s.adminMux())
		servers = append(servers, adm)
		serve(adm, lns.Admin, false)
	}
	s.Log.InfoContext(ctx, "edge: serving", "domain", e.Domain, "tls", e.TLS)

	<-gctx.Done()
	grace, cancel := context.WithTimeout(context.Background(), s.Cfg.ShutdownGrace)
	defer cancel()
	for _, srv := range servers {
		_ = srv.Shutdown(grace)
	}
	if err := g.Wait(); err != nil && !errors.Is(err, context.Canceled) {
		return err
	}
	return nil
}

// redirectToHTTPS answers plain-http requests for names the router serves with a redirect, and
// everything else with 404.
func (s *Server) redirectToHTTPS(https net.Listener) http.Handler {
	port := ""
	if https != nil {
		if _, p, err := net.SplitHostPort(https.Addr().String()); err == nil && p != "443" {
			port = ":" + p
		}
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host, ok := NormalizeHost(r.Host)
		if _, found := s.Loader.Table().Lookup(host); !ok || !found {
			http.Error(w, "no site is served at this address", http.StatusNotFound)
			return
		}
		u := url.URL{Scheme: "https", Host: host + port, Path: r.URL.Path, RawQuery: r.URL.RawQuery}
		http.Redirect(w, r, u.String(), http.StatusPermanentRedirect)
	})
}

func (s *Server) adminMux() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("ok\n")) })
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, _ *http.Request) {
		// Ready once routes have loaded, and not when they have gone stale (the database is gone).
		if last := s.Loader.LastLoad(); last.IsZero() || time.Since(last) > 3*s.Cfg.Edge.ReloadEvery {
			http.Error(w, "routes are not loaded", http.StatusServiceUnavailable)
			return
		}
		_, _ = w.Write([]byte("ready\n"))
	})
	mux.Handle("GET /metrics", promhttp.HandlerFor(s.Metrics, promhttp.HandlerOpts{}))
	return mux
}
