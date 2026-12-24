package edge_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"transform-deploy/control-plane/internal/edge"
	"transform-deploy/control-plane/internal/firewall"
	"transform-deploy/control-plane/internal/protection"
	"transform-deploy/control-plane/internal/rules"
)

type fwRig struct {
	*rig
	pol     *edge.FirewallPolicy
	mu      sync.Mutex
	reports []edge.PersistentReport
}

func newFwRig(t *testing.T, cfg firewall.Config, mod func(*edge.Handler)) *fwRig {
	t.Helper()
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("service")) }))
	t.Cleanup(up.Close)
	eng, err := firewall.Compile(cfg)
	if err != nil {
		t.Fatal(err)
	}
	key := make([]byte, 32)
	key[1] = 9
	fr := &fwRig{pol: &edge.FirewallPolicy{Engine: eng, Keys: protection.NewKeys(key)}}
	rt := route("app.example.org", up.Listener.Addr().String())
	rt.Env = edge.NewEnvConfig(rt.ServiceEnvID, map[string]any{"firewall": fr.pol})
	fr.rig = newRig(t, []edge.Route{rt}, func(h *edge.Handler) {
		h.Reserved = &edge.ChallengeStage{}
		h.Firewall = &edge.FirewallStage{Report: func(r edge.PersistentReport) {
			fr.mu.Lock()
			fr.reports = append(fr.reports, r)
			fr.mu.Unlock()
		}}
		if mod != nil {
			mod(h)
		}
	})
	return fr
}

func (fr *fwRig) req(method, path string, hdr map[string]string, form url.Values) (*answer, string) {
	fr.t.Helper()
	var body io.Reader
	if form != nil {
		body = strings.NewReader(form.Encode())
	}
	req, _ := http.NewRequestWithContext(context.Background(), method, fr.front.URL+path, body)
	req.Host = "app.example.org"
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	resp, err := (&http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}).Do(req)
	if err != nil {
		fr.t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(resp.Body)
	return &answer{resp.StatusCode, resp.Header}, string(b)
}

func fwRule(id, name, action string, params map[string]string, attr, op, value string) firewall.Rule {
	return firewall.Rule{ID: id, Name: name, Enabled: true, Action: firewall.Action{Action: action, Params: params},
		Conditions: rules.Groups{{{ID: "c", Attr: attr, Op: op, Value: value}}}}
}

func TestTheFirewallDeniesRedirectsAndRateLimits(t *testing.T) {
	cfg := firewall.Empty()
	cfg.Rules = []firewall.Rule{
		fwRule("old", "Old docs", "redirect", map[string]string{"location": "/v2/:path", "status": "308"}, "path", "starts", "/docs"),
		fwRule("rl", "Login limit", "ratelimit", map[string]string{"requests": "3", "window": "60", "key": "ip", "then": "deny", "persist": "10"}, "path", "eq", "/login"),
		fwRule("ua", "No scrapers", "deny", nil, "ua", "contains", "scraper"),
	}
	fr := newFwRig(t, cfg, nil)
	if a, body := fr.req("GET", "/", map[string]string{"User-Agent": "my scraper"}, nil); a.StatusCode != 403 || !strings.Contains(body, "blocked by the site&#39;s firewall") {
		t.Fatalf("deny: %d %q", a.StatusCode, body)
	}
	if a, _ := fr.req("GET", "/docs/intro", nil, nil); a.StatusCode != 308 || a.Header.Get("Location") != "/v2/docs/intro" {
		t.Fatalf("redirect: %d %v", a.StatusCode, a.Header)
	}
	for i := range 3 {
		if a, body := fr.req("POST", "/login", nil, nil); a.StatusCode != 200 || body != "service" {
			t.Fatalf("login %d: %d", i, a.StatusCode)
		}
	}
	if a, _ := fr.req("POST", "/login", nil, nil); a.StatusCode != 429 || a.Header.Get("Retry-After") == "" {
		t.Fatalf("fourth login: %d", a.StatusCode)
	}
	// The limit persists: the client is kept out of every path, and the control plane is told once.
	if a, _ := fr.req("GET", "/", nil, nil); a.StatusCode != 403 {
		t.Fatalf("kept out: %d", a.StatusCode)
	}
	_, _ = fr.req("POST", "/login", nil, nil)
	fr.mu.Lock()
	defer fr.mu.Unlock()
	if len(fr.reports) != 1 || fr.reports[0].RuleID != "rl" || fr.reports[0].RuleName != "Login limit" || fr.reports[0].IP != "127.0.0.1" ||
		fr.reports[0].End.Sub(fr.reports[0].Start) != 10*time.Minute {
		t.Fatalf("%+v", fr.reports)
	}
	// What decided is what the request log keeps.
	firewalled := 0
	for _, l := range fr.logs.lines() {
		if l["kind"] == "firewall" {
			firewalled++
		}
	}
	if firewalled < 3 {
		t.Fatalf("%d requests logged as the firewall's", firewalled)
	}
}

