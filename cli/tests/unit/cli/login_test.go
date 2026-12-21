package cli_test

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"transform-deploy/cli/tests/support"
)

func meHandler(cp *support.ControlPlane) {
	cp.JSON("GET /api/v1/me", 200, map[string]any{
		"user":              map[string]any{"id": "u1", "username": "alice", "email": "alice@example.test", "display_name": "Alice"},
		"orgs":              []any{map[string]any{"org": map[string]any{"id": "o1", "slug": "acme", "name": "Acme"}, "role": "owner"}},
		"auth_method":       "jwt",
		"is_platform_admin": false,
	})
}

func readCreds(t *testing.T, r *support.Rig) map[string]any {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(r.Config, "credentials.json"))
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func TestLoginWithABrowserUsesPKCEAndKeepsTheTokensPrivate(t *testing.T) {
	idp := support.NewIdP(t)
	cp := support.NewControlPlane(t, idp)
	meHandler(cp)
	r := support.NewRig(t)
	r.Browser(support.Follow)

	code, out, errOut := r.Run("login", "--server", cp.URL)
	if code != 0 {
		t.Fatalf("%d\n%s\n%s", code, out, errOut)
	}
	mustContain(t, "output", out, "Signed in to "+cp.URL+" as alice (alice@example.test)")
	mustContain(t, "progress", errOut, "Opening your browser", "/oauth/authorize")
	mustNotContain(t, "output", out+errOut, "access-", "refresh-", "code-")

	if len(idp.Authorized) != 1 {
		t.Fatalf("%d authorization requests", len(idp.Authorized))
	}
	q := idp.Authorized[0]
	if q.Get("code_challenge_method") != "S256" || q.Get("response_type") != "code" || q.Get("resource") != "transform-cp" ||
		!strings.Contains(q.Get("scope"), "offline_access") || !strings.HasPrefix(q.Get("redirect_uri"), "http://127.0.0.1:") ||
		len(q.Get("state")) < 20 || len(q.Get("code_challenge")) < 40 {
		t.Fatalf("%v", q)
	}
	if len(idp.Tokens) != 1 || idp.Tokens[0].Get("code_verifier") == "" || idp.Tokens[0].Get("resource") != "transform-cp" {
		t.Fatalf("%v", idp.Tokens)
	}
	// What the server saw was the access token.
	if got := cp.Requests("GET", "/api/v1/me"); len(got) != 1 || !strings.HasPrefix(got[0].Auth, "Bearer access-") {
		t.Fatalf("%v", got)
	}

	// The file is private to the user.
	st, err := os.Stat(filepath.Join(r.Config, "credentials.json"))
	if err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("%v %v", st, err)
	}
	if st, _ := os.Stat(r.Config); st.Mode().Perm() != 0o700 && st.Mode().Perm() != 0o755 { // the temp dir exists already
		t.Logf("config dir mode %v", st.Mode().Perm())
	}
	c := readCreds(t, r)
	if c["default"] != cp.URL {
		t.Fatalf("%v", c)
	}

	// A second login reuses the registration instead of registering again.
	r.Browser(support.Follow)
	if code, _, e := r.Run("login", "--server", cp.URL); code != 0 {
		t.Fatalf("%d %s", code, e)
	}
	if idp.Registered != 1 {
		t.Fatalf("registered %d times", idp.Registered)
	}
}

