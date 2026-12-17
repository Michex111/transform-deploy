// Package server assembles the api role: configuration, dependencies, routes and
// the HTTP listeners.
package server

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"time"

	"transform-deploy/control-plane/internal/api"
	"transform-deploy/control-plane/internal/auth"
	"transform-deploy/control-plane/internal/config"
	"transform-deploy/control-plane/internal/store"
)

// App is a fully wired api role.
type App struct {
	Cfg     *config.Config
	Log     *slog.Logger
	Store   *store.Store
	Metrics *api.Metrics
	Handler http.Handler
}

// New builds the application. It does not listen and does not contact identity:
// discovery happens on first use, so the process starts while identity is down.
func New(cfg *config.Config, log *slog.Logger, st *store.Store) (*App, error) {
	client := &http.Client{
		Timeout: 10 * time.Second,
		// Identity's JSON endpoints never redirect; refuse to follow one anywhere else.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	provider := auth.NewProvider(cfg.IssuerURL, client)
	keys := auth.NewKeySet(provider.JWKSURI, client)
	sessions := &auth.Sessions{
		Store: st, Secret: cfg.SessionSecret, CookieName: cfg.SessionCookieName, Secure: cfg.SecureCookies,
		TTL: cfg.SessionTTL, IdleTTL: cfg.SessionIdleTTL,
	}
	authn := &auth.Authenticator{
		Store: st, Sessions: sessions, RequiredScope: cfg.RequiredAPIScope,
		Verifier: &auth.Verifier{
			Keys: keys, Issuer: cfg.IssuerURL, Audiences: cfg.Audiences, Scope: cfg.RequiredAPIScope, Skew: cfg.JWTClockSkew,
		},
		Introspector: &auth.Introspector{
			Provider: provider, ClientID: cfg.IntrospectClientID, ClientSecret: cfg.IntrospectSecret,
			PosTTL: cfg.APIKeyCacheTTL, NegTTL: cfg.APIKeyNegativeTTL,
		},
	}
	login := &auth.Login{
		Provider: provider, ClientID: cfg.OIDCClientID, ClientSecret: cfg.OIDCClientSecret,
		RedirectURL: cfg.Origin() + "/auth/callback", Store: st, Sessions: sessions, Secret: cfg.SessionSecret,
		StateTTL: cfg.LoginStateTTL, CookieName: cfg.LoginStateCookieName, Secure: cfg.SecureCookies, Log: log,
	}

	apiServer := &api.Server{Cfg: cfg, Store: st, Sessions: sessions, Log: log}
	apiHandler, err := apiServer.Handler()
	if err != nil {
		return nil, fmt.Errorf("api handler: %w", err)
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = w.Write([]byte("ok\n"))
	})
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		if err := st.Pool.Ping(ctx); err != nil {
			log.ErrorContext(r.Context(), "not ready", "err", err)
			http.Error(w, "database unavailable", http.StatusServiceUnavailable)
			return
		}
		_, _ = w.Write([]byte("ready\n"))
	})
	mux.HandleFunc("GET /auth/login", login.Start)
	mux.HandleFunc("GET /auth/callback", login.Callback)
	mux.Handle("/api/", api.Authenticate(authn, cfg, log, apiHandler))

	metrics := api.NewMetrics()
	h := api.Observe(log, metrics, api.LimitBody(cfg.MaxBodyBytes, mux))
	return &App{Cfg: cfg, Log: log, Store: st, Metrics: metrics, Handler: h}, nil
}

// BootstrapAdmins makes the configured identity subjects platform administrators.
func (a *App) BootstrapAdmins(ctx context.Context) error {
	for _, sub := range a.Cfg.BootstrapAdminSubs {
		u, err := a.Store.EnsureUserBySub(ctx, sub)
		if err != nil {
			return fmt.Errorf("bootstrap admin: %w", err)
		}
		if err := a.Store.GrantPlatformAdmin(ctx, u.ID); err != nil {
			return fmt.Errorf("bootstrap admin: %w", err)
		}
		a.Log.InfoContext(ctx, "platform admin ensured", "user_id", u.ID.String())
	}
	return nil
}

// PruneSessions deletes sessions past their absolute or idle deadline and returns how many.
func (a *App) PruneSessions(ctx context.Context) (int64, error) {
	return a.Store.DeleteExpiredSessions(ctx)
}

func (a *App) pruneLoop(ctx context.Context) {
	t := time.NewTicker(10 * time.Minute)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if n, err := a.PruneSessions(ctx); err != nil {
				a.Log.ErrorContext(ctx, "prune sessions", "err", err)
			} else if n > 0 {
				a.Log.InfoContext(ctx, "pruned sessions", "count", n)
			}
		}
	}
}

// Run serves until ctx is cancelled, then drains in-flight requests.
func (a *App) Run(ctx context.Context) error {
	srv := &http.Server{
		Addr: a.Cfg.HTTPAddr, Handler: a.Handler,
		ReadHeaderTimeout: a.Cfg.ReadHeaderTimeout, ReadTimeout: 30 * time.Second,
		IdleTimeout: 2 * time.Minute, MaxHeaderBytes: 64 << 10,
		BaseContext: func(net.Listener) context.Context { return context.WithoutCancel(ctx) },
	}
	servers := []*http.Server{srv}
	if a.Cfg.MetricsAddr != "" {
		mux := http.NewServeMux()
		mux.Handle("GET /metrics", a.Metrics.Handler())
		servers = append(servers, &http.Server{Addr: a.Cfg.MetricsAddr, Handler: mux, ReadHeaderTimeout: 5 * time.Second})
	}

	go a.pruneLoop(ctx)
	errc := make(chan error, len(servers))
	for _, s := range servers {
		ln, err := (&net.ListenConfig{}).Listen(ctx, "tcp", s.Addr)
		if err != nil {
			return fmt.Errorf("listen %s: %w", s.Addr, err)
		}
		a.Log.InfoContext(ctx, "listening", "addr", ln.Addr().String())
		go func() {
			if err := s.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
				errc <- err
			}
		}()
	}

	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	a.Log.InfoContext(ctx, "shutting down")
	sctx, cancel := context.WithTimeout(context.Background(), a.Cfg.ShutdownGracePeriod)
	defer cancel()
	var errs []error
	for _, s := range servers {
		errs = append(errs, s.Shutdown(sctx))
	}
	return errors.Join(errs...)
}
