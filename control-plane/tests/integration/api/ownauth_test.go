package api_test

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"transform-deploy/control-plane/tests/support"
	"transform-deploy/control-plane/tests/support/fakeoidc"
)

// The dashboard's own sign-in, sign-up and password pages: /api/v1/auth/*.

const ownPassword = "correct-horse-battery"

var grace = fakeoidc.Account{Sub: "sub-grace", Username: "grace", Email: "grace@example.test", Password: ownPassword,
	DisplayName: "Grace Hopper", Verified: true}

func ownApp(t *testing.T, opts ...support.AppOption) *support.App {
	t.Helper()
	app := support.StartApp(t, append([]support.AppOption{support.WithEnv("CP_HOSTED_LOGIN", "false")}, opts...)...)
	app.IDP.AddAccount(grace)
	return app
}

func login(b *support.Browser, name, password string, headers ...string) *support.Reply {
	return b.Do("POST", "/api/v1/auth/login", map[string]any{"login": name, "password": password}, headers...)
}

func TestOwnSignInStartsASession(t *testing.T) {
	app := ownApp(t)
	for _, name := range []string{"grace", "grace@example.test"} {
		b := app.NewBrowser()
		r := login(b, name, ownPassword)
		if r.Status != 204 {
			t.Fatalf("sign in as %s: %d %s", name, r.Status, r.Body)
		}
		cookie := r.Header.Get("Set-Cookie")
		if !strings.Contains(cookie, "HttpOnly") || !strings.Contains(cookie, "SameSite=Lax") {
			t.Errorf("session cookie: %q", cookie)
		}
		var me struct {
			Username    string `json:"username"`
			DisplayName string `json:"display_name"`
			CSRF        string `json:"csrf_token"`
		}
		got := b.Do("GET", "/api/v1/me", nil)
		if got.Status != 200 {
			t.Fatalf("/me: %d %s", got.Status, got.Body)
		}
		got.JSON(&me)
		if !strings.Contains(got.Body, "Grace Hopper") || me.CSRF == "" {
			t.Errorf("/me: %s", got.Body)
		}
	}
	if logs := app.Logs.String(); strings.Contains(logs, ownPassword) {
		t.Error("the password reached the logs")
	}
}

// The dashboard can be opened under another name than CP_PUBLIC_URL (localhost for 127.0.0.1, a forwarded
// port). The browser then says the request is same-origin, and both signing in and later changes work.
func TestOwnSignInUnderAnotherAddress(t *testing.T) {
	app := ownApp(t)
	b := app.NewBrowser()
	other := []string{"Origin", "http://localhost:8081", "Sec-Fetch-Site", "same-origin"}
	if r := login(b, "grace", ownPassword, other...); r.Status != 204 {
		t.Fatalf("sign in: %d %s", r.Status, r.Body)
	}
	b.LoadCSRF()
	if r := b.Do("DELETE", "/api/v1/session", nil, append([]string{"X-CSRF-Token", b.CSRF}, other...)...); r.Status != 204 {
		t.Fatalf("sign out: %d %s", r.Status, r.Body)
	}
	// Without the browser's word for it, an unknown origin is still refused.
	if r := login(b, "grace", ownPassword, "Origin", "http://localhost:8081"); r.Status != 403 || r.Code() != "csrf_origin" {
		t.Errorf("no Sec-Fetch-Site: %d %s", r.Status, r.Body)
	}
}

