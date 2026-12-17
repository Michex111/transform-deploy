package edge_test

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/caddyserver/certmagic"

	"transform-deploy/control-plane/internal/edge"
)

// testCA signs certificates the way an ACME CA would, and writes down what it was asked for.
type testCA struct {
	name string
	cert *x509.Certificate
	key  *ecdsa.PrivateKey
	pool *x509.CertPool
	mu   sync.Mutex
	got  [][]string
}

func newCA(t *testing.T, name string) *testCA {
	t.Helper()
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tpl := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: name}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(10 * 365 * 24 * time.Hour),
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign,
	}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert, _ := x509.ParseCertificate(der)
	pool := x509.NewCertPool()
	pool.AddCert(cert)
	return &testCA{name: name, cert: cert, key: key, pool: pool}
}

// Issue implements certmagic.Issuer.
func (c *testCA) Issue(_ context.Context, csr *x509.CertificateRequest) (*certmagic.IssuedCertificate, error) {
	c.mu.Lock()
	c.got = append(c.got, append([]string(nil), csr.DNSNames...))
	c.mu.Unlock()
	tpl := &x509.Certificate{
		SerialNumber: big.NewInt(time.Now().UnixNano()), Subject: pkix.Name{CommonName: csr.DNSNames[0]}, DNSNames: csr.DNSNames,
		NotBefore: time.Now().Add(-time.Minute), NotAfter: time.Now().Add(90 * 24 * time.Hour), KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tpl, c.cert, csr.PublicKey, c.key)
	if err != nil {
		return nil, err
	}
	chain := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	return &certmagic.IssuedCertificate{Certificate: chain}, nil
}

func (c *testCA) IssuerKey() string { return "test-ca-" + c.name }

func (c *testCA) asked() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []string
	for _, names := range c.got {
		out = append(out, strings.Join(names, ","))
	}
	sort.Strings(out)
	return out
}

// handshake connects to a server using cfg, asking for serverName, and returns the certificate chain's leaf.
func handshake(t *testing.T, cfg *tls.Config, serverName string, roots *x509.CertPool) (*x509.Certificate, error) {
	t.Helper()
	ln, err := tls.Listen("tcp", "127.0.0.1:0", cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() { _ = c.(*tls.Conn).HandshakeContext(context.Background()); _ = c.Close() }()
		}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	d := &tls.Dialer{NetDialer: &net.Dialer{}, Config: &tls.Config{ServerName: serverName, RootCAs: roots, MinVersion: tls.VersionTLS12}}
	c, err := d.DialContext(ctx, "tcp", ln.Addr().String())
	if err != nil {
		return nil, err
	}
	defer func() { _ = c.Close() }()
	return c.(*tls.Conn).ConnectionState().PeerCertificates[0], nil
}

func TestCertificatesAreObtainedOnlyForNamesTheRouterServes(t *testing.T) {
	ca, wildCA := newCA(t, "demand"), newCA(t, "wildcard")
	served := map[string]bool{"app.customer.example.org": true, "api-acme.apps.example.test": true}
	var mu sync.Mutex
	allowed := func(h string) bool { mu.Lock(); defer mu.Unlock(); return served[h] }

	tc, err := edge.NewTLS(context.Background(), edge.TLSOptions{
		Mode: "acme", Domain: "apps.example.test", Allowed: allowed, Dir: t.TempDir(), Issuer: ca, WildcardIssuer: wildCA,
	})
	if err != nil {
		t.Fatal(err)
	}

	// The platform's names share one wildcard certificate, obtained when the router starts.
	if got := wildCA.asked(); len(got) != 1 || got[0] != "*.apps.example.test" {
		t.Fatalf("the wildcard was asked for as %v", got)
	}
	for _, name := range []string{"api-acme.apps.example.test", "anything-else.apps.example.test"} {
		leaf, err := handshake(t, tc.Config, name, wildCA.pool)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if len(leaf.DNSNames) != 1 || leaf.DNSNames[0] != "*.apps.example.test" {
			t.Fatalf("%s got %v", name, leaf.DNSNames)
		}
	}
	if len(wildCA.asked()) != 1 || len(ca.asked()) != 0 {
		t.Fatalf("platform names must not cost certificates: wildcard %v, others %v", wildCA.asked(), ca.asked())
	}

	// A verified custom domain gets a certificate of its own the first time somebody connects, and keeps it.
	leaf, err := handshake(t, tc.Config, "app.customer.example.org", ca.pool)
	if err != nil {
		t.Fatal(err)
	}
	if len(leaf.DNSNames) != 1 || leaf.DNSNames[0] != "app.customer.example.org" {
		t.Fatalf("%v", leaf.DNSNames)
	}
	if _, err := handshake(t, tc.Config, "app.customer.example.org", ca.pool); err != nil {
		t.Fatal(err)
	}
	if got := ca.asked(); len(got) != 1 {
		t.Fatalf("a certificate was obtained twice: %v", got)
	}

	// Nobody can make the router ask a CA for a name it does not serve.
	for _, name := range []string{
		"unverified.customer.example.org", "attacker.example.net", "apps.example.test.attacker.net", "localhost", "127.0.0.1", "",
		strings.Repeat("a", 60) + ".example.org", "app.customer.example.org.evil.net", "APP.CUSTOMER.EXAMPLE.ORG.EVIL.NET",
	} {
		if _, err := handshake(t, tc.Config, name, ca.pool); err == nil {
			t.Errorf("a certificate was served for %q", name)
		}
	}
	if got := ca.asked(); len(got) != 1 || got[0] != "app.customer.example.org" {
		t.Fatalf("the CA was asked for %v", got)
	}
	if got := wildCA.asked(); len(got) != 1 {
		t.Fatalf("the wildcard CA was asked for %v", got)
	}

	// A name that stops being served stops getting new certificates (one that is already cached keeps working until it expires).
	mu.Lock()
	served["later.customer.example.org"] = true
	mu.Unlock()
	if _, err := handshake(t, tc.Config, "later.customer.example.org", ca.pool); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	delete(served, "later2.customer.example.org")
	mu.Unlock()
	if _, err := handshake(t, tc.Config, "later2.customer.example.org", ca.pool); err == nil {
		t.Fatal("served a name nobody claimed")
	}
}

