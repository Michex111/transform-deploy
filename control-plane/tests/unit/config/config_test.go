package config_test

import (
	"bytes"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"transform-deploy/control-plane/internal/config"
)

func base() map[string]string {
	return map[string]string{
		"CP_ENV":             "development",
		"CP_DATABASE_URL":    "postgres://cp:cp@localhost/cp",
		"CP_PUBLIC_URL":      "https://cp.example.com",
		"CP_SESSION_SECRET":  strings.Repeat("s", 32),
		"CP_IDENTITY_ISSUER": "https://identity.example.com/",
		"CP_OIDC_CLIENT_ID":  "cp-web",
	}
}

func prod() map[string]string {
	m := base()
	m["CP_ENV"] = "production"
	m["CP_OIDC_CLIENT_SECRET"] = "client-secret"
	m["CP_INTROSPECTION_CLIENT_ID"] = "cp"
	m["CP_INTROSPECTION_CLIENT_SECRET"] = "introspect-secret"
	return m
}

func load(m map[string]string) (*config.Config, error) {
	return config.Load(func(k string) string { return m[k] })
}

func TestMinimalDevelopmentConfig(t *testing.T) {
	c, err := load(base())
	if err != nil {
		t.Fatal(err)
	}
	if c.IssuerURL != "https://identity.example.com" {
		t.Errorf("issuer trailing slash kept: %q", c.IssuerURL)
	}
	if got := c.Audiences; len(got) != 1 || got[0] != "transform-cp" {
		t.Errorf("audiences %v", got)
	}
	if c.Origin() != "https://cp.example.com" || !c.SecureCookies || c.SessionCookieName != "__Host-cp_session" {
		t.Errorf("origin=%s secure=%v cookie=%s", c.Origin(), c.SecureCookies, c.SessionCookieName)
	}
	if c.JWTClockSkew != 30*time.Second || c.APIKeyCacheTTL != time.Minute || c.APIKeyNegativeTTL != 5*time.Second {
		t.Errorf("defaults: %v %v %v", c.JWTClockSkew, c.APIKeyCacheTTL, c.APIKeyNegativeTTL)
	}
	if !c.AutoMigrate {
		t.Error("development should auto-migrate")
	}
	if c.HTTPAddr != "127.0.0.1:8081" || c.MetricsAddr != "127.0.0.1:9464" {
		t.Errorf("listeners default to loopback: %s %s", c.HTTPAddr, c.MetricsAddr)
	}
}

func TestProductionRequirements(t *testing.T) {
	if _, err := load(prod()); err != nil {
		t.Fatalf("valid production config rejected: %v", err)
	}
	c, _ := load(prod())
	if c.AutoMigrate {
		t.Error("production must not migrate implicitly")
	}
	for name, mutate := range map[string]func(map[string]string){
		"no client secret": func(m map[string]string) { delete(m, "CP_OIDC_CLIENT_SECRET") },
		"no introspection creds": func(m map[string]string) {
			delete(m, "CP_INTROSPECTION_CLIENT_ID")
			delete(m, "CP_INTROSPECTION_CLIENT_SECRET")
		},
		"insecure http flag": func(m map[string]string) { m["CP_ALLOW_INSECURE_HTTP"] = "true" },
		"http public url":    func(m map[string]string) { m["CP_PUBLIC_URL"] = "http://cp.example.com" },
		"http issuer":        func(m map[string]string) { m["CP_IDENTITY_ISSUER"] = "http://identity.example.com" },
	} {
		t.Run(name, func(t *testing.T) {
			m := prod()
			mutate(m)
			if _, err := load(m); err == nil {
				t.Fatal("accepted")
			}
		})
	}
}

func TestInsecureHTTPOnlyWhenExplicit(t *testing.T) {
	m := base()
	m["CP_PUBLIC_URL"] = "http://localhost:8081"
	m["CP_IDENTITY_ISSUER"] = "http://localhost:8100"
	if _, err := load(m); err == nil {
		t.Fatal("plain http accepted without CP_ALLOW_INSECURE_HTTP")
	}
	m["CP_ALLOW_INSECURE_HTTP"] = "true"
	c, err := load(m)
	if err != nil {
		t.Fatal(err)
	}
	if c.SecureCookies || c.SessionCookieName != "cp_session" {
		t.Errorf("http deployment must not use Secure/__Host- cookies (browsers would drop them): %v %s", c.SecureCookies, c.SessionCookieName)
	}
}

func TestRequiredSettings(t *testing.T) {
	for _, key := range []string{"CP_DATABASE_URL", "CP_PUBLIC_URL", "CP_SESSION_SECRET", "CP_IDENTITY_ISSUER", "CP_OIDC_CLIENT_ID"} {
		t.Run(key, func(t *testing.T) {
			m := base()
			delete(m, key)
			_, err := load(m)
			if err == nil || !strings.Contains(err.Error(), key) {
				t.Fatalf("want an error naming %s, got %v", key, err)
			}
		})
	}
}

func TestAllProblemsAreReportedTogether(t *testing.T) {
	_, err := load(map[string]string{})
	if err == nil {
		t.Fatal("empty config accepted")
	}
	for _, key := range []string{"CP_DATABASE_URL", "CP_PUBLIC_URL", "CP_SESSION_SECRET", "CP_IDENTITY_ISSUER", "CP_OIDC_CLIENT_ID"} {
		if !strings.Contains(err.Error(), key) {
			t.Errorf("error does not mention %s:\n%v", key, err)
		}
	}
}

