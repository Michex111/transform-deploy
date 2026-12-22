package support

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"transform-deploy/control-plane/internal/config"
	"transform-deploy/control-plane/internal/server"
	"transform-deploy/control-plane/internal/store"
	"transform-deploy/control-plane/tests/support/fakeoidc"
)

// App is the whole api role running against a real Postgres database and the
// fake identity provider, behind an httptest server.
type App struct {
	T      testing.TB
	URL    string
	IDP    *fakeoidc.Server
	Store  *store.Store
	Cfg    *config.Config
	DSN    string
	App    *server.App
	Logs   *SyncBuffer
	Server *httptest.Server
}

// SyncBuffer is a concurrency-safe log sink tests can inspect.
type SyncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *SyncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}
func (s *SyncBuffer) String() string { s.mu.Lock(); defer s.mu.Unlock(); return s.b.String() }

// AppOption adjusts the environment before the app starts.
// TestSecretsKey is the key ring every test control plane starts with.
const TestSecretsKey = "test1:AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8="

type AppOption func(env map[string]string)

// WithEnv sets an extra CP_* variable.
func WithEnv(k, v string) AppOption { return func(env map[string]string) { env[k] = v } }

// WithBackground starts the periodic tasks (internal/background) as App.Run does. Without it a test drives them with
// app.App.Background.RunOnce, which is the usual way: no test should wait for a ticker.
func WithBackground() AppOption { return WithEnv(backgroundKey, "1") }

// backgroundKey is not a CP_* setting: StartApp reads it and config ignores it.
const backgroundKey = "TEST_BACKGROUND"

// WithDatabase points the app at an existing database (to run several replicas).
func WithDatabase(dsn string) AppOption { return WithEnv("CP_DATABASE_URL", dsn) }

// AgentAddr is where agents dial the gateway ("" when it is off).
func (a *App) AgentAddr() string {
	if a.App.Gateway == nil {
		return ""
	}
	return a.App.Gateway.Addr()
}

