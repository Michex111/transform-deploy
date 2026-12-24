// Package fakeoidc is an in-process stand-in for transform-identity: discovery,
// JWKS, authorization code + PKCE, token, and API-key introspection, following
// ~/transform-identity/docs/contracts.md. It can also mint deliberately broken
// tokens so the verifier's rejections are tested against real signatures.
package fakeoidc

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hmac"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	jose "github.com/go-jose/go-jose/v4"
)

// DefaultAudience is what minted access tokens carry unless overridden.
const DefaultAudience = "transform-cp"

// User is an account the fake can log in.
type User struct {
	Sub      string
	Username string
	Email    string
}

// APIKey is what introspection returns for a key.
type APIKey struct {
	Sub   string
	KeyID string
	Scope string
	Exp   time.Time // zero = no expiry
}

// Server is a running fake identity provider.
type Server struct {
	*httptest.Server
	t testing.TB

	mu           sync.Mutex
	keys         []*signingKey // keys[0] signs by default
	users        map[string]User
	acct         accounts
	loginAs      string
	clients      map[string]*client
	codes        map[string]*codeGrant
	refresh      map[string]*refreshGrant
	registered   []string // client ids made through /oauth/register
	apiKeys      map[string]APIKey
	introspectID string
	introspectPW string
	hits         map[string]int
	jwksDown     bool
	idNonce      string // when set, ID tokens carry this nonce instead of the request's
	idAud        string // when set, ID tokens carry this audience instead of the client id
}

type signingKey struct {
	kid  string
	alg  jose.SignatureAlgorithm
	priv crypto.Signer
}

type client struct {
	id, secret string
	redirect   string
	redirects  []string // registered dynamically: any of these
}

func (c *client) allows(uri string) bool {
	if uri != "" && uri == c.redirect {
		return true
	}
	for _, r := range c.redirects {
		if uri == r {
			return true
		}
	}
	return false
}

type codeGrant struct {
	clientID, redirect, challenge, nonce, sub, scope, resource string
	expires                                                    time.Time
}

type refreshGrant struct {
	clientID, sub, scope, resource string
}

var (
	rsaOnce sync.Once
	rsaKeys []*rsa.PrivateKey
)

func rsaKey(i int) *rsa.PrivateKey {
	rsaOnce.Do(func() {
		for range 4 { // generated once per test binary: 2048-bit keys are slow
			k, err := rsa.GenerateKey(rand.Reader, 2048)
			if err != nil {
				panic(err)
			}
			rsaKeys = append(rsaKeys, k)
		}
	})
	return rsaKeys[i%len(rsaKeys)]
}

// New starts the server and stops it when the test ends.
func New(t testing.TB) *Server {
	t.Helper()
	s := &Server{
		t:            t,
		users:        map[string]User{},
		acct:         accounts{byName: map[string]*Account{}},
		clients:      map[string]*client{},
		codes:        map[string]*codeGrant{},
		refresh:      map[string]*refreshGrant{},
		apiKeys:      map[string]APIKey{},
		hits:         map[string]int{},
		introspectID: "gateway",
		introspectPW: "introspect-secret",
	}
	s.keys = []*signingKey{{kid: "key-1", alg: jose.RS256, priv: rsaKey(0)}}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /.well-known/openid-configuration", s.discovery)
	mux.HandleFunc("GET /.well-known/jwks.json", s.jwks)
	mux.HandleFunc("GET /oauth/authorize", s.authorize)
	mux.HandleFunc("POST /oauth/token", s.token)
	mux.HandleFunc("POST /oauth/introspect", s.introspect)
	mux.HandleFunc("POST /oauth/register", s.register)
	s.accountRoutes(mux)
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		s.hits[r.URL.Path]++
		s.mu.Unlock()
		mux.ServeHTTP(w, r)
	}))
	t.Cleanup(s.Close)
	return s
}

// Issuer is the `iss` of every token and the discovery base.
func (s *Server) Issuer() string { return s.URL }

