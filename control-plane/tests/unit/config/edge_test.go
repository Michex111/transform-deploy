package config_test

import (
	"strings"
	"testing"
	"time"

	"transform-deploy/control-plane/internal/config"
)

func edgeEnv() map[string]string {
	return map[string]string{"CP_DATABASE_URL": "postgres://cp:cp@localhost/cp", "CP_EDGE_DOMAIN": "apps.example.com"}
}

func loadEdge(m map[string]string) (*config.EdgeRole, error) {
	return config.LoadEdge(func(k string) string { return m[k] })
}

func TestTheRouterNeedsADomainAndADatabase(t *testing.T) {
	c, err := loadEdge(edgeEnv())
	if err != nil {
		t.Fatal(err)
	}
	e := c.Edge
	if e.Domain != "apps.example.com" || e.CNAMETarget != "edge.apps.example.com" || e.TLS != "off" || e.HTTPAddr != "127.0.0.1:8080" ||
		e.ResponseWait != 60*time.Second || e.ReloadEvery != time.Minute || e.TrustForwarded || c.SitesPrefix != "sites" {
		t.Fatalf("%+v", e)
	}
	if _, err := loadEdge(map[string]string{"CP_EDGE_DOMAIN": "apps.example.com"}); err == nil || !strings.Contains(err.Error(), "CP_DATABASE_URL") {
		t.Fatalf("%v", err)
	}
	if _, err := loadEdge(map[string]string{"CP_DATABASE_URL": "x"}); err == nil || !strings.Contains(err.Error(), "CP_EDGE_DOMAIN") {
		t.Fatalf("%v", err)
	}
}

func TestTheDomainMustBeADomain(t *testing.T) {
	for _, bad := range []string{"localhost", "Apps Example.com", "apps_example.com", "-a.example.com", "a..example.com", "https://apps.example.com", "apps.example.com/x", "*.apps.example.com"} {
		m := edgeEnv()
		m["CP_EDGE_DOMAIN"] = bad
		if _, err := loadEdge(m); err == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
	m := edgeEnv()
	m["CP_EDGE_DOMAIN"] = "Apps.Example.COM."
	if c, err := loadEdge(m); err != nil || c.Edge.Domain != "apps.example.com" {
		t.Fatalf("%v %v", c, err)
	}
	// The api role, which only names services, checks the same thing.
	b := base()
	b["CP_EDGE_DOMAIN"] = "nope"
	if _, err := load(b); err == nil || !strings.Contains(err.Error(), "CP_EDGE_DOMAIN") {
		t.Fatalf("%v", err)
	}
	b["CP_EDGE_DOMAIN"] = "apps.example.com"
	if c, err := load(b); err != nil || c.Edge.Domain != "apps.example.com" || c.Edge.CNAMETarget != "edge.apps.example.com" {
		t.Fatalf("%v %v", c, err)
	}
}

func TestTLSModes(t *testing.T) {
	fail := func(name string, set map[string]string, want string) {
		t.Helper()
		m := edgeEnv()
		for k, v := range set {
			m[k] = v
		}
		if _, err := loadEdge(m); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v (want %q)", name, err, want)
		}
	}
	fail("unknown mode", map[string]string{"CP_EDGE_TLS": "maybe"}, "off, files or acme")
	fail("files without files", map[string]string{"CP_EDGE_TLS": "files", "CP_EDGE_HTTPS_ADDR": ":443"}, "CP_EDGE_TLS_CERT_FILE")
	fail("tls without a port", map[string]string{"CP_EDGE_TLS": "files", "CP_EDGE_TLS_CERT_FILE": "c", "CP_EDGE_TLS_KEY_FILE": "k"}, "CP_EDGE_HTTPS_ADDR")
	fail("acme without agreeing", map[string]string{"CP_EDGE_TLS": "acme", "CP_EDGE_HTTPS_ADDR": ":443", "CP_EDGE_ACME_EMAIL": "ops@example.com"}, "CP_EDGE_ACME_AGREE")
	fail("acme without an email", map[string]string{"CP_EDGE_TLS": "acme", "CP_EDGE_HTTPS_ADDR": ":443", "CP_EDGE_ACME_AGREE": "true"}, "CP_EDGE_ACME_EMAIL")
	fail("unknown dns provider", map[string]string{"CP_EDGE_TLS": "acme", "CP_EDGE_HTTPS_ADDR": ":443", "CP_EDGE_ACME_AGREE": "true", "CP_EDGE_ACME_EMAIL": "o@example.com", "CP_EDGE_DNS_PROVIDER": "bind"}, "not supported")
	fail("dns provider without token", map[string]string{"CP_EDGE_TLS": "acme", "CP_EDGE_HTTPS_ADDR": ":443", "CP_EDGE_ACME_AGREE": "true", "CP_EDGE_ACME_EMAIL": "o@example.com", "CP_EDGE_DNS_PROVIDER": "cloudflare"}, "CP_EDGE_DNS_TOKEN")
	fail("no tls in production", map[string]string{"CP_ENV": "production"}, "not allowed in production")
	fail("tiny timeout", map[string]string{"CP_EDGE_RESPONSE_TIMEOUT": "100ms"}, "CP_EDGE_RESPONSE_TIMEOUT")
	fail("header limit", map[string]string{"CP_EDGE_MAX_HEADER_BYTES": "10"}, "CP_EDGE_MAX_HEADER_BYTES")

	m := edgeEnv()
	m["CP_ENV"] = "production"
	m["CP_EDGE_TLS"] = "acme"
	m["CP_EDGE_HTTPS_ADDR"] = ":443"
	m["CP_EDGE_HTTP_ADDR"] = ":80"
	m["CP_EDGE_ACME_AGREE"] = "true"
	m["CP_EDGE_ACME_EMAIL"] = "ops@example.com"
	m["CP_EDGE_DNS_PROVIDER"] = "cloudflare"
	m["CP_EDGE_DNS_TOKEN"] = "tok"
	c, err := loadEdge(m)
	if err != nil || c.Edge.TLS != "acme" || c.Edge.DNSToken != "tok" {
		t.Fatalf("%v", err)
	}
}