func TestLoginRefusesWhatItShouldNotTrust(t *testing.T) {
	r := support.NewRig(t)
	// Plain http to a remote machine would send the sign-in in the clear.
	code, _, errOut := r.Run("login", "--server", "http://deploy.example.com")
	if code != 1 || !strings.Contains(errOut, "unencrypted") {
		t.Fatalf("%d %s", code, errOut)
	}
	for _, bad := range []string{"https://user:pw@example.com", "https://example.com/path", "ftp://example.com", "https://example.com?x=1"} {
		if code, _, errOut := r.Run("login", "--server", bad); code != 1 || errOut == "" {
			t.Errorf("%s: %d %s", bad, code, errOut)
		}
	}
	if code, _, _ := r.Run("login"); code != 2 {
		t.Errorf("no server: %d", code)
	}
	// An identity provider over plain http on another machine is refused, even if the control plane names it.
	cp := support.NewControlPlane(t, nil)
	cp.JSON("GET /api/v1/cli/config", 200, map[string]any{"issuer": "http://idp.example.com", "audience": "x", "scope": "openid"})
	if code, _, errOut := r.Run("login", "--server", cp.URL); code != 1 || !strings.Contains(errOut, "not acceptable") {
		t.Fatalf("%d %s", code, errOut)
	}
	// A server that is not a control plane.
	other := support.NewControlPlane(t, nil)
	if code, _, errOut := r.Run("login", "--server", other.URL); code != 1 || !strings.Contains(errOut, "is it a transform control plane") {
		t.Fatalf("%d %s", code, errOut)
	}
}

func TestALoginThatTheBrowserDeniesOrNeverAnswersFails(t *testing.T) {
	idp := support.NewIdP(t)
	cp := support.NewControlPlane(t, idp)
	meHandler(cp)
	r := support.NewRig(t)

	idp.Deny = true
	r.Browser(support.Follow)
	code, _, errOut := r.Run("login", "--server", cp.URL)
	if code != 1 || !strings.Contains(errOut, "refused the sign-in (access_denied)") {
		t.Fatalf("%d %s", code, errOut)
	}
	if _, err := os.Stat(filepath.Join(r.Config, "credentials.json")); err == nil {
		if c := readCreds(t, r); c["servers"] != nil {
			t.Fatalf("a denied login was saved: %v", c)
		}
	}

	idp.Deny = false
	r.Env.LoginTimeout = 150 * time.Millisecond
	r.Browser(func(string) {}) // the user never comes back
	code, _, errOut = r.Run("login", "--server", cp.URL)
	if code != 1 || !strings.Contains(errOut, "timed out") {
		t.Fatalf("%d %s", code, errOut)
	}
}

func TestOnlyTheCommandsOwnStateIsAcceptedOnTheLoopbackAddress(t *testing.T) {
	idp := support.NewIdP(t)
	cp := support.NewControlPlane(t, idp)
	meHandler(cp)
	r := support.NewRig(t)
	r.Browser(func(u string) {
		// Somebody else's callback (a wrong state) must not finish the login, and must not break it either.
		resp, err := http.Get(redirectOf(t, u) + "?code=stolen&state=wrong") //nolint:noctx // test
		if err == nil {
			if resp.StatusCode != http.StatusBadRequest {
				t.Errorf("a wrong state got %d", resp.StatusCode)
			}
			_ = resp.Body.Close()
		}
		support.Follow(u)
	})
	if code, _, errOut := r.Run("login", "--server", cp.URL); code != 0 {
		t.Fatalf("%d %s", code, errOut)
	}
	for _, f := range idp.Tokens {
		if f.Get("code") == "stolen" {
			t.Fatal("a code with the wrong state was used")
		}
	}
}

func redirectOf(t *testing.T, authURL string) string {
	t.Helper()
	i := strings.Index(authURL, "redirect_uri=")
	if i < 0 {
		t.Fatal(authURL)
	}
	rest := authURL[i+len("redirect_uri="):]
	if j := strings.Index(rest, "&"); j >= 0 {
		rest = rest[:j]
	}
	return strings.ReplaceAll(strings.ReplaceAll(rest, "%3A", ":"), "%2F", "/")
}

