// Package registry is the control plane's side of the container registry.
//
// The registry itself is the stock distribution server. It trusts tokens signed
// by the control plane and nothing else. This package makes those tokens:
//
//   - Tickets are what the control plane hands to the parties that need the
//     registry: a build worker that pushes, a deploy host that pulls. A ticket
//     is a signed, short-lived statement "this bearer may do these actions on
//     these repositories".
//   - The token endpoint trades a ticket (sent as the password of HTTP Basic,
//     which is what Docker clients and registry libraries do) for a registry
//     token limited to the repositories the ticket allows.
//
// Repositories are named <org id>/<service id>, so a grant for one organization
// can never match another's.
package registry

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hkdf"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
	"github.com/google/uuid"
)

// File names inside a key directory.
const (
	KeyFile  = "token.key"
	JWKSFile = "jwks.json"
)

// Key signs registry tokens.
type Key struct {
	priv *ecdsa.PrivateKey
	kid  string
}

// InitKey creates a signing key in dir: token.key (private, mode 0600) and
// jwks.json (the public half, which the registry is configured with). It
// refuses to replace an existing key, because that would invalidate every token.
func InitKey(dir string) (*Key, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	keyPath := filepath.Join(dir, KeyFile)
	if _, err := os.Stat(keyPath); err == nil {
		return nil, fmt.Errorf("%s already exists: refusing to replace the registry signing key", keyPath)
	}
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	der, err := x509.MarshalECPrivateKey(priv)
	if err != nil {
		return nil, err
	}
	k := &Key{priv: priv, kid: kidOf(&priv.PublicKey)}
	if err := writeNew(keyPath, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: der}), 0o600); err != nil {
		return nil, err
	}
	jwks, err := k.JWKS()
	if err != nil {
		return nil, err
	}
	if err := writeNew(filepath.Join(dir, JWKSFile), jwks, 0o644); err != nil {
		return nil, err
	}
	return k, nil
}

func writeNew(path string, data []byte, mode os.FileMode) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode) //nolint:gosec // path is built from an operator-supplied directory
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

// LoadKey reads the key made by InitKey. A key other users can read is refused.
func LoadKey(dir string) (*Key, error) {
	path := filepath.Join(dir, KeyFile)
	st, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if st.Mode().Perm()&0o077 != 0 {
		return nil, fmt.Errorf("%s is readable by other users (mode %o): chmod 600 it", path, st.Mode().Perm())
	}
	raw, err := os.ReadFile(path) //nolint:gosec // operator-supplied directory
	if err != nil {
		return nil, err
	}
	block, _ := pem.Decode(raw)
	if block == nil {
		return nil, fmt.Errorf("%s: not a PEM file", path)
	}
	priv, err := x509.ParseECPrivateKey(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if priv.Curve != elliptic.P256() {
		return nil, fmt.Errorf("%s: the key must be on curve P-256", path)
	}
	return &Key{priv: priv, kid: kidOf(&priv.PublicKey)}, nil
}

func kidOf(pub *ecdsa.PublicKey) string {
	der, _ := x509.MarshalPKIXPublicKey(pub)
	sum := sha256.Sum256(der)
	return base64.RawURLEncoding.EncodeToString(sum[:12])
}

// JWKS is the public key as a JSON Web Key Set, for the registry's `jwks` setting.
func (k *Key) JWKS() ([]byte, error) {
	return json.MarshalIndent(jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{
		Key: &k.priv.PublicKey, KeyID: k.kid, Algorithm: string(jose.ES256), Use: "sig",
	}}}, "", "  ")
}

// Access is one grant inside a registry token.
type Access struct {
	Type    string   `json:"type"`
	Name    string   `json:"name"`
	Actions []string `json:"actions"`
}

// Issue signs a registry token.
func (k *Key) Issue(issuer, service, subject string, access []Access, ttl time.Duration, now time.Time) (string, error) {
	signer, err := jose.NewSigner(
		jose.SigningKey{Algorithm: jose.ES256, Key: k.priv},
		(&jose.SignerOptions{}).WithType("JWT").WithHeader("kid", k.kid),
	)
	if err != nil {
		return "", err
	}
	if access == nil {
		access = []Access{}
	}
	claims := jwt.Claims{
		Issuer: issuer, Subject: subject, Audience: jwt.Audience{service},
		IssuedAt: jwt.NewNumericDate(now), NotBefore: jwt.NewNumericDate(now.Add(-5 * time.Second)),
		Expiry: jwt.NewNumericDate(now.Add(ttl)), ID: uuid.NewString(),
	}
	return jwt.Signed(signer).Claims(claims).Claims(map[string]any{"access": access}).Serialize()
}

// TicketSecret derives the ticket signing secret from the platform secret, so
// every api and worker process agrees on it without another setting.
func TicketSecret(platformSecret []byte) ([]byte, error) {
	return hkdf.Key(sha256.New, platformSecret, nil, "transform-cp registry ticket secret v1", 32)
}

// Grant lets a ticket holder do Actions on Repo. A Repo ending in "/*" covers
// every repository directly under that prefix, and nothing else.
type Grant struct {
	Repo    string   `json:"r"`
	Actions []string `json:"a"`
}

