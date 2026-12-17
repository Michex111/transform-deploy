// Package support has what the command's tests share: an environment with a temporary home and
// repository, a fake identity provider and a fake control plane.
package support

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"transform-deploy/cli/internal/cli"
	coresupport "transform-deploy/core/tests/support"
)

// Rig is one command's world.
type Rig struct {
	T      *testing.T
	Env    *cli.Env
	Out    *bytes.Buffer
	Err    *bytes.Buffer
	Repo   *coresupport.Repo
	Config string
	Vars   map[string]string
	Now    time.Time
	// Opened collects the addresses the command asked the browser to open.
	Opened []string
}

// NewRig makes an environment whose home is empty and whose working directory is a git checkout whose
// origin is github.com/acme/shop.
func NewRig(t *testing.T) *Rig {
	t.Helper()
	repo := coresupport.NewMonorepo(t)
	repo.Git("remote", "add", "origin", "https://github.com/acme/shop.git")
	r := &Rig{T: t, Out: &bytes.Buffer{}, Err: &bytes.Buffer{}, Repo: repo, Config: t.TempDir(), Vars: map[string]string{}, Now: time.Now()}
	r.Vars["TRANSFORM_CONFIG_DIR"] = r.Config
	r.Env = &cli.Env{
		Stdout: r.Out, Stderr: r.Err, Stdin: strings.NewReader(""), Dir: repo.Dir,
		Getenv: func(k string) string { return r.Vars[k] }, HTTP: cli.NewHTTPClient(),
		Now: func() time.Time { return r.Now }, PollEvery: 5 * time.Millisecond, LoginTimeout: 10 * time.Second,
	}
	return r
}

// Run executes a command line and returns the exit code and what was printed.
func (r *Rig) Run(args ...string) (code int, out, errOut string) {
	r.T.Helper()
	r.Out.Reset()
	r.Err.Reset()
	code = r.Env.Run(args)
	return code, r.Out.String(), r.Err.String()
}

// Stdin sets what the next commands read from standard input.
func (r *Rig) Stdin(s string) { r.Env.Stdin = strings.NewReader(s) }

// Browser makes the command's "open a browser" step call fn with the address.
func (r *Rig) Browser(fn func(u string)) {
	r.Env.OpenBrowser = func(u string) error {
		r.Opened = append(r.Opened, u)
		go fn(u)
		return nil
	}
}

// IdP is a fake identity provider that does the authorization-code flow with PKCE.
type IdP struct {
	*httptest.Server
	mu         sync.Mutex
	Registered int
	Revoked    []string
	Authorized []url.Values // the authorization requests it saw
	Tokens     []url.Values // the token requests it saw
	codes      map[string]codeInfo
	refresh    map[string]string
	n          int
	// RefuseRefresh makes every refresh_token grant fail with invalid_grant.
	RefuseRefresh bool
	// ExpiresIn is the lifetime of the access tokens it issues (default 300 s).
	ExpiresIn int
	// Deny makes the authorization step answer access_denied.
	Deny bool
}

type codeInfo struct {
	challenge, redirect, client string
}

