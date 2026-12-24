// Package config reads the control plane's settings from environment variables.
// Every variable is prefixed CP_. Secrets come from the environment (or a file
// named by CP_<NAME>_FILE) and are never logged: Config.LogValue prints names only.
package config

import (
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"transform-deploy/control-plane/internal/compute"
)

// Config is the validated configuration of one process.
type Config struct {
	Env          string // "development" or "production"
	HTTPAddr     string
	MetricsAddr  string // empty disables the metrics listener
	PublicURL    *url.URL
	DatabaseURL  string
	LogLevel     slog.Level
	MaxBodyBytes int64

	// Identity (transform-identity) as the OIDC provider.
	IssuerURL    string
	Audiences    []string // accepted `aud` values for bearer tokens
	OIDCClientID string
	// IdentityAPIURL is where identity's account API is reached (CP_IDENTITY_API_URL), for a private address
	// that skips the public gateway and its per-address limit. Empty means the issuer.
	IdentityAPIURL string
	// IdentityApp is the name this dashboard is known by to identity (CP_IDENTITY_APP), so that the emails it
	// sends link here. It must be a key of identity's APP_LINK_URLS.
	IdentityApp string
	// HostedLogin sends people to identity's own sign-in page instead of the dashboard's (CP_HOSTED_LOGIN).
	HostedLogin         bool
	OIDCClientSecret    string
	IntrospectClientID  string
	IntrospectSecret    string
	JWTClockSkew        time.Duration
	APIKeyCacheTTL      time.Duration
	APIKeyNegativeTTL   time.Duration
	RequiredAPIScope    string
	BootstrapAdminSubs  []string // identity subjects made platform admins at startup
	SessionSecret       []byte   // seals the login-state cookie
	SessionTTL          time.Duration
	SessionIdleTTL      time.Duration
	AllowInsecureHTTP   bool // development only: plain-http issuer and cookies without Secure
	AutoMigrate         bool // apply migrations when the api role starts
	LoginStateTTL       time.Duration
	ReadHeaderTimeout   time.Duration
	ShutdownGracePeriod time.Duration
	DefaultPageSize     int
	MaxPageSize         int
	SecureCookies       bool
	SessionCookieName   string
	CSRFHeaderName      string
	GitHub              GitHub
	MirrorDir           string // blobless git mirrors live here
	WebDir              string // the built dashboard (web/dist) to serve at /; empty serves none
	Gateway             Gateway
	Registry            Registry
	Deploy              Deploy
	Edge                Edge
	Blob                Blob
	Limits              Limits
	Mail                Mail
	RequestLog          RequestLog
	Billing             Billing
	Webhooks            Webhooks
	// OTLPEndpoint is where apps are told to send traces (CP_OTLP_ENDPOINT); empty is this server's /otlp/v1/traces.
	OTLPEndpoint string
	// BlobStores is how organizations' blob stores are offered.
	BlobStores BlobStores
	// Sandboxes is how organizations' sandboxes are run.
	Sandboxes Sandboxes
	// InstanceTypes is the catalog of service sizes (CP_INSTANCE_TYPES, a JSON array; built-in if unset).
	InstanceTypes        *compute.Catalog
	LoginStateCookieName string
}

// GitHub holds the GitHub App settings. The integration is off unless AppID is set.
type GitHub struct {
	AppID         int64
	AppSlug       string // the app's URL name: https://github.com/apps/<slug>
	PrivateKeyPEM []byte // signs the app JWTs
	WebhookSecret string
	ClientID      string // the app's OAuth client, for sign-in and installation checks
	ClientSecret  string
	APIURL        string // https://api.github.com, or a GitHub Enterprise or test server
	WebURL        string // https://github.com
}

// Gateway holds the host-agent gateway settings. It is off unless Addr is set.
type Gateway struct {
	Addr             string        // gRPC listen address agents dial, e.g. 0.0.0.0:7443
	CADir            string        // directory made by `transform-cp ca init`
	HeartbeatTimeout time.Duration // an agent silent for this long is disconnected
	HelloTimeout     time.Duration // a new connection must say Hello within this
	PeerAddr         string        // internal HTTP listen address for the other replicas
	PeerAdvertise    string        // URL other replicas use to reach PeerAddr
	PeerToken        string        // shared secret for the peer API
	// EventGap is the least time between two timeline events of one kind for one service
	// environment that an agent reports (a crash loop would otherwise fill the timeline).
	EventGap time.Duration
	// LogLinesPerSec is the most log lines one host may add per second (0 = the default, 3000).
	LogLinesPerSec int
}

