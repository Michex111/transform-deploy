package edge

import (
	"context"
	"html"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"transform-deploy/control-plane/internal/protection"
	"transform-deploy/control-plane/internal/store"
	"transform-deploy/control-plane/internal/store/db"
)

// Deployment protection at the router: a non-production deployment whose team (or project) chose members or password
// asks the visitor in before anything else of the service answers. See internal/protection for the modes and tokens.

// ProtectionSource loads each service environment's protection policy (part "protection").
type ProtectionSource struct {
	// APIOrigin is the control plane's public origin, where members sign in (CP_EDGE_API_ORIGIN).
	APIOrigin string
}

// Name implements ConfigSource.
func (ProtectionSource) Name() string { return "protection" }

// Load implements ConfigSource.
func (p ProtectionSource) Load(ctx context.Context, st *store.Store) (map[uuid.UUID]any, error) {
	rows, err := st.ListProtectionPolicies(ctx)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	key, err := st.EnsurePlatformKey(ctx, db.EnsurePlatformKeyParams{Name: "edge", Key: protection.NewLinkKey()})
	if err != nil {
		return nil, err
	}
	keys := protection.NewKeys(key)
	out := make(map[uuid.UUID]any, len(rows))
	for _, r := range rows {
		var trusted []netip.Prefix
		for _, s := range r.TrustedIps {
			if n, err := protection.ParseTrusted(s); err == nil {
				trusted = append(trusted, n)
			}
		}
		out[r.ServiceEnvID] = &protection.Policy{
			Mode: r.Mode, PasswordHash: r.PasswordHash, PasswordTag: protection.Tag([]byte(r.PasswordHash)),
			Links: r.ShareableLinks, LinkTag: protection.Tag(r.LinkKey), OrgID: r.OrgID, Keys: keys, APIOrigin: p.APIOrigin,
			BypassHash: r.BypassHash, Trusted: trusted,
		}
	}
	return out, nil
}

// ProtectionStage enforces the policies ProtectionSource loads.
type ProtectionStage struct {
	// Now is the clock (tests); nil is time.Now.
	Now     func() time.Time
	guesses guessLimiter
}

// Password guesses one client may make at one hostname per window.
const (
	guessesPerWindow = 10
	guessWindow      = time.Minute
	maxFormBytes     = 4 << 10
)

func (p *ProtectionStage) now() time.Time {
	if p.Now != nil {
		return p.Now()
	}
	return time.Now()
}

// Serve implements Stage.
func (p *ProtectionStage) Serve(x *Exchange) bool {
	pol, _ := x.Route.Env.Part("protection").(*protection.Policy)
	if pol == nil || pol.Mode == protection.Off || x.Route.IsDefault || !pol.Keys.Valid() {
		return false
	}
	r, host, now := x.R, strings.ToLower(x.Route.Host), p.now()
	if pol.Trusts(r.Header.Get(protection.BypassHeader), x.Facts.IP) {
		r.Header.Del(protection.BypassHeader) // the service never sees it
		return false
	}
	switch r.URL.Path {
	case protection.CallbackPath:
		p.callback(x, pol, host, now)
		return true
	case protection.PathPrefix:
		p.passwordForm(x, pol, host, now)
		return true
	}
	if c, err := r.Cookie(protection.CookieName); err == nil {
		if claims, err := pol.Keys.Verify(protection.PurposeCookie, c.Value, host, now); err == nil && pol.Admits(claims) {
			dropCookie(r, protection.CookieName) // the service never sees it
			return false
		}
	}
	if tok := r.URL.Query().Get(protection.LinkParam); tok != "" {
		p.link(x, pol, host, tok, now)
		return true
	}
	p.ask(x, pol, host, now)
	return true
}

