package webhooks_test

import (
	"context"
	"crypto/x509"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"regexp"
	"strings"
	"testing"
	"time"

	"transform-deploy/control-plane/internal/webhooks"
)

func TestSecretsAndSignatures(t *testing.T) {
	a, err := webhooks.NewSecret()
	if err != nil {
		t.Fatal(err)
	}
	b, _ := webhooks.NewSecret()
	if !regexp.MustCompile(`^whsec_[a-z0-9]{32}$`).MatchString(a) || a == b {
		t.Fatalf("%q %q", a, b)
	}
	body := []byte(`{"type":"ping"}`)
	sig := webhooks.Sign(a, body)
	if !strings.HasPrefix(sig, "sha256=") || len(sig) != 7+64 {
		t.Fatal(sig)
	}
	if !webhooks.Verify(a, body, sig) || webhooks.Verify(b, body, sig) || webhooks.Verify(a, []byte(`{"type":"pong"}`), sig) {
		t.Fatal("verify")
	}
}

func TestRegisteredAddresses(t *testing.T) {
	for raw, want := range map[string]string{
		"https://example.com/hook":          "https://example.com/hook",
		" https://example.com/a?b=c#frag ":  "https://example.com/a?b=c",
		"https://8.8.8.8/x":                 "https://8.8.8.8/x",
		"http://example.com/hook":           "",
		"ftp://example.com":                 "",
		"https:///nohost":                   "",
		"https://user:pw@example.com/":      "",
		"https://localhost/":                "",
		"https://api.localhost/":            "",
		"https://metadata.google.internal/": "",
		"https://127.0.0.1:8443/":           "",
		"https://[::1]/":                    "",
		"https://[::ffff:10.0.0.1]/":        "",
		"https://192.168.1.1/":              "",
		"https://169.254.169.254/":          "",
		"https://100.64.0.1/":               "",
	} {
		got, err := webhooks.CheckURL(raw, false)
		if (want == "") != (err != nil) || got != want {
			t.Errorf("%q: got %q, %v; want %q", raw, got, err, want)
		}
	}
	if _, err := webhooks.CheckURL("https://127.0.0.1/", true); err != nil {
		t.Fatal("private addresses are allowed when configured")
	}
}

func TestPublicAddresses(t *testing.T) {
	for s, want := range map[string]bool{
		"8.8.8.8": true, "1.1.1.1": true, "2606:4700::1111": true,
		"0.0.0.0": false, "127.0.0.2": false, "10.9.8.7": false, "172.20.0.1": false, "192.168.0.1": false,
		"169.254.169.254": false, "100.100.100.200": false, "224.0.0.1": false, "255.255.255.255": false,
		"::": false, "::1": false, "fd00::1": false, "fe80::1": false, "::ffff:127.0.0.1": false, "ff02::1": false,
	} {
		if got := webhooks.Public(netip.MustParseAddr(s)); got != want {
			t.Errorf("%s: %v", s, got)
		}
	}
}

func trust(srv *httptest.Server) *x509.CertPool {
	pool := x509.NewCertPool()
	pool.AddCert(srv.Certificate())
	return pool
}

// The client signs, sends JSON with the event and delivery headers, follows no redirect, and refuses a private
// address at dial time unless allowed.
func TestSend(t *testing.T) {
	var got *http.Request
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r
		if r.URL.Path == "/moved" {
			http.Redirect(w, r, "https://example.com/elsewhere", http.StatusFound)
			return
		}
		w.WriteHeader(http.StatusAccepted)
	}))
	defer srv.Close()
	ctx := context.Background()
	open := webhooks.NewClient(webhooks.ClientConfig{AllowPrivate: true, RootCAs: trust(srv), Timeout: 5 * time.Second})
	body := []byte(`{"id":"d1"}`)
	res := webhooks.Send(ctx, open, srv.URL+"/hook", "whsec_x", "d1", "deploy.failed", body)
	if !res.OK || res.Status != 202 || res.Err != "" || got.Header.Get(webhooks.EventHeader) != "deploy.failed" ||
		got.Header.Get(webhooks.DeliveryHeader) != "d1" || got.Header.Get(webhooks.SignatureHeader) != webhooks.Sign("whsec_x", body) ||
		got.Header.Get("User-Agent") != webhooks.UserAgent {
		t.Fatalf("%+v %v", res, got.Header)
	}
	res = webhooks.Send(ctx, open, srv.URL+"/moved", "whsec_x", "d2", "ping", body)
	if res.OK || res.Status != http.StatusFound || res.Err != "answered 302" {
		t.Fatalf("redirect: %+v", res)
	}
	guarded := webhooks.NewClient(webhooks.ClientConfig{RootCAs: trust(srv)})
	got = nil
	res = webhooks.Send(ctx, guarded, srv.URL+"/hook", "whsec_x", "d3", "ping", body)
	if res.OK || res.Status != 0 || !strings.HasPrefix(res.Err, "refused:") || got != nil {
		t.Fatalf("private: %+v", res)
	}
	// An untrusted certificate fails without the address in the error (it may carry a token).
	res = webhooks.Send(ctx, webhooks.NewClient(webhooks.ClientConfig{AllowPrivate: true}), srv.URL+"/hook?token=secret", "whsec_x", "d4", "ping", body)
	if res.OK || res.Err != "the certificate is not valid" {
		t.Fatalf("certificate: %+v", res)
	}
}