func TestOwnSignInRefusals(t *testing.T) {
	app := ownApp(t)
	app.IDP.AddAccount(fakeoidc.Account{Sub: "sub-off", Username: "off", Email: "off@example.test", Password: ownPassword, Inactive: true})
	b := app.NewBrowser()

	wrong := login(b, "grace", "not-the-password-9")
	nobody := login(b, "nobody", "not-the-password-9")
	if wrong.Status != 403 || wrong.Code() != "bad_credentials" || nobody.Status != 403 || nobody.Code() != "bad_credentials" {
		t.Fatalf("wrong password %d %s, unknown name %d %s", wrong.Status, wrong.Body, nobody.Status, nobody.Body)
	}
	if r := login(b, "off", ownPassword); r.Status != 403 || r.Code() != "account_disabled" {
		t.Errorf("inactive: %d %s", r.Status, r.Body)
	}
	// Another site cannot sign a visitor in.
	for _, h := range [][]string{{"Origin", "https://evil.example"}, {"Sec-Fetch-Site", "cross-site"}, {"Sec-Fetch-Site", "same-site"}} {
		if r := login(b, "grace", ownPassword, h...); r.Status != 403 || r.Code() != "csrf_origin" {
			t.Errorf("%v: %d %s", h, r.Status, r.Body)
		}
	}
	// A form, the only thing another site can post without asking, is not accepted.
	form := url.Values{"login": {"grace"}, "password": {ownPassword}}.Encode()
	if r := b.Do("POST", "/api/v1/auth/login", form, "Content-Type", "application/x-www-form-urlencoded"); r.Status != 400 {
		t.Errorf("form post: %d %s", r.Status, r.Body)
	}
	// An over-long password is refused without being repeated back or logged.
	long := strings.Repeat("Zq7", 60)
	if r := login(b, "grace", long); r.Status != 400 || strings.Contains(r.Body, long) {
		t.Errorf("long password: %d %s", r.Status, r.Body)
	}
	if r := b.Do("GET", "/api/v1/me", nil); r.Status != 401 {
		t.Errorf("a refused sign-in left a session: %d", r.Status)
	}
	app.IDP.AccountsDown(http.StatusBadGateway)
	if r := login(b, "grace", ownPassword); r.Status != 503 {
		t.Errorf("identity down: %d %s", r.Status, r.Body)
	}
	app.IDP.AccountsDown(http.StatusTooManyRequests)
	if r := login(b, "grace", ownPassword); r.Status != 429 {
		t.Errorf("identity limiting: %d %s", r.Status, r.Body)
	}
	for _, secret := range []string{ownPassword, "not-the-password-9", long} {
		if strings.Contains(app.Logs.String(), secret) {
			t.Error("a password reached the logs")
		}
	}
}

func TestOwnSignUpVerifyAndReset(t *testing.T) {
	app := ownApp(t)
	app.IDP.RequireEmailVerification()
	b := app.NewBrowser()

	sign := map[string]any{"username": "linus", "email": "linus@example.test", "password": ownPassword, "first_name": "Linus"}
	r := b.Do("POST", "/api/v1/auth/register", sign)
	if r.Status != 201 || !strings.Contains(r.Body, `"email_verified":false`) {
		t.Fatalf("register: %d %s", r.Status, r.Body)
	}
	if r := b.Do("POST", "/api/v1/auth/register", sign); r.Status != 409 || r.Code() != "account_taken" {
		t.Errorf("register twice: %d %s", r.Status, r.Body)
	}
	short := map[string]any{"username": "ken", "email": "ken@example.test", "password": "short"}
	if r := b.Do("POST", "/api/v1/auth/register", short); r.Status != 422 || !strings.Contains(r.Body, `"field":"password"`) {
		t.Errorf("short password: %d %s", r.Status, r.Body)
	}
	if r := login(b, "linus", ownPassword); r.Status != 403 || r.Code() != "email_not_verified" {
		t.Errorf("unverified: %d %s", r.Status, r.Body)
	}
	if r := b.Do("POST", "/api/v1/auth/resend-verification", map[string]any{"email": "linus@example.test"}); r.Status != 202 {
		t.Errorf("resend: %d %s", r.Status, r.Body)
	}
	mails := app.IDP.Mails()
	if len(mails) != 2 || mails[0].App != "deploy" || mails[1].App != "deploy" {
		t.Fatalf("mails: %+v", mails)
	}
	verify := map[string]any{"token": mails[1].Token}
	if r := b.Do("POST", "/api/v1/auth/verify-email", verify); r.Status != 200 || !strings.Contains(r.Body, "linus") {
		t.Fatalf("verify: %d %s", r.Status, r.Body)
	}
	if r := b.Do("POST", "/api/v1/auth/verify-email", verify); r.Status != 400 || r.Code() != "bad_link" {
		t.Errorf("a spent link: %d %s", r.Status, r.Body)
	}
	if r := login(b, "linus", ownPassword); r.Status != 204 {
		t.Fatalf("after verifying: %d %s", r.Status, r.Body)
	}

	// The answer is the same whether or not there is an account.
	for _, email := range []string{"linus@example.test", "nobody@example.test"} {
		if r := b.Do("POST", "/api/v1/auth/forgot-password", map[string]any{"email": email}); r.Status != 202 || r.Body != "" {
			t.Errorf("forgot %s: %d %s", email, r.Status, r.Body)
		}
	}
	mails = app.IDP.Mails()
	reset := mails[len(mails)-1]
	if reset.Kind != "reset" || reset.To != "linus@example.test" || reset.App != "deploy" {
		t.Fatalf("reset mail: %+v", reset)
	}
	const changed = "a-different-passphrase"
	if r := b.Do("POST", "/api/v1/auth/reset-password", map[string]any{"token": reset.Token, "password": changed}); r.Status != 200 {
		t.Fatalf("reset: %d %s", r.Status, r.Body)
	}
	if r := login(app.NewBrowser(), "linus", changed); r.Status != 204 {
		t.Errorf("new password: %d %s", r.Status, r.Body)
	}
	for _, secret := range []string{ownPassword, changed, reset.Token} {
		if strings.Contains(app.Logs.String(), secret) {
			t.Error("a password or token reached the logs")
		}
	}
}