func TestASystemBypassSkipsTheClientLimit(t *testing.T) {
	cfg := firewall.Empty()
	cfg.Bypasses = []firewall.IPEntry{{ID: "b", IP: "127.0.0.0/8", Host: "*"}}
	fr := newFwRig(t, cfg, func(h *edge.Handler) { h.Limits = &edge.Limits{ClientPerSec: 1} })
	for i := range 5 {
		if a, _ := fr.req("GET", "/", nil, nil); a.StatusCode != 200 {
			t.Fatalf("request %d: %d", i, a.StatusCode)
		}
	}
	fr.pol.Engine, _ = firewall.Compile(firewall.Empty())
	limited := false
	for range 5 {
		if a, _ := fr.req("GET", "/", nil, nil); a.StatusCode == 429 {
			limited = true
		}
	}
	if !limited {
		t.Fatal("without the bypass the client limit applies")
	}
}

// A challenged visitor gets a page whose script finds the proof of work; posting it sets a cookie that lets the same
// client through. The script is run as a browser would run it.
func TestAttackModeChallengesUntilTheBrowserCheckIsSolved(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is needed to run the browser check's script")
	}
	fr := newFwRig(t, firewall.Empty(), nil)
	fr.pol.Attack = true
	a, page := fr.req("GET", "/account?tab=1", nil, nil)
	if a.StatusCode != 403 || !strings.Contains(page, "Checking your browser") || !strings.Contains(a.Header.Get("Content-Security-Policy"), "script-src 'nonce-") {
		t.Fatalf("%d %q", a.StatusCode, page)
	}
	field := func(name string) string {
		m := regexp.MustCompile(`name="` + name + `" value="([^"]*)"`).FindStringSubmatch(page)
		if m == nil {
			t.Fatalf("no %s in %s", name, page)
		}
		return strings.ReplaceAll(m[1], "&#43;", "+")
	}
	script := regexp.MustCompile(`(?s)<script nonce="[^"]+">(.*)</script>`).FindStringSubmatch(page)[1]
	stub := `var answer;var form={token:{value:` + jsString(field("token")) + `},answer:{set value(v){answer=v}},submit:function(){console.log(answer)}};` +
		`var document={getElementById:function(){return form}};var setTimeout=function(f){f()};`
	file := filepath.Join(t.TempDir(), "check.js")
	if err := os.WriteFile(file, []byte(stub+script), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := exec.CommandContext(context.Background(), node, file).CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	answerText := strings.TrimSpace(string(out))
	bad, _ := fr.req("POST", "/_transform/challenge", nil, url.Values{"token": {field("token")}, "answer": {"x" + answerText}, "back": {field("back")}})
	if bad.StatusCode != 403 {
		t.Fatalf("a wrong answer passed: %d", bad.StatusCode)
	}
	ok, _ := fr.req("POST", "/_transform/challenge", nil, url.Values{"token": {field("token")}, "answer": {answerText}, "back": {field("back")}})
	if ok.StatusCode != http.StatusSeeOther || ok.Header.Get("Location") != "/account?tab=1" {
		t.Fatalf("answer %q: %d %v", answerText, ok.StatusCode, ok.Header)
	}
	var cookie string
	for _, c := range (&http.Response{Header: ok.Header}).Cookies() {
		cookie = c.Name + "=" + c.Value
	}
	if a, body := fr.req("GET", "/account", map[string]string{"Cookie": cookie}, nil); a.StatusCode != 200 || body != "service" {
		t.Fatalf("with the cookie: %d %q", a.StatusCode, body)
	}
	if a, _ := fr.req("GET", "/account", nil, nil); a.StatusCode != 403 {
		t.Fatalf("without it: %d", a.StatusCode)
	}
}

func jsString(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`
}
