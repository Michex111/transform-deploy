package config

import (
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"strings"
	"time"
)

// Edge is the router's configuration. The api role reads Domain and CNAMETarget too, because it
// names services (<service>-<org>.<Domain>) and tells users where to point their own domains.
type Edge struct {
	// Domain is the platform domain services get a name under. Empty turns platform names off.
	Domain string
	// CNAMETarget is what users point their own domains at (default edge.<Domain>).
	CNAMETarget string

	HTTPAddr  string // plain http; with TLS on it redirects
	HTTPSAddr string // https; empty when TLS is off
	// TLS is how connections are secured: "off" (plain http only: development, or behind a load
	// balancer that terminates TLS), "files" (one certificate for the platform domain, from files) or
	// "acme" (certificates for the platform domain and for every verified custom domain, from ACME).
	TLS      string
	CertFile string // files mode: PEM certificate chain
	KeyFile  string // files mode: PEM private key

	ACMEEmail   string
	ACMEAgree   bool   // the operator accepts the CA's terms of service
	ACMECA      string // directory URL; default Let's Encrypt production
	ACMEDir     string // where certificates and account keys are kept
	DNSProvider string // "cloudflare": issues the platform wildcard with DNS-01
	DNSToken    string

	// TrustForwarded keeps an incoming X-Forwarded-For (the router is behind a load balancer you
	// trust); otherwise the router sets it from the connection and ignores what clients send.
	TrustForwarded bool

	MetricsAddr   string
	ResponseWait  time.Duration // how long an upstream may take to start answering
	ReloadEvery   time.Duration // full route reload even without notifications
	MaxHeaderSize int

	// IngestToken is the router's own credential (made by `transform-cp edges add`) on the router role, which
	// reports when it and IngestURL are set (CP_EDGE_INGEST_TOKEN). On the api role it is the old shared secret,
	// still accepted unless IngestLegacy is off.
	IngestToken string
	// IngestLegacy keeps accepting the shared IngestToken on the api role (CP_EDGE_INGEST_LEGACY, default
	// true) next to the per-edge tokens made by `transform-cp edges add`. Turn it off once every router has its own.
	IngestLegacy bool
	// IngestURL is where the router reports, the api role's address (CP_EDGE_INGEST_URL).
	IngestURL string
	// MetricsFlush is how often the router reports (CP_EDGE_METRICS_FLUSH).
	MetricsFlush time.Duration
	// ClientPerSec is the most requests a second one client address may send to one hostname (CP_EDGE_CLIENT_PER_SEC,
	// default 100); 0 turns the limit off.
	ClientPerSec int
	// RequestLog reports every request served for a tenant to the control plane's request log (CP_EDGE_REQUEST_LOG,
	// default true), besides the counters. It needs the ingest URL and token.
	RequestLog bool
	// GeoCountryHeader, GeoASNHeader and GeoASNameHeader name the request headers in which a trusted fronting proxy
	// writes the client's country, autonomous system number and its name (CP_EDGE_GEO_COUNTRY_HEADER, ...). They are read
	// only with CP_EDGE_TRUST_FORWARDED; without them every country is unknown.
	GeoCountryHeader, GeoASNHeader, GeoASNameHeader string
	// APIOrigin is the control plane's public origin (scheme://host), where the router sends visitors of a
	// members-only deployment to sign in (CP_EDGE_API_ORIGIN). Without it members-only deployments cannot be opened.
	APIOrigin string
	// CacheMB is how much memory the router's edge cache may hold (CP_EDGE_CACHE_MB, default 256; 0 turns it off).
	CacheMB int
}

// Enabled reports whether platform names are on.
func (e Edge) Enabled() bool { return e.Domain != "" }

