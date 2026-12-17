package api_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"transform-deploy/control-plane/tests/support"
	"transform-deploy/control-plane/tests/support/fakeoidc"
)

func TestHealthAndReadiness(t *testing.T) {
	app := support.StartApp(t)
	if r := app.Anonymous("GET", "/healthz", nil); r.Status != 200 {
		t.Fatalf("healthz %d", r.Status)
	}
	if r := app.Anonymous("GET", "/readyz", nil); r.Status != 200 {
		t.Fatalf("readyz %d", r.Status)
	}
	// Liveness must not depend on the database; readiness must.
	app.Store.Close()
	if r := app.Anonymous("GET", "/healthz", nil); r.Status != 200 {
		t.Fatalf("healthz with the database closed: %d", r.Status)
	}
	if r := app.Anonymous("GET", "/readyz", nil); r.Status != 503 {
		t.Fatalf("readyz with the database closed: %d", r.Status)
	}
}

func TestPublicRoutesAreOnlyTheDocumentedOnes(t *testing.T) {
	app := support.StartApp(t)
	for _, p := range []string{"/metrics", "/debug/pprof/", "/api/", "/api/v1", "/admin", "/internal/x", "/assets/x.js", "/index.html"} {
		r := app.Anonymous("GET", p, nil)
		if r.Status != 401 && r.Status != 404 {
			t.Errorf("GET %s: %d (want 401 or 404)", p, r.Status)
		}
		if r.Status == 200 {
			t.Errorf("GET %s is publicly served", p)
		}
	}
	// The dashboard is the one thing served at "/": a static page that holds no data (everything it
	// shows comes through the authenticated API) and says so in its headers.
	for _, p := range []string{"/", "/orgs/acme", "/hosts"} {
		r := anonymousGet(app, p)
		if r.Status != 200 || !strings.Contains(r.Header.Get("Content-Type"), "text/html") || r.Header.Get("Content-Security-Policy") == "" {
			t.Errorf("GET %s: %d %v", p, r.Status, r.Header)
		}
		if strings.Contains(r.Body, "alice") || strings.Contains(r.Body, "acme-") {
			t.Errorf("GET %s leaks data", p)
		}
	}
	// /metrics is not on the public listener at all.
	if r := app.Anonymous("GET", "/metrics", nil); r.Status != 404 {
		t.Errorf("/metrics on the public port: %d", r.Status)
	}
}

func anonymousGet(app *support.App, p string) *support.Reply { return app.Anonymous("GET", p, nil) }

func TestMetricsLabelsAreBounded(t *testing.T) {
	w := newWorld(t)
	w.owner.Do("GET", "/api/v1/orgs/alpha", nil)
	w.owner.Do("GET", "/api/v1/orgs/"+strings.Repeat("z", 20), nil)
	w.owner.Do("GET", "/api/v1/orgs/alpha/projects/"+w.alphaProject.String(), nil)
	w.app.Anonymous("GET", "/nonexistent/"+strings.Repeat("q", 30), nil)

	rec := httptest.NewRecorder()
	w.app.App.Metrics.Handler().ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/metrics", nil))
	body, _ := io.ReadAll(rec.Body)
	text := string(body)
	for _, want := range []string{`route="GetOrg"`, `route="GetProject"`, "cp_http_request_duration_seconds_bucket", "go_goroutines"} {
		if !strings.Contains(text, want) {
			t.Errorf("metrics lack %s", want)
		}
	}
	for _, leak := range []string{w.alphaProject.String(), "zzzzzzzz", "qqqqqqqq", "alpha/api"} {
		if strings.Contains(text, leak) {
			t.Errorf("metrics contain request-specific value %q", leak)
		}
	}
}

func TestLogsNeverContainCredentials(t *testing.T) {
	app := support.StartApp(t)

	// Exercise every credential type, successful and failed.
	b := app.NewBrowser()
	b.SignIn(ada, "")
	b.LoadCSRF()
	jwt := app.IDP.Access("sub-logs", fakeoidc.Claims{"email": "logs@example.test"})
	app.Bearer(jwt).Do("GET", "/api/v1/me", nil)
	key := apiKey("logkey")
	app.IDP.AddAPIKey(key, fakeoidc.APIKey{Sub: "sub-logs", KeyID: "kid-logs"})
	app.Bearer(key).Do("GET", "/api/v1/me", nil)
	app.Bearer("tr_"+strings.Repeat("Z", 45)).Do("GET", "/api/v1/me", nil)
	app.Bearer(jwt+"tampered").Do("GET", "/api/v1/me", nil)
	app.IDP.TamperIDTokens("bad-nonce", "")
	app.NewBrowser().SignIn(ada, "")

	logs := app.Logs.String()
	if logs == "" {
		t.Fatal("no logs captured")
	}
	var session string
	for _, c := range b.Client.Jar.Cookies(mustURL(t, app.URL)) {
		if c.Name == "cp_session" {
			session = c.Value
		}
	}
	secrets := map[string]string{
		"access token": jwt, "api key": key, "unknown key": strings.Repeat("Z", 45), "session cookie": session,
		"csrf token": b.CSRF, "oidc client secret": "web-secret", "session secret": "0123456789abcdef", "introspection secret": "introspect-secret",
		"authorization code param": "code=", "state param": "state=", "email": "ada@example.test",
	}
	for name, s := range secrets {
		if s != "" && strings.Contains(logs, s) {
			t.Errorf("logs contain the %s", name)
		}
	}
	// What we do want: a request log with the route name and request id.
	for _, want := range []string{`"route":"GetMe"`, `"request_id"`, `"status":401`, `"user_id"`} {
		if !strings.Contains(logs, want) {
			t.Errorf("logs lack %s", want)
		}
	}
}
