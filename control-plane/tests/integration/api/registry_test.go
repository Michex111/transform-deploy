package api_test

import (
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
	"github.com/google/uuid"

	"transform-deploy/control-plane/internal/registry"
	"transform-deploy/control-plane/tests/support"
)

func TestTheTokenEndpointServesTicketsThatTheRegistryCanVerify(t *testing.T) {
	dir := t.TempDir()
	key, err := registry.InitKey(dir)
	if err != nil {
		t.Fatal(err)
	}
	app := support.StartApp(t, support.WithEnv("CP_REGISTRY_ADDR", "registry.test:5000"), support.WithEnv("CP_REGISTRY_KEY_DIR", dir))
	secret, err := registry.TicketSecret(app.Cfg.SessionSecret)
	if err != nil {
		t.Fatal(err)
	}
	org, svc := uuid.New(), uuid.New()
	ticket, _ := registry.Tickets{Secret: secret}.Mint("test", registry.PullGrants(org, svc), time.Minute, time.Now())
	scope := url.Values{"service": {"transform-registry"}, "scope": {"repository:" + registry.RepoName(org, svc) + ":pull,push"}}.Encode()

	// The token endpoint is reachable without a session: registry clients use their own credentials.
	req := app.Anonymous("GET", "/registry/token?"+scope, nil)
	if req.Status != 200 {
		t.Fatalf("%d %s", req.Status, req.Body)
	}
	var anon struct{ Token string }
	req.JSON(&anon)
	if len(verify(t, key, anon.Token)) != 0 {
		t.Fatal("an anonymous token grants access")
	}

	r := basic(t, app, "/registry/token?"+scope, ticket)
	if r.Status != 200 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	var tok struct {
		Token string `json:"token"`
	}
	r.JSON(&tok)
	acc := verify(t, key, tok.Token)
	if len(acc) != 1 || acc[0].Name != registry.RepoName(org, svc) || len(acc[0].Actions) != 1 || acc[0].Actions[0] != "pull" {
		t.Fatalf("a pull ticket got %+v", acc)
	}
	if r := basic(t, app, "/registry/token?"+scope, "ct1.forged.forged"); r.Status != 401 {
		t.Fatalf("forged ticket: %d", r.Status)
	}
	// Tickets made with the platform secret of another installation are not accepted.
	other, _ := registry.Tickets{Secret: []byte("another-secret-another-secret-123")}.Mint("x", registry.PullGrants(org, svc), time.Minute, time.Now())
	if r := basic(t, app, "/registry/token?"+scope, other); r.Status != 401 {
		t.Fatalf("a ticket from another installation: %d", r.Status)
	}
}

func TestWithoutAKeyThereIsNoTokenEndpoint(t *testing.T) {
	app := support.StartApp(t)
	if r := app.Anonymous("GET", "/registry/token?service=transform-registry", nil); r.Status != 404 && r.Status != 401 {
		t.Fatalf("%d", r.Status)
	}
}

func TestAWorldReadableRegistryKeyStopsTheServer(t *testing.T) {
	dir := t.TempDir()
	if _, err := registry.InitKey(dir); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(dir, registry.KeyFile), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := registry.LoadKey(dir); err == nil {
		t.Fatal("loaded a world-readable signing key")
	}
}

func basic(t *testing.T, app *support.App, path, password string) *support.Reply {
	t.Helper()
	return app.Anonymous("GET", path, nil, "Authorization", "Basic "+b64("transform:"+password))
}

func verify(t *testing.T, key *registry.Key, tok string) []registry.Access {
	t.Helper()
	jwks, _ := key.JWKS()
	var set jose.JSONWebKeySet
	_ = json.Unmarshal(jwks, &set)
	parsed, err := jwt.ParseSigned(tok, []jose.SignatureAlgorithm{jose.ES256})
	if err != nil {
		t.Fatal(err)
	}
	var std jwt.Claims
	var extra struct {
		Access []registry.Access `json:"access"`
	}
	if err := parsed.Claims(set.Keys[0].Public(), &std, &extra); err != nil {
		t.Fatal(err)
	}
	return extra.Access
}
