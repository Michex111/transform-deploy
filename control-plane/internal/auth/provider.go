package auth

import (
	"context"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
)

// Provider discovers transform-identity lazily, so the control plane can start
// (and serve /healthz) while identity is down. Failed discoveries are retried at
// most every retryEvery.
type Provider struct {
	issuer string
	client *http.Client

	mu        sync.Mutex
	p         *oidc.Provider
	jwksURI   string
	introURL  string
	lastErr   error
	lastTried time.Time
}

const retryEvery = 2 * time.Second

// NewProvider prepares discovery for issuer. client must have a timeout.
func NewProvider(issuer string, client *http.Client) *Provider {
	return &Provider{issuer: issuer, client: client}
}

// Issuer is the configured issuer URL.
func (p *Provider) Issuer() string { return p.issuer }

// Client is the HTTP client used for every call to identity.
func (p *Provider) Client() *http.Client { return p.client }

func (p *Provider) ensure(ctx context.Context) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.p != nil {
		return nil
	}
	if p.lastErr != nil && time.Since(p.lastTried) < retryEvery {
		return p.lastErr
	}
	p.lastTried = time.Now()
	ctx = oidc.ClientContext(ctx, p.client)
	prov, err := oidc.NewProvider(ctx, p.issuer)
	if err != nil {
		p.lastErr = fmt.Errorf("identity discovery: %w", err)
		return p.lastErr
	}
	var meta struct {
		JWKSURI       string `json:"jwks_uri"`
		Introspection string `json:"introspection_endpoint"`
	}
	if err := prov.Claims(&meta); err != nil {
		p.lastErr = fmt.Errorf("identity discovery document: %w", err)
		return p.lastErr
	}
	if meta.JWKSURI == "" {
		p.lastErr = fmt.Errorf("identity discovery document has no jwks_uri")
		return p.lastErr
	}
	if meta.Introspection == "" {
		meta.Introspection = p.issuer + "/oauth/introspect"
	}
	p.p, p.jwksURI, p.introURL, p.lastErr = prov, meta.JWKSURI, meta.Introspection, nil
	return nil
}

// OIDC returns the go-oidc provider.
func (p *Provider) OIDC(ctx context.Context) (*oidc.Provider, error) {
	if err := p.ensure(ctx); err != nil {
		return nil, err
	}
	return p.p, nil
}

// JWKSURI returns the key set location from discovery.
func (p *Provider) JWKSURI(ctx context.Context) (string, error) {
	if err := p.ensure(ctx); err != nil {
		return "", err
	}
	return p.jwksURI, nil
}

// IntrospectionURL returns the RFC 7662 endpoint.
func (p *Provider) IntrospectionURL(ctx context.Context) (string, error) {
	if err := p.ensure(ctx); err != nil {
		return "", err
	}
	return p.introURL, nil
}
