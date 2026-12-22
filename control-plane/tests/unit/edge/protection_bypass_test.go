package edge_test

import (
	"net/netip"
	"testing"

	"transform-deploy/control-plane/internal/protection"
)

func TestTrustedCallersAreTheSecretHoldersAndListedAddresses(t *testing.T) {
	n, err := protection.ParseTrusted("10.1.0.0/16")
	if err != nil {
		t.Fatal(err)
	}
	p := &protection.Policy{BypassHash: protection.HashBypass("open-sesame"), Trusted: []netip.Prefix{n}}
	outside := netip.MustParseAddr("192.0.2.1")
	for name, c := range map[string]struct {
		header string
		ip     netip.Addr
		want   bool
	}{
		"the secret":          {"open-sesame", outside, true},
		"a wrong secret":      {"open-sesame!", outside, false},
		"nothing":             {"", outside, false},
		"a listed address":    {"", netip.MustParseAddr("10.1.2.3"), true},
		"the same, as IPv6":   {"", netip.MustParseAddr("::ffff:10.1.2.3"), true},
		"just outside it":     {"", netip.MustParseAddr("10.2.0.1"), false},
		"no address is known": {"", netip.Addr{}, false},
	} {
		if got := p.Trusts(c.header, c.ip); got != c.want {
			t.Errorf("%s: %v", name, got)
		}
	}
	if (&protection.Policy{}).Trusts("anything", outside) {
		t.Error("a policy with neither trusts no one")
	}
}