// IntrospectionCredentials returns the client id and secret introspection requires.
func (s *Server) IntrospectionCredentials() (string, string) { return s.introspectID, s.introspectPW }

// Hits reports how many requests the path has received.
func (s *Server) Hits(path string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.hits[path]
}

// AddUser registers an account and makes it the one /oauth/authorize logs in.
func (s *Server) AddUser(u User) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.users[u.Sub] = u
	if s.loginAs == "" {
		s.loginAs = u.Sub
	}
}

// LoginAs picks which user the next authorizations sign in.
func (s *Server) LoginAs(sub string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.loginAs = sub
}

// AddClient registers an OIDC client. An empty secret makes it a public (PKCE-only) client.
func (s *Server) AddClient(id, secret, redirectURI string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.clients[id] = &client{id: id, secret: secret, redirect: redirectURI}
}

// AddAPIKey registers a key the introspection endpoint reports as active.
func (s *Server) AddAPIKey(plaintext string, k APIKey) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if k.Scope == "" {
		k.Scope = "api:full"
	}
	s.apiKeys[plaintext] = k
}

// RevokeAPIKey makes introspection report the key as inactive.
func (s *Server) RevokeAPIKey(plaintext string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.apiKeys, plaintext)
}

// TamperIDTokens makes issued ID tokens carry a wrong nonce and/or audience
// (empty leaves that claim correct). It simulates a replayed or misdirected token.
func (s *Server) TamperIDTokens(nonce, aud string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.idNonce, s.idAud = nonce, aud
}

// SetJWKSDown makes the JWKS endpoint answer 503.
func (s *Server) SetJWKSDown(down bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.jwksDown = down
}

// RotateKey adds a new active signing key. The previous keys stay in the JWKS.
func (s *Server) RotateKey(kid string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.keys = append([]*signingKey{{kid: kid, alg: jose.RS256, priv: rsaKey(len(s.keys))}}, s.keys...)
}

// DropKey removes a key from the JWKS (emergency rotation).
func (s *Server) DropKey(kid string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var keep []*signingKey
	for _, k := range s.keys {
		if k.kid != kid {
			keep = append(keep, k)
		}
	}
	s.keys = keep
}

// UseES256 replaces the signing keys with a single P-256 key.
func (s *Server) UseES256(kid string) {
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		s.t.Fatal(err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.keys = []*signingKey{{kid: kid, alg: jose.ES256, priv: k}}
}

// Claims are the access-token claims. Zero values get sensible defaults in Access.
type Claims map[string]any

// Access returns a valid access token for sub, with overrides applied last.
// Set an override to nil to remove the claim.
func (s *Server) Access(sub string, override Claims) string {
	now := time.Now()
	c := Claims{
		"iss":       s.URL,
		"sub":       sub,
		"aud":       DefaultAudience,
		"exp":       now.Add(5 * time.Minute).Unix(),
		"iat":       now.Unix(),
		"nbf":       now.Unix(),
		"jti":       randToken(8),
		"token_use": "access",
		"scope":     "openid profile email api:full",
		"client_id": "transform-cli",
		"username":  "user-" + sub,
		"email":     sub + "@example.test",
	}
	for k, v := range override {
		if v == nil {
			delete(c, k)
		} else {
			c[k] = v
		}
	}
	return s.Sign(c, SignOpts{})
}

// SignOpts lets a test sign with something other than the server's current key.
type SignOpts struct {
	KID      string // header kid; "" uses the signing key's
	OmitKID  bool
	KeyIndex int // which of the server's keys to sign with
}

// Sign signs arbitrary claims with one of the server's keys.
func (s *Server) Sign(claims map[string]any, o SignOpts) string {
	s.mu.Lock()
	k := s.keys[o.KeyIndex]
	s.mu.Unlock()
	kid := k.kid
	if o.KID != "" {
		kid = o.KID
	}
	if o.OmitKID {
		kid = ""
	}
	return signWith(s.t, k.alg, k.priv, kid, claims)
}

// SignWithForeignKey signs with a key the server never publishes, claiming a published kid.
func (s *Server) SignWithForeignKey(claims map[string]any, kid string) string {
	return signWith(s.t, jose.RS256, rsaKey(3), kid, claims)
}

// SignHS256WithPublicKey is the classic algorithm-confusion forgery: an HMAC
// token keyed with the server's public key PEM.
func (s *Server) SignHS256WithPublicKey(claims map[string]any) string {
	s.mu.Lock()
	k := s.keys[0]
	s.mu.Unlock()
	der, err := x509.MarshalPKIXPublicKey(k.priv.Public())
	if err != nil {
		s.t.Fatal(err)
	}
	pemBytes := pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der})
	head := b64(mustJSON(s.t, map[string]any{"alg": "HS256", "typ": "JWT", "kid": k.kid}))
	body := b64(mustJSON(s.t, claims))
	mac := hmac.New(sha256.New, pemBytes)
	mac.Write([]byte(head + "." + body))
	return head + "." + body + "." + b64(mac.Sum(nil))
}

