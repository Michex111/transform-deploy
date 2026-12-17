package auth

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	jose "github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
)

// ErrInvalidToken is returned for every kind of bad token. The wrapped reason is
// for logs; callers must not show it to the client.
var ErrInvalidToken = errors.New("invalid token")

// Token holds the claims the control plane uses. Profile claims are display-only.
type Token struct {
	Sub      string
	ClientID string
	Scopes   []string
	Username string
	Email    string
}

// Verifier validates transform-identity access tokens.
//
// Following ~/transform-identity/docs/contracts.md section 3: the signature must
// verify against a published key with the token's kid; iss must match; aud must
// be one of ours; exp is required and in the future (within the clock skew);
// token_use must be "access"; and the token must carry the scope that grants API
// access. Only RS256 and ES256 are accepted, so "none" and HMAC tokens fail at
// parse time.
type Verifier struct {
	Keys      *KeySet
	Issuer    string
	Audiences []string
	Scope     string
	Skew      time.Duration
	Now       func() time.Time
}

var allowedAlgs = []jose.SignatureAlgorithm{jose.RS256, jose.ES256}

// Verify checks raw and returns its claims.
func (v *Verifier) Verify(ctx context.Context, raw string) (*Token, error) {
	fail := func(format string, args ...any) (*Token, error) {
		return nil, fmt.Errorf("%w: %s", ErrInvalidToken, fmt.Sprintf(format, args...))
	}
	tok, err := jwt.ParseSigned(raw, allowedAlgs)
	if err != nil {
		return fail("parse: %v", err)
	}
	if len(tok.Headers) != 1 {
		return fail("expected one signature, got %d", len(tok.Headers))
	}
	h := tok.Headers[0]
	if h.KeyID == "" {
		return fail("missing kid")
	}
	key, err := v.Keys.Key(ctx, h.KeyID)
	if err != nil {
		if errors.Is(err, ErrUnknownKey) {
			return fail("kid %q is not published", h.KeyID)
		}
		return nil, fmt.Errorf("load signing keys: %w", err) // identity unreachable: not the client's fault
	}
	if key.Algorithm != "" && key.Algorithm != h.Algorithm {
		return fail("alg %s does not match the key's %s", h.Algorithm, key.Algorithm)
	}

	var std jwt.Claims
	var extra struct {
		TokenUse string `json:"token_use"`
		Scope    string `json:"scope"`
		ClientID string `json:"client_id"`
		Username string `json:"username"`
		Email    string `json:"email"`
	}
	if err := tok.Claims(key.Key, &std, &extra); err != nil {
		return fail("signature: %v", err)
	}
	if std.Expiry == nil {
		return fail("missing exp")
	}
	now := time.Now
	if v.Now != nil {
		now = v.Now
	}
	if err := std.ValidateWithLeeway(jwt.Expected{
		Issuer:      v.Issuer,
		AnyAudience: v.Audiences,
		Time:        now(),
	}, v.Skew); err != nil {
		return fail("claims: %v", err)
	}
	if extra.TokenUse != "access" {
		return fail("token_use is %q, want access", extra.TokenUse)
	}
	if std.Subject == "" || len(std.Subject) > 200 {
		return fail("bad sub")
	}
	scopes := strings.Fields(extra.Scope)
	if v.Scope != "" && !slices.Contains(scopes, v.Scope) {
		return fail("missing scope %s", v.Scope)
	}
	return &Token{Sub: std.Subject, ClientID: extra.ClientID, Scopes: scopes, Username: extra.Username, Email: extra.Email}, nil
}