// Enabled reports whether the gateway is configured.
func (g Gateway) Enabled() bool { return g.Addr != "" }

// Enabled reports whether the GitHub integration is configured.
func (g GitHub) Enabled() bool { return g.AppID != 0 }

// Getenv abstracts os.Getenv so tests need not touch the process environment.
type Getenv func(string) string

// Load reads and validates the configuration.
func Load(get Getenv) (*Config, error) {
	r := &reader{get: get}
	c := &Config{
		Env:                 r.str("CP_ENV", "development"),
		HTTPAddr:            r.str("CP_HTTP_ADDR", "127.0.0.1:8081"),
		MetricsAddr:         r.str("CP_METRICS_ADDR", "127.0.0.1:9464"),
		DatabaseURL:         r.secret("CP_DATABASE_URL"),
		IssuerURL:           strings.TrimRight(r.str("CP_IDENTITY_ISSUER", ""), "/"),
		Audiences:           r.list("CP_IDENTITY_AUDIENCES", "transform-cp"),
		IdentityAPIURL:      strings.TrimRight(r.str("CP_IDENTITY_API_URL", ""), "/"),
		IdentityApp:         r.str("CP_IDENTITY_APP", "deploy"),
		HostedLogin:         r.boolean("CP_HOSTED_LOGIN", false),
		OIDCClientID:        r.str("CP_OIDC_CLIENT_ID", ""),
		OIDCClientSecret:    r.secret("CP_OIDC_CLIENT_SECRET"),
		IntrospectClientID:  r.str("CP_INTROSPECTION_CLIENT_ID", ""),
		IntrospectSecret:    r.secret("CP_INTROSPECTION_CLIENT_SECRET"),
		JWTClockSkew:        r.dur("CP_JWT_CLOCK_SKEW", 30*time.Second),
		APIKeyCacheTTL:      r.dur("CP_API_KEY_CACHE_TTL", 60*time.Second),
		APIKeyNegativeTTL:   r.dur("CP_API_KEY_NEGATIVE_CACHE_TTL", 5*time.Second),
		RequiredAPIScope:    r.str("CP_REQUIRED_SCOPE", "api:full"),
		BootstrapAdminSubs:  r.list("CP_BOOTSTRAP_ADMIN_SUBS", ""),
		SessionTTL:          r.dur("CP_SESSION_TTL", 7*24*time.Hour),
		SessionIdleTTL:      r.dur("CP_SESSION_IDLE_TTL", 12*time.Hour),
		LoginStateTTL:       r.dur("CP_LOGIN_STATE_TTL", 10*time.Minute),
		ReadHeaderTimeout:   r.dur("CP_READ_HEADER_TIMEOUT", 10*time.Second),
		ShutdownGracePeriod: r.dur("CP_SHUTDOWN_GRACE", 20*time.Second),
		MaxBodyBytes:        int64(r.integer("CP_MAX_BODY_BYTES", 1<<20)),
		DefaultPageSize:     50,
		MaxPageSize:         100,
		AllowInsecureHTTP:   r.boolean("CP_ALLOW_INSECURE_HTTP", false),
		AutoMigrate:         r.boolean("CP_AUTO_MIGRATE", r.str("CP_ENV", "development") == "development"),
	}
	c.MirrorDir = r.str("CP_MIRROR_DIR", "")
	c.WebDir = r.str("CP_WEB_DIR", "")
	c.GitHub = GitHub{
		AppID:         int64(r.integer("CP_GITHUB_APP_ID", 0)),
		AppSlug:       r.str("CP_GITHUB_APP_SLUG", ""),
		WebhookSecret: r.secret("CP_GITHUB_WEBHOOK_SECRET"),
		ClientID:      r.str("CP_GITHUB_CLIENT_ID", ""),
		ClientSecret:  r.secret("CP_GITHUB_CLIENT_SECRET"),
		APIURL:        strings.TrimRight(r.str("CP_GITHUB_API_URL", "https://api.github.com"), "/"),
		WebURL:        strings.TrimRight(r.str("CP_GITHUB_WEB_URL", "https://github.com"), "/"),
	}
	c.Gateway = Gateway{
		Addr:             r.str("CP_AGENT_ADDR", ""),
		CADir:            r.str("CP_AGENT_CA_DIR", ""),
		HeartbeatTimeout: r.dur("CP_AGENT_HEARTBEAT_TIMEOUT", 45*time.Second),
		HelloTimeout:     r.dur("CP_AGENT_HELLO_TIMEOUT", 10*time.Second),
		EventGap:         r.dur("CP_AGENT_EVENT_GAP", 30*time.Second),
		LogLinesPerSec:   r.integer("CP_AGENT_LOG_LINES_PER_SEC", 0),
		PeerAddr:         r.str("CP_PEER_ADDR", ""),
		PeerAdvertise:    strings.TrimRight(r.str("CP_PEER_ADVERTISE", ""), "/"),
		PeerToken:        r.secret("CP_PEER_TOKEN"),
	}
	if k := r.secret("CP_GITHUB_PRIVATE_KEY"); k != "" {
		c.GitHub.PrivateKeyPEM = []byte(k)
	}
	if s := r.secret("CP_SESSION_SECRET"); s != "" {
		c.SessionSecret = []byte(s)
	}
	c.Registry, c.Blob = r.loadRegistry(), r.loadBlob()
	c.Deploy = r.loadDeploy()
	c.Edge = r.loadEdge()
	c.Limits = r.loadLimits()
	c.Mail = r.loadMail()
	c.RequestLog = r.loadRequestLog()
	c.Billing = r.loadBilling()
	c.Webhooks = r.loadWebhooks()
	c.OTLPEndpoint = r.str("CP_OTLP_ENDPOINT", "")
	c.BlobStores = r.loadBlobStores()
	c.Sandboxes = r.loadSandboxes(c.Edge.Domain)
	c.InstanceTypes = r.loadInstanceTypes()
	pub := r.str("CP_PUBLIC_URL", "")
	lvl := r.str("CP_LOG_LEVEL", "info")

	var errs []error
	errs = append(errs, r.errs...)

	switch c.Env {
	case "development", "production":
	default:
		errs = append(errs, fmt.Errorf("CP_ENV must be development or production, got %q", c.Env))
	}
	if err := c.LogLevel.UnmarshalText([]byte(lvl)); err != nil {
		errs = append(errs, fmt.Errorf("CP_LOG_LEVEL: %w", err))
	}
	if c.DatabaseURL == "" {
		errs = append(errs, errors.New("CP_DATABASE_URL is required"))
	}
	if pub == "" {
		errs = append(errs, errors.New("CP_PUBLIC_URL is required (the address users reach the dashboard and API on)"))
	} else if u, err := parsePublicURL(pub); err != nil {
		errs = append(errs, fmt.Errorf("CP_PUBLIC_URL: %w", err))
	} else {
		c.PublicURL = u
	}
	if len(c.SessionSecret) < 32 {
		errs = append(errs, errors.New("CP_SESSION_SECRET is required and must be at least 32 bytes"))
	}
	if c.IssuerURL == "" {
		errs = append(errs, errors.New("CP_IDENTITY_ISSUER is required"))
	} else if _, err := url.ParseRequestURI(c.IssuerURL); err != nil {
		errs = append(errs, fmt.Errorf("CP_IDENTITY_ISSUER: %w", err))
	}
	if c.OIDCClientID == "" {
		errs = append(errs, errors.New("CP_OIDC_CLIENT_ID is required"))
	}
	if len(c.Audiences) == 0 {
		errs = append(errs, errors.New("CP_IDENTITY_AUDIENCES must not be empty"))
	}
	if c.SessionIdleTTL > c.SessionTTL {
		c.SessionIdleTTL = c.SessionTTL
	}
	if (c.IntrospectClientID == "") != (c.IntrospectSecret == "") {
		errs = append(errs, errors.New("CP_INTROSPECTION_CLIENT_ID and CP_INTROSPECTION_CLIENT_SECRET must be set together"))
	}

	if c.Env == "production" {
		if c.AllowInsecureHTTP {
			errs = append(errs, errors.New("CP_ALLOW_INSECURE_HTTP is not allowed in production"))
		}
		if c.OIDCClientSecret == "" {
			errs = append(errs, errors.New("CP_OIDC_CLIENT_SECRET is required in production (a confidential client)"))
		}
		if c.IntrospectClientID == "" {
			errs = append(errs, errors.New("CP_INTROSPECTION_CLIENT_ID and _SECRET are required in production (API keys)"))
		}
	}
	if c.PublicURL != nil && c.IssuerURL != "" && !c.AllowInsecureHTTP {
		if c.PublicURL.Scheme != "https" {
			errs = append(errs, errors.New("CP_PUBLIC_URL must be https (set CP_ALLOW_INSECURE_HTTP=true for local development only)"))
		}
		if iu, err := url.Parse(c.IssuerURL); err == nil && iu.Scheme != "https" {
			errs = append(errs, errors.New("CP_IDENTITY_ISSUER must be https (set CP_ALLOW_INSECURE_HTTP=true for local development only)"))
		}
	}
	errs = append(errs, c.validateGitHub()...)
	errs = append(errs, c.validateGateway()...)
	errs = append(errs, c.Registry.validate(c.AllowInsecureHTTP, false)...)
	errs = append(errs, c.Blob.validate()...)
	errs = append(errs, c.Deploy.validate()...)
	errs = append(errs, c.Mail.validate()...)
	errs = append(errs, c.RequestLog.validate()...)
	errs = append(errs, c.Billing.validate()...)
	errs = append(errs, c.Webhooks.validate()...)
	errs = append(errs, c.Edge.validateDomain()...)
	if c.MirrorDir == "" {
		if c.Env == "production" && c.GitHub.Enabled() {
			errs = append(errs, errors.New("CP_MIRROR_DIR is required in production"))
		}
		c.MirrorDir = "data/mirrors"
	}
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}

	c.SecureCookies = c.PublicURL.Scheme == "https"
	c.SessionCookieName = "cp_session"
	c.LoginStateCookieName = "cp_login"
	if c.SecureCookies {
		// The __Host- prefix makes browsers insist on Secure, Path=/ and no Domain.
		c.SessionCookieName = "__Host-cp_session"
		c.LoginStateCookieName = "__Host-cp_login"
	}
	c.CSRFHeaderName = "X-CSRF-Token"
	return c, nil
}

