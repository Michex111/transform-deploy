// Package protection is deployment protection: keeping non-production deployments from being public. The control plane
// stores each organization's and project's choice; the routers enforce it (internal/edge's Protection stage). Both
// sides share what is here: password hashes the router can check, and the signed tokens that pass between them and
// end up in the visitor's cookie.
//
// Modes: off (anyone with the address), members (a person signed in to the platform who belongs to the team that owns
// the deployment: the router sends the browser to the control plane, which checks and sends it back with a short-lived
// token), password (a shared password, typed into a form the router serves). With shareable links on, a member can
// mint a link that lets one person in without either; turning links off revokes every link at once.
package protection

import (
	"bytes"
	"crypto/hkdf"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"strings"
	"time"

	"github.com/google/uuid"
	"golang.org/x/crypto/argon2"
)

// Modes.
const (
	Off      = "off"
	Members  = "members"
	Password = "password"
	Inherit  = "inherit" // a project that follows its organization
)

// Reserved paths and names the router answers on a protected deployment's own hostname.
const (
	PathPrefix   = "/_transform/protection"          // the password form (GET) and its answer (POST)
	CallbackPath = "/_transform/protection/callback" // where the control plane sends a member back
	CookieName   = "__transform_protection"
	LinkParam    = "_transform_link" // the query parameter of a shareable link
	// AuthorizePath is the control plane's page that checks a member and sends them back (outside /api/v1, because a
	// browser arrives there with its dashboard session).
	AuthorizePath = "/protection/authorize"
)

// Lifetimes.
const (
	CookieTTL    = 12 * time.Hour   // a visitor who typed the password or signed in
	RequestTTL   = 10 * time.Minute // the router's request to the control plane to check a member
	CallbackTTL  = 2 * time.Minute  // the control plane's answer
	MaxLinkHours = 720              // a shareable link lasts up to 30 days
)

// ------------------------------------------------------------------------------------------- password hashes

// argon2id parameters: OWASP's minimum (19 MiB, 2 passes). The router checks a password with these, so they also
// bound what one guess costs it; the router limits guesses per client.
const (
	argonTime    = 2
	argonMemory  = 19 * 1024
	argonThreads = 1
	argonKeyLen  = 32
)

// HashPassword returns an argon2id hash of pw in the PHC string format.
func HashPassword(pw string) (string, error) {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	key := argon2.IDKey([]byte(pw), salt, argonTime, argonMemory, argonThreads, argonKeyLen)
	b64 := base64.RawStdEncoding
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s", argon2.Version, argonMemory, argonTime, argonThreads,
		b64.EncodeToString(salt), b64.EncodeToString(key)), nil
}

// CheckPassword reports whether pw matches hash (made by HashPassword).
func CheckPassword(hash, pw string) bool {
	parts := strings.Split(hash, "$")
	if len(parts) != 6 || parts[1] != "argon2id" {
		return false
	}
	var v int
	var m, t uint32
	var p uint8
	if _, err := fmt.Sscanf(parts[2], "v=%d", &v); err != nil || v != argon2.Version {
		return false
	}
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &m, &t, &p); err != nil || m == 0 || m > 256*1024 || t == 0 || t > 10 || p == 0 {
		return false
	}
	b64 := base64.RawStdEncoding
	salt, err1 := b64.DecodeString(parts[4])
	want, err2 := b64.DecodeString(parts[5])
	if err1 != nil || err2 != nil || len(want) == 0 || len(want) > 64 {
		return false
	}
	got := argon2.IDKey([]byte(pw), salt, t, m, p, uint32(len(want))) //nolint:gosec // at most 64
	return subtle.ConstantTimeCompare(got, want) == 1
}

// Tag is a short fingerprint of a secret (a password hash or a link key). A cookie carries the tag of what admitted
// it, so changing the password, or the link key, turns away everyone admitted by the old one.
func Tag(secret []byte) string {
	if len(secret) == 0 {
		return ""
	}
	sum := sha256.Sum256(secret)
	return hex.EncodeToString(sum[:6])
}

// NewLinkKey returns a fresh key for an organization's shareable links.
func NewLinkKey() []byte {
	k := make([]byte, 32)
	_, _ = rand.Read(k)
	return k
}

// ------------------------------------------------------------------------------------------- signed tokens

// Purposes of signed tokens; each is signed with its own key derived from the platform's edge key.
const (
	PurposeCookie   = "cookie"   // the visitor's cookie, set by the router
	PurposeRequest  = "request"  // the router asks the control plane to check a member
	PurposeCallback = "callback" // the control plane answers that a person is a member
	PurposeLink     = "link"     // a shareable link
)

// Claims is what a token says.
type Claims struct {
	Host    string    `json:"h"`           // the hostname it is good for
	Expires int64     `json:"x"`           // unix seconds
	Mode    string    `json:"m,omitempty"` // how the visitor got in: members, password or link
	Tag     string    `json:"t,omitempty"` // the Tag of the password hash or link key that admitted them
	OrgID   uuid.UUID `json:"o,omitzero"`  // the team that owns the deployment (request)
	Back    string    `json:"b,omitempty"` // where to send the browser afterwards (request, callback): a path on Host
	User    uuid.UUID `json:"u,omitzero"`  // the member (callback, cookie)
	Scheme  string    `json:"s,omitempty"` // http or https, how the visitor reached the router (request)
	Nonce   string    `json:"n,omitempty"`
}

