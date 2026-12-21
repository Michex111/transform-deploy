package edge_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"transform-deploy/control-plane/internal/edge"
	"transform-deploy/control-plane/internal/protection"
)

type protRig struct {
	*rig
	keys protection.Keys
	pol  *protection.Policy
	seen *http.Request
}

// newProtRig serves preview.example.org (protected by pol) and prod.example.org (production of the same service).
func newProtRig(t *testing.T, pol *protection.Policy) *protRig {
	t.Helper()
	pr := &protRig{pol: pol}
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		pr.seen = r.Clone(context.Background())
		_, _ = w.Write([]byte("service"))
	}))
	t.Cleanup(up.Close)
	key := make([]byte, 32)
	key[0] = 7
	pr.keys = protection.NewKeys(key)
	pol.Keys = pr.keys
	se := uuid.New()
	cfg := edge.NewEnvConfig(se, map[string]any{"protection": pol})
	preview := route("preview.example.org", up.Listener.Addr().String())
	preview.ServiceEnvID, preview.Env = se, cfg
	prod := route("prod.example.org", up.Listener.Addr().String())
	prod.ServiceEnvID, prod.Env, prod.IsDefault = se, cfg, true
	pr.rig = newRig(t, []edge.Route{preview, prod}, func(h *edge.Handler) { h.Protection = &edge.ProtectionStage{} })
	return pr
}

func (pr *protRig) send(method, path, cookie string, form url.Values) (*answer, string) {
	pr.t.Helper()
	var body io.Reader
	if form != nil {
		body = strings.NewReader(form.Encode())
	}
	req, _ := http.NewRequestWithContext(context.Background(), method, pr.front.URL+path, body)
	req.Host = "preview.example.org"
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	if cookie != "" {
		req.Header.Set("Cookie", cookie)
	}
	resp, err := (&http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}).Do(req)
	if err != nil {
		pr.t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(resp.Body)
	return &answer{resp.StatusCode, resp.Header}, string(b)
}

// cookies are the cookies an answer sets.
func (a *answer) cookies() []*http.Cookie { return (&http.Response{Header: a.Header}).Cookies() }

func protCookie(t *testing.T, resp *answer) string {
	t.Helper()
	for _, c := range resp.cookies() {
		if c.Name == protection.CookieName {
			if !c.HttpOnly || c.SameSite != http.SameSiteLaxMode || c.Path != "/" {
				t.Fatalf("cookie attributes: %+v", c)
			}
			return c.Name + "=" + c.Value
		}
	}
	t.Fatalf("no protection cookie in %v", resp.Header)
	return ""
}

func TestPasswordProtectionAsksOnceAndOnlyOffProduction(t *testing.T) {
	hash, _ := protection.HashPassword("open sesame")
	pr := newProtRig(t, &protection.Policy{Mode: protection.Password, PasswordHash: hash, PasswordTag: protection.Tag([]byte(hash))})
	if a, body := pr.do("prod.example.org", "GET", "/", nil); a.StatusCode != 200 || body != "service" {
		t.Fatalf("production was protected: %d %q", a.StatusCode, body)
	}
	pr.seen = nil
	resp, body := pr.send("GET", "/docs?page=2", "", nil)
	if resp.StatusCode != 401 || !strings.Contains(body, "Password required") || !strings.Contains(body, `value="/docs?page=2"`) ||
		resp.Header.Get("Cache-Control") != "no-store" || pr.seen != nil {
		t.Fatalf("%d %q", resp.StatusCode, body)
	}
	if resp, body := pr.send("POST", "/api", "", nil); resp.StatusCode != 401 || !strings.Contains(body, "protected") {
		t.Fatalf("an API call gets text, not a form: %d %q", resp.StatusCode, body)
	}
	resp, body = pr.send("POST", protection.PathPrefix, "", url.Values{"password": {"open says me"}, "back": {"/docs?page=2"}})
	if resp.StatusCode != 401 || !strings.Contains(body, "That password is not right.") {
		t.Fatalf("wrong password: %d %q", resp.StatusCode, body)
	}
	resp, _ = pr.send("POST", protection.PathPrefix, "", url.Values{"password": {"open sesame"}, "back": {"https://evil.example/"}})
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/" {
		t.Fatalf("right password: %d %v", resp.StatusCode, resp.Header)
	}
	cookie := protCookie(t, resp)
	resp, body = pr.send("GET", "/docs", cookie+"; theme=dark", nil)
	if resp.StatusCode != 200 || body != "service" {
		t.Fatalf("with the cookie: %d %q", resp.StatusCode, body)
	}
	if c := pr.seen.Header.Get("Cookie"); strings.Contains(c, protection.CookieName) || !strings.Contains(c, "theme=dark") {
		t.Fatalf("the service saw %q", c)
	}
	// A new password turns away everyone the old one let in.
	hash2, _ := protection.HashPassword("new secret!")
	pr.pol.PasswordHash, pr.pol.PasswordTag = hash2, protection.Tag([]byte(hash2))
	if resp, _ := pr.send("GET", "/docs", cookie, nil); resp.StatusCode != 401 {
		t.Fatalf("old cookie after a new password: %d", resp.StatusCode)
	}
	// Guesses are limited per client and hostname.
	var last *answer
	for range 11 {
		last, _ = pr.send("POST", protection.PathPrefix, "", url.Values{"password": {"guess"}})
	}
	if last.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("eleventh guess: %d", last.StatusCode)
	}
}

