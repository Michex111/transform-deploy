package api_test

import (
	"fmt"
	"strings"
	"testing"

	"transform-deploy/control-plane/tests/support"
	"transform-deploy/control-plane/tests/support/fakeoidc"
)

func TestCookieSessionNeedsCSRFOnUnsafeMethods(t *testing.T) {
	app := support.StartApp(t)
	b := app.NewBrowser()
	b.SignIn(ada, "")
	csrf := b.LoadCSRF()
	body := map[string]string{"slug": "acme", "name": "Acme"}

	cases := []struct {
		name    string
		headers []string
		want    int
		code    string
	}{
		{"no token", nil, 403, "csrf_token"},
		{"wrong token", []string{"X-CSRF-Token", "nope"}, 403, "csrf_token"},
		{"token of a different length", []string{"X-CSRF-Token", csrf + "x"}, 403, "csrf_token"},
		{"right token, foreign Origin", []string{"X-CSRF-Token", csrf, "Origin", "https://evil.example"}, 403, "csrf_origin"},
		{"foreign Origin and no token", []string{"Origin", "https://evil.example"}, 403, "csrf_origin"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := b.Do("POST", "/api/v1/orgs", body, tc.headers...)
			if r.Status != tc.want || r.Code() != tc.code {
				t.Fatalf("got %d %s, want %d %s", r.Status, r.Body, tc.want, tc.code)
			}
		})
	}
	// Nothing was created by the rejected requests.
	var n int
	_ = app.Store.Pool.QueryRow(t.Context(), `select count(*) from orgs`).Scan(&n)
	if n != 0 {
		t.Fatalf("%d orgs created by refused requests", n)
	}

	if r := b.Do("POST", "/api/v1/orgs", body, "X-CSRF-Token", csrf, "Origin", app.URL); r.Status != 201 {
		t.Fatalf("valid request: %d %s", r.Status, r.Body)
	}
	// Reading never needs the token.
	if r := b.Do("GET", "/api/v1/orgs", nil, "Origin", "https://evil.example"); r.Status != 200 {
		t.Fatalf("GET: %d", r.Status)
	}
}

func TestCSRFTokenBelongsToOneSession(t *testing.T) {
	app := support.StartApp(t)
	one, two := app.NewBrowser(), app.NewBrowser()
	one.SignIn(ada, "")
	two.SignIn(ada, "")
	if one.LoadCSRF() == two.LoadCSRF() {
		t.Fatal("two sessions share a CSRF token")
	}
	// A token taken from one session is useless in another.
	r := two.Do("POST", "/api/v1/orgs", map[string]string{"slug": "acme", "name": "A"}, "X-CSRF-Token", one.CSRF)
	if r.Status != 403 {
		t.Fatalf("cross-session token accepted: %d", r.Status)
	}
}

func TestLogoutEndsTheSession(t *testing.T) {
	app := support.StartApp(t)
	b := app.NewBrowser()
	b.SignIn(ada, "")
	if r := b.Do("DELETE", "/api/v1/session", nil); r.Status != 403 {
		t.Fatalf("logout without CSRF: %d", r.Status)
	}
	r := b.Mutate("DELETE", "/api/v1/session", nil)
	if r.Status != 204 {
		t.Fatalf("logout: %d %s", r.Status, r.Body)
	}
	if sc := strings.Join(r.Header.Values("Set-Cookie"), ";"); !strings.Contains(sc, "cp_session=") || !strings.Contains(sc, "Max-Age=0") {
		t.Fatalf("cookie not cleared: %q", sc)
	}
	var n int
	_ = app.Store.Pool.QueryRow(t.Context(), `select count(*) from sessions`).Scan(&n)
	if n != 0 {
		t.Fatalf("%d sessions left in the database", n)
	}
	// Even if the browser keeps sending the old cookie value, it is dead.
	if r := b.Do("GET", "/api/v1/me", nil); r.Status != 401 {
		t.Fatalf("after logout: %d", r.Status)
	}
}

func TestSessionsExpire(t *testing.T) {
	for name, col := range map[string]string{"absolute": "expires_at", "idle": "idle_expires_at"} {
		t.Run(name, func(t *testing.T) {
			app := support.StartApp(t)
			b := app.NewBrowser()
			b.SignIn(ada, "")
			if r := b.Do("GET", "/api/v1/me", nil); r.Status != 200 {
				t.Fatal(r.Status)
			}
			if _, err := app.Store.Pool.Exec(t.Context(), `update sessions set `+col+` = now() - interval '1 second'`); err != nil {
				t.Fatal(err)
			}
			if r := b.Do("GET", "/api/v1/me", nil); r.Status != 401 {
				t.Fatalf("expired (%s) session accepted: %d", name, r.Status)
			}
		})
	}
}