func (r *reader) loadEdge() Edge {
	e := Edge{
		Domain:           strings.ToLower(strings.TrimSuffix(r.str("CP_EDGE_DOMAIN", ""), ".")),
		CNAMETarget:      strings.ToLower(strings.TrimSuffix(r.str("CP_EDGE_CNAME_TARGET", ""), ".")),
		HTTPAddr:         r.str("CP_EDGE_HTTP_ADDR", "127.0.0.1:8080"),
		HTTPSAddr:        r.str("CP_EDGE_HTTPS_ADDR", ""),
		TLS:              r.str("CP_EDGE_TLS", "off"),
		CertFile:         r.str("CP_EDGE_TLS_CERT_FILE", ""),
		KeyFile:          r.str("CP_EDGE_TLS_KEY_FILE", ""),
		ACMEEmail:        r.str("CP_EDGE_ACME_EMAIL", ""),
		ACMEAgree:        r.boolean("CP_EDGE_ACME_AGREE", false),
		ACMECA:           r.str("CP_EDGE_ACME_CA", "https://acme-v02.api.letsencrypt.org/directory"),
		ACMEDir:          r.str("CP_EDGE_ACME_DIR", "data/acme"),
		DNSProvider:      r.str("CP_EDGE_DNS_PROVIDER", ""),
		DNSToken:         r.secret("CP_EDGE_DNS_TOKEN"),
		TrustForwarded:   r.boolean("CP_EDGE_TRUST_FORWARDED", false),
		MetricsAddr:      r.str("CP_EDGE_METRICS_ADDR", "127.0.0.1:9466"),
		ResponseWait:     r.dur("CP_EDGE_RESPONSE_TIMEOUT", 60*time.Second),
		ReloadEvery:      r.dur("CP_EDGE_RELOAD_INTERVAL", time.Minute),
		MaxHeaderSize:    r.integer("CP_EDGE_MAX_HEADER_BYTES", 64<<10),
		IngestToken:      r.secret("CP_EDGE_INGEST_TOKEN"),
		IngestLegacy:     r.boolean("CP_EDGE_INGEST_LEGACY", true),
		IngestURL:        strings.TrimRight(r.str("CP_EDGE_INGEST_URL", ""), "/"),
		MetricsFlush:     r.dur("CP_EDGE_METRICS_FLUSH", 10*time.Second),
		ClientPerSec:     r.nonNegative("CP_EDGE_CLIENT_PER_SEC", 100),
		RequestLog:       r.boolean("CP_EDGE_REQUEST_LOG", true),
		GeoCountryHeader: r.str("CP_EDGE_GEO_COUNTRY_HEADER", ""),
		GeoASNHeader:     r.str("CP_EDGE_GEO_ASN_HEADER", ""),
		GeoASNameHeader:  r.str("CP_EDGE_GEO_AS_NAME_HEADER", ""),
		APIOrigin:        strings.TrimRight(r.str("CP_EDGE_API_ORIGIN", ""), "/"),
		CacheMB:          r.nonNegative("CP_EDGE_CACHE_MB", 256),
	}
	if e.CNAMETarget == "" && e.Domain != "" {
		e.CNAMETarget = "edge." + e.Domain
	}
	return e
}

// validateDomain checks what the api role needs.
func (e Edge) validateDomain() []error {
	var errs []error
	if e.IngestToken != "" && len(e.IngestToken) < 16 {
		errs = append(errs, errors.New("CP_EDGE_INGEST_TOKEN must be at least 16 characters"))
	}
	if e.IngestURL != "" && e.IngestToken == "" {
		errs = append(errs, errors.New("CP_EDGE_INGEST_URL needs CP_EDGE_INGEST_TOKEN"))
	}
	if e.MetricsFlush < time.Second {
		errs = append(errs, errors.New("CP_EDGE_METRICS_FLUSH must be at least 1s"))
	}
	if e.MetricsFlush > time.Minute {
		// The control plane counts a router as alive for 90 seconds after its last report.
		errs = append(errs, errors.New("CP_EDGE_METRICS_FLUSH must be at most 1m: the control plane counts a router that is silent for longer as gone"))
	}
	if e.APIOrigin != "" {
		if u, err := url.Parse(e.APIOrigin); err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || (u.Path != "" && u.Path != "/") {
			errs = append(errs, errors.New("CP_EDGE_API_ORIGIN must be an origin like https://app.example.com"))
		}
	}
	if e.Domain == "" {
		return errs
	}
	if !validDomain(e.Domain) || strings.Count(e.Domain, ".") < 1 {
		errs = append(errs, fmt.Errorf("CP_EDGE_DOMAIN %q is not a domain name with at least two labels", e.Domain))
	}
	return errs
}