// Unsigned returns an alg=none token.
func (s *Server) Unsigned(claims map[string]any) string {
	head := b64(mustJSON(s.t, map[string]any{"alg": "none", "typ": "JWT"}))
	return head + "." + b64(mustJSON(s.t, claims)) + "."
}

func signWith(t testing.TB, alg jose.SignatureAlgorithm, key crypto.Signer, kid string, claims map[string]any) string {
	t.Helper()
	opts := (&jose.SignerOptions{}).WithType("JWT")
	jwk := jose.JSONWebKey{Key: key, Algorithm: string(alg), KeyID: kid}
	sig, err := jose.NewSigner(jose.SigningKey{Algorithm: alg, Key: jwk}, opts)
	if err != nil {
		t.Fatal(err)
	}
	obj, err := sig.Sign(mustJSON(t, claims))
	if err != nil {
		t.Fatal(err)
	}
	out, err := obj.CompactSerialize()
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func (s *Server) discovery(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"issuer":                                s.URL,
		"authorization_endpoint":                s.URL + "/oauth/authorize",
		"token_endpoint":                        s.URL + "/oauth/token",
		"jwks_uri":                              s.URL + "/.well-known/jwks.json",
		"introspection_endpoint":                s.URL + "/oauth/introspect",
		"registration_endpoint":                 s.URL + "/oauth/register",
		"response_types_supported":              []string{"code"},
		"subject_types_supported":               []string{"public"},
		"id_token_signing_alg_values_supported": []string{"RS256", "ES256"},
		"code_challenge_methods_supported":      []string{"S256"},
		"scopes_supported":                      []string{"openid", "profile", "email", "offline_access", "api:full"},
	})
}

func (s *Server) jwks(w http.ResponseWriter, _ *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.jwksDown {
		http.Error(w, "down", http.StatusServiceUnavailable)
		return
	}
	set := jose.JSONWebKeySet{}
	for _, k := range s.keys {
		set.Keys = append(set.Keys, jose.JSONWebKey{Key: k.priv.Public(), KeyID: k.kid, Algorithm: string(k.alg), Use: "sig"})
	}
	w.Header().Set("Cache-Control", "public, max-age=300")
	writeJSON(w, http.StatusOK, set)
}