// validateGateway checks the agent gateway and its peer API.
func (c *Config) validateGateway() []error {
	g := c.Gateway
	var errs []error
	if g.Addr == "" {
		if g.CADir != "" || g.PeerAddr != "" {
			errs = append(errs, errors.New("CP_AGENT_ADDR is required when CP_AGENT_CA_DIR or CP_PEER_ADDR is set"))
		}
		return errs
	}
	if g.CADir == "" {
		errs = append(errs, errors.New("CP_AGENT_CA_DIR is required with CP_AGENT_ADDR (create one with `transform-cp ca init`)"))
	}
	if g.HeartbeatTimeout < 5*time.Second {
		errs = append(errs, errors.New("CP_AGENT_HEARTBEAT_TIMEOUT must be at least 5s"))
	}
	if g.HelloTimeout < time.Second {
		errs = append(errs, errors.New("CP_AGENT_HELLO_TIMEOUT must be at least 1s"))
	}
	if (g.PeerAddr != "") != (g.PeerAdvertise != "") {
		errs = append(errs, errors.New("CP_PEER_ADDR and CP_PEER_ADVERTISE go together"))
	}
	if g.PeerAddr != "" {
		if len(g.PeerToken) < 32 {
			errs = append(errs, errors.New("CP_PEER_TOKEN must be at least 32 characters when the peer API is on"))
		}
		if u, err := url.Parse(g.PeerAdvertise); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			errs = append(errs, errors.New("CP_PEER_ADVERTISE must be an http(s) URL"))
		}
	}
	return errs
}

