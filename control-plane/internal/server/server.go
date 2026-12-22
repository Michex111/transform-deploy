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
	"net/url"
	"time"

	"strings"
	"transform-deploy/control-plane/internal/agentgw"
	"transform-deploy/control-plane/internal/api"
	"transform-deploy/control-plane/internal/auth"
	"transform-deploy/control-plane/internal/background"
	"transform-deploy/control-plane/internal/blob"
	"transform-deploy/control-plane/internal/config"
	"transform-deploy/control-plane/internal/deploy"
	"transform-deploy/control-plane/internal/entitlements"
	"transform-deploy/control-plane/internal/events"
	"transform-deploy/control-plane/internal/githubauth"
	"transform-deploy/control-plane/internal/githubhook"
	"transform-deploy/control-plane/internal/gitprovider"
	"transform-deploy/control-plane/internal/jobs"
	"transform-deploy/control-plane/internal/logstore"
	"transform-deploy/control-plane/internal/metricstore"
	"transform-deploy/control-plane/internal/notify"
	"transform-deploy/control-plane/internal/opsmetrics"
	"transform-deploy/control-plane/internal/pipeline"
	"transform-deploy/control-plane/internal/pki"
	"transform-deploy/control-plane/internal/protection"
	"transform-deploy/control-plane/internal/registry"
	"transform-deploy/control-plane/internal/requestlog"
	"transform-deploy/control-plane/internal/retention"
	"transform-deploy/control-plane/internal/sandbox"
	"transform-deploy/control-plane/internal/secrets"
	"transform-deploy/control-plane/internal/store"
	"transform-deploy/control-plane/internal/web"
	"transform-deploy/core/gitmirror"
)

