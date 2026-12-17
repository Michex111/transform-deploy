package api_test

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"transform-deploy/control-plane/tests/support"
	"transform-deploy/control-plane/tests/support/fakeoidc"
)

var ada = fakeoidc.User{Sub: "sub-ada", Username: "ada", Email: "ada@example.test"}

func location(t *testing.T, r *support.Redirect) *url.URL {
	t.Helper()
	if r.Location == nil {
		t.Fatalf("not a redirect (status %d)", r.Status)
	}
	return r.Location
}

func TestBrowserLoginHappyPath(t *testing.T) {
	app := support.StartApp(t)
	b := app.NewBrowser()

	resp := b.SignIn(ada, "")
	if resp.Status != http.StatusFound || location(t, resp).Path != "/" || location(t, resp).RawQuery != "" {
		t.Fatalf("want a clean redirect to /, got %d %v", resp.Status, location(t, resp))
	}

	r := b.Do("GET", "/api/v1/me", nil)
	if r.Status != 200 {
		t.Fatalf("me: %d %s", r.Status, r.Body)
	}
	var me struct {
		User struct {
			Username string  `json:"username"`
			Email    *string `json:"email"`
		} `json:"user"`
		AuthMethod string `json:"auth_method"`
		CSRF       string `json:"csrf_token"`
		Admin      bool   `json:"is_platform_admin"`
	}
	r.JSON(&me)
	if me.User.Username != "ada" || me.User.Email == nil || *me.User.Email != "ada@example.test" {
		t.Fatalf("profile not taken from the ID token: %+v", me)
	}
	if me.AuthMethod != "session" || me.CSRF == "" || me.Admin {
		t.Fatalf("unexpected session details: %+v", me)
	}
}

func TestSessionCookieAttributes(t *testing.T) {
	app := support.StartApp(t)
	b := app.NewBrowser()
	resp := hitCallback(b, callbackFor(t, app, startFlow(t, app, b)))

	var session, login string
	for _, sc := range resp.SetCookies {
		switch {
		case strings.HasPrefix(sc, "cp_session="):
			session = sc
		case strings.HasPrefix(sc, "cp_login="):
			login = sc
		}
	}
	if session == "" {
		t.Fatalf("no session cookie in %v", resp.SetCookies)
	}
	for _, want := range []string{"HttpOnly", "SameSite=Lax", "Path=/"} {
		if !strings.Contains(session, want) {
			t.Errorf("session cookie lacks %s: %s", want, session)
		}
	}
	// The one-shot login cookie is cleared on the same response.
	if !strings.Contains(login, "Max-Age=0") && !strings.Contains(login, "Max-Age=-1") {
		t.Errorf("login state cookie not cleared: %q", login)
	}
}

func TestReturnToIsHonouredOnlyForLocalPaths(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"/orgs/acme/projects", "/orgs/acme/projects"},
		{"//evil.example/steal", "/"},
		{"https://evil.example", "/"},
		{"/\\evil.example", "/"},
		{"javascript:alert(1)", "/"},
	} {
		t.Run(tc.in, func(t *testing.T) {
			app := support.StartApp(t)
			resp := app.NewBrowser().SignIn(ada, tc.in)
			if got := location(t, resp); got.Host != strings.TrimPrefix(app.URL, "http://") || got.Path != tc.want {
				t.Fatalf("redirected to %v, want path %s on our host", got, tc.want)
			}
		})
	}
}

// startFlow performs the first leg and returns the identity provider URL.
func startFlow(t *testing.T, app *support.App, b *support.Browser) (authorizeURL string) {
	t.Helper()
	app.IDP.AddUser(ada)
	app.IDP.LoginAs(ada.Sub)
	r := b.Step(app.URL + "/auth/login")
	if r.Status != http.StatusFound {
		t.Fatalf("login start: %d", r.Status)
	}
	return location(t, r).String()
}

// callbackFor asks the fake identity provider to authorize (as a separate
// browser, so cookies do not mix) and returns the callback URL it redirects to.
func callbackFor(t *testing.T, app *support.App, authorizeURL string) *url.URL {
	t.Helper()
	return location(t, app.NewBrowser().Step(authorizeURL))
}

func hitCallback(b *support.Browser, u *url.URL) *support.Redirect { return b.Step(u.String()) }

func assertLoginRejected(t *testing.T, b *support.Browser, resp *support.Redirect, wantErr string) {
	t.Helper()
	loc := location(t, resp)
	if resp.Status != http.StatusFound || loc.Path != "/" || loc.Query().Get("login_error") != wantErr {
		t.Fatalf("want redirect to /?login_error=%s, got %d %v", wantErr, resp.Status, loc)
	}
	if r := b.Do("GET", "/api/v1/me", nil); r.Status != 401 {
		t.Fatalf("a rejected login must not create a session, /me gave %d", r.Status)
	}
}