func TestLoginWithATokenFromStandardInput(t *testing.T) {
	cp := support.NewControlPlane(t, nil)
	meHandler(cp)
	r := support.NewRig(t)
	r.Stdin("tr_secret-key\n")
	code, out, errOut := r.Run("login", "--server", cp.URL, "--with-token")
	if code != 0 {
		t.Fatalf("%d %s", code, errOut)
	}
	mustContain(t, "output", out, "as alice")
	mustNotContain(t, "output", out+errOut, "tr_secret-key")
	if got := cp.Requests("GET", "/api/v1/me"); len(got) != 1 || got[0].Auth != "Bearer tr_secret-key" {
		t.Fatalf("%v", got)
	}
	// A key the server rejects is not kept.
	cp2 := support.NewControlPlane(t, nil)
	cp2.Problem("GET /api/v1/me", 401, "unauthorized", "bad key")
	r.Stdin("nope\n")
	if code, _, e := r.Run("login", "--server", cp2.URL, "--with-token"); code != 1 || !strings.Contains(e, "did not accept") {
		t.Fatalf("%d %s", code, e)
	}
	if c := readCreds(t, r); c["servers"].(map[string]any)[cp2.URL] != nil {
		t.Fatal("a rejected key was saved")
	}
	r.Stdin("")
	if code, _, _ := r.Run("login", "--server", cp.URL, "--with-token"); code != 1 {
		t.Fatalf("empty input: %d", code)
	}
}

func TestAnExpiredAccessTokenIsRefreshedOnceAndTheNewOneIsKept(t *testing.T) {
	idp := support.NewIdP(t)
	cp := support.NewControlPlane(t, idp)
	meHandler(cp)
	r := support.NewRig(t)
	idp.ExpiresIn = 60
	r.Browser(support.Follow)
	if code, _, e := r.Run("login", "--server", cp.URL); code != 0 {
		t.Fatalf("%d %s", code, e)
	}
	first := cp.Requests("GET", "/api/v1/me")[0].Auth

	// Within its lifetime the token is used as it is.
	if code, _, e := r.Run("whoami"); code != 0 {
		t.Fatalf("%d %s", code, e)
	}
	if n := len(idp.Tokens); n != 1 {
		t.Fatalf("%d token requests", n)
	}
	// Past it, one refresh happens and the rotated refresh token replaces the old one.
	r.Now = r.Now.Add(2 * time.Hour)
	code, out, e := r.Run("whoami")
	if code != 0 || !strings.Contains(out, "alice") {
		t.Fatalf("%d %s %s", code, out, e)
	}
	if n := len(idp.Tokens); n != 2 || idp.Tokens[1].Get("grant_type") != "refresh_token" || idp.Tokens[1].Get("resource") != "transform-cp" {
		t.Fatalf("%v", idp.Tokens)
	}
	last := cp.Seen[len(cp.Seen)-1].Auth
	if last == first {
		t.Fatal("the old token was used after it expired")
	}
	// The new one is remembered: another run does not refresh again.
	r.Now = r.Now.Add(time.Second)
	idp.ExpiresIn = 3600
	if code, _, _ := r.Run("whoami"); code != 0 || len(idp.Tokens) != 2 {
		t.Fatalf("%d, %d token requests", code, len(idp.Tokens))
	}
}

func TestARefusedRefreshTellsTheUserToSignInAgain(t *testing.T) {
	idp := support.NewIdP(t)
	cp := support.NewControlPlane(t, idp)
	meHandler(cp)
	r := support.NewRig(t)
	idp.ExpiresIn = 60
	r.Browser(support.Follow)
	if code, _, e := r.Run("login", "--server", cp.URL); code != 0 {
		t.Fatalf("%d %s", code, e)
	}
	idp.RefuseRefresh = true
	r.Now = r.Now.Add(time.Hour)
	code, _, errOut := r.Run("whoami")
	if code != 1 || !strings.Contains(errOut, "has expired; run: transform login --server "+cp.URL) {
		t.Fatalf("%d %s", code, errOut)
	}
}