// App is a fully wired api role.
type App struct {
	Cfg     *config.Config
	Log     *slog.Logger
	Store   *store.Store
	Metrics *api.Metrics
	Handler http.Handler
	// Jobs and GitHub are nil unless the GitHub integration is configured.
	Jobs   *jobs.Client
	GitHub gitprovider.Provider
	// Gateway is nil unless the agent gateway is configured.
	Gateway *agentgw.Gateway
	// MetricStore holds what services use and serve; nil unless the agent gateway is configured.
	MetricStore *metricstore.Store
	// Logs stores runtime logs; nil unless the agent gateway is configured.
	Logs *logstore.Store
	// Blob is nil unless object storage is configured.
	Blob blob.Store
	// Vault is nil unless CP_SECRETS_KEYS is set.
	Vault *secrets.Vault
	// Deploys is nil unless GitHub, the agent gateway and the job queue are all configured.
	Deploys *deploy.Deployer
	// API is the REST server (tests replace its DNS resolver).
	API *api.Server
	// Events wakes live event streams across replicas.
	Events *events.Bus
	// Retention archives and deletes expired timeline, audit and host events.
	Retention *retention.Runner
	// RequestLog is what the edge routers served (internal/requestlog).
	RequestLog *requestlog.Store
	// Background runs the periodic tasks of the platform areas (internal/background). Run starts it; tests call
	// RunOnce or RunAll instead.
	Background *background.Runner

	stopEvents context.CancelFunc
	rates      *api.Rates
	eventsDone chan struct{}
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
	if cfg.HostedLogin {
		mux.HandleFunc("GET /auth/login", login.Start)
	} else {
		mux.HandleFunc("GET /auth/login", ownLoginPage)
	}
	mux.HandleFunc("GET /auth/callback", login.Callback)

	app := &App{Cfg: cfg, Log: log, Store: st}
	apiServer := &api.Server{Cfg: cfg, Store: st, Sessions: sessions, Log: log, Instances: cfg.InstanceTypes}
	mux.HandleFunc("GET /api/v1/cli/config", apiServer.CLIConfig)
	mux.HandleFunc("POST /hooks/deploy/{token}", apiServer.DeployHook)
	// Routers report here with a token of their own (see `transform-cp edges`); keep the path off the internet.
	mux.HandleFunc("POST /internal/edge/metrics", apiServer.EdgeMetrics)
	mux.HandleFunc("POST /internal/edge/requests", apiServer.EdgeRequests)
	mux.HandleFunc("POST /internal/edge/firewall", apiServer.EdgeFirewall)
	mux.HandleFunc("POST "+api.OTLPPath, apiServer.IngestTraces)
	mux.HandleFunc("POST /internal/edge/vitals", apiServer.EdgeVitals)
	mux.HandleFunc("POST /internal/edge/wake", apiServer.EdgeWake)
	mux.HandleFunc("/blob/v1/", apiServer.BlobAPI)
	mux.Handle("/s3/", apiServer.S3API("/s3"))
	app.API = apiServer
	identityAPI := cfg.IdentityAPIURL
	if identityAPI == "" {
		identityAPI = cfg.IssuerURL
	}
	apiServer.Identity = &auth.Identity{Provider: provider, BaseURL: identityAPI, App: cfg.IdentityApp}
	apiServer.Verifier = authn.Verifier
	app.Events = &events.Bus{Pool: st.Pool, Log: log}
	apiServer.Events = app.Events
	if cfg.GitHub.Enabled() {
		if err := app.setupGitHub(mux, sessions); err != nil {
			return nil, err
		}
		apiServer.GitHub, apiServer.Jobs = app.GitHub, app.Jobs
	}
	if cfg.Gateway.Enabled() {
		ca, err := pki.Load(cfg.Gateway.CADir)
		if err != nil {
			return nil, fmt.Errorf("agent CA: %w", err)
		}
		app.Gateway = agentgw.New(st, log, ca, cfg.Gateway, cfg.SessionSecret)
		apiServer.Gateway = app.Gateway
		app.Logs = logstore.New(st.Pool)
		app.Gateway.Logs, apiServer.Logs = app.Logs, app.Logs
		app.MetricStore = metricstore.New(st.Pool)
		app.Gateway.Metrics, apiServer.MetricStore = app.MetricStore, app.MetricStore
	}
	if cfg.Blob.Enabled() {
		bs, err := OpenBlob(context.Background(), cfg.Blob, cfg.AllowInsecureHTTP)
		if err != nil {
			return nil, err
		}
		app.Blob, apiServer.Blob = bs, bs
		if app.Logs != nil {
			app.Logs.Archive = bs
		}
	}
	if cfg.Registry.KeyDir != "" {
		key, err := registry.LoadKey(cfg.Registry.KeyDir)
		if err != nil {
			return nil, fmt.Errorf("registry signing key: %w", err)
		}
		secret, err := registry.TicketSecret(cfg.SessionSecret)
		if err != nil {
			return nil, err
		}
		mux.Handle("GET /registry/token", &registry.TokenServer{
			Key: key, Tickets: registry.Tickets{Secret: secret}, Service: cfg.Registry.Service,
			Issuer: cfg.Registry.Issuer, TTL: cfg.Registry.TokenTTL, Log: log,
		})
	}
	if err := app.setupDeploy(apiServer); err != nil {
		return nil, err
	}
	app.Metrics = api.NewMetrics()
	rates, err := api.NewRates(cfg.Limits, app.Metrics, log)
	if err != nil {
		return nil, err
	}
	apiServer.Rates, app.rates = rates, rates
	apiServer.Metrics = app.Metrics
	app.Metrics.Registry.MustRegister(&opsmetrics.Collector{Pool: st.Pool})
	app.Retention = &retention.Runner{
		Pool: st.Pool, Queries: st.Queries, Archive: app.Blob, Plans: entitlements.StoreSource{Q: st.Queries}, Log: log,
		Metrics:        retention.NewMetrics(app.Metrics.Registry, time.Now()),
		AuditRetention: cfg.Limits.AuditRetention, HostEventRetention: cfg.Limits.HostEventRetention,
		WithoutArchive: cfg.Limits.RetentionWithoutArchive,
	}
	app.Background = &background.Runner{Pool: st.Pool, Log: log}
	apiServer.Background = app.Background
	apiServer.Billing = cfg.Billing.ProviderImpl()
	apiServer.RegisterBillingTasks(app.Background)
	apiServer.RegisterWebhookTasks(app.Background)
	apiServer.RegisterFirewallTasks(app.Background)
	apiServer.RegisterCdnTasks(app.Background)
	apiServer.RegisterAlertTasks(app.Background)
	apiServer.RegisterTraceTasks(app.Background)
	apiServer.RegisterWebStatsTasks(app.Background)
	apiServer.RegisterSleepTasks(app.Background)
	apiServer.RegisterSandboxTasks(app.Background)
	apiServer.RegisterDeletionTasks(app.Background)
	apiServer.RegisterLogDrainTasks(app.Background)
	// A payment provider says a checkout completed or a subscription ended; the body is signed (CP_BILLING_WEBHOOK_SECRET).
	mux.HandleFunc("POST /webhooks/billing", apiServer.BillingWebhook)
	mux.HandleFunc("GET "+protection.AuthorizePath, apiServer.ProtectionAuthorize)
	app.RequestLog = requestlog.New(st.Pool)
	apiServer.RequestLog = app.RequestLog
	app.Background.Add(background.Task{Name: "request-log", Every: 15 * time.Minute, Run: func(ctx context.Context) error {
		rep, err := app.RequestLog.Maintain(ctx, requestlog.PlanRetention(entitlements.StoreSource{Q: st.Queries}),
			requestlog.Thinning{RawDays: cfg.RequestLog.RawDays, PerHour: cfg.RequestLog.SamplePerHour})
		if rep.Thinned+rep.Deleted > 0 || rep.Dropped > 0 {
			log.InfoContext(ctx, "request log maintained", "sampled_days", rep.Sampled, "thinned", rep.Thinned, "deleted", rep.Deleted, "dropped", rep.Dropped)
		}
		return err
	}})
	if cfg.Mail.Enabled() {
		sender := &notify.Sender{Q: st.Queries, Mail: cfg.Mail, Log: log}
		app.Background.Add(background.Task{Name: "mail", Every: 30 * time.Second, Run: sender.RunOnce})
	}
	apiHandler, err := apiServer.Handler()
	if err != nil {
		return nil, fmt.Errorf("api handler: %w", err)
	}
	// The terminal connection upgrades to a WebSocket, which the generated handlers cannot do.
	mux.Handle("GET /api/v1/orgs/{org}/service-envs/{service_env_id}/shell", api.Authenticate(authn, cfg, log, apiServer.Rates, apiServer.Rates.LimitUser(http.HandlerFunc(apiServer.ShellSocket))))
	mux.Handle("GET /api/v1/orgs/{org}/sandboxes/{sandbox_id}/shell", api.Authenticate(authn, cfg, log, apiServer.Rates, apiServer.Rates.LimitUser(http.HandlerFunc(apiServer.SandboxShellSocket))))
	// Sign-in, sign-up and password reset are what you do before you have credentials.
	mux.Handle("POST /api/v1/auth/", apiHandler)
	mux.Handle("/api/", api.Authenticate(authn, cfg, log, apiServer.Rates, apiServer.Rates.LimitUser(apiHandler)))
	if cfg.WebDir != "" {
		// The dashboard, at every path no other handler takes.
		dash, err := web.Handler(cfg.WebDir)
		if err != nil {
			return nil, err
		}
		mux.Handle("/", dash)
	}

	if app.Gateway != nil {
		app.Gateway.Register(app.Metrics.Registry)
	}
	limit := func(r *http.Request) int64 {
		if strings.HasPrefix(r.URL.Path, "/webhooks/") {
			return githubhook.MaxBody // the handler enforces and reports this itself
		}
		if r.URL.Path == "/internal/edge/requests" {
			return api.MaxRequestLogBody // batches of request records; the handler enforces this itself
		}
		if isBlobUpload(r, cfg) {
			return api.MaxBlobObject // objects; the handlers enforce what the plan allows
		}
		if r.URL.Path == "/internal/edge/vitals" {
			return 4 << 20 // batches of Speed Insights reports; the handler enforces this itself
		}
		if r.URL.Path == api.OTLPPath {
			return api.MaxOTLPBody // trace exports; the handler enforces this itself
		}
		return cfg.MaxBodyBytes
	}
	var root http.Handler = mux
	if h := cfg.BlobStores.S3Host; h != "" {
		// The S3-compatible API at the root of its own host (virtual hosts are not supported: path style only).
		s3 := apiServer.S3API("")
		root = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.EqualFold(hostOnly(r.Host), h) {
				s3.ServeHTTP(w, r)
				return
			}
			mux.ServeHTTP(w, r)
		})
	}
	app.Handler = uploadDeadline(cfg, api.Observe(log, app.Metrics, api.LimitBodyBy(limit, apiServer.Rates.LimitAnon(root))))
	return app, nil
}