func TestCallbackWithoutTheLoginCookieIsRejected(t *testing.T) {
	// Login CSRF: an attacker starts a flow in their own browser and tricks the
	// victim into completing it. The victim has no matching state cookie.
	app := support.StartApp(t)
	attacker := app.NewBrowser()
	cb := callbackFor(t, app, startFlow(t, app, attacker))

	victim := app.NewBrowser()
	assertLoginRejected(t, victim, hitCallback(victim, cb), "failed")
}

func TestCallbackWithWrongStateIsRejected(t *testing.T) {
	app := support.StartApp(t)
	b := app.NewBrowser()
	cb := callbackFor(t, app, startFlow(t, app, b))
	q := cb.Query()
	q.Set("state", "not-the-state")
	cb.RawQuery = q.Encode()
	assertLoginRejected(t, b, hitCallback(b, cb), "failed")
}

func TestCallbackCannotBeReplayed(t *testing.T) {
	app := support.StartApp(t)
	b := app.NewBrowser()
	cb := callbackFor(t, app, startFlow(t, app, b))

	first := hitCallback(b, cb)
	if location(t, first).Query().Get("login_error") != "" {
		t.Fatalf("first use should succeed: %v", location(t, first))
	}
	// Same URL again, even in the same browser: the state cookie was single use.
	b2 := app.NewBrowser()
	assertLoginRejected(t, b2, hitCallback(b2, cb), "failed")
	assertLoginRejected(t, b, hitCallbackAfterLogout(t, b, cb), "failed")
}

func hitCallbackAfterLogout(t *testing.T, b *support.Browser, cb *url.URL) *support.Redirect {
	t.Helper()
	b.LoadCSRF()
	if r := b.Mutate("DELETE", "/api/v1/session", nil); r.Status != 204 {
		t.Fatalf("logout: %d", r.Status)
	}
	return hitCallback(b, cb)
}

func TestTamperedLoginCookieIsRejected(t *testing.T) {
	app := support.StartApp(t)
	b := app.NewBrowser()
	cb := callbackFor(t, app, startFlow(t, app, b))
	u, _ := url.Parse(app.URL)
	jar := b.Client.Jar
	for _, c := range jar.Cookies(u) {
		if c.Name == "cp_login" {
			v := []byte(c.Value)
			v[len(v)/2] ^= 1 // flip a bit in the sealed value
			jar.SetCookies(u, []*http.Cookie{{Name: "cp_login", Value: string(v), Path: "/"}})
		}
	}
	assertLoginRejected(t, b, hitCallback(b, cb), "failed")
}

func TestIDTokenWithWrongNonceOrAudienceIsRejected(t *testing.T) {
	for name, tamper := range map[string][2]string{
		"nonce":    {"attacker-nonce", ""},
		"audience": {"", "some-other-client"},
	} {
		t.Run(name, func(t *testing.T) {
			app := support.StartApp(t)
			app.IDP.TamperIDTokens(tamper[0], tamper[1])
			b := app.NewBrowser()
			assertLoginRejected(t, b, b.SignIn(ada, ""), "failed")
		})
	}
}

func TestIdentityDenyingAccessIsReportedDistinctly(t *testing.T) {
	app := support.StartApp(t)
	b := app.NewBrowser()
	// No user registered at the provider: it answers the authorize request with access_denied.
	start := b.Step(app.URL + "/auth/login")
	cb := callbackFor(t, app, location(t, start).String())
	assertLoginRejected(t, b, hitCallback(b, cb), "access_denied")
}

func TestDisabledAccountCannotSignIn(t *testing.T) {
	app := support.StartApp(t)
	b := app.NewBrowser()
	b.SignIn(ada, "")
	if _, err := app.Store.Pool.Exec(t.Context(), `update users set disabled_at = now()`); err != nil {
		t.Fatal(err)
	}
	b2 := app.NewBrowser()
	assertLoginRejected(t, b2, b2.SignIn(ada, ""), "access_denied")
	// The session that already existed stops working too: the lookup excludes
	// disabled accounts, so the browser is simply signed out.
	if r := b.Do("GET", "/api/v1/me", nil); r.Status != 401 {
		t.Fatalf("existing session of a disabled account: %d %s", r.Status, r.Body)
	}
}

func TestLoginRefreshesProfileWithoutErasingIt(t *testing.T) {
	app := support.StartApp(t)
	b := app.NewBrowser()
	b.SignIn(ada, "")
	// A later ID token without an email must not wipe the stored one.
	app.IDP.AddUser(fakeoidc.User{Sub: ada.Sub, Username: "ada2", Email: ""})
	app.NewBrowser().SignIn(fakeoidc.User{Sub: ada.Sub, Username: "ada2"}, "")
	var username, email string
	if err := app.Store.Pool.QueryRow(t.Context(), `select username, coalesce(email,'') from users where identity_sub = $1`, ada.Sub).Scan(&username, &email); err != nil {
		t.Fatal(err)
	}
	if username != "ada2" || email != "ada@example.test" {
		t.Fatalf("username=%q email=%q", username, email)
	}
}
