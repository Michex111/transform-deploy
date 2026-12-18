package api_test

import (
	"context"
	"strings"

	"net/http"
	"net/netip"
	"testing"
	"transform-deploy/control-plane/internal/api/apigen"

	"transform-deploy/control-plane/internal/api"
)

func req(remote string, xff ...string) *http.Request {
	r, _ := http.NewRequestWithContext(context.Background(), "GET", "http://cp.test/", nil)
	r.RemoteAddr = remote
	for _, v := range xff {
		r.Header.Add("X-Forwarded-For", v)
	}
	return r
}

func prefixes(t *testing.T, cidrs ...string) []netip.Prefix {
	t.Helper()
	var out []netip.Prefix
	for _, c := range cidrs {
		out = append(out, netip.MustParsePrefix(c))
	}
	return out
}

func TestTheConnectionAddressIsTheClientWhenNoProxyIsTrusted(t *testing.T) {
	// A client that sends its own X-Forwarded-For must not be able to pick its key.
	got := api.ClientIP(req("203.0.113.7:5555", "1.2.3.4"), nil)
	if got != "203.0.113.7" {
		t.Fatalf("got %q", got)
	}
}

func TestForwardedForIsBelievedOnlyFromATrustedProxy(t *testing.T) {
	trusted := prefixes(t, "10.0.0.0/8")
	if got := api.ClientIP(req("198.51.100.9:1", "1.2.3.4"), trusted); got != "198.51.100.9" {
		t.Fatalf("an untrusted peer's header is ignored: %q", got)
	}
	if got := api.ClientIP(req("10.1.1.1:1", "198.51.100.77"), trusted); got != "198.51.100.77" {
		t.Fatalf("a trusted proxy's header is believed: %q", got)
	}
}

func TestTheClientIsTheFirstUntrustedAddressFromTheRight(t *testing.T) {
	trusted := prefixes(t, "10.0.0.0/8")
	// The client forged "9.9.9.9"; the proxy appended the real peer. The forged part is to the left.
	got := api.ClientIP(req("10.0.0.2:1", "9.9.9.9, 198.51.100.5, 10.0.0.3"), trusted)
	if got != "198.51.100.5" {
		t.Fatalf("got %q", got)
	}
	// Several header lines count as one chain.
	if got := api.ClientIP(req("10.0.0.2:1", "9.9.9.9", "198.51.100.5"), trusted); got != "198.51.100.5" {
		t.Fatalf("two header lines: %q", got)
	}
}

func TestAMalformedChainIsNotBelieved(t *testing.T) {
	trusted := prefixes(t, "10.0.0.0/8")
	if got := api.ClientIP(req("10.0.0.2:1", "198.51.100.5, not-an-ip"), trusted); got != "10.0.0.2" {
		t.Fatalf("got %q", got)
	}
	if got := api.ClientIP(req("10.0.0.2:1"), trusted); got != "10.0.0.2" {
		t.Fatalf("no header: %q", got)
	}
}

func TestIPv4MappedAndIPv6(t *testing.T) {
	trusted := prefixes(t, "10.0.0.0/8", "fd00::/8")
	if got := api.ClientIP(req("[::ffff:10.0.0.2]:1", "198.51.100.5"), trusted); got != "198.51.100.5" {
		t.Fatalf("a mapped proxy address is still the proxy: %q", got)
	}
	if got := api.ClientIP(req("[fd00::1]:1", "2001:db8::5"), trusted); got != "2001:db8::5" {
		t.Fatalf("v6 chain: %q", got)
	}
	if got := api.ClientIP(req("[2001:db8::9]:443"), nil); got != "2001:db8::9" {
		t.Fatalf("v6 peer: %q", got)
	}
}

func TestEveryCostlyOperationNamesARealOperation(t *testing.T) {
	spec, err := apigen.GetSwagger()
	if err != nil {
		t.Fatal(err)
	}
	have := map[string]bool{}
	for _, item := range spec.Paths.Map() {
		for _, op := range item.Operations() {
			have[strings.ToUpper(op.OperationID[:1])+op.OperationID[1:]] = true
		}
	}
	for _, name := range api.HeavyOperations() {
		if !have[name] {
			t.Errorf("heavy operation %q is not in the OpenAPI document (a rename would silently turn its limit off)", name)
		}
	}
}
