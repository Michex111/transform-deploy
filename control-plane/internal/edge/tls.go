package edge

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/caddyserver/certmagic"
	"github.com/libdns/cloudflare"
)

// TLSOptions say how the router secures connections.
type TLSOptions struct {
	// Mode is "files" or "acme".
	Mode              string
	CertFile, KeyFile string

	// Domain is the platform domain.
	Domain string
	// SandboxDomain is where sandboxes' ports are served. With a wildcard certificate it gets one of its own.
	SandboxDomain string
	// Allowed says whether a hostname is one the router serves. In acme mode a certificate is
	// obtained only for such names, so nobody can make the router ask a CA for a name it does not serve.
	Allowed func(host string) bool

	Email, CA, Dir string
	DNSProvider    string
	DNSToken       string

	// Issuer replaces the ACME issuer (tests). WildcardIssuer does the same for the platform wildcard.
	Issuer, WildcardIssuer certmagic.Issuer

	// CheckEvery is how often files mode looks for a renewed certificate (default one minute).
	CheckEvery time.Duration

	Log *slog.Logger
}

// TLS is a ready TLS configuration and the hook the plain-http listener needs.
type TLS struct {
	Config *tls.Config
	// Challenges wraps the plain-http handler so ACME HTTP-01 challenges are answered.
	Challenges func(http.Handler) http.Handler
}

// NewTLS builds the router's TLS configuration.
func NewTLS(ctx context.Context, o TLSOptions) (*TLS, error) {
	switch o.Mode {
	case "files":
		return newFileTLS(o)
	case "acme":
		return newACMETLS(ctx, o)
	}
	return nil, fmt.Errorf("unknown TLS mode %q", o.Mode)
}

// fileCert serves one certificate from files and picks up a new one when the files change (the
// certificate is renewed by something else).
type fileCert struct {
	cert, key string
	every     time.Duration
	mu        sync.Mutex
	loaded    *tls.Certificate
	checked   time.Time
	state     [2]fileState
}

func (f *fileCert) get(*tls.ClientHelloInfo) (*tls.Certificate, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.loaded != nil && time.Since(f.checked) < f.every {
		return f.loaded, nil
	}
	f.checked = time.Now()
	m, err := f.stat()
	if err == nil && f.loaded != nil && m[0].same(f.state[0]) && m[1].same(f.state[1]) {
		return f.loaded, nil
	}
	c, lerr := tls.LoadX509KeyPair(f.cert, f.key)
	if lerr != nil {
		if f.loaded != nil {
			return f.loaded, nil // keep serving the certificate we have
		}
		return nil, lerr
	}
	f.loaded, f.state = &c, m
	return f.loaded, nil
}

// stat describes the two files closely enough to notice a replacement: a renewal that renames a new file
// into place changes the file itself, one that rewrites it in place changes its time or size.
func (f *fileCert) stat() ([2]fileState, error) {
	var m [2]fileState
	for i, p := range []string{f.cert, f.key} {
		st, err := os.Stat(p)
		if err != nil {
			return m, err
		}
		m[i] = fileState{info: st, mtime: st.ModTime(), size: st.Size()}
	}
	return m, nil
}

type fileState struct {
	info  os.FileInfo
	mtime time.Time
	size  int64
}

func (a fileState) same(b fileState) bool {
	return a.mtime.Equal(b.mtime) && a.size == b.size && os.SameFile(a.info, b.info)
}

func newFileTLS(o TLSOptions) (*TLS, error) {
	every := o.CheckEvery
	if every <= 0 {
		every = time.Minute
	}
	f := &fileCert{cert: o.CertFile, key: o.KeyFile, every: every}
	if _, err := f.get(nil); err != nil {
		return nil, fmt.Errorf("load the certificate: %w", err)
	}
	return &TLS{
		Config:     &tls.Config{MinVersion: tls.VersionTLS12, NextProtos: []string{"h2", "http/1.1"}, GetCertificate: f.get},
		Challenges: func(h http.Handler) http.Handler { return h },
	}, nil
}

func newACMETLS(ctx context.Context, o TLSOptions) (*TLS, error) {
	if o.Allowed == nil {
		return nil, errors.New("acme mode needs to know which hostnames are served")
	}
	storage := &certmagic.FileStorage{Path: o.Dir}
	var wild, demand *certmagic.Config
	cache := certmagic.NewCache(certmagic.CacheOptions{
		GetConfigForCert: func(c certmagic.Certificate) (*certmagic.Config, error) {
			for _, n := range c.Names {
				if strings.HasPrefix(n, "*.") && wild != nil {
					return wild, nil
				}
			}
			return demand, nil
		},
	})

	// Names the platform does not control are served only once somebody has proved they control them.
	demand = certmagic.New(cache, certmagic.Config{
		Storage: storage,
		OnDemand: &certmagic.OnDemandConfig{DecisionFunc: func(_ context.Context, name string) error {
			if o.Allowed(strings.ToLower(name)) {
				return nil
			}
			return fmt.Errorf("%q is not a hostname served here", name)
		}},
	})
	var httpChallenges func(http.Handler) http.Handler
	if o.Issuer != nil {
		demand.Issuers = []certmagic.Issuer{o.Issuer}
	} else {
		iss := certmagic.NewACMEIssuer(demand, certmagic.ACMEIssuer{CA: o.CA, Email: o.Email, Agreed: true})
		demand.Issuers = []certmagic.Issuer{iss}
		httpChallenges = iss.HTTPChallengeHandler
	}

	// The platform's own names share one wildcard certificate, which only DNS-01 can get.
	if o.DNSProvider != "" || o.WildcardIssuer != nil {
		wild = certmagic.New(cache, certmagic.Config{Storage: storage})
		if o.WildcardIssuer != nil {
			wild.Issuers = []certmagic.Issuer{o.WildcardIssuer}
		} else {
			wild.Issuers = []certmagic.Issuer{certmagic.NewACMEIssuer(wild, certmagic.ACMEIssuer{
				CA: o.CA, Email: o.Email, Agreed: true,
				DNS01Solver: &certmagic.DNS01Solver{DNSManager: certmagic.DNSManager{DNSProvider: &cloudflare.Provider{APIToken: o.DNSToken}}},
			})}
		}
		names := []string{"*." + o.Domain}
		if o.SandboxDomain != "" {
			names = append(names, "*."+o.SandboxDomain)
		}
		if err := wild.ManageSync(ctx, names); err != nil {
			return nil, fmt.Errorf("certificate for %s: %w", strings.Join(names, " and "), err)
		}
	}

	under := "." + o.Domain
	get := func(hello *tls.ClientHelloInfo) (*tls.Certificate, error) {
		name := strings.ToLower(hello.ServerName)
		challenge := false
		for _, p := range hello.SupportedProtos {
			if p == "acme-tls/1" {
				challenge = true
			}
		}
		if wild != nil && !challenge && (strings.HasSuffix(name, under) || (o.SandboxDomain != "" && strings.HasSuffix(name, "."+o.SandboxDomain))) {
			return wild.GetCertificate(hello)
		}
		return demand.GetCertificate(hello)
	}
	if httpChallenges == nil {
		httpChallenges = func(h http.Handler) http.Handler { return h }
	}
	return &TLS{
		Config:     &tls.Config{MinVersion: tls.VersionTLS12, NextProtos: []string{"h2", "http/1.1", "acme-tls/1"}, GetCertificate: get},
		Challenges: httpChallenges,
	}, nil
}