// StartApp boots the app. The test is skipped unless DOCKER_TESTS=1.
func StartApp(t testing.TB, opts ...AppOption) *App {
	t.Helper()
	dsn := Database(t)
	idp := fakeoidc.New(t)

	// The public URL must be known before the config is built, so reserve the
	// listener first and attach the handler afterwards.
	srv := httptest.NewUnstartedServer(nil)
	publicURL := "http://" + srv.Listener.Addr().String()
	idp.AddClient("cp-web", "web-secret", publicURL+"/auth/callback")

	introID, introPW := idp.IntrospectionCredentials()
	env := map[string]string{
		"CP_ENV":                         "development",
		"CP_ALLOW_INSECURE_HTTP":         "true",
		"CP_DATABASE_URL":                dsn,
		"CP_PUBLIC_URL":                  publicURL,
		"CP_SESSION_SECRET":              "0123456789abcdef0123456789abcdef-test",
		"CP_IDENTITY_ISSUER":             idp.Issuer(),
		"CP_OIDC_CLIENT_ID":              "cp-web",
		"CP_OIDC_CLIENT_SECRET":          "web-secret",
		"CP_INTROSPECTION_CLIENT_ID":     introID,
		"CP_INTROSPECTION_CLIENT_SECRET": introPW,
		"CP_METRICS_ADDR":                "",
		"CP_SECRETS_KEYS":                TestSecretsKey,
		"CP_LOG_LEVEL":                   "debug",
		// Tests poll hard and fail logins on purpose; the rate-limit tests turn the limits back on.
		"CP_RATE_ANON_PER_MIN":      "0",
		"CP_RATE_API_PER_MIN":       "0",
		"CP_RATE_HEAVY_PER_MIN":     "0",
		"CP_RATE_AUTH_FAIL_PER_MIN": "0",
		"CP_RATE_LOGIN_PER_MIN":     "0",
		// Most tests sign in through identity's own page (the authorization-code flow).
		"CP_HOSTED_LOGIN": "true",
	}
	for _, o := range opts {
		o(env)
	}
	cfg, err := config.Load(func(k string) string { return env[k] })
	if err != nil {
		t.Fatalf("config: %v", err)
	}
	dsn = cfg.DatabaseURL // an option may point several apps at one database

	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if err := store.Migrate(ctx, dsn); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	st, err := store.Open(ctx, dsn)
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	t.Cleanup(st.Close)

	logs := &SyncBuffer{}
	log := slog.New(slog.NewJSONHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	app, err := server.New(cfg, log, st)
	if err != nil {
		t.Fatalf("server: %v", err)
	}
	if err := app.BootstrapAdmins(ctx); err != nil {
		t.Fatalf("bootstrap: %v", err)
	}
	srv.Config.Handler = app.Handler
	srv.Start()
	t.Cleanup(srv.Close)
	if err := app.StartJobs(context.Background()); err != nil {
		t.Fatalf("start jobs: %v", err)
	}
	t.Cleanup(func() {
		sctx, scancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer scancel()
		_ = app.StopJobs(sctx)
	})
	app.StartEvents(context.Background())
	t.Cleanup(func() {
		sctx, scancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer scancel()
		_ = app.StopEvents(sctx)
	})
	if err := app.StartGateway(context.Background()); err != nil {
		t.Fatalf("start gateway: %v", err)
	}
	t.Cleanup(func() {
		sctx, scancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer scancel()
		_ = app.StopGateway(sctx)
	})
	if env[backgroundKey] == "1" {
		bctx, bcancel := context.WithCancel(context.Background())
		t.Cleanup(bcancel)
		app.Background.Start(bctx)
	}
	return &App{T: t, URL: publicURL, IDP: idp, Store: st, Cfg: cfg, DSN: dsn, App: app, Logs: logs, Server: srv}
}

// Browser is an HTTP client with a cookie jar, like a person's browser.
type Browser struct {
	T      testing.TB
	App    *App
	Client *http.Client
	CSRF   string
}

// NewBrowser returns a client that follows redirects and keeps cookies.
func (a *App) NewBrowser() *Browser {
	jar, err := cookiejar.New(nil)
	if err != nil {
		a.T.Fatal(err)
	}
	return &Browser{T: a.T, App: a, Client: &http.Client{Jar: jar, Timeout: 20 * time.Second}}
}

// Redirect is the outcome of one navigation step that ended in a redirect (or a
// plain response): everything a test needs, with the body already discarded.
type Redirect struct {
	Status     int
	Location   *url.URL // nil when the response was not a redirect
	SetCookies []string
}

// SignIn runs the real login flow as the given identity user and returns the
// final redirect (the one that leaves /auth/ for the app, or an error page).
func (b *Browser) SignIn(user fakeoidc.User, returnTo string) *Redirect {
	b.T.Helper()
	b.App.IDP.AddUser(user)
	b.App.IDP.LoginAs(user.Sub)
	u := b.App.URL + "/auth/login"
	if returnTo != "" {
		u += "?return_to=" + url.QueryEscape(returnTo)
	}
	return b.Follow(u)
}

// Step performs one GET without following redirects, keeping cookies.
func (b *Browser) Step(rawURL string) *Redirect {
	b.T.Helper()
	c := &http.Client{
		Jar: b.Client.Jar, Timeout: 20 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	resp := Get(b.T, c, rawURL)
	_ = resp.Body.Close()
	r := &Redirect{Status: resp.StatusCode, SetCookies: resp.Header.Values("Set-Cookie")}
	if resp.StatusCode/100 == 3 {
		loc, err := resp.Location()
		if err != nil {
			b.T.Fatalf("redirect without location: %v", err)
		}
		r.Location = loc
	}
	return r
}

// Follow walks redirects by hand, keeping cookies, until one points into the app
// outside /auth/ (or the response is not a redirect). It returns that step.
func (b *Browser) Follow(u string) *Redirect {
	b.T.Helper()
	appHost := b.App.Server.Listener.Addr().String()
	for range 10 {
		r := b.Step(u)
		if r.Location == nil || (r.Location.Host == appHost && !strings.HasPrefix(r.Location.Path, "/auth/")) {
			return r
		}
		u = r.Location.String()
	}
	b.T.Fatal("too many redirects")
	return nil
}

// Do sends a request with the browser's cookies. body may be nil, a string, or any JSON-encodable value.
func (b *Browser) Do(method, path string, body any, headers ...string) *Reply {
	b.T.Helper()
	return do(b.T, b.Client, b.App.URL, method, path, body, headers...)
}

// WithCSRF fetches the CSRF token once and adds it to later requests via Mutate.
func (b *Browser) LoadCSRF() string {
	b.T.Helper()
	r := b.Do("GET", "/api/v1/me", nil)
	if r.Status != 200 {
		b.T.Fatalf("GET /me: %d %s", r.Status, r.Body)
	}
	var me struct {
		CSRF string `json:"csrf_token"`
	}
	r.JSON(&me)
	b.CSRF = me.CSRF
	return me.CSRF
}

// Mutate sends an unsafe request with the CSRF header.
func (b *Browser) Mutate(method, path string, body any, headers ...string) *Reply {
	b.T.Helper()
	if b.CSRF == "" {
		b.LoadCSRF()
	}
	return b.Do(method, path, body, append([]string{"X-CSRF-Token", b.CSRF}, headers...)...)
}

// Bearer is a token-authenticated client (JWT or API key).
type Bearer struct {
	T     testing.TB
	App   *App
	Token string
}

// Bearer returns a client that authenticates with Authorization: Bearer token.
func (a *App) Bearer(token string) *Bearer { return &Bearer{T: a.T, App: a, Token: token} }

// Do sends a request with the bearer token.
func (b *Bearer) Do(method, path string, body any, headers ...string) *Reply {
	b.T.Helper()
	h := append([]string{"Authorization", "Bearer " + b.Token}, headers...)
	return do(b.T, &http.Client{Timeout: 20 * time.Second}, b.App.URL, method, path, body, h...)
}

// Anonymous sends a request with no credentials.
func (a *App) Anonymous(method, path string, body any, headers ...string) *Reply {
	a.T.Helper()
	return do(a.T, &http.Client{Timeout: 20 * time.Second}, a.URL, method, path, body, headers...)
}

// Reply is a fully read HTTP response.
type Reply struct {
	T      testing.TB
	Status int
	Header http.Header
	Body   string
}

// JSON decodes the body into v, failing the test on error.
func (r *Reply) JSON(v any) {
	r.T.Helper()
	if err := json.Unmarshal([]byte(r.Body), v); err != nil {
		r.T.Fatalf("decode %q: %v", r.Body, err)
	}
}

// Code returns the problem+json "code" of an error response.
func (r *Reply) Code() string {
	var p struct {
		Code string `json:"code"`
	}
	_ = json.Unmarshal([]byte(r.Body), &p)
	return p.Code
}

func do(t testing.TB, c *http.Client, base, method, path string, body any, headers ...string) *Reply {
	t.Helper()
	var rd io.Reader
	switch v := body.(type) {
	case nil:
	case string:
		rd = strings.NewReader(v)
	default:
		raw, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		rd = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(context.Background(), method, base+path, rd)
	if err != nil {
		t.Fatal(err)
	}
	if rd != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	cc := *c
	cc.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := cc.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		t.Fatal(err)
	}
	return &Reply{T: t, Status: resp.StatusCode, Header: resp.Header, Body: string(raw)}
}

// Get issues a GET with a context, for clients that must not follow redirects.
func Get(t testing.TB, c *http.Client, rawURL string) *http.Response {
	t.Helper()
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, rawURL, nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := c.Do(req)
	if err != nil {
		t.Fatalf("GET %s: %v", rawURL, err)
	}
	return resp
}
