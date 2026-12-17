package edge

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/netip"
	"strings"

	"github.com/google/uuid"
)

// MaxLabel is the longest DNS label.
const MaxLabel = 63

// PlatformLabel is the first label of a service's platform hostname: <service>-<org> for the
// environment on the project's default branch, <service>-<env>-<org> for the others. A name that
// would not fit in a DNS label is shortened with a hash of the whole, so two long names stay apart.
func PlatformLabel(service, env, org string, isDefault bool) string {
	base := service
	if !isDefault {
		base += "-" + env
	}
	tail := "-" + org
	if len(base)+len(tail) <= MaxLabel {
		return base + tail
	}
	sum := sha256.Sum256([]byte(base + tail))
	h := hex.EncodeToString(sum[:])[:6]
	keep := MaxLabel - len(tail) - len(h) - 1
	return strings.TrimRight(base[:keep], "-") + "-" + h + tail
}

// WithSuffix makes a label different from another that is taken, by adding the start of the
// service environment's id (which nobody else has).
func WithSuffix(label string, id uuid.UUID) string {
	short := strings.ReplaceAll(id.String(), "-", "")[:6]
	if len(label) > MaxLabel-7 {
		label = strings.TrimRight(label[:MaxLabel-7], "-")
	}
	return label + "-" + short
}

// PlatformHostname is label.domain.
func PlatformHostname(label, domain string) string { return label + "." + domain }

// ChallengeName is the DNS name where a claimant publishes the TXT record that proves control.
func ChallengeName(hostname string) string { return "_transform-challenge." + hostname }

// ChallengeValue is what that record must contain.
func ChallengeValue(token string) string { return "transform-verify=" + token }

var reservedSuffixes = []string{".local", ".localhost", ".internal", ".lan", ".home.arpa", ".invalid", ".example", ".test", ".onion"}

// ValidCustomHostname checks a hostname a user wants to serve a service on. It must be a lower-case
// DNS name of at least two labels that is not an address, does not belong to the platform and is not
// in a name space that is never publicly resolvable.
func ValidCustomHostname(h, platformDomain string) error {
	if h != strings.ToLower(h) {
		return errors.New("use lower case")
	}
	if len(h) > 253 || len(h) < 4 {
		return errors.New("that is not a valid hostname")
	}
	if _, err := netip.ParseAddr(h); err == nil {
		return errors.New("a hostname is needed, not an IP address")
	}
	labels := strings.Split(h, ".")
	if len(labels) < 2 {
		return errors.New("a hostname has at least two labels, like app.example.com")
	}
	for _, l := range labels {
		if len(l) == 0 || len(l) > MaxLabel || l[0] == '-' || l[len(l)-1] == '-' {
			return fmt.Errorf("label %q is not valid", l)
		}
		for _, c := range l {
			if (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '-' {
				return fmt.Errorf("label %q has a character a hostname cannot have (use punycode for international names)", l)
			}
		}
	}
	if labels[len(labels)-1][0] >= '0' && labels[len(labels)-1][0] <= '9' {
		return errors.New("the last label cannot start with a digit")
	}
	if platformDomain != "" && (h == platformDomain || strings.HasSuffix(h, "."+platformDomain)) {
		return fmt.Errorf("names under %s are made by the platform", platformDomain)
	}
	for _, s := range reservedSuffixes {
		if strings.HasSuffix(h, s) || h == s[1:] {
			return fmt.Errorf("%s names cannot be served on the internet", s)
		}
	}
	return nil
}

// NormalizeHost turns a Host header into a lookup key: no port, no trailing dot, lower case. It
// reports false for anything that is not a plausible hostname.
func NormalizeHost(hostport string) (string, bool) {
	h := hostport
	if strings.HasPrefix(h, "[") { // an IPv6 literal is never a service
		return "", false
	}
	if i := strings.LastIndexByte(h, ':'); i >= 0 {
		h = h[:i]
	}
	h = strings.ToLower(strings.TrimSuffix(h, "."))
	if len(h) == 0 || len(h) > 253 {
		return "", false
	}
	for i := 0; i < len(h); i++ {
		c := h[i]
		if (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '-' && c != '.' {
			return "", false
		}
	}
	return h, true
}