// ask turns a visitor without a valid cookie away: the password form, or to the control plane to sign in.
func (p *ProtectionStage) ask(x *Exchange, pol *protection.Policy, host string, now time.Time) {
	w, r := x.W, x.R
	page := r.Method == http.MethodGet || r.Method == http.MethodHead
	switch pol.Mode {
	case protection.Password:
		if !page {
			protectedText(w)
			return
		}
		formPage(w, http.StatusUnauthorized, r.URL.RequestURI(), "")
	case protection.Members:
		if !page {
			protectedText(w)
			return
		}
		if pol.APIOrigin == "" {
			edgePage(w, http.StatusServiceUnavailable, "Sign-in is not available", "This deployment is open to its team's members, and this router cannot send you to sign in.")
			return
		}
		tok, err := pol.Keys.Sign(protection.PurposeRequest, protection.Claims{
			Host: host, Expires: now.Add(protection.RequestTTL).Unix(), OrgID: pol.OrgID,
			Back: protection.SafeBack(r.URL.RequestURI()), Scheme: x.Facts.Scheme,
		})
		if err != nil {
			edgePage(w, http.StatusInternalServerError, "Something went wrong", "Try again in a moment.")
			return
		}
		to := strings.TrimRight(pol.APIOrigin, "/") + protection.AuthorizePath + "?" + url.Values{"host": {host}, "req": {tok}}.Encode()
		noStore(w)
		http.Redirect(w, r, to, http.StatusFound)
	}
}

// callback lets in a member the control plane vouched for.
func (p *ProtectionStage) callback(x *Exchange, pol *protection.Policy, host string, now time.Time) {
	c, err := pol.Keys.Verify(protection.PurposeCallback, x.R.URL.Query().Get("token"), host, now)
	if err != nil || pol.Mode != protection.Members || c.User == uuid.Nil {
		edgePage(x.W, http.StatusBadRequest, "This sign-in has expired", "Open the deployment again to sign in.")
		return
	}
	if !p.admit(x, pol, host, protection.Claims{Mode: protection.Members, User: c.User, Expires: now.Add(protection.CookieTTL).Unix()}) {
		return
	}
	http.Redirect(x.W, x.R, protection.SafeBack(c.Back), http.StatusSeeOther)
}

