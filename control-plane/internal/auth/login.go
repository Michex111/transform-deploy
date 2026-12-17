package auth

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"

	"transform-deploy/control-plane/internal/store"
	"transform-deploy/control-plane/internal/store/db"
)

// Login runs the browser sign-in with transform-identity: authorization code
// flow with PKCE (S256), a state value bound to the browser by a sealed cookie,
// and a nonce checked against the ID token.
type Login struct {
	Provider     *Provider
	ClientID     string
	ClientSecret string
	RedirectURL  string // https://<public>/auth/callback
	Store        *store.Store
	Sessions     *Sessions
	Secret       []byte
	StateTTL     time.Duration
	CookieName   string
	Secure       bool
	Log          *slog.Logger
	Now          func() time.Time
}

type loginState struct {
	State    string `json:"s"`
	Nonce    string `json:"n"`
	Verifier string `json:"v"`
	ReturnTo string `json:"r"`
	Expires  int64  `json:"e"`
}

func (l *Login) now() time.Time {
	if l.Now != nil {
		return l.Now()
	}
	return time.Now()
}

func (l *Login) oauth(ctx context.Context) (*oauth2.Config, *oidc.Provider, error) {
	p, err := l.Provider.OIDC(ctx)
	if err != nil {
		return nil, nil, err
	}
	ep := p.Endpoint()
	if l.ClientSecret != "" {
		ep.AuthStyle = oauth2.AuthStyleInHeader
	} else {
		ep.AuthStyle = oauth2.AuthStyleInParams
	}
	return &oauth2.Config{
		ClientID: l.ClientID, ClientSecret: l.ClientSecret, Endpoint: ep,
		RedirectURL: l.RedirectURL, Scopes: []string{oidc.ScopeOpenID, "profile", "email"},
	}, p, nil
}

// Start handles GET /auth/login[?return_to=/path].
func (l *Login) Start(w http.ResponseWriter, r *http.Request) {
	cfg, _, err := l.oauth(r.Context())
	if err != nil {
		l.Log.ErrorContext(r.Context(), "login: identity unavailable", "err", err)
		http.Error(w, "sign-in is temporarily unavailable", http.StatusServiceUnavailable)
		return
	}
	st := loginState{
		State: randString(24), Nonce: randString(24), Verifier: oauth2.GenerateVerifier(),
		ReturnTo: SafeReturnTo(r.URL.Query().Get("return_to")),
		Expires:  l.now().Add(l.StateTTL).Unix(),
	}
	sealed, err := l.seal(st)
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	http.SetCookie(w, &http.Cookie{ //nolint:gosec // G124: Secure follows the https public URL; plain http is allowed only in development
		Name: l.CookieName, Value: sealed, Path: "/", MaxAge: int(l.StateTTL.Seconds()),
		HttpOnly: true, Secure: l.Secure, SameSite: http.SameSiteLaxMode, // Lax: it must survive the redirect back from identity
	})
	u := cfg.AuthCodeURL(st.State,
		oauth2.S256ChallengeOption(st.Verifier),
		oauth2.SetAuthURLParam("nonce", st.Nonce))
	w.Header().Set("Cache-Control", "no-store")
	http.Redirect(w, r, u, http.StatusFound)
}

