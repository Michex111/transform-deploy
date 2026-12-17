// Package oauth signs the transform command in to the control plane's identity provider: discovery,
// registering this machine as a public client, the authorization-code flow with PKCE over a loopback
// redirect (RFC 8252), token refresh and revocation. Nothing here prints or logs a token, a code or
// the state value.
package oauth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// LoopbackPorts are the local ports the sign-in may listen on. Identity matches redirect URIs
// exactly, so all of them are registered up front and the first free one is used.
var LoopbackPorts = []int{53682, 53683, 53684, 53685, 53686, 53687, 53688, 53689}

// ServerConfig is what the control plane says about how to sign in to it.
type ServerConfig struct {
	Issuer   string `json:"issuer"`
	Audience string `json:"audience"`
	Scope    string `json:"scope"`
}

// Metadata is the part of the provider's discovery document that is used.
type Metadata struct {
	Issuer                string `json:"issuer"`
	AuthorizationEndpoint string `json:"authorization_endpoint"`
	TokenEndpoint         string `json:"token_endpoint"`
	RegistrationEndpoint  string `json:"registration_endpoint"`
	RevocationEndpoint    string `json:"revocation_endpoint"`
}

// Tokens is what a token request returns.
type Tokens struct {
	AccessToken  string    `json:"access_token"`
	RefreshToken string    `json:"refresh_token"`
	ExpiresAt    time.Time `json:"-"`
	Scope        string    `json:"scope"`
}

// Client talks to the provider.
type Client struct {
	HTTP *http.Client
	Now  func() time.Time
}

func (c *Client) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

// A Error is an OAuth error response.
type Error struct {
	Code, Description string
	Status            int
}

func (e *Error) Error() string {
	if e.Description != "" {
		return fmt.Sprintf("%s: %s", e.Code, e.Description)
	}
	return e.Code
}

// IsInvalidGrant reports whether err says a refresh token or code is no longer good.
func IsInvalidGrant(err error) bool {
	var oe *Error
	return errors.As(err, &oe) && (oe.Code == "invalid_grant" || oe.Code == "invalid_client")
}

const maxBody = 1 << 20

func (c *Client) getJSON(ctx context.Context, u string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s answered %s", u, resp.Status)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, maxBody)).Decode(out)
}

// ServerConfig asks the control plane how to sign in.
func (c *Client) ServerConfig(ctx context.Context, server string) (*ServerConfig, error) {
	var sc ServerConfig
	if err := c.getJSON(ctx, strings.TrimRight(server, "/")+"/api/v1/cli/config", &sc); err != nil {
		return nil, fmt.Errorf("cannot ask %s how to sign in (is it a transform control plane?): %w", server, err)
	}
	if sc.Issuer == "" {
		return nil, fmt.Errorf("%s did not say which identity provider to use", server)
	}
	return &sc, nil
}

// Discover reads the provider's metadata and checks it is the provider that was asked for.
func (c *Client) Discover(ctx context.Context, issuer string) (*Metadata, error) {
	var m Metadata
	if err := c.getJSON(ctx, strings.TrimRight(issuer, "/")+"/.well-known/openid-configuration", &m); err != nil {
		return nil, fmt.Errorf("cannot read the identity provider's settings: %w", err)
	}
	if strings.TrimRight(m.Issuer, "/") != strings.TrimRight(issuer, "/") {
		return nil, fmt.Errorf("the identity provider at %s calls itself %q", issuer, m.Issuer)
	}
	if m.AuthorizationEndpoint == "" || m.TokenEndpoint == "" {
		return nil, errors.New("the identity provider does not offer the authorization-code flow")
	}
	return &m, nil
}

// RedirectURI is the loopback address for a port.
func RedirectURI(port int) string { return "http://127.0.0.1:" + strconv.Itoa(port) + "/callback" }