// passwordForm shows the form (GET) and checks what was typed (POST).
func (p *ProtectionStage) passwordForm(x *Exchange, pol *protection.Policy, host string, now time.Time) {
	w, r := x.W, x.R
	if pol.Mode != protection.Password {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	if r.Method != http.MethodPost {
		formPage(w, http.StatusUnauthorized, protection.SafeBack(r.URL.Query().Get("back")), "")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxFormBytes)
	if err := r.ParseForm(); err != nil {
		formPage(w, http.StatusBadRequest, "/", "That form could not be read.")
		return
	}
	back := protection.SafeBack(r.PostForm.Get("back"))
	if !p.guesses.allow(x.Facts.IP, host, now) {
		w.Header().Set("Retry-After", "60")
		formPage(w, http.StatusTooManyRequests, back, "Too many tries. Wait a minute and try again.")
		return
	}
	if !protection.CheckPassword(pol.PasswordHash, r.PostForm.Get("password")) {
		formPage(w, http.StatusUnauthorized, back, "That password is not right.")
		return
	}
	if !p.admit(x, pol, host, protection.Claims{Mode: protection.Password, Tag: pol.PasswordTag, Expires: now.Add(protection.CookieTTL).Unix()}) {
		return
	}
	http.Redirect(w, r, back, http.StatusSeeOther)
}

// link lets in the holder of a valid shareable link, and sends them on to the same address without it.
func (p *ProtectionStage) link(x *Exchange, pol *protection.Policy, host, tok string, now time.Time) {
	c, err := pol.Keys.Verify(protection.PurposeLink, tok, host, now)
	if err != nil || !pol.Admits(c) {
		edgePage(x.W, http.StatusForbidden, "This link no longer works", "It has expired or was revoked. Ask the person who sent it for a new one.")
		return
	}
	exp := min(c.Expires, now.Add(protection.CookieTTL).Unix())
	if !p.admit(x, pol, host, protection.Claims{Mode: "link", Tag: pol.LinkTag, Expires: exp}) {
		return
	}
	u := *x.R.URL
	q := u.Query()
	q.Del(protection.LinkParam)
	u.RawQuery = q.Encode()
	http.Redirect(x.W, x.R, protection.SafeBack(u.RequestURI()), http.StatusSeeOther)
}

// admit sets the cookie for c (signed for host); it answers the request itself when it cannot.
func (p *ProtectionStage) admit(x *Exchange, pol *protection.Policy, host string, c protection.Claims) bool {
	c.Host = host
	v, err := pol.Keys.Sign(protection.PurposeCookie, c)
	if err != nil {
		edgePage(x.W, http.StatusInternalServerError, "Something went wrong", "Try again in a moment.")
		return false
	}
	noStore(x.W)
	// Secure whenever the visitor came over https; a router without TLS (development) cannot set it.
	http.SetCookie(x.W, &http.Cookie{ //nolint:gosec // see above
		Name: protection.CookieName, Value: v, Path: "/", Expires: time.Unix(c.Expires, 0), HttpOnly: true,
		Secure: x.Facts.Scheme == "https", SameSite: http.SameSiteLaxMode,
	})
	return true
}

// dropCookie removes one cookie from the request.
func dropCookie(r *http.Request, name string) {
	cs := r.Cookies()
	r.Header.Del("Cookie")
	for _, c := range cs {
		if c.Name != name {
			r.AddCookie(c)
		}
	}
}

func noStore(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
}

func protectedText(w http.ResponseWriter) {
	noStore(w)
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(http.StatusUnauthorized)
	_, _ = w.Write([]byte("This deployment is protected. Open it in a browser to sign in.\n"))
}

const pageHead = `<!doctype html><html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width">` +
	`<meta name="robots" content="noindex"><style>body{font:16px system-ui,sans-serif;max-width:28rem;margin:15vh auto;padding:0 1rem;color:#222}` +
	`input,button{font:inherit;padding:.5rem;margin:.25rem 0;width:100%;box-sizing:border-box}.err{color:#b00020}</style>`

func edgePage(w http.ResponseWriter, status int, title, text string) {
	noStore(w)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'")
	w.WriteHeader(status)
	_, _ = w.Write([]byte(pageHead + `<title>` + html.EscapeString(title) + `</title></head><body><h1>` + html.EscapeString(title) +
		`</h1><p>` + html.EscapeString(text) + `</p></body></html>`))
}

func formPage(w http.ResponseWriter, status int, back, problem string) {
	noStore(w)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; form-action 'self'")
	w.WriteHeader(status)
	msg := ""
	if problem != "" {
		msg = `<p class="err" role="alert">` + html.EscapeString(problem) + `</p>`
	}
	_, _ = w.Write([]byte(pageHead + `<title>Password required</title></head><body><h1>Password required</h1>` +
		`<p>This deployment is protected. Enter its password to open it.</p>` + msg +
		`<form method="post" action="` + protection.PathPrefix + `"><input type="hidden" name="back" value="` + html.EscapeString(back) + `">` +
		`<label>Password<input type="password" name="password" autocomplete="current-password" required autofocus></label>` +
		`<button type="submit">Continue</button></form></body></html>`))
}

// guessLimiter counts password tries per client and hostname in fixed windows.
type guessLimiter struct {
	mu     sync.Mutex
	window time.Time
	counts map[string]int
}

func (g *guessLimiter) allow(ip netip.Addr, host string, now time.Time) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if now.Sub(g.window) >= guessWindow || g.counts == nil || len(g.counts) > 100_000 {
		g.window, g.counts = now, map[string]int{}
	}
	k := ip.String() + " " + host
	g.counts[k]++
	return g.counts[k] <= guessesPerWindow
}