// NewIdP starts one.
func NewIdP(t *testing.T) *IdP {
	t.Helper()
	p := &IdP{codes: map[string]codeInfo{}, refresh: map[string]string{}, ExpiresIn: 300}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /.well-known/openid-configuration", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, 200, map[string]any{
			"issuer": p.URL, "authorization_endpoint": p.URL + "/oauth/authorize", "token_endpoint": p.URL + "/oauth/token",
			"registration_endpoint": p.URL + "/oauth/register", "revocation_endpoint": p.URL + "/oauth/revoke",
		})
	})
	mux.HandleFunc("POST /oauth/register", func(w http.ResponseWriter, r *http.Request) {
		var b struct {
			RedirectURIs []string `json:"redirect_uris"`
			AuthMethod   string   `json:"token_endpoint_auth_method"`
		}
		_ = json.NewDecoder(r.Body).Decode(&b)
		if b.AuthMethod != "none" || len(b.RedirectURIs) == 0 {
			writeJSON(w, 400, map[string]any{"error": "invalid_client_metadata"})
			return
		}
		for _, u := range b.RedirectURIs {
			if !strings.HasPrefix(u, "http://127.0.0.1:") {
				writeJSON(w, 400, map[string]any{"error": "invalid_redirect_uri"})
				return
			}
		}
		p.mu.Lock()
		p.Registered++
		id := "client-" + string(rune('a'+p.Registered))
		p.mu.Unlock()
		writeJSON(w, 201, map[string]any{"client_id": id})
	})
	mux.HandleFunc("GET /oauth/authorize", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		p.mu.Lock()
		p.Authorized = append(p.Authorized, q)
		p.n++
		code := "code-" + string(rune('a'+p.n))
		deny := p.Deny
		p.codes[code] = codeInfo{challenge: q.Get("code_challenge"), redirect: q.Get("redirect_uri"), client: q.Get("client_id")}
		p.mu.Unlock()
		u, _ := url.Parse(q.Get("redirect_uri"))
		v := u.Query()
		v.Set("state", q.Get("state"))
		if deny {
			v.Set("error", "access_denied")
		} else {
			v.Set("code", code)
		}
		u.RawQuery = v.Encode()
		http.Redirect(w, r, u.String(), http.StatusFound)
	})
	mux.HandleFunc("POST /oauth/token", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		p.mu.Lock()
		defer p.mu.Unlock()
		p.Tokens = append(p.Tokens, r.PostForm)
		p.n++
		switch r.PostForm.Get("grant_type") {
		case "authorization_code":
			ci, ok := p.codes[r.PostForm.Get("code")]
			delete(p.codes, r.PostForm.Get("code"))
			sum := sha256.Sum256([]byte(r.PostForm.Get("code_verifier")))
			if !ok || ci.client != r.PostForm.Get("client_id") || ci.redirect != r.PostForm.Get("redirect_uri") ||
				base64.RawURLEncoding.EncodeToString(sum[:]) != ci.challenge {
				writeJSON(w, 400, map[string]any{"error": "invalid_grant"})
				return
			}
		case "refresh_token":
			rt := r.PostForm.Get("refresh_token")
			_, ok := p.refresh[rt]
			delete(p.refresh, rt)
			if !ok || p.RefuseRefresh {
				writeJSON(w, 400, map[string]any{"error": "invalid_grant", "error_description": "the refresh token is no longer valid"})
				return
			}
		default:
			writeJSON(w, 400, map[string]any{"error": "unsupported_grant_type"})
			return
		}
		rt := "refresh-" + string(rune('a'+p.n))
		p.refresh[rt] = r.PostForm.Get("client_id")
		writeJSON(w, 200, map[string]any{"access_token": "access-" + string(rune('a'+p.n)), "refresh_token": rt, "token_type": "Bearer", "expires_in": p.ExpiresIn})
	})
	mux.HandleFunc("POST /oauth/revoke", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		p.mu.Lock()
		p.Revoked = append(p.Revoked, r.PostForm.Get("token"))
		p.mu.Unlock()
		w.WriteHeader(200)
	})
	p.Server = httptest.NewServer(mux)
	t.Cleanup(p.Close)
	return p
}

// Follow is the browser: it goes to the authorization address and follows the redirect back to the command.
func Follow(u string) {
	c := &http.Client{Timeout: 5 * time.Second}
	resp, err := c.Get(u) //nolint:noctx // a test's stand-in for a browser
	if err == nil {
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// Request is a call the fake control plane received.
type Request struct {
	Method, Path, Query, Auth, Body string
}

// ControlPlane is a fake control plane: tests give it handlers by "METHOD /path" and read what it saw.
type ControlPlane struct {
	*httptest.Server
	Mux  *http.ServeMux
	mu   sync.Mutex
	Seen []Request
}

// NewControlPlane starts one whose /api/v1/cli/config points at idp (when not nil).
func NewControlPlane(t *testing.T, idp *IdP) *ControlPlane {
	t.Helper()
	cp := &ControlPlane{Mux: http.NewServeMux()}
	if idp != nil {
		cp.Mux.HandleFunc("GET /api/v1/cli/config", func(w http.ResponseWriter, _ *http.Request) {
			writeJSON(w, 200, map[string]any{"issuer": idp.URL, "audience": "transform-cp", "scope": "openid profile email offline_access api:full"})
		})
	}
	cp.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
		r.Body = io.NopCloser(bytes.NewReader(b))
		cp.mu.Lock()
		cp.Seen = append(cp.Seen, Request{Method: r.Method, Path: r.URL.Path, Query: r.URL.RawQuery, Auth: r.Header.Get("Authorization"), Body: string(b)})
		cp.mu.Unlock()
		cp.Mux.ServeHTTP(w, r)
	}))
	t.Cleanup(cp.Close)
	return cp
}

// JSON answers a route with a fixed body.
func (cp *ControlPlane) JSON(pattern string, status int, v any) {
	cp.Mux.HandleFunc(pattern, func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, status, v) })
}

// Problem answers a route with an error in the server's format.
func (cp *ControlPlane) Problem(pattern string, status int, code, detail string) {
	cp.Mux.HandleFunc(pattern, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/problem+json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(map[string]any{"type": "about:blank", "title": http.StatusText(status), "status": status, "detail": detail, "code": code, "request_id": "req-123"})
	})
}

// Requests returns what was received for a method and path.
func (cp *ControlPlane) Requests(method, path string) []Request {
	cp.mu.Lock()
	defer cp.mu.Unlock()
	var out []Request
	for _, r := range cp.Seen {
		if r.Method == method && r.Path == path {
			out = append(out, r)
		}
	}
	return out
}
