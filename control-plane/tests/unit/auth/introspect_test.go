package auth_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"transform-deploy/control-plane/internal/auth"
	"transform-deploy/control-plane/tests/support/fakeoidc"
)

// key builds a string with the shape of an identity API key.
func key(tag string) string {
	return "tr_ABCD1234_" + tag + strings.Repeat("x", 43-len(tag))
}

type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *clock) add(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

func newIntrospector(e *env, clk *clock) *auth.Introspector {
	id, pw := e.idp.IntrospectionCredentials()
	return &auth.Introspector{
		Provider: e.provider, ClientID: id, ClientSecret: pw,
		PosTTL: time.Minute, NegTTL: 5 * time.Second, Now: clk.now,
	}
}

func TestIntrospectionActiveKey(t *testing.T) {
	e := newEnv(t)
	k := key("a")
	e.idp.AddAPIKey(k, fakeoidc.APIKey{Sub: "42", KeyID: "key-uuid"})
	i := newIntrospector(e, &clock{t: time.Now()})

	info, err := i.Check(context.Background(), k)
	if err != nil {
		t.Fatal(err)
	}
	if !info.Active || info.Sub != "42" || info.KeyID != "key-uuid" || len(info.Scopes) != 1 || info.Scopes[0] != "api:full" {
		t.Fatalf("unexpected: %+v", info)
	}
}

func TestIntrospectionUnknownKeyIsInactiveNotAnError(t *testing.T) {
	e := newEnv(t)
	i := newIntrospector(e, &clock{t: time.Now()})
	info, err := i.Check(context.Background(), key("nope"))
	if err != nil || info.Active {
		t.Fatalf("want inactive, got %+v err=%v", info, err)
	}
}

func TestMalformedKeysNeverReachIdentity(t *testing.T) {
	e := newEnv(t)
	i := newIntrospector(e, &clock{t: time.Now()})
	for _, bad := range []string{"", "tr_", "tr_short", "eyJhbGciOi.payload.sig", strings.Repeat("a", 500),
		"tr_ABCD1234_" + strings.Repeat("x", 30) + " " + strings.Repeat("y", 10), "tr_" + strings.Repeat("é", 30), key("a") + "\n"} {
		info, err := i.Check(context.Background(), bad)
		if err != nil || info.Active {
			t.Errorf("%q: got %+v err=%v", bad, info, err)
		}
	}
	if got := e.idp.Hits("/oauth/introspect"); got != 0 {
		t.Fatalf("identity was called %d times for malformed keys", got)
	}
}

func TestPositiveAndNegativeCaching(t *testing.T) {
	e := newEnv(t)
	clk := &clock{t: time.Now()}
	i := newIntrospector(e, clk)
	good, bad := key("good"), key("bad")
	e.idp.AddAPIKey(good, fakeoidc.APIKey{Sub: "1", KeyID: "k"})
	ctx := context.Background()

	for range 5 {
		if info, _ := i.Check(ctx, good); !info.Active {
			t.Fatal("good key inactive")
		}
		if info, _ := i.Check(ctx, bad); info.Active {
			t.Fatal("bad key active")
		}
	}
	if got := e.idp.Hits("/oauth/introspect"); got != 2 {
		t.Fatalf("%d introspection calls for 10 checks of 2 keys, want 2", got)
	}

	// An unknown key that becomes valid is noticed after the short negative TTL.
	e.idp.AddAPIKey(bad, fakeoidc.APIKey{Sub: "2", KeyID: "k2"})
	clk.add(6 * time.Second)
	if info, _ := i.Check(ctx, bad); !info.Active {
		t.Fatal("negative entry outlived its TTL")
	}
	if info, _ := i.Check(ctx, good); !info.Active { // still inside the 60 s positive TTL
		t.Fatal("good key lost early")
	}
}

func TestRevocationIsVisibleAfterThePositiveTTL(t *testing.T) {
	e := newEnv(t)
	clk := &clock{t: time.Now()}
	i := newIntrospector(e, clk)
	k := key("rev")
	e.idp.AddAPIKey(k, fakeoidc.APIKey{Sub: "1", KeyID: "k"})
	ctx := context.Background()
	if info, _ := i.Check(ctx, k); !info.Active {
		t.Fatal("inactive")
	}
	e.idp.RevokeAPIKey(k)
	clk.add(30 * time.Second)
	if info, _ := i.Check(ctx, k); !info.Active {
		t.Fatal("documented behaviour: a revoked key keeps working until the positive TTL ends")
	}
	clk.add(31 * time.Second)
	if info, _ := i.Check(ctx, k); info.Active {
		t.Fatal("revoked key still active after the positive TTL")
	}
}

func TestCacheNeverOutlivesTheKeysOwnExpiry(t *testing.T) {
	e := newEnv(t)
	clk := &clock{t: time.Now()}
	i := newIntrospector(e, clk)
	k := key("exp")
	e.idp.AddAPIKey(k, fakeoidc.APIKey{Sub: "1", KeyID: "k", Exp: clk.now().Add(10 * time.Second)})
	ctx := context.Background()
	if info, _ := i.Check(ctx, k); !info.Active {
		t.Fatal("inactive")
	}
	clk.add(11 * time.Second)
	// The fake compares against the real clock, which has not moved, so it still
	// says active; the cache entry must nevertheless have expired and been re-asked.
	before := e.idp.Hits("/oauth/introspect")
	_, _ = i.Check(ctx, k)
	if e.idp.Hits("/oauth/introspect") != before+1 {
		t.Fatal("cache served a key past its own expiry")
	}
}

func TestIdentityDownIsNotRevocation(t *testing.T) {
	e := newEnv(t)
	k := key("down")
	e.idp.AddAPIKey(k, fakeoidc.APIKey{Sub: "1", KeyID: "k"})
	i := newIntrospector(e, &clock{t: time.Now()})
	e.idp.Close()
	_, err := i.Check(context.Background(), k)
	if !errors.Is(err, auth.ErrIntrospectionUnavailable) {
		t.Fatalf("want ErrIntrospectionUnavailable, got %v", err)
	}
}

func TestWrongIntrospectionCredentialsAreAnOperatorErrorNotAnInactiveKey(t *testing.T) {
	e := newEnv(t)
	k := key("cred")
	e.idp.AddAPIKey(k, fakeoidc.APIKey{Sub: "1", KeyID: "k"})
	i := newIntrospector(e, &clock{t: time.Now()})
	i.ClientSecret = "wrong"
	_, err := i.Check(context.Background(), k)
	if !errors.Is(err, auth.ErrIntrospectionUnavailable) {
		t.Fatalf("want ErrIntrospectionUnavailable, got %v", err)
	}
}

func TestCacheIsBounded(t *testing.T) {
	e := newEnv(t)
	i := newIntrospector(e, &clock{t: time.Now()})
	i.MaxEntries = 10
	ctx := context.Background()
	keys := make([]string, 30)
	for n := range keys {
		keys[n] = key(fmt.Sprintf("k%02d", n))
	}
	for _, k := range keys {
		_, _ = i.Check(ctx, k)
	}
	if got := e.idp.Hits("/oauth/introspect"); got != 30 {
		t.Fatalf("first pass: %d calls, want 30", got)
	}
	// Only the first 10 fit. The rest are asked again, so memory stays bounded
	// however many distinct keys an attacker sends.
	for _, k := range keys {
		_, _ = i.Check(ctx, k)
	}
	if got := e.idp.Hits("/oauth/introspect"); got != 50 {
		t.Fatalf("after second pass: %d calls, want 50 (20 uncached)", got)
	}
}

func TestConcurrentChecksOfOneKeyCallIdentityOnce(t *testing.T) {
	e := newEnv(t)
	k := key("conc")
	e.idp.AddAPIKey(k, fakeoidc.APIKey{Sub: "1", KeyID: "k"})
	i := newIntrospector(e, &clock{t: time.Now()})
	var wg sync.WaitGroup
	for range 30 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if info, err := i.Check(context.Background(), k); err != nil || !info.Active {
				t.Errorf("info=%+v err=%v", info, err)
			}
		}()
	}
	wg.Wait()
	if got := e.idp.Hits("/oauth/introspect"); got != 1 {
		t.Fatalf("%d calls, want 1", got)
	}
}