// Callback handles GET /auth/callback.
func (l *Login) Callback(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	// The state cookie is single use whatever happens next.
	http.SetCookie(w, &http.Cookie{ //nolint:gosec // G124: Secure follows the https public URL; plain http is allowed only in development
		Name: l.CookieName, Value: "", Path: "/", MaxAge: -1,
		HttpOnly: true, Secure: l.Secure, SameSite: http.SameSiteLaxMode,
	})

	c, err := r.Cookie(l.CookieName)
	if err != nil {
		l.fail(w, r, "no login in progress", "failed")
		return
	}
	st, err := l.open(c.Value)
	if err != nil || l.now().Unix() > st.Expires {
		l.fail(w, r, "login state invalid or expired", "failed")
		return
	}
	q := r.URL.Query()
	if subtle.ConstantTimeCompare([]byte(q.Get("state")), []byte(st.State)) != 1 {
		l.fail(w, r, "state mismatch", "failed")
		return
	}
	if e := q.Get("error"); e != "" {
		code := "failed"
		if e == "access_denied" {
			code = "access_denied"
		}
		l.fail(w, r, "identity returned an error: "+e, code)
		return
	}
	code := q.Get("code")
	if code == "" || len(code) > 2048 {
		l.fail(w, r, "missing code", "failed")
		return
	}

	cfg, prov, err := l.oauth(r.Context())
	if err != nil {
		l.Log.ErrorContext(r.Context(), "login: identity unavailable", "err", err)
		http.Error(w, "sign-in is temporarily unavailable", http.StatusServiceUnavailable)
		return
	}
	ctx := context.WithValue(r.Context(), oauth2.HTTPClient, l.Provider.Client())
	tok, err := cfg.Exchange(ctx, code, oauth2.VerifierOption(st.Verifier))
	if err != nil {
		// Log only the OAuth error code: the provider's response body is not ours to copy into logs.
		reason := "code exchange failed"
		var re *oauth2.RetrieveError
		if errors.As(err, &re) && re.ErrorCode != "" {
			reason += ": " + re.ErrorCode
		}
		l.fail(w, r, reason, "failed")
		return
	}
	rawID, _ := tok.Extra("id_token").(string)
	if rawID == "" {
		l.fail(w, r, "no id_token in token response", "failed")
		return
	}
	idt, err := prov.Verifier(&oidc.Config{
		ClientID: l.ClientID, SupportedSigningAlgs: []string{"RS256", "ES256"},
	}).Verify(oidc.ClientContext(r.Context(), l.Provider.Client()), rawID)
	if err != nil {
		l.fail(w, r, "id token rejected: "+err.Error(), "failed")
		return
	}
	var claims struct {
		TokenUse string `json:"token_use"`
		Username string `json:"username"`
		Email    string `json:"email"`
		Name     string `json:"name"`
	}
	if err := idt.Claims(&claims); err != nil {
		l.fail(w, r, "id token claims: "+err.Error(), "failed")
		return
	}
	if subtle.ConstantTimeCompare([]byte(idt.Nonce), []byte(st.Nonce)) != 1 {
		l.fail(w, r, "nonce mismatch", "failed")
		return
	}
	if claims.TokenUse != "id" || idt.Subject == "" || len(idt.Subject) > 200 {
		l.fail(w, r, "id token is not an id token for a subject", "failed")
		return
	}

	user, err := l.Store.UpsertUserBySub(r.Context(), db.UpsertUserBySubParams{
		IdentitySub: idt.Subject, Username: clip(claims.Username, 100),
		Email: nonEmpty(clip(claims.Email, 320)), DisplayName: clip(claims.Name, 100),
	})
	if err != nil {
		l.Log.ErrorContext(r.Context(), "login: upsert user", "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	if user.DisabledAt != nil {
		l.fail(w, r, "account disabled", "access_denied")
		return
	}
	sess, expires, err := l.Sessions.Create(r.Context(), user.ID, r.UserAgent())
	if err != nil {
		l.Log.ErrorContext(r.Context(), "login: create session", "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	l.Sessions.SetCookie(w, sess, expires)
	http.Redirect(w, r, st.ReturnTo, http.StatusFound)
}

// fail logs the reason (never shown to the browser) and sends the user back to the app.
func (l *Login) fail(w http.ResponseWriter, r *http.Request, reason, code string) {
	l.Log.WarnContext(r.Context(), "login rejected", "reason", reason)
	http.Redirect(w, r, "/?login_error="+url.QueryEscape(code), http.StatusFound)
}

// SafeReturnTo allows only same-site absolute paths, so the post-login redirect
// cannot be turned into an open redirect.
func SafeReturnTo(s string) string {
	if s == "" || len(s) > 512 || s[0] != '/' {
		return "/"
	}
	if strings.HasPrefix(s, "//") || strings.HasPrefix(s, "/\\") {
		return "/"
	}
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 || s[i] == 0x7f || s[i] == '\\' {
			return "/"
		}
	}
	u, err := url.Parse(s)
	if err != nil || u.Scheme != "" || u.Host != "" {
		return "/"
	}
	return s
}

func (l *Login) key() []byte {
	k, err := hkdf.Key(sha256.New, l.Secret, nil, "transform-cp login state v1", 32)
	if err != nil {
		panic(err) // fixed-size output from a valid hash cannot fail
	}
	return k
}

func (l *Login) seal(st loginState) (string, error) {
	plain, err := json.Marshal(st)
	if err != nil {
		return "", err
	}
	block, err := aes.NewCipher(l.key())
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(gcm.Seal(nonce, nonce, plain, []byte(l.CookieName))), nil
}

func (l *Login) open(s string) (loginState, error) {
	var st loginState
	raw, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		return st, err
	}
	block, err := aes.NewCipher(l.key())
	if err != nil {
		return st, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return st, err
	}
	if len(raw) < gcm.NonceSize() {
		return st, errors.New("short")
	}
	plain, err := gcm.Open(nil, raw[:gcm.NonceSize()], raw[gcm.NonceSize():], []byte(l.CookieName))
	if err != nil {
		return st, err
	}
	return st, json.Unmarshal(plain, &st)
}

func randString(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return base64.RawURLEncoding.EncodeToString(b)
}