func TestSessionTokensAreStoredHashed(t *testing.T) {
	app := support.StartApp(t)
	b := app.NewBrowser()
	b.SignIn(ada, "")
	u := app.URL
	var cookie string
	for _, c := range b.Client.Jar.Cookies(mustURL(t, u)) {
		if c.Name == "cp_session" {
			cookie = c.Value
		}
	}
	if cookie == "" {
		t.Fatal("no cookie")
	}
	var n int
	_ = app.Store.Pool.QueryRow(t.Context(), `select count(*) from sessions where encode(token_hash,'escape') like '%' || $1 || '%'`, cookie).Scan(&n)
	if n != 0 {
		t.Fatal("the session token is stored in the clear")
	}
}

func TestBearerJWTProvisionsAndRecognisesUsers(t *testing.T) {
	app := support.StartApp(t)
	tok := app.IDP.Access("sub-grace", fakeoidc.Claims{"username": "grace", "email": "grace@example.test"})
	c := app.Bearer(tok)

	for range 3 {
		r := c.Do("GET", "/api/v1/me", nil)
		if r.Status != 200 {
			t.Fatalf("me: %d %s", r.Status, r.Body)
		}
		if !strings.Contains(r.Body, `"auth_method":"jwt"`) || strings.Contains(r.Body, "csrf_token") {
			t.Fatalf("unexpected body: %s", r.Body)
		}
	}
	var n int
	_ = app.Store.Pool.QueryRow(t.Context(), `select count(*) from users where identity_sub = 'sub-grace'`).Scan(&n)
	if n != 1 {
		t.Fatalf("%d user rows", n)
	}
}

func TestBearerRejections(t *testing.T) {
	app := support.StartApp(t)
	good := func(over fakeoidc.Claims) string { return app.IDP.Access("sub-x", over) }
	cases := map[string]string{
		"wrong audience":    good(fakeoidc.Claims{"aud": "transform-api"}),
		"wrong issuer":      good(fakeoidc.Claims{"iss": "https://evil.example"}),
		"no api scope":      good(fakeoidc.Claims{"scope": "openid profile"}),
		"id token":          good(fakeoidc.Claims{"token_use": "id"}),
		"unsigned":          app.IDP.Unsigned(map[string]any{"iss": app.IDP.Issuer(), "sub": "x", "aud": fakeoidc.DefaultAudience, "exp": 4102444800, "token_use": "access", "scope": "api:full"}),
		"garbage":           "not-a-token",
		"empty-looking jwt": "a.b.c",
	}
	// Whatever is wrong with the token, the answer is byte-for-byte the same, so
	// it tells a forger nothing about which check they tripped.
	var first string
	for name, tok := range cases {
		t.Run(name, func(t *testing.T) {
			r := app.Bearer(tok).Do("GET", "/api/v1/me", nil)
			if r.Status != 401 || r.Code() != "unauthenticated" {
				t.Fatalf("got %d %s", r.Status, r.Body)
			}
			if r.Header.Get("WWW-Authenticate") == "" {
				t.Error("401 without WWW-Authenticate")
			}
			var p map[string]any
			r.JSON(&p)
			delete(p, "request_id")
			norm := fmt.Sprint(p)
			if first == "" {
				first = norm
			} else if norm != first {
				t.Errorf("rejection bodies differ:\n  %s\n  %s", first, norm)
			}
		})
	}
	var n int
	_ = app.Store.Pool.QueryRow(t.Context(), `select count(*) from users`).Scan(&n)
	if n != 0 {
		t.Fatalf("rejected tokens provisioned %d users", n)
	}
}

func TestAnAuthorizationHeaderNeverFallsBackToTheCookie(t *testing.T) {
	app := support.StartApp(t)
	b := app.NewBrowser()
	b.SignIn(ada, "")
	if r := b.Do("GET", "/api/v1/me", nil); r.Status != 200 {
		t.Fatal(r.Status)
	}
	// A bad bearer plus a perfectly good cookie is a 401, not a cookie login.
	if r := b.Do("GET", "/api/v1/me", nil, "Authorization", "Bearer garbage"); r.Status != 401 {
		t.Fatalf("cookie used despite a bad Authorization header: %d", r.Status)
	}
	if r := b.Do("GET", "/api/v1/me", nil, "Authorization", "Basic Zm9vOmJhcg=="); r.Status != 401 {
		t.Fatalf("Basic header: %d", r.Status)
	}
	// And a bearer request carrying a cookie is not subject to CSRF rules (it is not ambient).
	tok := app.IDP.Access("sub-bearer", nil)
	r := b.Do("POST", "/api/v1/orgs", map[string]string{"slug": "bearer-org", "name": "B"}, "Authorization", "Bearer "+tok)
	if r.Status != 201 {
		t.Fatalf("bearer POST with a cookie jar: %d %s", r.Status, r.Body)
	}
	if !strings.Contains(r.Body, `"role":"owner"`) {
		t.Fatal(r.Body)
	}
	// The org belongs to the bearer's user, not the cookie's.
	var owner string
	_ = app.Store.Pool.QueryRow(t.Context(), `select u.identity_sub from members m join users u on u.id=m.user_id join orgs o on o.id=m.org_id where o.slug='bearer-org'`).Scan(&owner)
	if owner != "sub-bearer" {
		t.Fatalf("owner is %q", owner)
	}
}