// Matches reports whether the grant covers repo.
func (g Grant) Matches(repo string) bool {
	if prefix, ok := strings.CutSuffix(g.Repo, "/*"); ok {
		rest, found := strings.CutPrefix(repo, prefix+"/")
		return found && rest != "" && !strings.Contains(rest, "/")
	}
	return g.Repo == repo
}

// Ticket is what a ticket says. Subject only labels tokens in registry logs.
type Ticket struct {
	Subject string  `json:"s"`
	Grants  []Grant `json:"g"`
	Expires int64   `json:"e"`
}

// Tickets makes and checks tickets with a shared secret.
type Tickets struct{ Secret []byte }

const ticketPrefix = "ct1."

// Mint signs a ticket valid for ttl.
func (t Tickets) Mint(subject string, grants []Grant, ttl time.Duration, now time.Time) (string, error) {
	if len(t.Secret) < 32 {
		return "", errors.New("ticket secret is too short")
	}
	body, err := json.Marshal(Ticket{Subject: subject, Grants: grants, Expires: now.Add(ttl).Unix()})
	if err != nil {
		return "", err
	}
	enc := base64.RawURLEncoding.EncodeToString(body)
	return ticketPrefix + enc + "." + t.mac(enc), nil
}

func (t Tickets) mac(enc string) string {
	m := hmac.New(sha256.New, t.Secret)
	_, _ = m.Write([]byte("transform-cp registry ticket v1\x00" + enc))
	return base64.RawURLEncoding.EncodeToString(m.Sum(nil))
}

// ErrBadTicket is returned for every kind of invalid ticket, so callers cannot tell them apart.
var ErrBadTicket = errors.New("invalid or expired ticket")

// Parse checks the signature and expiry.
func (t Tickets) Parse(s string, now time.Time) (Ticket, error) {
	var out Ticket
	rest, ok := strings.CutPrefix(s, ticketPrefix)
	if !ok || len(s) > 4096 {
		return out, ErrBadTicket
	}
	enc, mac, ok := strings.Cut(rest, ".")
	if !ok || len(t.Secret) < 32 || !hmac.Equal([]byte(mac), []byte(t.mac(enc))) {
		return out, ErrBadTicket
	}
	body, err := base64.RawURLEncoding.DecodeString(enc)
	if err != nil || json.Unmarshal(body, &out) != nil || now.Unix() >= out.Expires {
		return Ticket{}, ErrBadTicket
	}
	return out, nil
}

// RepoName is the registry repository of a service.
func RepoName(org, service uuid.UUID) string { return org.String() + "/" + service.String() }

// PushGrants is what a build worker gets: push and pull anywhere under one organization.
func PushGrants(org uuid.UUID) []Grant {
	return []Grant{{Repo: org.String() + "/*", Actions: []string{"pull", "push"}}}
}

// PullGrants is what a deploy host gets: pull of one service's repository.
func PullGrants(org, service uuid.UUID) []Grant {
	return []Grant{{Repo: RepoName(org, service), Actions: []string{"pull"}}}
}

// DockerAuth is the registry_auth value the agent protocol carries: base64 JSON
// that a Docker client accepts as credentials.
func DockerAuth(registryAddr, ticket string) string {
	b, _ := json.Marshal(map[string]string{"username": "transform", "password": ticket, "serveraddress": registryAddr})
	return base64.StdEncoding.EncodeToString(b)
}

var reRepo = regexp.MustCompile(`^[a-z0-9]+(?:[._-][a-z0-9]+)*(?:/[a-z0-9]+(?:[._-][a-z0-9]+)*)*$`)

// ParseScope reads one `scope` query value: "repository:<name>:<action>,<action>".
func ParseScope(s string) (Access, bool) {
	kind, rest, ok := strings.Cut(s, ":")
	if !ok || kind != "repository" {
		return Access{}, false
	}
	i := strings.LastIndex(rest, ":")
	if i <= 0 {
		return Access{}, false
	}
	name, actions := rest[:i], rest[i+1:]
	if len(name) > 255 || !reRepo.MatchString(name) {
		return Access{}, false
	}
	a := Access{Type: kind, Name: name}
	for _, act := range strings.Split(actions, ",") {
		if act == "pull" || act == "push" {
			a.Actions = append(a.Actions, act)
		}
	}
	return a, len(a.Actions) > 0
}

// Narrow keeps only what the grants allow of what was asked for.
func Narrow(asked []Access, grants []Grant) []Access {
	out := []Access{}
	for _, a := range asked {
		var ok []string
		for _, act := range a.Actions {
			for _, g := range grants {
				if g.Matches(a.Name) && contains(g.Actions, act) {
					ok = append(ok, act)
					break
				}
			}
		}
		if len(ok) > 0 {
			out = append(out, Access{Type: a.Type, Name: a.Name, Actions: ok})
		}
	}
	return out
}

func contains(l []string, s string) bool {
	for _, x := range l {
		if x == s {
			return true
		}
	}
	return false
}