func TestStaticSitesNeedObjectStorageTheRouterCanRead(t *testing.T) {
	m := edgeEnv()
	c, err := loadEdge(m)
	if err != nil || c.SitesBucket != "" {
		t.Fatalf("%v %q", err, c.SitesBucket)
	}
	m["CP_S3_ENDPOINT"], m["CP_S3_BUCKET"], m["CP_S3_ACCESS_KEY"], m["CP_S3_SECRET_KEY"] = "s3.internal:9000", "cp", "a", "b"
	if c, err = loadEdge(m); err != nil || c.SitesBucket != "cp" {
		t.Fatalf("%v %q", err, c.SitesBucket)
	}
	m["CP_SITES_BUCKET"], m["CP_SITES_PREFIX"] = "sites-bucket", "/published/"
	if c, err = loadEdge(m); err != nil || c.SitesBucket != "sites-bucket" || c.SitesPrefix != "published" {
		t.Fatalf("%v %+v", err, c)
	}
}

func TestEdgeLimitsAndLegacyTokenSettings(t *testing.T) {
	c, err := loadEdge(edgeEnv())
	if err != nil || c.Edge.ClientPerSec != 100 || !c.Edge.IngestLegacy {
		t.Fatalf("defaults: %v %+v", err, c.Edge)
	}
	m := edgeEnv()
	m["CP_EDGE_CLIENT_PER_SEC"] = "0"
	m["CP_EDGE_INGEST_LEGACY"] = "false"
	if c, err := loadEdge(m); err != nil || c.Edge.ClientPerSec != 0 || c.Edge.IngestLegacy {
		t.Fatalf("zero turns the client limit off, legacy can be refused: %v %+v", err, c.Edge)
	}
	for _, bad := range []string{"-1", "ten", "1.5"} {
		m["CP_EDGE_CLIENT_PER_SEC"] = bad
		if _, err := loadEdge(m); err == nil || !strings.Contains(err.Error(), "CP_EDGE_CLIENT_PER_SEC") {
			t.Errorf("%q accepted: %v", bad, err)
		}
	}
	m = edgeEnv()
	m["CP_EDGE_METRICS_FLUSH"] = "5m"
	if _, err := loadEdge(m); err == nil || !strings.Contains(err.Error(), "CP_EDGE_METRICS_FLUSH") {
		t.Errorf("a router that reports less often than it is counted alive: %v", err)
	}
}