func (s *Server) authorize(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	s.mu.Lock()
	cl := s.clients[q.Get("client_id")]
	user, hasUser := s.users[s.loginAs]
	s.mu.Unlock()
	if cl == nil || !cl.allows(q.Get("redirect_uri")) {
		http.Error(w, "unknown client or redirect_uri", http.StatusBadRequest)
		return
	}
	redirect := q.Get("redirect_uri")
	if q.Get("response_type") != "code" || q.Get("code_challenge_method") != "S256" || q.Get("code_challenge") == "" {
		redirectErr(w, r, redirect, q.Get("state"), "invalid_request")
		return
	}
	if !hasUser {
		redirectErr(w, r, redirect, q.Get("state"), "access_denied")
		return
	}
	code := randToken(16)
	s.mu.Lock()
	s.codes[code] = &codeGrant{
		clientID: cl.id, redirect: redirect, challenge: q.Get("code_challenge"),
		nonce: q.Get("nonce"), sub: user.Sub, scope: q.Get("scope"), resource: q.Get("resource"),
		expires: time.Now().Add(time.Minute),
	}
	s.mu.Unlock()
	u, _ := url.Parse(redirect)
	v := u.Query()
	v.Set("code", code)
	v.Set("state", q.Get("state"))
	u.RawQuery = v.Encode()
	http.Redirect(w, r, u.String(), http.StatusFound)
}

func redirectErr(w http.ResponseWriter, r *http.Request, redirect, state, code string) {
	u, _ := url.Parse(redirect)
	v := u.Query()
	v.Set("error", code)
	v.Set("state", state)
	u.RawQuery = v.Encode()
	http.Redirect(w, r, u.String(), http.StatusFound)
}

func (s *Server) token(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		oauthErr(w, "invalid_request")
		return
	}
	switch r.PostForm.Get("grant_type") {
	case "authorization_code":
	case "refresh_token":
		s.refreshToken(w, r)
		return
	default:
		oauthErr(w, "unsupported_grant_type")
		return
	}
	id, secret, basic := r.BasicAuth()
	if !basic {
		id, secret = r.PostForm.Get("client_id"), r.PostForm.Get("client_secret")
	}
	s.mu.Lock()
	cl := s.clients[id]
	grant := s.codes[r.PostForm.Get("code")]
	delete(s.codes, r.PostForm.Get("code")) // single use, even on failure
	user := User{}
	if grant != nil {
		user = s.users[grant.sub]
	}
	s.mu.Unlock()
	if cl == nil || (cl.secret != "" && subtle.ConstantTimeCompare([]byte(cl.secret), []byte(secret)) != 1) {
		oauthErr(w, "invalid_client")
		return
	}
	if grant == nil || grant.clientID != cl.id || time.Now().After(grant.expires) ||
		grant.redirect != r.PostForm.Get("redirect_uri") {
		oauthErr(w, "invalid_grant")
		return
	}
	sum := sha256.Sum256([]byte(r.PostForm.Get("code_verifier")))
	if b64(sum[:]) != grant.challenge {
		oauthErr(w, "invalid_grant")
		return
	}
	now := time.Now()
	s.mu.Lock()
	tamperNonce, tamperAud := s.idNonce, s.idAud
	s.mu.Unlock()
	idAud := cl.id
	if tamperAud != "" {
		idAud = tamperAud
	}
	idc := Claims{
		"iss": s.URL, "sub": user.Sub, "aud": idAud, "exp": now.Add(5 * time.Minute).Unix(),
		"iat": now.Unix(), "token_use": "id", "username": user.Username, "email": user.Email, "email_verified": true,
	}
	if grant.nonce != "" {
		idc["nonce"] = grant.nonce
	}
	if tamperNonce != "" {
		idc["nonce"] = tamperNonce
	}
	out := map[string]any{
		"access_token": s.Access(user.Sub, s.accessOverrides(cl.id, grant.scope, grant.resource)),
		"id_token":     s.Sign(idc, SignOpts{}),
		"token_type":   "Bearer",
		"expires_in":   300,
	}
	if strings.Contains(" "+grant.scope+" ", " offline_access ") {
		out["refresh_token"] = s.newRefresh(&refreshGrant{clientID: cl.id, sub: user.Sub, scope: grant.scope, resource: grant.resource})
	}
	writeJSON(w, http.StatusOK, out)
}

