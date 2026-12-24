package webhooks

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"syscall"
	"time"
)

// The headers every delivery carries.
const (
	SignatureHeader = "X-Transform-Signature" // sha256=<hex HMAC-SHA256 of the body under the webhook's secret>
	EventHeader     = "X-Transform-Event"
	DeliveryHeader  = "X-Transform-Delivery"
	UserAgent       = "transform-webhooks/1"
)

// PingKind is the event of a test delivery.
const PingKind = "ping"

// SecretPrefix starts every signing secret.
const SecretPrefix = "whsec_"

// NewSecret returns a signing secret: SecretPrefix and 32 lowercase letters and digits.
func NewSecret() (string, error) {
	const alphabet = "abcdefghijklmnopqrstuvwxyz0123456789"
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	for i := range b {
		b[i] = alphabet[int(b[i])%len(alphabet)] // 256 % 36 bias is irrelevant for a 165-bit secret
	}
	return SecretPrefix + string(b), nil
}

// Sign is the signature header value for body under secret.
func Sign(secret string, body []byte) string {
	m := hmac.New(sha256.New, []byte(secret))
	m.Write(body)
	return "sha256=" + hex.EncodeToString(m.Sum(nil))
}

// Verify reports whether header is a valid signature of body under secret (what a receiver does).
func Verify(secret string, body []byte, header string) bool {
	return hmac.Equal([]byte(Sign(secret, body)), []byte(strings.TrimSpace(header)))
}

// Org names the organization in a delivery.
type Org struct {
	ID   string `json:"id"`
	Slug string `json:"slug"`
}

// Envelope is the JSON body of every delivery.
type Envelope struct {
	ID        string         `json:"id"`   // the delivery's id, also in DeliveryHeader
	Type      string         `json:"type"` // a Kind, or PingKind
	CreatedAt time.Time      `json:"created_at"`
	Org       Org            `json:"org"`
	Data      map[string]any `json:"data"`
}

// Body encodes e.
func (e Envelope) Body() ([]byte, error) {
	if e.Data == nil {
		e.Data = map[string]any{}
	}
	return json.Marshal(e)
}

// BadURL is why an address cannot be registered, as a sentence for the person who typed it.
type BadURL string

func (b BadURL) Error() string { return string(b) }

// CheckURL validates a webhook address when it is registered: https, a host, no credentials, and (unless private
// addresses are allowed) not an address literal or name that is obviously the platform's own network. Names are
// checked again, after resolution, on every delivery.
func CheckURL(raw string, allowPrivate bool) (string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme != "https" || u.Host == "" || u.Opaque != "" {
		return "", BadURL("Use an https URL, like https://example.com/hooks/transform.")
	}
	if u.User != nil {
		return "", BadURL("Put credentials in a path or query parameter, not in the address's user part.")
	}
	if len(u.String()) > 2048 {
		return "", BadURL("That address is too long (2048 characters at most).")
	}
	u.Fragment = ""
	if !allowPrivate {
		host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
		if host == "localhost" || strings.HasSuffix(host, ".localhost") || strings.HasSuffix(host, ".internal") {
			return "", BadURL("That address is on a private network, which webhooks cannot reach.")
		}
		if ip, err := netip.ParseAddr(host); err == nil && !Public(ip) {
			return "", BadURL("That address is on a private network, which webhooks cannot reach.")
		}
	}
	return u.String(), nil
}

// blocked are the ranges that are not the public internet: this host, private networks, link-local (cloud metadata),
// carrier-grade NAT, benchmarking, documentation, multicast and reserved space.
var blocked = func() []netip.Prefix {
	var out []netip.Prefix
	for _, s := range []string{
		"0.0.0.0/8", "10.0.0.0/8", "100.64.0.0/10", "127.0.0.0/8", "169.254.0.0/16", "172.16.0.0/12",
		"192.0.0.0/24", "192.0.2.0/24", "192.88.99.0/24", "192.168.0.0/16", "198.18.0.0/15", "198.51.100.0/24",
		"203.0.113.0/24", "224.0.0.0/4", "240.0.0.0/4",
		"::/128", "::1/128", "64:ff9b::/96", "64:ff9b:1::/48", "100::/64", "2001::/23", "2001:db8::/32", "2002::/16",
		"fc00::/7", "fe80::/10", "ff00::/8",
	} {
		out = append(out, netip.MustParsePrefix(s))
	}
	return out
}()