func validDomain(d string) bool {
	if len(d) == 0 || len(d) > 200 {
		return false
	}
	for _, l := range strings.Split(d, ".") {
		if len(l) == 0 || len(l) > 63 || l[0] == '-' || l[len(l)-1] == '-' {
			return false
		}
		for _, c := range l {
			if (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '-' {
				return false
			}
		}
	}
	return true
}

// EdgeRole is the router role's configuration.
type EdgeRole struct {
	Env           string
	LogLevel      slog.Level
	DatabaseURL   string
	Edge          Edge
	Blob          Blob   // object storage that holds static sites
	SitesBucket   string // defaults to the blob bucket
	SitesPrefix   string
	ShutdownGrace time.Duration
	// SandboxDomain is where sandboxes' ports are served (<id>-<port>.<SandboxDomain>); empty serves none.
	SandboxDomain string
}

// LoadEdge reads and validates the router role's configuration.
func LoadEdge(get Getenv) (*EdgeRole, error) {
	r := &reader{get: get}
	c := &EdgeRole{
		Env:           r.str("CP_ENV", "development"),
		DatabaseURL:   r.secret("CP_DATABASE_URL"),
		Edge:          r.loadEdge(),
		Blob:          r.loadBlob(),
		SitesBucket:   r.str("CP_SITES_BUCKET", ""),
		SitesPrefix:   strings.Trim(r.str("CP_SITES_PREFIX", "sites"), "/"),
		ShutdownGrace: r.dur("CP_SHUTDOWN_GRACE", 20*time.Second),
	}
	c.SandboxDomain = r.loadSandboxes(c.Edge.Domain).Domain
	lvl := r.str("CP_LOG_LEVEL", "info")
	errs := append([]error{}, r.errs...)
	if c.Env != "development" && c.Env != "production" {
		errs = append(errs, fmt.Errorf("CP_ENV must be development or production, got %q", c.Env))
	}
	if err := c.LogLevel.UnmarshalText([]byte(lvl)); err != nil {
		errs = append(errs, fmt.Errorf("CP_LOG_LEVEL: %w", err))
	}
	if c.DatabaseURL == "" {
		errs = append(errs, errors.New("CP_DATABASE_URL is required"))
	}
	if c.SitesBucket == "" {
		c.SitesBucket = c.Blob.S3Bucket
	}
	if c.Blob.S3Endpoint == "" {
		// Without S3 the router still routes containers; static sites answer 404.
		c.SitesBucket = ""
	}
	errs = append(errs, c.Edge.validate(c.Env == "production")...)
	errs = append(errs, c.Blob.validate()...)
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	return c, nil
}

func (e Edge) validate(production bool) []error {
	errs := e.validateDomain()
	if e.Domain == "" {
		errs = append(errs, errors.New("CP_EDGE_DOMAIN is required: it is the domain services are served under"))
	}
	switch e.TLS {
	case "off":
		if production {
			errs = append(errs, errors.New("CP_EDGE_TLS=off is not allowed in production: terminate TLS at the router (files or acme)"))
		}
	case "files":
		if e.CertFile == "" || e.KeyFile == "" {
			errs = append(errs, errors.New("CP_EDGE_TLS=files needs CP_EDGE_TLS_CERT_FILE and CP_EDGE_TLS_KEY_FILE"))
		}
	case "acme":
		if e.ACMEEmail == "" || !e.ACMEAgree {
			errs = append(errs, errors.New("CP_EDGE_TLS=acme needs CP_EDGE_ACME_EMAIL and CP_EDGE_ACME_AGREE=true (accepting the CA's terms of service)"))
		}
		if e.DNSProvider != "" && e.DNSProvider != "cloudflare" {
			errs = append(errs, fmt.Errorf("CP_EDGE_DNS_PROVIDER %q is not supported (cloudflare)", e.DNSProvider))
		}
		if e.DNSProvider != "" && e.DNSToken == "" {
			errs = append(errs, errors.New("CP_EDGE_DNS_PROVIDER needs CP_EDGE_DNS_TOKEN"))
		}
	default:
		errs = append(errs, fmt.Errorf("CP_EDGE_TLS must be off, files or acme, got %q", e.TLS))
	}
	if e.TLS != "off" && e.HTTPSAddr == "" {
		errs = append(errs, errors.New("CP_EDGE_HTTPS_ADDR is required unless CP_EDGE_TLS=off"))
	}
	if e.HTTPAddr == "" {
		errs = append(errs, errors.New("CP_EDGE_HTTP_ADDR is required"))
	}
	if e.ResponseWait < time.Second || e.ReloadEvery < 5*time.Second {
		errs = append(errs, errors.New("CP_EDGE_RESPONSE_TIMEOUT must be at least 1s and CP_EDGE_RELOAD_INTERVAL at least 5s"))
	}
	if e.MaxHeaderSize < 4<<10 || e.MaxHeaderSize > 1<<20 {
		errs = append(errs, errors.New("CP_EDGE_MAX_HEADER_BYTES must be between 4096 and 1048576"))
	}
	return errs
}