// accessOverrides makes the access token carry what was asked for: the scope (without the
// offline_access marker) and, when the client named one (RFC 8707), the audience.
func (s *Server) accessOverrides(clientID, scope, resource string) Claims {
	c := Claims{"client_id": clientID}
	if scope != "" {
		var keep []string
		for _, v := range strings.Fields(scope) {
			if v != "offline_access" {
				keep = append(keep, v)
			}
		}
		c["scope"] = strings.Join(keep, " ")
	}
	if resource != "" {
		c["aud"] = resource
	}
	return c
}

func (s *Server) newRefresh(g *refreshGrant) string {
	tok := "rt_" + randToken(24)
	s.mu.Lock()
	s.refresh[tok] = g
	s.mu.Unlock()
	return tok
}

// refreshToken rotates a refresh token: it works once.
func (s *Server) refreshToken(w http.ResponseWriter, r *http.Request) {
	tok := r.PostForm.Get("refresh_token")
	s.mu.Lock()
	g := s.refresh[tok]
	delete(s.refresh, tok)
	s.mu.Unlock()
	if g == nil || g.clientID != r.PostForm.Get("client_id") {
		oauthErr(w, "invalid_grant")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"access_token":  s.Access(g.sub, s.accessOverrides(g.clientID, g.scope, g.resource)),
		"token_type":    "Bearer",
		"expires_in":    300,
		"refresh_token": s.newRefresh(g),
	})
}

// register is RFC 7591 dynamic registration, public clients only, like identity's.
func (s *Server) register(w http.ResponseWriter, r *http.Request) {
	var body struct {
		RedirectURIs []string `json:"redirect_uris"`
		AuthMethod   string   `json:"token_endpoint_auth_method"`
		ClientName   string   `json:"client_name"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&body); err != nil || len(body.RedirectURIs) == 0 {
		oauthErr(w, "invalid_client_metadata")
		return
	}
	if body.AuthMethod != "" && body.AuthMethod != "none" {
		oauthErr(w, "invalid_client_metadata")
		return
	}
	id := "dyn-" + randToken(6)
	s.mu.Lock()
	s.clients[id] = &client{id: id, redirects: body.RedirectURIs}
	s.registered = append(s.registered, id)
	s.mu.Unlock()
	writeJSON(w, http.StatusCreated, map[string]any{"client_id": id, "redirect_uris": body.RedirectURIs, "token_endpoint_auth_method": "none"})
}

// Registered lists the client ids created through /oauth/register.
func (s *Server) Registered() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.registered...)
}

func (s *Server) introspect(w http.ResponseWriter, r *http.Request) {
	id, pw, ok := r.BasicAuth()
	if !ok || subtle.ConstantTimeCompare([]byte(id), []byte(s.introspectID)) != 1 ||
		subtle.ConstantTimeCompare([]byte(pw), []byte(s.introspectPW)) != 1 {
		w.Header().Set("WWW-Authenticate", `Basic realm="introspection"`)
		oauthErrStatus(w, http.StatusUnauthorized, "invalid_client")
		return
	}
	if err := r.ParseForm(); err != nil {
		oauthErr(w, "invalid_request")
		return
	}
	s.mu.Lock()
	k, found := s.apiKeys[r.PostForm.Get("token")]
	s.mu.Unlock()
	if !found || (!k.Exp.IsZero() && time.Now().After(k.Exp)) {
		writeJSON(w, http.StatusOK, map[string]any{"active": false})
		return
	}
	out := map[string]any{
		"active": true, "token_type": "api_key", "sub": k.Sub, "key_id": k.KeyID,
		"client_id": "gateway", "scope": k.Scope, "rate_limit_per_minute": 100,
	}
	if !k.Exp.IsZero() {
		out["exp"] = k.Exp.Unix()
	}
	writeJSON(w, http.StatusOK, out)
}

func oauthErr(w http.ResponseWriter, code string) { oauthErrStatus(w, http.StatusBadRequest, code) }

func oauthErrStatus(w http.ResponseWriter, status int, code string) {
	writeJSON(w, status, map[string]string{"error": code})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func mustJSON(t testing.TB, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func b64(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

func randToken(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(fmt.Sprintf("rand: %v", err))
	}
	return b64(b)
}