// Public reports whether ip is an address on the public internet.
func Public(ip netip.Addr) bool {
	ip = ip.Unmap()
	if !ip.IsValid() {
		return false
	}
	for _, p := range blocked {
		if p.Contains(ip) {
			return false
		}
	}
	return true
}

// ErrPrivateAddress is a delivery refused because the name resolved to an address that is not public.
var ErrPrivateAddress = errors.New("the address resolves to a private network")

// ClientConfig configures the client deliveries are sent with.
type ClientConfig struct {
	Timeout      time.Duration // the whole exchange; 10 s when zero
	AllowPrivate bool          // allow private and loopback addresses (a self-hosted platform whose receivers are internal)
	RootCAs      *x509.CertPool
}

// NewClient is the client deliveries go out on. It connects to the destination itself (never through HTTP(S)_PROXY,
// so the address check sees the real destination), checks every address it dials, follows no redirect, and sends
// no cookies.
func NewClient(c ClientConfig) *http.Client {
	if c.Timeout <= 0 {
		c.Timeout = 10 * time.Second
	}
	dialer := &net.Dialer{Timeout: 5 * time.Second, KeepAlive: -1}
	if !c.AllowPrivate {
		dialer.Control = func(_, address string, _ syscall.RawConn) error {
			host, _, err := net.SplitHostPort(address)
			if err != nil {
				return err
			}
			ip, err := netip.ParseAddr(host)
			if err != nil || !Public(ip) {
				return ErrPrivateAddress
			}
			return nil
		}
	}
	tr := &http.Transport{
		Proxy:                  nil,
		DialContext:            dialer.DialContext,
		TLSClientConfig:        &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: c.RootCAs},
		TLSHandshakeTimeout:    5 * time.Second,
		ResponseHeaderTimeout:  c.Timeout,
		DisableKeepAlives:      true,
		MaxResponseHeaderBytes: 16 << 10,
		ForceAttemptHTTP2:      true,
	}
	return &http.Client{
		Transport:     tr,
		Timeout:       c.Timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// Result is what one attempt did.
type Result struct {
	Status int           // 0 when the endpoint did not answer
	Took   time.Duration //
	OK     bool          // a 2xx answer
	Err    string        // why it failed, for the operator; never the response body
}

// maxResponse is how much of an answer is read (and thrown away) so the connection ends cleanly.
const maxResponse = 64 << 10

// Send posts body to rawURL, signed with secret.
func Send(ctx context.Context, client *http.Client, rawURL, secret, deliveryID, event string, body []byte) Result {
	start := time.Now()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, rawURL, bytes.NewReader(body))
	if err != nil {
		return Result{Err: "bad address"}
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", UserAgent)
	req.Header.Set(EventHeader, event)
	req.Header.Set(DeliveryHeader, deliveryID)
	req.Header.Set(SignatureHeader, Sign(secret, body))
	resp, err := client.Do(req)
	took := time.Since(start)
	if err != nil {
		return Result{Took: took, Err: describe(err)}
	}
	defer func() { _ = resp.Body.Close() }()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxResponse))
	r := Result{Status: resp.StatusCode, Took: took, OK: resp.StatusCode >= 200 && resp.StatusCode < 300}
	if !r.OK {
		r.Err = fmt.Sprintf("answered %d", resp.StatusCode)
	}
	return r
}

// describe turns a transport error into a short sentence without the URL (which may carry a token in its query).
func describe(err error) string {
	var dns *net.DNSError
	switch {
	case errors.Is(err, ErrPrivateAddress):
		return "refused: " + ErrPrivateAddress.Error()
	case errors.Is(err, context.DeadlineExceeded) || isTimeout(err):
		return "timed out"
	case errors.As(err, &dns):
		return "could not resolve the host"
	}
	var cert *tls.CertificateVerificationError
	if errors.As(err, &cert) {
		return "the certificate is not valid"
	}
	var ue *url.Error
	if errors.As(err, &ue) {
		err = ue.Err
	}
	var op *net.OpError
	if errors.As(err, &op) {
		return "could not connect"
	}
	return "the request failed"
}

func isTimeout(err error) bool {
	var t interface{ Timeout() bool }
	return errors.As(err, &t) && t.Timeout()
}