func TestMembersOnlySendsVisitorsToSignInAndBack(t *testing.T) {
	org := uuid.New()
	pr := newProtRig(t, &protection.Policy{Mode: protection.Members, OrgID: org, APIOrigin: "https://app.example.com"})
	resp, _ := pr.send("GET", "/report?x=1", "", nil)
	loc, _ := url.Parse(resp.Header.Get("Location"))
	if resp.StatusCode != 302 || loc.Host != "app.example.com" || loc.Path != protection.AuthorizePath || loc.Query().Get("host") != "preview.example.org" {
		t.Fatalf("%d %v", resp.StatusCode, loc)
	}
	c, err := pr.keys.Verify(protection.PurposeRequest, loc.Query().Get("req"), "preview.example.org", time.Now())
	if err != nil || c.OrgID != org || c.Back != "/report?x=1" || c.Scheme != "http" {
		t.Fatalf("%v %+v", err, c)
	}
	// The control plane vouches for a member.
	tok, _ := pr.keys.Sign(protection.PurposeCallback, protection.Claims{Host: "preview.example.org", Expires: time.Now().Add(time.Minute).Unix(), User: uuid.New(), Back: c.Back})
	resp, _ = pr.send("GET", protection.CallbackPath+"?token="+url.QueryEscape(tok), "", nil)
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/report?x=1" {
		t.Fatalf("callback: %d %v", resp.StatusCode, resp.Header)
	}
	if resp, body := pr.send("GET", "/report", protCookie(t, resp), nil); resp.StatusCode != 200 || body != "service" {
		t.Fatalf("member: %d %q", resp.StatusCode, body)
	}
	// A token for another host, or a forged one, is refused.
	other, _ := pr.keys.Sign(protection.PurposeCallback, protection.Claims{Host: "other.example.org", Expires: time.Now().Add(time.Minute).Unix(), User: uuid.New()})
	for _, bad := range []string{other, "forged.token"} {
		if resp, _ := pr.send("GET", protection.CallbackPath+"?token="+url.QueryEscape(bad), "", nil); resp.StatusCode != 400 || len(resp.cookies()) != 0 {
			t.Fatalf("bad callback: %d", resp.StatusCode)
		}
	}
	// Without the control plane's address no one can sign in.
	pr.pol.APIOrigin = ""
	if resp, _ := pr.send("GET", "/", "", nil); resp.StatusCode != 503 {
		t.Fatalf("no origin: %d", resp.StatusCode)
	}
}

func TestShareableLinksLetOnePersonInUntilRevoked(t *testing.T) {
	pr := newProtRig(t, &protection.Policy{Mode: protection.Members, Links: true, LinkTag: "k1", APIOrigin: "https://app.example.com"})
	link, _ := pr.keys.Sign(protection.PurposeLink, protection.Claims{Host: "preview.example.org", Expires: time.Now().Add(time.Hour).Unix(), Mode: "link", Tag: "k1"})
	resp, _ := pr.send("GET", "/page?a=b&"+protection.LinkParam+"="+url.QueryEscape(link), "", nil)
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/page?a=b" {
		t.Fatalf("%d %v", resp.StatusCode, resp.Header)
	}
	cookie := protCookie(t, resp)
	if resp, _ := pr.send("GET", "/page", cookie, nil); resp.StatusCode != 200 {
		t.Fatalf("with the link's cookie: %d", resp.StatusCode)
	}
	pr.pol.Links = false
	if resp, _ := pr.send("GET", "/page", cookie, nil); resp.StatusCode != 302 {
		t.Fatalf("links turned off, the cookie should no longer work: %d", resp.StatusCode)
	}
	if resp, body := pr.send("GET", "/?"+protection.LinkParam+"="+url.QueryEscape(link), "", nil); resp.StatusCode != 403 || !strings.Contains(body, "no longer works") {
		t.Fatalf("revoked link: %d", resp.StatusCode)
	}
}