// validateGitHub requires the GitHub settings to come as a set.
func (c *Config) validateGitHub() []error {
	g := c.GitHub
	anySet := g.AppID != 0 || g.AppSlug != "" || len(g.PrivateKeyPEM) > 0 || g.WebhookSecret != "" || g.ClientID != "" || g.ClientSecret != ""
	if !anySet {
		return nil
	}
	var errs []error
	for name, ok := range map[string]bool{
		"CP_GITHUB_APP_ID": g.AppID != 0, "CP_GITHUB_APP_SLUG": g.AppSlug != "", "CP_GITHUB_PRIVATE_KEY": len(g.PrivateKeyPEM) > 0,
		"CP_GITHUB_WEBHOOK_SECRET": g.WebhookSecret != "", "CP_GITHUB_CLIENT_ID": g.ClientID != "", "CP_GITHUB_CLIENT_SECRET": g.ClientSecret != "",
	} {
		if !ok {
			errs = append(errs, fmt.Errorf("%s is required when any GitHub setting is given", name))
		}
	}
	if len(g.WebhookSecret) > 0 && len(g.WebhookSecret) < 16 {
		errs = append(errs, errors.New("CP_GITHUB_WEBHOOK_SECRET must be at least 16 characters"))
	}
	if !c.AllowInsecureHTTP {
		for name, v := range map[string]string{"CP_GITHUB_API_URL": g.APIURL, "CP_GITHUB_WEB_URL": g.WebURL} {
			if !strings.HasPrefix(v, "https://") {
				errs = append(errs, fmt.Errorf("%s must be https", name))
			}
		}
	}
	return errs
}

