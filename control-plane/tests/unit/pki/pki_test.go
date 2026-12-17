package pki_test

import (
	"crypto/x509"
	"encoding/pem"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"transform-deploy/control-plane/internal/pki"
)

func newCA(t *testing.T) (*pki.CA, string) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "ca")
	ca, err := pki.Init(dir, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return ca, dir
}

func parse(t *testing.T, certPEM []byte) *x509.Certificate {
	t.Helper()
	b, _ := pem.Decode(certPEM)
	c, err := x509.ParseCertificate(b.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestAgentCertificatesCarryTheAgentIDAndOnlyClientAuth(t *testing.T) {
	ca, _ := newCA(t)
	is, err := ca.IssueAgent("web-1.eu")
	if err != nil {
		t.Fatal(err)
	}
	c := parse(t, is.CertPEM)
	if c.Subject.CommonName != "web-1.eu" || c.IsCA {
		t.Fatalf("cn=%q ca=%v", c.Subject.CommonName, c.IsCA)
	}
	if len(c.ExtKeyUsage) != 1 || c.ExtKeyUsage[0] != x509.ExtKeyUsageClientAuth {
		t.Fatalf("EKU %v", c.ExtKeyUsage)
	}
	if got := time.Until(c.NotAfter); got < 300*24*time.Hour || got > 400*24*time.Hour {
		t.Fatalf("valid for %v", got)
	}
	if pki.Fingerprint(c.Raw) != is.Fingerprint || len(is.Fingerprint) != 64 {
		t.Fatalf("fingerprint %q", is.Fingerprint)
	}
	opts := x509.VerifyOptions{Roots: ca.Pool(), KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}
	if _, err := c.Verify(opts); err != nil {
		t.Fatal(err)
	}
	// It cannot pass as a server certificate.
	opts.KeyUsages = []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}
	if _, err := c.Verify(opts); err == nil {
		t.Fatal("an agent certificate verified as a server certificate")
	}
}

func TestServerCertificatesAreForServersOnly(t *testing.T) {
	ca, _ := newCA(t)
	is, err := ca.IssueServer([]string{"cp.example.com"}, []net.IP{net.ParseIP("10.0.0.5")})
	if err != nil {
		t.Fatal(err)
	}
	c := parse(t, is.CertPEM)
	if err := c.VerifyHostname("cp.example.com"); err != nil {
		t.Fatal(err)
	}
	if err := c.VerifyHostname("10.0.0.5"); err != nil {
		t.Fatal(err)
	}
	if err := c.VerifyHostname("evil.example.com"); err == nil {
		t.Fatal("matched a name it was not issued for")
	}
	opts := x509.VerifyOptions{Roots: ca.Pool(), KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}
	if _, err := c.Verify(opts); err == nil {
		t.Fatal("a server certificate verified as a client certificate")
	}
	if _, err := ca.IssueServer(nil, nil); err == nil {
		t.Fatal("a server certificate with no names")
	}
}

func TestEveryCertificateIsDistinct(t *testing.T) {
	ca, _ := newCA(t)
	a, _ := ca.IssueAgent("web-1")
	b, _ := ca.IssueAgent("web-1")
	if a.Fingerprint == b.Fingerprint || string(a.KeyPEM) == string(b.KeyPEM) {
		t.Fatal("re-issuing gave the same certificate or key (rotation would revoke nothing)")
	}
}

func TestAgentIDsAreValidated(t *testing.T) {
	ca, _ := newCA(t)
	for _, bad := range []string{"", "-lead", ".lead", "a b", "a/b", "a\x00b", "a,CN=admin", strings.Repeat("a", 64), "ünï", "a*b"} {
		if _, err := ca.IssueAgent(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	for _, ok := range []string{"a", "web-1", "Web_1.eu", strings.Repeat("a", 63)} {
		if _, err := ca.IssueAgent(ok); err != nil {
			t.Errorf("%q: %v", ok, err)
		}
	}
}

func TestACAIsNeverReplaced(t *testing.T) {
	_, dir := newCA(t)
	before, _ := os.ReadFile(filepath.Join(dir, pki.CACertFile))
	if _, err := pki.Init(dir, time.Now()); err == nil {
		t.Fatal("Init replaced an existing CA")
	}
	after, _ := os.ReadFile(filepath.Join(dir, pki.CACertFile))
	if string(before) != string(after) {
		t.Fatal("the CA certificate changed")
	}
	// Half a CA (key without certificate) also blocks a fresh one.
	_ = os.Remove(filepath.Join(dir, pki.CACertFile))
	if _, err := pki.Init(dir, time.Now()); err == nil {
		t.Fatal("Init overwrote a CA key")
	}
}

func TestLoadChecksTheKey(t *testing.T) {
	ca, dir := newCA(t)
	loaded, err := pki.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	// A CA reloaded from disk signs certificates the original trusts.
	is, _ := loaded.IssueAgent("web-1")
	if _, err := parse(t, is.CertPEM).Verify(x509.VerifyOptions{Roots: ca.Pool(), KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}); err != nil {
		t.Fatal(err)
	}

	t.Run("key readable by others", func(t *testing.T) {
		if err := os.Chmod(filepath.Join(dir, pki.CAKeyFile), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := pki.Load(dir); err == nil || !strings.Contains(err.Error(), "chmod 600") {
			t.Fatalf("%v", err)
		}
		_ = os.Chmod(filepath.Join(dir, pki.CAKeyFile), 0o600)
	})
	t.Run("key from another CA", func(t *testing.T) {
		_, other := newCA(t)
		otherKey, _ := os.ReadFile(filepath.Join(other, pki.CAKeyFile))
		if err := os.WriteFile(filepath.Join(dir, pki.CAKeyFile), otherKey, 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := pki.Load(dir); err == nil || !strings.Contains(err.Error(), "does not match") {
			t.Fatalf("%v", err)
		}
	})
	t.Run("missing files", func(t *testing.T) {
		if _, err := pki.Load(t.TempDir()); err == nil {
			t.Fatal("loaded a CA from an empty directory")
		}
	})
}

func TestTheCAKeyFileIsPrivate(t *testing.T) {
	_, dir := newCA(t)
	st, err := os.Stat(filepath.Join(dir, pki.CAKeyFile))
	if err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("%v %v", st.Mode(), err)
	}
	if d, _ := os.Stat(dir); d.Mode().Perm() != 0o700 {
		t.Fatalf("directory mode %v", d.Mode().Perm())
	}
}