// setupDeploy wires secrets and the deployer. Secrets need only the key ring; the
// deployer also needs the job queue and the agent gateway.
func (a *App) setupDeploy(apiServer *api.Server) error {
	var vault *secrets.Vault
	if a.Cfg.Deploy.SecretsKeys != "" {
		ring, err := secrets.ParseRing(a.Cfg.Deploy.SecretsKeys)
		if err != nil {
			return fmt.Errorf("CP_SECRETS_KEYS: %w", err)
		}
		vault = secrets.New(a.Store, ring)
	}
	a.Vault, apiServer.Vault = vault, vault
	ticketSecret, err := registry.TicketSecret(a.Cfg.SessionSecret)
	if err != nil {
		return err
	}
	if a.Gateway != nil {
		if _, err := sandbox.ParseRuntimes(a.Cfg.Sandboxes.Runtimes); err != nil {
			return err
		}
		// Placement counts services and sandboxes alike, whether or not deployments are configured here.
		hosts := &deploy.Deployer{Catalog: a.Cfg.InstanceTypes}
		apiServer.Sandboxes = &sandbox.Agent{
			Store: a.Store, Gateway: a.Gateway, Hosts: hosts.Candidates, Registry: a.Cfg.Registry.Addr,
			Tickets: registry.Tickets{Secret: ticketSecret}, PortMin: a.Cfg.Deploy.PortMin, PortMax: a.Cfg.Deploy.PortMax,
			Pids: a.Cfg.Deploy.ContainerPids, StartTimeout: a.Cfg.Sandboxes.StartTimeout,
		}
	}
	if a.Jobs == nil || a.Gateway == nil {
		return nil
	}
	cfg := a.Cfg.Deploy
	if cfg.SitesBucket == "" {
		cfg.SitesBucket = a.Cfg.Blob.S3Bucket
	}
	if cfg.SitesRegion == "" {
		cfg.SitesRegion = a.Cfg.Blob.S3Region
	}
	dep := &deploy.Deployer{
		Store: a.Store, Log: a.Log, Gateway: a.Gateway, Vault: vault, Jobs: a.Jobs,
		Registry: a.Cfg.Registry, Tickets: registry.Tickets{Secret: ticketSecret}, Blob: a.Blob, Cfg: cfg, Edge: a.Cfg.Edge,
		Catalog: a.Cfg.InstanceTypes,
	}
	if a.GitHub != nil {
		dep.Reporter = &deploy.GitHubReporter{Store: a.Store, Provider: a.GitHub, Log: a.Log, PublicURL: a.Cfg.Origin()}
	}
	a.Deploys, apiServer.Deploys = dep, dep
	a.Jobs.Deploys = dep
	a.Jobs.Resolver.Deploys = dep
	return nil
}