// Keys signs and verifies tokens. Every router and the control plane derive the same keys from the platform's edge
// key, which they read from the database.
type Keys struct{ root []byte }

// NewKeys returns Keys for the platform's edge key.
func NewKeys(edgeKey []byte) Keys { return Keys{root: bytes.Clone(edgeKey)} }

// Valid reports whether k has a key.
func (k Keys) Valid() bool { return len(k.root) >= 32 }

func (k Keys) key(purpose string) []byte {
	out, err := hkdf.Key(sha256.New, k.root, nil, "transform deployment protection v1: "+purpose, 32)
	if err != nil {
		panic(err) // only for a hash that cannot give 32 bytes
	}
	return out
}

// ErrInvalid is any token that is not valid now: malformed, signed for another purpose, or expired.
var ErrInvalid = errors.New("protection: invalid token")

// Sign returns a token for c.
func (k Keys) Sign(purpose string, c Claims) (string, error) {
	if !k.Valid() {
		return "", errors.New("protection: no edge key")
	}
	if c.Nonce == "" {
		n := make([]byte, 8)
		_, _ = rand.Read(n)
		c.Nonce = base64.RawURLEncoding.EncodeToString(n)
	}
	raw, err := json.Marshal(c)
	if err != nil {
		return "", err
	}
	m := hmac.New(sha256.New, k.key(purpose))
	m.Write(raw)
	enc := base64.RawURLEncoding
	return enc.EncodeToString(raw) + "." + enc.EncodeToString(m.Sum(nil)), nil
}

// Verify returns the claims of a valid token for purpose and host.
func (k Keys) Verify(purpose, token, host string, now time.Time) (Claims, error) {
	if !k.Valid() || len(token) > 4096 {
		return Claims{}, ErrInvalid
	}
	body, sig, ok := strings.Cut(token, ".")
	if !ok {
		return Claims{}, ErrInvalid
	}
	enc := base64.RawURLEncoding
	raw, err1 := enc.DecodeString(body)
	got, err2 := enc.DecodeString(sig)
	if err1 != nil || err2 != nil {
		return Claims{}, ErrInvalid
	}
	m := hmac.New(sha256.New, k.key(purpose))
	m.Write(raw)
	if !hmac.Equal(got, m.Sum(nil)) {
		return Claims{}, ErrInvalid
	}
	var c Claims
	if err := json.Unmarshal(raw, &c); err != nil {
		return Claims{}, ErrInvalid
	}
	if c.Expires < now.Unix() || !strings.EqualFold(c.Host, host) {
		return Claims{}, ErrInvalid
	}
	return c, nil
}

// SafeBack keeps a return path on the same host: an absolute path, not a scheme-relative or backslash trick.
func SafeBack(p string) string {
	if p == "" || p[0] != '/' || strings.HasPrefix(p, "//") || strings.ContainsAny(p, "\\\r\n") || len(p) > 2048 {
		return "/"
	}
	return p
}

// ------------------------------------------------------------------------------------------- policy

// Policy is what the router enforces for one service environment that is not production.
type Policy struct {
	Mode         string
	PasswordHash string // password mode
	PasswordTag  string
	Links        bool // shareable links are on
	LinkTag      string
	OrgID        uuid.UUID
	Keys         Keys
	// APIOrigin is where the control plane's AuthorizePath is (scheme://host), for members mode.
	APIOrigin string
	// BypassHash is the SHA-256 (hex) of the secret automation sends in BypassHeader; "" when there is none.
	BypassHash string
	// Trusted are addresses let through without asking.
	Trusted []netip.Prefix
}

// BypassHeader carries the secret that lets automation past protection.
const BypassHeader = "X-Transform-Protection-Bypass"

// HashBypass is what is stored of a bypass secret. The secret is random and long, so a plain digest is enough.
func HashBypass(secret string) string {
	sum := sha256.Sum256([]byte(secret))
	return hex.EncodeToString(sum[:])
}

// Trusts reports whether a request with this bypass header value, from this address, is let through as it is.
func (p *Policy) Trusts(header string, ip netip.Addr) bool {
	if p.BypassHash != "" && header != "" && subtle.ConstantTimeCompare([]byte(HashBypass(header)), []byte(p.BypassHash)) == 1 {
		return true
	}
	for _, n := range p.Trusted {
		if ip.IsValid() && n.Contains(ip.Unmap()) {
			return true
		}
	}
	return false
}

// ParseTrusted reads an address or a range ("203.0.113.7", "10.0.0.0/8").
func ParseTrusted(s string) (netip.Prefix, error) {
	if a, err := netip.ParseAddr(s); err == nil {
		return netip.PrefixFrom(a, a.BitLen()), nil
	}
	n, err := netip.ParsePrefix(s)
	if err != nil {
		return netip.Prefix{}, err
	}
	return n.Masked(), nil
}

// Admits reports whether a valid cookie's claims still let the visitor in under p.
func (p *Policy) Admits(c Claims) bool {
	switch c.Mode {
	case Members:
		return p.Mode == Members && c.User != uuid.Nil
	case Password:
		return p.Mode == Password && c.Tag != "" && c.Tag == p.PasswordTag
	case "link":
		return p.Mode != Off && p.Links && c.Tag != "" && c.Tag == p.LinkTag
	}
	return false
}
