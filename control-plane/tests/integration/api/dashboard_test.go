package api_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"transform-deploy/control-plane/tests/support"
	"transform-deploy/control-plane/tests/support/fakeoidc"
)

// The built dashboard, served by this control plane, signed in as the owner of an organization with a project and a
// service: every page reachable from the organization, the project, the service and the account is opened in a real
// browser, and no request it makes is one the server does not know, refuses as malformed, or fails on. This server
// has no agent gateway, metrics store or GitHub, so what needs them answers 503 or 501 by design, which is logged. Needs
// the dashboard built (npm run build in web/), Node and Playwright; it is skipped without them.
func TestTheDashboardOpensEveryPageAgainstThisServer(t *testing.T) {
	dist, _ := filepath.Abs("../../../../web/dist")
	if _, err := os.Stat(filepath.Join(dist, "index.html")); err != nil {
		t.Skip("the dashboard is not built (npm run build in web/)")
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed")
	}
	if exec.CommandContext(context.Background(), node, "-e", "require('playwright')").Run() != nil { //nolint:gosec // a fixed program
		t.Skip("playwright is not installed")
	}
	w := newWorldWith(t, support.WithEnv("CP_WEB_DIR", dist), support.WithEnv("CP_RATE_API_PER_MIN", "0"), support.WithEnv("CP_RATE_HEAVY_PER_MIN", "0"),
		support.WithEnv("CP_BLOB_DIR", t.TempDir()))
	se := support.SeedServiceEnv(t, w.app, w.alphaProject, "api", "production")

	b := w.app.NewBrowser()
	b.SignIn(fakeoidc.User{Sub: w.owner.Sub, Username: w.owner.Name, Email: w.owner.Email}, "/")
	u := mustURL(t, w.app.URL)
	type cookie struct {
		Name  string `json:"name"`
		Value string `json:"value"`
	}
	var cookies []cookie
	for _, c := range b.Client.Jar.Cookies(u) {
		cookies = append(cookies, cookie{c.Name, c.Value})
	}
	if len(cookies) == 0 {
		t.Fatal("signing in set no cookie")
	}
	project := "/alpha/p/" + w.alphaProject.String()
	cfg := map[string]any{
		"base": w.app.URL, "cookies": cookies, "max": 300,
		"start":    []string{"/alpha", project, project + "/s/" + se.String(), "/account"},
		"prefixes": []string{"/alpha", "/account"},
	}
	raw, _ := json.Marshal(cfg)
	file := filepath.Join(t.TempDir(), "crawl.json")
	if err := os.WriteFile(file, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	script, _ := filepath.Abs("testdata/crawl.mjs")
	out, err := exec.CommandContext(context.Background(), node, script, file).Output() //nolint:gosec // this repository's script
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			t.Fatalf("crawl: %v\n%s", err, ee.Stderr)
		}
		t.Fatalf("crawl: %v", err)
	}
	var res struct {
		Visited  []string
		Problems []struct {
			Page, Method, Path, Body, Error string
			Status                          int
		}
	}
	if err := json.Unmarshal(out, &res); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	t.Logf("opened %d pages", len(res.Visited))
	if len(res.Visited) < 40 {
		t.Fatalf("only %d pages: %v", len(res.Visited), res.Visited)
	}
	var bad []string
	for _, p := range res.Problems {
		switch {
		case p.Error != "":
			bad = append(bad, p.Page+": "+p.Error)
		case p.Status == 503 && (p.Body == "" || strings.Contains(p.Body, `"code":"unavailable"`)),
			p.Status == 501 && strings.Contains(p.Body, "github_not_configured"):
			t.Logf("not configured here, on %s: %s %s → %d", p.Page, p.Method, p.Path, p.Status)
		case p.Status >= 500, p.Status == 405, p.Status == 400 && strings.Contains(p.Body, "invalid_request"),
			p.Status == 404 && !strings.Contains(p.Body, `"code"`):
			bad = append(bad, p.Page+": "+p.Method+" "+p.Path+" → "+p.Body)
		default:
			t.Logf("expected refusal on %s: %s %s → %d %s", p.Page, p.Method, p.Path, p.Status, oneLine(p.Body))
		}
	}
	if len(bad) > 0 {
		t.Fatalf("%d problems:\n%s", len(bad), strings.Join(bad, "\n"))
	}

	// A file uploaded on a store's page reaches the store whole: the dashboard sends the bytes themselves
	// (application/octet-stream, with the cookie session's CSRF token), larger than an ordinary API request may be.
	r := w.owner.Do("POST", "/api/v1/orgs/alpha/stores", map[string]any{"name": "files", "region": "default", "access": "private"})
	if r.Status != 201 {
		t.Fatalf("create a store: %d %s", r.Status, r.Body)
	}
	var st struct{ ID string }
	r.JSON(&st)
	const size = 2 << 20
	ucfg, _ := json.Marshal(map[string]any{"base": w.app.URL, "cookies": cookies, "page": "/alpha/stores/blob/" + st.ID, "name": "big.bin", "size": size})
	ufile := filepath.Join(t.TempDir(), "upload.json")
	if err := os.WriteFile(ufile, ucfg, 0o600); err != nil {
		t.Fatal(err)
	}
	uscript, _ := filepath.Abs("testdata/upload.mjs")
	uout, err := exec.CommandContext(context.Background(), node, uscript, ufile).Output() //nolint:gosec // this repository's script
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			t.Fatalf("upload: %v\n%s", err, ee.Stderr)
		}
		t.Fatalf("upload: %v", err)
	}
	var up struct {
		Status      int
		ContentType string
		Body        string
		Listed      *bool
	}
	if err := json.Unmarshal(uout, &up); err != nil {
		t.Fatalf("%v: %s", err, uout)
	}
	if up.Status != 201 || up.ContentType != "application/octet-stream" || (up.Listed != nil && !*up.Listed) {
		t.Fatalf("the dashboard's upload: %+v", up)
	}
	list := w.owner.Do("GET", "/api/v1/orgs/alpha/stores/"+st.ID+"/blobs?prefix=", nil)
	if !strings.Contains(list.Body, `"pathname":"big.bin"`) || !strings.Contains(list.Body, `"size":2097152`) || !strings.Contains(list.Body, `"content_type":"application/x-test"`) {
		t.Fatalf("what the store holds: %s", list.Body)
	}
}