func parsePublicURL(s string) (*url.URL, error) {
	u, err := url.Parse(s)
	if err != nil {
		return nil, err
	}
	if (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, errors.New("must be an absolute http(s) URL")
	}
	if u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") {
		return nil, errors.New("must be an origin only: no userinfo, path, query or fragment")
	}
	u.Path = ""
	return u, nil
}

// Origin is the scheme://host of the public URL, as browsers send in Origin.
func (c *Config) Origin() string { return c.PublicURL.Scheme + "://" + c.PublicURL.Host }

// LogValue lists settings without any secret values.
func (c *Config) LogValue() slog.Value {
	return slog.GroupValue(
		slog.String("env", c.Env),
		slog.String("http_addr", c.HTTPAddr),
		slog.String("public_url", c.Origin()),
		slog.String("issuer", c.IssuerURL),
		slog.Any("audiences", c.Audiences),
		slog.Bool("api_keys", c.IntrospectClientID != ""),
		slog.Bool("secure_cookies", c.SecureCookies),
		slog.Bool("github", c.GitHub.Enabled()),
		slog.Bool("agent_gateway", c.Gateway.Enabled()),
	)
}

type reader struct {
	get  Getenv
	errs []error
}

func (r *reader) str(name, def string) string {
	if v := strings.TrimSpace(r.get(name)); v != "" {
		return v
	}
	return def
}

// secret reads NAME, or the file named by NAME_FILE (trailing newline removed).
func (r *reader) secret(name string) string {
	if path := strings.TrimSpace(r.get(name + "_FILE")); path != "" {
		b, err := os.ReadFile(path) //nolint:gosec // operator-supplied secret file path
		if err != nil {
			r.errs = append(r.errs, fmt.Errorf("%s_FILE: %w", name, err))
			return ""
		}
		return strings.TrimRight(string(b), "\r\n")
	}
	return r.get(name)
}

func (r *reader) list(name, def string) []string {
	raw := r.str(name, def)
	var out []string
	for _, p := range strings.Split(raw, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func (r *reader) dur(name string, def time.Duration) time.Duration {
	v := r.str(name, "")
	if v == "" {
		return def
	}
	d, err := time.ParseDuration(v)
	if err != nil || d <= 0 {
		r.errs = append(r.errs, fmt.Errorf("%s: %q is not a positive duration", name, v))
		return def
	}
	return d
}

func (r *reader) integer(name string, def int) int {
	v := r.str(name, "")
	if v == "" {
		return def
	}
	n, err := strconv.Atoi(v)
	if err != nil || n <= 0 {
		r.errs = append(r.errs, fmt.Errorf("%s: %q is not a positive integer", name, v))
		return def
	}
	return n
}

func (r *reader) boolean(name string, def bool) bool {
	v := r.str(name, "")
	if v == "" {
		return def
	}
	b, err := strconv.ParseBool(v)
	if err != nil {
		r.errs = append(r.errs, fmt.Errorf("%s: %q is not a boolean", name, v))
		return def
	}
	return b
}

// DatabaseURL reads only the database setting, for roles (migrate) that need nothing else.
func DatabaseURL(get Getenv) (string, error) {
	r := &reader{get: get}
	u := r.secret("CP_DATABASE_URL")
	if err := errors.Join(r.errs...); err != nil {
		return "", err
	}
	if u == "" {
		return "", errors.New("CP_DATABASE_URL is required")
	}
	return u, nil
}

func (r *reader) loadInstanceTypes() *compute.Catalog {
	raw := r.str("CP_INSTANCE_TYPES", "")
	if raw == "" {
		return compute.Default()
	}
	c, err := compute.ParseCatalog(raw)
	if err != nil {
		r.errs = append(r.errs, fmt.Errorf("CP_INSTANCE_TYPES: %w", err))
		return compute.Default()
	}
	return c
}
