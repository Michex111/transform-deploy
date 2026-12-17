package auth_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"transform-deploy/control-plane/internal/auth"
	"transform-deploy/control-plane/tests/support/fakeoidc"
)

func claimsFor(e *env, over fakeoidc.Claims) map[string]any {
	now := time.Now()
	c := map[string]any{
		"iss": e.idp.Issuer(), "sub": "42", "aud": fakeoidc.DefaultAudience,
		"exp": now.Add(5 * time.Minute).Unix(), "iat": now.Unix(), "nbf": now.Unix(),
		"token_use": "access", "scope": "openid api:full", "client_id": "cli",
	}
	for k, v := range over {
		if v == nil {
			delete(c, k)
		} else {
			c[k] = v
		}
	}
	return c
}

func TestVerifierAcceptsAValidToken(t *testing.T) {
	e := newEnv(t)
	tok, err := e.verifier.Verify(context.Background(), e.idp.Access("42", fakeoidc.Claims{"username": "ada", "email": "ada@x.test"}))
	if err != nil {
		t.Fatal(err)
	}
	if tok.Sub != "42" || tok.Username != "ada" || tok.Email != "ada@x.test" || tok.ClientID != "transform-cli" {
		t.Fatalf("unexpected claims: %+v", tok)
	}
}

func TestVerifierRejects(t *testing.T) {
	e := newEnv(t)
	now := time.Now()
	cases := []struct {
		name string
		raw  string
	}{
		{"wrong issuer", e.idp.Access("42", fakeoidc.Claims{"iss": "https://evil.example"})},
		{"wrong audience", e.idp.Access("42", fakeoidc.Claims{"aud": "transform-api"})},
		{"audience list without ours", e.idp.Access("42", fakeoidc.Claims{"aud": []string{"a", "b"}})},
		{"expired beyond skew", e.idp.Access("42", fakeoidc.Claims{"exp": now.Add(-time.Minute).Unix()})},
		{"not yet valid beyond skew", e.idp.Access("42", fakeoidc.Claims{"nbf": now.Add(2 * time.Minute).Unix()})},
		{"no exp", e.idp.Access("42", fakeoidc.Claims{"exp": nil})},
		{"id token used as access", e.idp.Access("42", fakeoidc.Claims{"token_use": "id"})},
		{"no token_use", e.idp.Access("42", fakeoidc.Claims{"token_use": nil})},
		{"missing api scope", e.idp.Access("42", fakeoidc.Claims{"scope": "openid profile email"})},
		{"scope is a prefix match only", e.idp.Access("42", fakeoidc.Claims{"scope": "api:fullest"})},
		{"no subject", e.idp.Access("", fakeoidc.Claims{"sub": nil})},
		{"empty subject", e.idp.Access("", nil)},
		{"unknown kid", e.idp.Sign(claimsFor(e, nil), fakeoidc.SignOpts{KID: "nope"})},
		{"no kid", e.idp.Sign(claimsFor(e, nil), fakeoidc.SignOpts{OmitKID: true})},
		{"signed by a key we do not publish", e.idp.SignWithForeignKey(claimsFor(e, nil), "key-1")},
		{"alg none", e.idp.Unsigned(claimsFor(e, nil))},
		{"HS256 keyed with the public key", e.idp.SignHS256WithPublicKey(claimsFor(e, nil))},
		{"not a jwt", "hello"},
		{"empty", ""},
		{"two segments", "a.b"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := e.verifier.Verify(context.Background(), tc.raw)
			if !errors.Is(err, auth.ErrInvalidToken) {
				t.Fatalf("want ErrInvalidToken, got %v", err)
			}
		})
	}
}