// setupGitHub wires the GitHub App, the job queue and the webhook route.
func (a *App) setupGitHub(mux *http.ServeMux, sessions *auth.Sessions) error {
	g := a.Cfg.GitHub
	prov, err := gitprovider.NewGitHub(gitprovider.Config{
		AppID: g.AppID, AppSlug: g.AppSlug, ClientID: g.ClientID, ClientSecret: g.ClientSecret,
		APIURL: g.APIURL, WebURL: g.WebURL, PrivateKeyPEM: g.PrivateKeyPEM,
	})
	if err != nil {
		return fmt.Errorf("github app: %w", err)
	}
	jc, err := jobs.NewClient(a.Store.Pool, a.Log, true, a.Cfg.Deploy.Concurrency)
	if err != nil {
		return err
	}
	jc.Resolver = &pipeline.Resolver{
		Store: a.Store, Provider: prov, Jobs: jc, Log: a.Log,
		Plans: entitlements.New(entitlements.StoreSource{Q: a.Store.Queries}), Instances: a.Cfg.InstanceTypes,
		// http remotes are for development against a local fake only; production refuses the flag.
		Mirror: &gitmirror.Mirror{Root: a.Cfg.MirrorDir, AllowInsecureHTTP: a.Cfg.AllowInsecureHTTP},
	}
	a.Jobs, a.GitHub = jc, prov
	flows := &githubauth.Flows{
		Provider: prov, Store: a.Store, Sessions: sessions, Secret: a.Cfg.SessionSecret,
		CallbackURL: a.Cfg.Origin() + "/auth/github/callback", StateTTL: a.Cfg.LoginStateTTL,
		Secure: a.Cfg.SecureCookies, Log: a.Log,
	}
	mux.HandleFunc("GET /auth/github/login", flows.Login)
	mux.HandleFunc("GET /auth/github/link", flows.Link)
	mux.HandleFunc("GET /auth/github/install", flows.Install)
	mux.HandleFunc("GET /auth/github/callback", flows.Callback)
	mux.HandleFunc("GET /auth/github/complete", flows.Complete)
	mux.Handle("POST /webhooks/github", &githubhook.Handler{Secret: []byte(g.WebhookSecret), Store: a.Store, Jobs: jc, Log: a.Log})
	return nil
}

// StartGateway opens the agent gateway's listeners (a no-op when it is not configured).
func (a *App) StartGateway(ctx context.Context) error {
	if a.Gateway == nil {
		return nil
	}
	return a.Gateway.Start(ctx)
}