func TestTheServerRefusingAFreshTokenTriggersOneRefreshAndRetry(t *testing.T) {
	idp := support.NewIdP(t)
	cp := support.NewControlPlane(t, idp)
	r := support.NewRig(t)
	calls := 0
	cp.Mux.HandleFunc("GET /api/v1/me", func(w http.ResponseWriter, req *http.Request) {
		calls++
		if calls == 2 { // the token looked valid to us but the server (key rotation, revoked grant) refused it
			w.Header().Set("Content-Type", "application/problem+json")
			w.WriteHeader(401)
			_, _ = w.Write([]byte(`{"title":"Unauthorized","status":401}`))
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"user": map[string]any{"username": "alice"}, "orgs": []any{}})
	})
	r.Browser(support.Follow)
	if code, _, e := r.Run("login", "--server", cp.URL); code != 0 {
		t.Fatalf("%d %s", code, e)
	}
	if code, out, e := r.Run("whoami"); code != 0 {
		t.Fatalf("%d %s %s", code, out, e)
	}
	if calls != 3 || len(idp.Tokens) != 2 {
		t.Fatalf("%d calls, %d token requests", calls, len(idp.Tokens))
	}
}

func TestLogoutRevokesAndForgets(t *testing.T) {
	idp := support.NewIdP(t)
	cp := support.NewControlPlane(t, idp)
	meHandler(cp)
	r := support.NewRig(t)
	r.Browser(support.Follow)
	if code, _, e := r.Run("login", "--server", cp.URL); code != 0 {
		t.Fatalf("%d %s", code, e)
	}
	code, out, _ := r.Run("logout")
	if code != 0 || !strings.Contains(out, "Signed out of "+cp.URL) {
		t.Fatalf("%d %s", code, out)
	}
	if len(idp.Revoked) != 1 || !strings.HasPrefix(idp.Revoked[0], "refresh-") {
		t.Fatalf("%v", idp.Revoked)
	}
	if code, _, e := r.Run("whoami", "--server", cp.URL); code != 1 || !strings.Contains(e, "not signed in") {
		t.Fatalf("%d %s", code, e)
	}
	if code, out, _ := r.Run("logout"); code != 0 || !strings.Contains(out, "not signed in") {
		t.Fatalf("%d %s", code, out)
	}
}

func TestATokenInTheEnvironmentNeedsNoLogin(t *testing.T) {
	cp := support.NewControlPlane(t, nil)
	meHandler(cp)
	r := support.NewRig(t)
	r.Vars["TRANSFORM_TOKEN"] = "tr_from-ci"
	r.Vars["TRANSFORM_SERVER"] = cp.URL
	code, out, e := r.Run("whoami", "--json")
	if code != 0 {
		t.Fatalf("%d %s", code, e)
	}
	var me map[string]any
	if err := json.Unmarshal([]byte(out), &me); err != nil || me["auth_method"] != "jwt" {
		t.Fatalf("%v %s", err, out)
	}
	if got := cp.Requests("GET", "/api/v1/me"); got[0].Auth != "Bearer tr_from-ci" {
		t.Fatalf("%v", got)
	}
	if _, err := os.Stat(filepath.Join(r.Config, "credentials.json")); err == nil {
		t.Fatal("a token from the environment was written to disk")
	}
}

// The dashboard tells people to run `transform login --token`: it reads a personal access token like --with-token, and
// --token=VALUE takes it from the command line.
func TestLoginWithAPersonalAccessTokenTheWayTheDashboardSays(t *testing.T) {
	cp := support.NewControlPlane(t, nil)
	meHandler(cp)
	r := support.NewRig(t)
	pat := "trf_pat_" + strings.Repeat("A", 32)
	r.Stdin(pat + "\n")
	if code, out, e := r.Run("login", "--server", cp.URL, "--token"); code != 0 || !strings.Contains(out, "as alice") {
		t.Fatalf("%d %s %s", code, out, e)
	}
	if code, _, e := r.Run("login", "--server", cp.URL, "--token="+pat); code != 0 {
		t.Fatalf("%d %s", code, e)
	}
	got := cp.Requests("GET", "/api/v1/me")
	if len(got) != 2 || got[0].Auth != "Bearer "+pat || got[1].Auth != "Bearer "+pat {
		t.Fatalf("%v", got)
	}
}