func TestVerifierToleratesClockSkewBothWays(t *testing.T) {
	e := newEnv(t)
	now := time.Now()
	for name, over := range map[string]fakeoidc.Claims{
		"just expired": {"exp": now.Add(-10 * time.Second).Unix()},
		"nearly valid": {"nbf": now.Add(10 * time.Second).Unix(), "iat": now.Add(10 * time.Second).Unix()},
	} {
		if _, err := e.verifier.Verify(context.Background(), e.idp.Access("42", over)); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestVerifierAcceptsAudienceListContainingOurs(t *testing.T) {
	e := newEnv(t)
	if _, err := e.verifier.Verify(context.Background(), e.idp.Access("42", fakeoidc.Claims{"aud": []string{"other", fakeoidc.DefaultAudience}})); err != nil {
		t.Fatal(err)
	}
}

func TestVerifierWithES256(t *testing.T) {
	e := newEnv(t)
	e.idp.UseES256("ec-1")
	if _, err := e.verifier.Verify(context.Background(), e.idp.Access("42", nil)); err != nil {
		t.Fatal(err)
	}
}

func TestKeyRotationNeedsOneRefresh(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	if _, err := e.verifier.Verify(ctx, e.idp.Access("42", nil)); err != nil {
		t.Fatal(err)
	}
	before := e.idp.Hits("/.well-known/jwks.json")

	e.idp.RotateKey("key-2")
	if _, err := e.verifier.Verify(ctx, e.idp.Access("42", nil)); err != nil {
		t.Fatalf("token from the new key: %v", err)
	}
	if got := e.idp.Hits("/.well-known/jwks.json") - before; got != 1 {
		t.Fatalf("rotation took %d JWKS fetches, want 1", got)
	}
	// The old key is still published, so old tokens keep working without a fetch.
	if _, err := e.verifier.Verify(ctx, e.idp.Sign(claimsFor(e, nil), fakeoidc.SignOpts{KeyIndex: 1})); err != nil {
		t.Fatalf("token from the previous key: %v", err)
	}
	if got := e.idp.Hits("/.well-known/jwks.json") - before; got != 1 {
		t.Fatalf("verifying a cached key fetched again: %d", got)
	}
}

func TestUnknownKidsCannotHammerIdentity(t *testing.T) {
	e := newEnv(t)
	e.keys.MinRefresh = time.Hour
	ctx := context.Background()
	if _, err := e.verifier.Verify(ctx, e.idp.Access("42", nil)); err != nil {
		t.Fatal(err)
	}
	before := e.idp.Hits("/.well-known/jwks.json")
	for i := range 50 {
		_, err := e.verifier.Verify(ctx, e.idp.Sign(claimsFor(e, nil), fakeoidc.SignOpts{KID: "random-" + string(rune('a'+i%26))}))
		if !errors.Is(err, auth.ErrInvalidToken) {
			t.Fatalf("want invalid token, got %v", err)
		}
	}
	if got := e.idp.Hits("/.well-known/jwks.json") - before; got != 0 {
		t.Fatalf("%d refreshes inside the cooldown, want 0", got)
	}
}

func TestConcurrentFirstUseFetchesTheKeysOnce(t *testing.T) {
	e := newEnv(t)
	tok := e.idp.Access("42", nil)
	var wg sync.WaitGroup
	for range 40 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := e.verifier.Verify(context.Background(), tok); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if got := e.idp.Hits("/.well-known/jwks.json"); got != 1 {
		t.Fatalf("%d JWKS fetches for one cold start, want 1", got)
	}
}

func TestIdentityOutage(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	tok := e.idp.Access("42", nil)

	// Cold cache and identity down: not the client's fault, so not ErrInvalidToken.
	e.idp.SetJWKSDown(true)
	_, err := e.verifier.Verify(ctx, tok)
	if err == nil || errors.Is(err, auth.ErrInvalidToken) {
		t.Fatalf("want a non-token error while identity is down, got %v", err)
	}

	// Once keys are cached, an outage does not log everyone out, even when stale.
	e.idp.SetJWKSDown(false)
	if _, err := e.verifier.Verify(ctx, tok); err != nil {
		t.Fatal(err)
	}
	e.keys.MaxAge = time.Nanosecond
	e.idp.SetJWKSDown(true)
	time.Sleep(2 * time.Millisecond)
	if _, err := e.verifier.Verify(ctx, tok); err != nil {
		t.Fatalf("stale keys should still verify during an outage: %v", err)
	}
}

func TestRolesRankAndParse(t *testing.T) {
	order := []auth.Role{auth.RoleViewer, auth.RoleDeveloper, auth.RoleAdmin, auth.RoleOwner}
	for i, hi := range order {
		for j, lo := range order {
			if got, want := hi.AtLeast(lo), i >= j; got != want {
				t.Errorf("%s.AtLeast(%s) = %v, want %v", hi, lo, got, want)
			}
		}
	}
	for _, bad := range []auth.Role{"", "root", "OWNER", "Admin"} {
		if bad.AtLeast(auth.RoleViewer) {
			t.Errorf("role %q must grant nothing", bad)
		}
		if _, ok := auth.ParseRole(string(bad)); ok {
			t.Errorf("ParseRole accepted %q", bad)
		}
	}
}

func TestSafeReturnTo(t *testing.T) {
	ok := []string{"/", "/projects", "/orgs/acme/projects?x=1", "/a/b#frag"}
	bad := []string{"", "projects", "//evil.example", "/\\evil.example", "https://evil.example", "javascript:alert(1)",
		"/ok\r\nSet-Cookie: x=y", "/with\ttab", "/back\\slash", "///", "/" + string(make([]byte, 600))}
	for _, s := range ok {
		if got := auth.SafeReturnTo(s); got != s {
			t.Errorf("SafeReturnTo(%q) = %q, want unchanged", s, got)
		}
	}
	for _, s := range bad {
		if got := auth.SafeReturnTo(s); got != "/" {
			t.Errorf("SafeReturnTo(%q) = %q, want /", s, got)
		}
	}
}