// StopGateway hangs up on agents and closes the gateway's listeners.
func (a *App) StopGateway(ctx context.Context) error {
	if a.Gateway == nil {
		return nil
	}
	return a.Gateway.Stop(ctx)
}

// StartJobs starts the background workers (a no-op without the GitHub integration).
func (a *App) StartJobs(ctx context.Context) error {
	if a.Jobs == nil {
		return nil
	}
	return a.Jobs.Start(ctx)
}

// StopJobs waits for running jobs to finish, up to ctx.
func (a *App) StopJobs(ctx context.Context) error {
	if a.Jobs == nil {
		return nil
	}
	return a.Jobs.Stop(ctx)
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

// retentionLoop expires old rows every CP_RETENTION_INTERVAL (the first pass a minute after start, so that a
// restart loop does not repeat it). Replicas all run it; the runner lets one work at a time.
func (a *App) retentionLoop(ctx context.Context) {
	every := a.Cfg.Limits.RetentionInterval
	if every <= 0 || a.Retention == nil {
		return
	}
	next := time.NewTimer(time.Minute)
	defer next.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-next.C:
		}
		if rep, err := a.Retention.Run(ctx); err != nil && ctx.Err() == nil {
			a.Log.ErrorContext(ctx, "retention", "err", err, "archived", rep.Archived, "deleted", rep.Deleted)
		} else if rep.Deleted > 0 {
			a.Log.InfoContext(ctx, "retention", "archived", rep.Archived, "deleted", rep.Deleted)
		}
		next.Reset(every)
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

	if err := a.StartJobs(ctx); err != nil {
		return fmt.Errorf("start jobs: %w", err)
	}
	if err := a.StartGateway(ctx); err != nil {
		return fmt.Errorf("start agent gateway: %w", err)
	}
	go a.pruneLoop(ctx)
	go a.retentionLoop(ctx)
	a.Background.Start(ctx)
	a.StartEvents(ctx)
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
	errs = append(errs, a.StopGateway(sctx), a.StopJobs(sctx), a.StopEvents(sctx), a.rates.Close())
	return errors.Join(errs...)
}

// StartEvents begins listening for new timeline events so live streams wake at once. It is
// called by Run and by the test harness, like StartJobs and StartGateway.
func (a *App) StartEvents(ctx context.Context) {
	if a.Events == nil || a.stopEvents != nil {
		return
	}
	ctx, a.stopEvents = context.WithCancel(ctx)
	a.eventsDone = make(chan struct{})
	go func() {
		defer close(a.eventsDone)
		a.Events.Run(ctx)
	}()
}

// StopEvents stops listening and waits for the listener to finish.
func (a *App) StopEvents(ctx context.Context) error {
	if a.stopEvents == nil {
		return nil
	}
	a.stopEvents()
	select {
	case <-a.eventsDone:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// isBlobUpload is a request whose body is a blob: the data plane, the S3-compatible API, or a file sent through the API.
func isBlobUpload(r *http.Request, cfg *config.Config) bool {
	return strings.HasPrefix(r.URL.Path, "/blob/v1/") || strings.HasPrefix(r.URL.Path, "/s3/") ||
		(cfg.BlobStores.S3Host != "" && strings.EqualFold(hostOnly(r.Host), cfg.BlobStores.S3Host)) || api.IsBlobFileUpload(r)
}

// uploadDeadline gives a request that carries a blob CP_BLOB_UPLOAD_TIMEOUT to send it, instead of the server's
// read timeout, which is meant for API calls and would cut off any file that takes longer than that to arrive.
func uploadDeadline(cfg *config.Config, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.ContentLength != 0 && isBlobUpload(r, cfg) {
			_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(cfg.BlobStores.UploadTimeout))
		}
		next.ServeHTTP(w, r)
	})
}

// hostOnly is a Host header without its port.
func hostOnly(h string) string {
	if host, _, err := net.SplitHostPort(h); err == nil {
		return host
	}
	return h
}

// ownLoginPage keeps /auth/login working for everything that sends people there (protected deployments,
// linking GitHub): it leads to the dashboard's sign-in page with the same way back.
func ownLoginPage(w http.ResponseWriter, r *http.Request) {
	to := "/login"
	if back := auth.SafeReturnTo(r.URL.Query().Get("return_to")); back != "/" {
		to += "?return_to=" + url.QueryEscape(back)
	}
	w.Header().Set("Cache-Control", "no-store")
	http.Redirect(w, r, to, http.StatusFound)
}