func apiKey(tag string) string { return "tr_ABCD1234_" + tag + strings.Repeat("k", 43-len(tag)) }

func TestAPIKeys(t *testing.T) {
	app := support.StartApp(t)
	key := apiKey("good")
	app.IDP.AddAPIKey(key, fakeoidc.APIKey{Sub: "sub-robot", KeyID: "key-1"})

	// Both header styles work, and the audit trail will say it was a key.
	if r := app.Bearer(key).Do("GET", "/api/v1/me", nil); r.Status != 200 || !strings.Contains(r.Body, `"api_key"`) {
		t.Fatalf("bearer key: %d %s", r.Status, r.Body)
	}
	if r := app.Anonymous("GET", "/api/v1/me", nil, "X-API-Key", key); r.Status != 200 {
		t.Fatalf("X-API-Key: %d %s", r.Status, r.Body)
	}
	for name, k := range map[string]string{"unknown": apiKey("unknown"), "malformed": "tr_short"} {
		if r := app.Bearer(k).Do("GET", "/api/v1/me", nil); r.Status != 401 {
			t.Errorf("%s key: %d", name, r.Status)
		}
	}
	// A key without the API scope is refused.
	scoped := apiKey("scoped")
	app.IDP.AddAPIKey(scoped, fakeoidc.APIKey{Sub: "sub-robot", KeyID: "key-2", Scope: "read:other"})
	if r := app.Bearer(scoped).Do("GET", "/api/v1/me", nil); r.Status != 401 {
		t.Errorf("key without scope: %d", r.Status)
	}
}

func TestIdentityOutageIs503NotLogout(t *testing.T) {
	app := support.StartApp(t)
	key := apiKey("outage")
	app.IDP.AddAPIKey(key, fakeoidc.APIKey{Sub: "sub-robot", KeyID: "key-1"})
	app.IDP.Close()
	r := app.Bearer(key).Do("GET", "/api/v1/me", nil)
	if r.Status != 503 || r.Code() != "unavailable" {
		t.Fatalf("got %d %s", r.Status, r.Body)
	}
	// Cookie sessions do not depend on identity at all.
}

func TestSessionsSurviveIdentityOutage(t *testing.T) {
	app := support.StartApp(t)
	b := app.NewBrowser()
	b.SignIn(ada, "")
	app.IDP.Close()
	if r := b.Do("GET", "/api/v1/me", nil); r.Status != 200 {
		t.Fatalf("session needed identity: %d", r.Status)
	}
}

func TestBootstrapPlatformAdmins(t *testing.T) {
	app := support.StartApp(t, support.WithEnv("CP_BOOTSTRAP_ADMIN_SUBS", "sub-root, sub-other"))
	root := newActor(t, app, "root")
	nobody := newActor(t, app, "nobody")
	var me struct {
		Admin bool `json:"is_platform_admin"`
	}
	root.Do("GET", "/api/v1/me", nil).JSON(&me)
	if !me.Admin {
		t.Fatal("bootstrap subject is not a platform admin")
	}
	me.Admin = true
	nobody.Do("GET", "/api/v1/me", nil).JSON(&me)
	if me.Admin {
		t.Fatal("ordinary user is a platform admin")
	}
}

func TestPlatformAdminsGetNoImplicitAccessToOrganizations(t *testing.T) {
	app := support.StartApp(t, support.WithEnv("CP_BOOTSTRAP_ADMIN_SUBS", "sub-root"))
	root := newActor(t, app, "root")
	owner := newActor(t, app, "owner")
	createOrg(t, owner, "private-org")
	if r := root.Do("GET", "/api/v1/orgs/private-org", nil); r.Status != 404 {
		t.Fatalf("platform admin read an organization they are not in: %d", r.Status)
	}
}

func TestExpiredSessionsArePruned(t *testing.T) {
	app := support.StartApp(t)
	for _, sub := range []string{"sub-p1", "sub-p2", "sub-p3"} {
		b := app.NewBrowser()
		b.SignIn(fakeoidc.User{Sub: sub, Username: sub}, "")
	}
	// One absolutely expired, one idle-expired, one live.
	if _, err := app.Store.Pool.Exec(t.Context(), `
		update sessions set expires_at = now() - interval '1 minute'
		where id = (select id from sessions order by created_at limit 1)`); err != nil {
		t.Fatal(err)
	}
	if _, err := app.Store.Pool.Exec(t.Context(), `
		update sessions set idle_expires_at = now() - interval '1 minute'
		where id = (select id from sessions where expires_at > now() order by created_at limit 1)`); err != nil {
		t.Fatal(err)
	}
	n, err := app.App.PruneSessions(t.Context())
	if err != nil || n != 2 {
		t.Fatalf("pruned %d, err %v; want 2", n, err)
	}
	var left int
	_ = app.Store.Pool.QueryRow(t.Context(), `select count(*) from sessions`).Scan(&left)
	if left != 1 {
		t.Fatalf("%d sessions left, want the 1 live one", left)
	}
}