// Register registers this machine as a public client with every loopback redirect and returns its id.
func (c *Client) Register(ctx context.Context, m *Metadata) (string, error) {
	endpoint := m.RegistrationEndpoint
	if endpoint == "" {
		endpoint = strings.TrimRight(m.Issuer, "/") + "/oauth/register"
	}
	var uris []string
	for _, p := range LoopbackPorts {
		uris = append(uris, RedirectURI(p))
	}
	body, _ := json.Marshal(map[string]any{
		"client_name":                "transform CLI",
		"redirect_uris":              uris,
		"token_endpoint_auth_method": "none",
		"grant_types":                []string{"authorization_code", "refresh_token"},
		"response_types":             []string{"code"},
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(string(body)))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return "", fmt.Errorf("registering with the identity provider: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, maxBody))
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated {
		return "", fmt.Errorf("the identity provider refused to register this machine (%s)", resp.Status)
	}
	var out struct {
		ClientID string `json:"client_id"`
	}
	if err := json.Unmarshal(b, &out); err != nil || out.ClientID == "" {
		return "", errors.New("the identity provider's registration answer has no client id")
	}
	return out.ClientID, nil
}

// Pending is a sign-in that is waiting for the browser.
type Pending struct {
	// URL is where the user goes.
	URL string
	// RedirectURI and Verifier are needed to finish.
	RedirectURI string
	Verifier    string
	state       string
	ln          net.Listener
}

// Close frees the loopback port.
func (p *Pending) Close() {
	if p.ln != nil {
		_ = p.ln.Close()
	}
}

func random(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic("no randomness: " + err.Error())
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

// Begin opens the loopback listener and builds the authorization URL.
func Begin(ctx context.Context, m *Metadata, clientID string, sc *ServerConfig) (*Pending, error) {
	var ln net.Listener
	var port int
	var lc net.ListenConfig
	for _, p := range LoopbackPorts {
		l, err := lc.Listen(ctx, "tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(p)))
		if err == nil {
			ln, port = l, p
			break
		}
	}
	if ln == nil {
		return nil, fmt.Errorf("none of the local ports %d-%d is free to receive the sign-in", LoopbackPorts[0], LoopbackPorts[len(LoopbackPorts)-1])
	}
	verifier := random(48)
	sum := sha256.Sum256([]byte(verifier))
	p := &Pending{RedirectURI: RedirectURI(port), Verifier: verifier, state: random(24), ln: ln}
	q := url.Values{
		"response_type":         {"code"},
		"client_id":             {clientID},
		"redirect_uri":          {p.RedirectURI},
		"scope":                 {sc.Scope},
		"state":                 {p.state},
		"code_challenge":        {base64.RawURLEncoding.EncodeToString(sum[:])},
		"code_challenge_method": {"S256"},
	}
	if sc.Audience != "" {
		q.Set("resource", sc.Audience) // RFC 8707: the access token is for the control plane
	}
	u, err := url.Parse(m.AuthorizationEndpoint)
	if err != nil {
		p.Close()
		return nil, err
	}
	if u.RawQuery != "" {
		q = mergeQuery(u.Query(), q)
	}
	u.RawQuery = q.Encode()
	p.URL = u.String()
	return p, nil
}

func mergeQuery(a, b url.Values) url.Values {
	for k, v := range b {
		a[k] = v
	}
	return a
}

const donePage = `<!doctype html><meta charset="utf-8"><title>transform</title>
<body style="font-family:system-ui;margin:4rem auto;max-width:32rem"><h1>%s</h1><p>%s</p></body>`

// Wait serves the loopback address until the provider redirects back, and returns the code.
// Only a request for /callback whose state matches counts; everything else is ignored.
func (p *Pending) Wait(ctx context.Context) (string, error) {
	type result struct {
		code string
		err  error
	}
	ch := make(chan result, 1)
	deliver := func(r result) {
		select {
		case ch <- r:
		default:
		}
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /callback", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		if subtle.ConstantTimeCompare([]byte(q.Get("state")), []byte(p.state)) != 1 {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = fmt.Fprintf(w, donePage, "That did not work", "This sign-in link does not belong to the command that is waiting. Run transform login again.")
			return
		}
		if e := q.Get("error"); e != "" {
			w.WriteHeader(http.StatusOK)
			_, _ = fmt.Fprintf(w, donePage, "Sign-in was not completed", "You can close this tab and go back to the terminal.")
			deliver(result{err: fmt.Errorf("the identity provider refused the sign-in (%s)", sanitize(e))})
			return
		}
		code := q.Get("code")
		if code == "" {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = fmt.Fprintf(w, donePage, "That did not work", "The answer had no code.")
			return
		}
		_, _ = fmt.Fprintf(w, donePage, "You are signed in", "You can close this tab and go back to the terminal.")
		deliver(result{code: code})
	})
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = srv.Serve(p.ln) }()
	defer func() {
		sctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = srv.Shutdown(sctx)
	}()
	select {
	case r := <-ch:
		return r.code, r.err
	case <-ctx.Done():
		return "", errors.New("timed out waiting for the browser; run transform login again")
	}
}

// sanitize keeps an error code from the query string safe to print.
func sanitize(s string) string {
	var b strings.Builder
	for _, r := range s {
		if len(b.String()) >= 64 {
			break
		}
		if r == '_' || r == '-' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// Exchange trades the code for tokens.
func (c *Client) Exchange(ctx context.Context, m *Metadata, clientID, code string, p *Pending, resource string) (*Tokens, error) {
	v := url.Values{
		"grant_type": {"authorization_code"}, "code": {code}, "redirect_uri": {p.RedirectURI},
		"client_id": {clientID}, "code_verifier": {p.Verifier},
	}
	if resource != "" {
		v.Set("resource", resource)
	}
	return c.token(ctx, m.TokenEndpoint, v)
}

// Refresh trades a refresh token for new tokens (the old refresh token stops working).
func (c *Client) Refresh(ctx context.Context, m *Metadata, clientID, refresh, resource string) (*Tokens, error) {
	v := url.Values{"grant_type": {"refresh_token"}, "refresh_token": {refresh}, "client_id": {clientID}}
	if resource != "" {
		v.Set("resource", resource)
	}
	return c.token(ctx, m.TokenEndpoint, v)
}

func (c *Client) token(ctx context.Context, endpoint string, v url.Values) (*Tokens, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(v.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, fmt.Errorf("the identity provider is not reachable: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, maxBody))
	if resp.StatusCode != http.StatusOK {
		var oe struct {
			Error       string `json:"error"`
			Description string `json:"error_description"`
		}
		_ = json.Unmarshal(b, &oe)
		if oe.Error == "" {
			oe.Error = "http_" + strconv.Itoa(resp.StatusCode)
		}
		return nil, &Error{Code: sanitize(oe.Error), Description: truncate(oe.Description, 200), Status: resp.StatusCode}
	}
	var out struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
		ExpiresIn    int64  `json:"expires_in"`
		Scope        string `json:"scope"`
	}
	if err := json.Unmarshal(b, &out); err != nil || out.AccessToken == "" {
		return nil, errors.New("the identity provider's token answer is not usable")
	}
	t := &Tokens{AccessToken: out.AccessToken, RefreshToken: out.RefreshToken, Scope: out.Scope}
	if out.ExpiresIn > 0 {
		t.ExpiresAt = c.now().Add(time.Duration(out.ExpiresIn) * time.Second)
	}
	return t, nil
}

func truncate(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

// Revoke tells the provider a refresh token is no longer wanted. Failures are for the caller to ignore:
// the local copy is deleted regardless.
func (c *Client) Revoke(ctx context.Context, m *Metadata, clientID, token string) error {
	if m.RevocationEndpoint == "" || token == "" {
		return nil
	}
	v := url.Values{"token": {token}, "client_id": {clientID}, "token_type_hint": {"refresh_token"}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, m.RevocationEndpoint, strings.NewReader(v.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	_ = resp.Body.Close()
	return nil
}