func TestOwnSignInIsRateLimitedByAddressAndByAccount(t *testing.T) {
	trusted := support.WithEnv("CP_TRUSTED_PROXIES", "127.0.0.1/32")
	app := ownApp(t, append(slow("LOGIN", 3), trusted)...)
	b := app.NewBrowser()
	// Guesses at one account from many addresses.
	for i := range 3 {
		if r := login(b, "grace", "not-the-password-9", "X-Forwarded-For", "198.51.100."+strconv.Itoa(i+1)); r.Status != 403 {
			t.Fatalf("guess %d: %d %s", i, r.Status, r.Body)
		}
	}
	r := login(b, "GRACE", ownPassword, "X-Forwarded-For", "198.51.100.9")
	if r.Status != 429 || r.Header.Get("Retry-After") == "" {
		t.Fatalf("account bucket: %d %s", r.Status, r.Body)
	}
	// Guesses at many accounts from one address.
	for i := range 3 {
		login(b, "user"+strconv.Itoa(i), "not-the-password-9", "X-Forwarded-For", "203.0.113.5")
	}
	if r := login(b, "user9", "not-the-password-9", "X-Forwarded-For", "203.0.113.5"); r.Status != 429 {
		t.Fatalf("address bucket: %d %s", r.Status, r.Body)
	}
	if limited(t, app, "login") < 2 {
		t.Errorf("refusals counted: %v", limited(t, app, "login"))
	}
}

func TestSignInLinkLeadsToTheDashboardsOwnPage(t *testing.T) {
	app := ownApp(t)
	b := app.NewBrowser()
	for from, want := range map[string]string{
		"/auth/login": "/login",
		"/auth/login?return_to=%2Forgs%2Facme%3Ftab%3D1":   "/login?return_to=%2Forgs%2Facme%3Ftab%3D1",
		"/auth/login?return_to=https%3A%2F%2Fevil.example": "/login",
		"/auth/login?return_to=%2F%2Fevil.example":         "/login",
	} {
		r := b.Step(app.URL + from)
		if r.Status != 302 || r.Location == nil || r.Location.RequestURI() != want || r.Location.Host != app.Server.Listener.Addr().String() {
			t.Errorf("%s: %d %v", from, r.Status, r.Location)
		}
	}
}