func TestWithoutAWildcardPlatformNamesGetTheirOwnCertificates(t *testing.T) {
	ca := newCA(t, "demand")
	served := map[string]bool{"api-acme.apps.example.test": true}
	tc, err := edge.NewTLS(context.Background(), edge.TLSOptions{
		Mode: "acme", Domain: "apps.example.test", Allowed: func(h string) bool { return served[h] }, Dir: t.TempDir(), Issuer: ca,
	})
	if err != nil {
		t.Fatal(err)
	}
	leaf, err := handshake(t, tc.Config, "api-acme.apps.example.test", ca.pool)
	if err != nil || leaf.DNSNames[0] != "api-acme.apps.example.test" {
		t.Fatalf("%v %v", leaf, err)
	}
	if _, err := handshake(t, tc.Config, "unknown.apps.example.test", ca.pool); err == nil {
		t.Fatal("a name that is not served got a certificate")
	}
}

func selfSigned(t *testing.T, dir, name string) (certFile, keyFile string) {
	t.Helper()
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tpl := &x509.Certificate{SerialNumber: big.NewInt(time.Now().UnixNano()), Subject: pkix.Name{CommonName: name}, DNSNames: []string{name},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(24 * time.Hour), KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, _ := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	kder, _ := x509.MarshalECPrivateKey(key)
	certFile, keyFile = filepath.Join(dir, "cert.pem"), filepath.Join(dir, "key.pem")
	if err := os.WriteFile(certFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keyFile, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: kder}), 0o600); err != nil {
		t.Fatal(err)
	}
	return
}

func TestACertificateFromFilesIsServedAndPicksUpRenewals(t *testing.T) {
	dir := t.TempDir()
	cert, key := selfSigned(t, dir, "first.example.test")
	tc, err := edge.NewTLS(context.Background(), edge.TLSOptions{Mode: "files", CertFile: cert, KeyFile: key, CheckEvery: 20 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	b, _ := os.ReadFile(cert)
	block, _ := pem.Decode(b)
	c1, _ := x509.ParseCertificate(block.Bytes)
	pool.AddCert(c1)
	leaf, err := handshake(t, tc.Config, "first.example.test", pool)
	if err != nil || leaf.DNSNames[0] != "first.example.test" {
		t.Fatalf("%v %v", leaf, err)
	}
	// Whatever renews the certificate replaces the files; the router serves the new one without a restart.
	selfSigned(t, dir, "second.example.test")
	later := time.Now().Add(time.Hour) // file times are coarse; make sure the replacement looks newer
	for _, f := range []string{cert, key} {
		if err := os.Chtimes(f, later, later); err != nil {
			t.Fatal(err)
		}
	}
	time.Sleep(60 * time.Millisecond)
	b, _ = os.ReadFile(cert)
	block, _ = pem.Decode(b)
	c2, _ := x509.ParseCertificate(block.Bytes)
	pool.AddCert(c2)
	leaf, err = handshake(t, tc.Config, "second.example.test", pool)
	if err != nil || leaf.DNSNames[0] != "second.example.test" {
		t.Fatalf("%v %v", leaf, err)
	}
	// A half-written replacement does not take the site down.
	if err := os.WriteFile(cert, []byte("not a certificate"), 0o600); err != nil {
		t.Fatal(err)
	}
	time.Sleep(60 * time.Millisecond)
	if _, err := handshake(t, tc.Config, "second.example.test", pool); err != nil {
		t.Fatalf("a broken file took the router down: %v", err)
	}
	if _, err := edge.NewTLS(context.Background(), edge.TLSOptions{Mode: "files", CertFile: filepath.Join(dir, "missing.pem"), KeyFile: key}); err == nil {
		t.Fatal("started without a certificate")
	}
}