func TestSessionSecretMustBeLongEnough(t *testing.T) {
	m := base()
	m["CP_SESSION_SECRET"] = strings.Repeat("s", 31)
	if _, err := load(m); err == nil {
		t.Fatal("31-byte secret accepted")
	}
}

func TestPublicURLMustBeAnOrigin(t *testing.T) {
	for _, bad := range []string{"cp.example.com", "ftp://cp.example.com", "https://", "https://user:pw@cp.example.com",
		"https://cp.example.com/app", "https://cp.example.com?x=1", "https://cp.example.com#f"} {
		m := base()
		m["CP_PUBLIC_URL"] = bad
		if _, err := load(m); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	m := base()
	m["CP_PUBLIC_URL"] = "https://cp.example.com/"
	if c, err := load(m); err != nil || c.Origin() != "https://cp.example.com" {
		t.Errorf("trailing slash: %v %v", c, err)
	}
}

func TestIntrospectionCredentialsComeAsAPair(t *testing.T) {
	m := base()
	m["CP_INTROSPECTION_CLIENT_ID"] = "cp"
	if _, err := load(m); err == nil {
		t.Fatal("id without secret accepted")
	}
	delete(m, "CP_INTROSPECTION_CLIENT_ID")
	m["CP_INTROSPECTION_CLIENT_SECRET"] = "x"
	if _, err := load(m); err == nil {
		t.Fatal("secret without id accepted")
	}
}

func TestSecretsCanComeFromFiles(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, "session")
	if err := os.WriteFile(f, []byte(strings.Repeat("f", 40)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	m := base()
	delete(m, "CP_SESSION_SECRET")
	m["CP_SESSION_SECRET_FILE"] = f
	c, err := load(m)
	if err != nil {
		t.Fatal(err)
	}
	if string(c.SessionSecret) != strings.Repeat("f", 40) {
		t.Fatalf("trailing newline kept or wrong value: %q", c.SessionSecret)
	}
	m["CP_SESSION_SECRET_FILE"] = filepath.Join(dir, "missing")
	if _, err := load(m); err == nil || !strings.Contains(err.Error(), "CP_SESSION_SECRET_FILE") {
		t.Fatalf("missing file: %v", err)
	}
}

func TestBadValuesAreReportedByName(t *testing.T) {
	for key, val := range map[string]string{
		"CP_JWT_CLOCK_SKEW": "soon", "CP_SESSION_TTL": "-5m", "CP_MAX_BODY_BYTES": "lots", "CP_ALLOW_INSECURE_HTTP": "maybe", "CP_LOG_LEVEL": "shout", "CP_ENV": "staging",
	} {
		m := base()
		m[key] = val
		if _, err := load(m); err == nil || !strings.Contains(err.Error(), key) {
			t.Errorf("%s=%q: %v", key, val, err)
		}
	}
}

func TestIdleTTLIsCappedByTheAbsoluteTTL(t *testing.T) {
	m := base()
	m["CP_SESSION_TTL"] = "1h"
	m["CP_SESSION_IDLE_TTL"] = "5h"
	c, err := load(m)
	if err != nil {
		t.Fatal(err)
	}
	if c.SessionIdleTTL != time.Hour {
		t.Fatalf("idle %v", c.SessionIdleTTL)
	}
}

func TestLoggedConfigContainsNoSecrets(t *testing.T) {
	m := prod()
	m["CP_SESSION_SECRET"] = "SESSION-SECRET-VALUE-0123456789abcdef"
	m["CP_DATABASE_URL"] = "postgres://user:DB-PASSWORD@db/cp"
	c, err := load(m)
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	slog.New(slog.NewJSONHandler(&buf, nil)).Info("starting", "config", c)
	out := buf.String()
	for _, secret := range []string{"SESSION-SECRET", "DB-PASSWORD", "client-secret", "introspect-secret"} {
		if strings.Contains(out, secret) {
			t.Errorf("log line contains %q: %s", secret, out)
		}
	}
	if !strings.Contains(out, "identity.example.com") {
		t.Errorf("log line should still say which issuer: %s", out)
	}
}

func TestDatabaseURLAlone(t *testing.T) {
	if _, err := config.DatabaseURL(func(string) string { return "" }); err == nil {
		t.Fatal("empty accepted")
	}
	u, err := config.DatabaseURL(func(k string) string {
		if k == "CP_DATABASE_URL" {
			return "postgres://x"
		}
		return ""
	})
	if err != nil || u != "postgres://x" {
		t.Fatalf("%q %v", u, err)
	}
}

func TestInstanceTypesDefaultAndOverride(t *testing.T) {
	c, err := load(base())
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := c.InstanceTypes.Get("starter"); !ok || len(c.InstanceTypes.All()) != 4 {
		t.Fatalf("built-in catalog: %+v", c.InstanceTypes.All())
	}
	m := base()
	m["CP_INSTANCE_TYPES"] = `[{"id":"only","cpu":1,"memory":1073741824}]`
	c, err = load(m)
	if err != nil {
		t.Fatal(err)
	}
	if all := c.InstanceTypes.All(); len(all) != 1 || all[0].ID != "only" {
		t.Fatalf("override: %+v", all)
	}
	m["CP_INSTANCE_TYPES"] = `[{"id":"bad","cpu":0,"memory":1}]`
	if _, err := load(m); err == nil || !strings.Contains(err.Error(), "CP_INSTANCE_TYPES") {
		t.Fatalf("a bad catalog must be named in the error: %v", err)
	}
}
