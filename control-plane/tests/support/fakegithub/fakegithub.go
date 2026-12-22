// Package fakegithub is an in-process GitHub: the App API (JWT-authenticated
// installation tokens, repositories, check runs), the OAuth web flow, the
// "install the app" redirect, a webhook sender, and real git served over smart
// HTTP only to holders of a valid installation token.
//
// It checks the control plane's behaviour rather than just accepting it: app
// JWTs are verified against the app's public key, tokens expire and carry the
// permissions that were requested, and every call is recorded.
package fakegithub

import (
	"bytes"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"net/url"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	jose "github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"

	"transform-deploy/control-plane/internal/gitprovider"
	"transform-deploy/control-plane/tests/support"
)

// Installation is an installation of the app.
type Installation struct {
	ID        int64
	Login     string
	Type      string
	Suspended bool
	Deleted   bool
	Repos     []int64
}

// Repo is a hosted repository backed by a bare git repository.
type Repo struct {
	ID            int64
	FullName      string
	DefaultBranch string
	bare          string
	source        *support.Repo
	syncMu        sync.Mutex // concurrent pushes must not fight over the bare repository's ref locks
}

// User is a GitHub account that can sign in with OAuth.
type User struct {
	ID            int64
	Login         string
	Installations map[int64]bool // installations the user can access
}

// CheckRun is a check run as the control plane last reported it.
type CheckRun struct {
	ID          int64
	Repo        string
	Name        string
	HeadSHA     string
	Status      string
	Conclusion  string
	Title       string
	Summary     string
	Annotations []map[string]any
	Updates     int
}

// Request is one recorded API call.
type Request struct {
	Method, Path string
	Auth         string // "app-jwt", "installation", "user", "basic", "none"
	Installation int64
}

type issued struct {
	installation int64
	perms        map[string]string
	expires      time.Time
}

// Server is the fake.
type Server struct {
	unsigned bool
	*httptest.Server
	t testing.TB

	AppID         int64
	AppSlug       string
	ClientID      string
	ClientSecret  string
	WebhookSecret []byte
	CallbackURL   string        // where "install" and OAuth redirect back to
	TokenTTL      time.Duration // lifetime of installation tokens

	appKey      *rsa.PrivateKey
	root        string
	gitBin      string
	mu          sync.Mutex
	nextID      int64
	insts       map[int64]*Installation
	repos       map[int64]*Repo
	byName      map[string]*Repo
	users       map[int64]*User
	loginAs     int64
	nextIns     int64
	codes       map[string]int64 // oauth code -> user id
	utokens     map[string]int64 // user token -> user id
	tokens      map[string]*issued
	runs        []*CheckRun
	deployments []*Deployment
	reqs        []Request
	tokensN     int
	fail        []*injected
}

type injected struct {
	prefix string
	status int
	left   int
	header http.Header
}

var (
	keyOnce sync.Once
	appKey  *rsa.PrivateKey
)

// New starts the fake. The app has id 4242, slug "transform-test".
func New(t testing.TB) *Server {
	t.Helper()
	support.RequireGit(t)
	keyOnce.Do(func() {
		k, err := rsa.GenerateKey(rand.Reader, 2048)
		if err != nil {
			panic(err)
		}
		appKey = k
	})
	backend, err := gitExecPath()
	if err != nil {
		t.Skipf("git http-backend not available: %v", err)
	}
	s := &Server{
		t: t, AppID: 4242, AppSlug: "transform-test", ClientID: "Iv1.fake", ClientSecret: "fake-client-secret",
		WebhookSecret: []byte("whsec-0123456789abcdef"), TokenTTL: time.Hour,
		appKey: appKey, root: t.TempDir(), gitBin: backend, nextID: 1000,
		insts: map[int64]*Installation{}, repos: map[int64]*Repo{}, byName: map[string]*Repo{},
		users: map[int64]*User{}, codes: map[string]int64{}, utokens: map[string]int64{}, tokens: map[string]*issued{},
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /app/installations/{id}/access_tokens", s.accessToken)
	mux.HandleFunc("GET /app/installations/{id}", s.getInstallation)
	mux.HandleFunc("GET /installation/repositories", s.installationRepos)
	mux.HandleFunc("GET /repositories/{id}", s.getRepo)
	mux.HandleFunc("GET /repos/{owner}/{name}/branches/{branch}", s.getBranch)
	mux.HandleFunc("GET /repos/{owner}/{name}/contents/{path...}", s.getContents)
	mux.HandleFunc("GET /repos/{owner}/{name}/commits/{sha}", s.getCommit)
	mux.HandleFunc("GET /repos/{owner}/{name}/compare/{basehead}", s.compare)
	mux.HandleFunc("POST /repos/{owner}/{name}/deployments", s.createDeployment)
	mux.HandleFunc("POST /repos/{owner}/{name}/deployments/{id}/statuses", s.createDeploymentStatus)
	mux.HandleFunc("POST /repos/{owner}/{name}/check-runs", s.createCheckRun)
	mux.HandleFunc("PATCH /repos/{owner}/{name}/check-runs/{id}", s.updateCheckRun)
	mux.HandleFunc("GET /user", s.getUser)
	mux.HandleFunc("GET /user/installations", s.userInstallations)
	mux.HandleFunc("GET /login/oauth/authorize", s.authorize)
	mux.HandleFunc("POST /login/oauth/access_token", s.exchange)
	mux.HandleFunc("GET /apps/{slug}/installations/new", s.installPage)
	mux.HandleFunc("/", s.git)
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.injectedFailure(w, r) {
			return
		}
		mux.ServeHTTP(w, r)
	}))
	t.Cleanup(s.Close)
	return s
}

func gitExecPath() (string, error) {
	out, err := exec.Command("git", "--exec-path").Output() //nolint:gosec,noctx // fixed arguments in a test helper
	if err != nil {
		return "", err
	}
	p := filepath.Join(strings.TrimSpace(string(out)), "git-http-backend")
	if _, err := exec.LookPath(p); err != nil {
		return "", err
	}
	return p, nil
}

// PrivateKeyPEM is the app's private key, to configure the control plane with.
func (s *Server) PrivateKeyPEM() []byte {
	return pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(s.appKey)})
}

// Provider returns a real GitHub client pointed at this fake.
func (s *Server) Provider() *gitprovider.GitHub {
	p, err := gitprovider.NewGitHub(gitprovider.Config{
		AppID: s.AppID, AppSlug: s.AppSlug, ClientID: s.ClientID, ClientSecret: s.ClientSecret,
		APIURL: s.URL, WebURL: s.URL, PrivateKeyPEM: s.PrivateKeyPEM(),
	})
	if err != nil {
		s.t.Fatal(err)
	}
	return p
}

func (s *Server) id() int64 { s.nextID++; return s.nextID }

// AddInstallation registers an installation of the app.
func (s *Server) AddInstallation(login, typ string) *Installation {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := &Installation{ID: s.id(), Login: login, Type: typ}
	s.insts[i.ID] = i
	return i
}

// AddRepo publishes src as owner/name and lets the installation access it.
func (s *Server) AddRepo(inst *Installation, fullName string, src *support.Repo) *Repo {
	s.mu.Lock()
	defer s.mu.Unlock()
	r := &Repo{ID: s.id(), FullName: fullName, DefaultBranch: "main", bare: filepath.Join(s.root, fullName+".git"), source: src}
	src.GitIn(s.root, "clone", "-q", "--bare", src.Dir, r.bare)
	src.GitIn(r.bare, "config", "uploadpack.allowFilter", "true")
	src.GitIn(r.bare, "config", "uploadpack.allowAnySHA1InWant", "true")
	s.repos[r.ID] = r
	s.byName[fullName] = r
	inst.Repos = append(inst.Repos, r.ID)
	return r
}

// AddPhantomRepos registers n repositories with no git behind them, for listing and pagination tests.
func (s *Server) AddPhantomRepos(inst *Installation, n int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range n {
		r := &Repo{ID: s.id(), FullName: fmt.Sprintf("phantom/repo-%04d", i), DefaultBranch: "main"}
		s.repos[r.ID] = r
		s.byName[r.FullName] = r
		inst.Repos = append(inst.Repos, r.ID)
	}
}

// HeadSHA is the tip of the hosted default branch.
func (r *Repo) HeadSHA() string { return r.source.Head() }

// Sync copies the source repository's refs into the hosted one, like a push.
func (r *Repo) Sync() {
	r.syncMu.Lock()
	defer r.syncMu.Unlock()
	r.source.GitIn(r.bare, "fetch", "-q", "--force", r.source.Dir, "+refs/*:refs/*")
}

// CloneURL is what GitHub would report as the repository's clone_url.
func (s *Server) CloneURL(r *Repo) string { return s.URL + "/" + r.FullName + ".git" }

// AddUser registers an account that can sign in and access the given installations.
func (s *Server) AddUser(login string, installations ...*Installation) *User {
	s.mu.Lock()
	defer s.mu.Unlock()
	u := &User{ID: s.id(), Login: login, Installations: map[int64]bool{}}
	for _, i := range installations {
		u.Installations[i.ID] = true
	}
	s.users[u.ID] = u
	if s.loginAs == 0 {
		s.loginAs = u.ID
	}
	return u
}

// LoginAs picks who the OAuth authorize step signs in; nil makes the user decline.
func (s *Server) LoginAs(u *User) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.loginAs = 0
	if u != nil {
		s.loginAs = u.ID
	}
}

// InstallOnNext makes the next visit to the "install the app" page install into inst.
func (s *Server) InstallOnNext(inst *Installation) { s.mu.Lock(); s.nextIns = inst.ID; s.mu.Unlock() }

// Suspend and Delete change an installation's state.
func (s *Server) Suspend(inst *Installation, v bool) { s.mu.Lock(); inst.Suspended = v; s.mu.Unlock() }
func (s *Server) Delete(inst *Installation)          { s.mu.Lock(); inst.Deleted = true; s.mu.Unlock() }

// CheckRuns returns the recorded check runs for a repository, oldest first.
func (s *Server) CheckRuns(fullName string) []CheckRun {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []CheckRun
	for _, c := range s.runs {
		if c.Repo == fullName {
			out = append(out, *c)
		}
	}
	return out
}

// Requests returns every recorded API call.
func (s *Server) Requests() []Request {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Request(nil), s.reqs...)
}

// TokensIssued counts installation tokens handed out.
func (s *Server) TokensIssued() int { s.mu.Lock(); defer s.mu.Unlock(); return s.tokensN }

// ExpireTokens makes every issued installation token invalid.
func (s *Server) ExpireTokens() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, t := range s.tokens {
		t.expires = time.Now().Add(-time.Minute)
	}
}

// FailNext makes the next n requests whose path starts with prefix answer status.
func (s *Server) FailNext(prefix string, status, n int, header http.Header) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.fail = append(s.fail, &injected{prefix: prefix, status: status, left: n, header: header})
}

func (s *Server) injectedFailure(w http.ResponseWriter, r *http.Request) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, f := range s.fail {
		if f.left > 0 && strings.HasPrefix(r.URL.Path, f.prefix) {
			f.left--
			for k, vs := range f.header {
				for _, v := range vs {
					w.Header().Add(k, v)
				}
			}
			http.Error(w, "injected failure", f.status)
			return true
		}
	}
	return false
}

func (s *Server) record(r *http.Request, auth string, inst int64) {
	s.mu.Lock()
	s.reqs = append(s.reqs, Request{Method: r.Method, Path: r.URL.Path, Auth: auth, Installation: inst})
	s.mu.Unlock()
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func deny(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"message": msg})
}

func bearer(r *http.Request) string {
	v, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok {
		return ""
	}
	return v
}

// appAuth verifies the app JWT the way GitHub does.
func (s *Server) appAuth(w http.ResponseWriter, r *http.Request) bool {
	raw := bearer(r)
	tok, err := jwt.ParseSigned(raw, []jose.SignatureAlgorithm{jose.RS256})
	if err != nil {
		deny(w, 401, "a JSON web token could not be decoded")
		return false
	}
	var c jwt.Claims
	if err := tok.Claims(&s.appKey.PublicKey, &c); err != nil {
		deny(w, 401, "signature mismatch")
		return false
	}
	now := time.Now()
	switch {
	case c.Issuer != strconv.FormatInt(s.AppID, 10):
		deny(w, 401, "wrong issuer")
	case c.Expiry == nil || c.IssuedAt == nil:
		deny(w, 401, "exp and iat are required")
	case now.After(c.Expiry.Time()):
		deny(w, 401, "token expired")
	case c.IssuedAt.Time().After(now):
		deny(w, 401, "'Issued at' claim ('iat') must be an Integer representing the time that the assertion was issued")
	case c.Expiry.Time().Sub(now) > 10*time.Minute:
		deny(w, 401, "'Expiration time' claim ('exp') is too far in the future")
	default:
		s.record(r, "app-jwt", 0)
		return true
	}
	return false
}

func (s *Server) installationFromPath(w http.ResponseWriter, r *http.Request) *Installation {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	s.mu.Lock()
	defer s.mu.Unlock()
	i := s.insts[id]
	if i == nil || i.Deleted {
		deny(w, 404, "Not Found")
		return nil
	}
	return i
}

func (s *Server) accessToken(w http.ResponseWriter, r *http.Request) {
	if !s.appAuth(w, r) {
		return
	}
	i := s.installationFromPath(w, r)
	if i == nil {
		return
	}
	if i.Suspended {
		deny(w, 403, "This installation has been suspended")
		return
	}
	var body struct {
		Permissions map[string]string `json:"permissions"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	tok := "ghs_" + randHex(16)
	s.mu.Lock()
	s.tokens[tok] = &issued{installation: i.ID, perms: body.Permissions, expires: time.Now().Add(s.TokenTTL)}
	s.tokensN++
	s.mu.Unlock()
	writeJSON(w, 201, map[string]any{"token": tok, "expires_at": time.Now().Add(s.TokenTTL).UTC().Format(time.RFC3339), "permissions": body.Permissions})
}

func (s *Server) getInstallation(w http.ResponseWriter, r *http.Request) {
	if !s.appAuth(w, r) {
		return
	}
	i := s.installationFromPath(w, r)
	if i == nil {
		return
	}
	writeJSON(w, 200, instJSON(i))
}

func instJSON(i *Installation) map[string]any {
	m := map[string]any{"id": i.ID, "account": map[string]any{"login": i.Login, "type": i.Type}}
	if i.Suspended {
		m["suspended_at"] = time.Now().UTC().Format(time.RFC3339)
	}
	return m
}

// instAuth resolves an installation token to its installation and permissions.
func (s *Server) instAuth(w http.ResponseWriter, r *http.Request, perm, level string) (*Installation, bool) {
	tok := bearer(r)
	s.mu.Lock()
	t := s.tokens[tok]
	var inst *Installation
	if t != nil {
		inst = s.insts[t.installation]
	}
	s.mu.Unlock()
	if t == nil || time.Now().After(t.expires) || inst == nil || inst.Deleted || inst.Suspended {
		deny(w, 401, "Bad credentials")
		return nil, false
	}
	have := t.perms[perm]
	if perm != "" && have != level && (level != "read" || have != "write") {
		deny(w, 403, "Resource not accessible by integration")
		return nil, false
	}
	s.record(r, "installation", inst.ID)
	return inst, true
}

func (s *Server) installationRepos(w http.ResponseWriter, r *http.Request) {
	inst, ok := s.instAuth(w, r, "metadata", "read")
	if !ok {
		return
	}
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	per, _ := strconv.Atoi(r.URL.Query().Get("per_page"))
	if page < 1 {
		page = 1
	}
	if per < 1 || per > 100 {
		per = 30
	}
	s.mu.Lock()
	var all []map[string]any
	for _, id := range inst.Repos {
		all = append(all, s.repoJSON(s.repos[id]))
	}
	s.mu.Unlock()
	lo, hi := min((page-1)*per, len(all)), min(page*per, len(all))
	writeJSON(w, 200, map[string]any{"total_count": len(all), "repositories": all[lo:hi]})
}

func (s *Server) repoJSON(r *Repo) map[string]any {
	return map[string]any{"id": r.ID, "full_name": r.FullName, "default_branch": r.DefaultBranch,
		"clone_url": s.URL + "/" + r.FullName + ".git", "private": true, "archived": false}
}

// SetUnsigned makes every commit report an unverified signature.
func (s *Server) SetUnsigned(unsigned bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.unsigned = unsigned
}

func (s *Server) getCommit(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.instAuth(w, r, "contents", "read"); !ok {
		return
	}
	s.mu.Lock()
	unsigned := s.unsigned
	s.mu.Unlock()
	writeJSON(w, 200, map[string]any{"sha": r.PathValue("sha"), "commit": map[string]any{"verification": map[string]any{"verified": !unsigned}}})
}

func (s *Server) getContents(w http.ResponseWriter, r *http.Request) {
	inst, ok := s.instAuth(w, r, "contents", "read")
	if !ok {
		return
	}
	full := r.PathValue("owner") + "/" + r.PathValue("name")
	s.mu.Lock()
	var repo *Repo
	for _, id := range inst.Repos {
		if s.repos[id].FullName == full {
			repo = s.repos[id]
		}
	}
	s.mu.Unlock()
	if repo == nil {
		deny(w, 404, "Not Found")
		return
	}
	data, err := exec.Command("git", "-C", repo.bare, "cat-file", "blob", r.URL.Query().Get("ref")+":"+r.PathValue("path")).Output()
	if err != nil {
		deny(w, 404, "Not Found")
		return
	}
	writeJSON(w, 200, map[string]any{"type": "file", "encoding": "base64", "content": base64.StdEncoding.EncodeToString(data)})
}

func (s *Server) getRepo(w http.ResponseWriter, r *http.Request) {
	inst, ok := s.instAuth(w, r, "metadata", "read")
	if !ok {
		return
	}
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	s.mu.Lock()
	repo := s.repos[id]
	allowed := false
	for _, rid := range inst.Repos {
		allowed = allowed || rid == id
	}
	var out map[string]any
	if repo != nil && allowed {
		out = s.repoJSON(repo)
	}
	s.mu.Unlock()
	if out == nil {
		deny(w, 404, "Not Found")
		return
	}
	writeJSON(w, 200, out)
}

func (s *Server) getBranch(w http.ResponseWriter, r *http.Request) {
	inst, ok := s.instAuth(w, r, "contents", "read")
	if !ok {
		return
	}
	full := r.PathValue("owner") + "/" + r.PathValue("name")
	s.mu.Lock()
	repo := s.byName[full]
	s.mu.Unlock()
	if repo == nil || !s.instHasRepo(inst, full) {
		deny(w, 404, "Not Found")
		return
	}
	out, err := exec.CommandContext(r.Context(), "git", "--git-dir", repo.bare, "rev-parse", "--verify", "-q", "refs/heads/"+r.PathValue("branch")+"^{commit}").Output() //nolint:gosec // test fake; the branch is a single path segment
	if err != nil {
		deny(w, 404, "Branch not found")
		return
	}
	writeJSON(w, 200, map[string]any{"name": r.PathValue("branch"), "commit": map[string]any{"sha": strings.TrimSpace(string(out))}})
}

// compare answers GET /repos/{owner}/{name}/compare/{base}...{head} with the parts the control plane reads: the
// status and the base commit.
func (s *Server) compare(w http.ResponseWriter, r *http.Request) {
	inst, ok := s.instAuth(w, r, "contents", "read")
	if !ok {
		return
	}
	full := r.PathValue("owner") + "/" + r.PathValue("name")
	s.mu.Lock()
	repo := s.byName[full]
	s.mu.Unlock()
	base, head, found := strings.Cut(r.PathValue("basehead"), "...")
	if repo == nil || !s.instHasRepo(inst, full) || !found || strings.HasPrefix(base, "-") {
		deny(w, 404, "Not Found")
		return
	}
	rev := func(name string) (string, bool) {
		out, err := exec.CommandContext(r.Context(), "git", "--git-dir", repo.bare, "rev-parse", "--verify", "-q", name+"^{commit}").Output() //nolint:gosec // test fake; base is hex-only after the check above in the caller, head is a branch name
		return strings.TrimSpace(string(out)), err == nil
	}
	b, ok1 := rev(base)
	h, ok2 := rev("refs/heads/" + head)
	if !ok1 || !ok2 {
		deny(w, 404, "Not Found")
		return
	}
	status := "diverged"
	switch {
	case b == h:
		status = "identical"
	case exec.CommandContext(r.Context(), "git", "--git-dir", repo.bare, "merge-base", "--is-ancestor", b, h).Run() == nil:
		status = "ahead"
	case exec.CommandContext(r.Context(), "git", "--git-dir", repo.bare, "merge-base", "--is-ancestor", h, b).Run() == nil:
		status = "behind"
	}
	writeJSON(w, 200, map[string]any{"status": status, "base_commit": map[string]any{"sha": b}})
}

func (s *Server) createCheckRun(w http.ResponseWriter, r *http.Request) {
	inst, ok := s.instAuth(w, r, "checks", "write")
	if !ok {
		return
	}
	full := r.PathValue("owner") + "/" + r.PathValue("name")
	if !s.instHasRepo(inst, full) {
		deny(w, 404, "Not Found")
		return
	}
	var in struct {
		Name, HeadSHA, Status, Conclusion string
		Output                            struct {
			Title, Summary string
			Annotations    []map[string]any
		}
	}
	var raw map[string]any
	data := new(bytes.Buffer)
	_, _ = data.ReadFrom(r.Body)
	_ = json.Unmarshal(data.Bytes(), &raw)
	_ = json.Unmarshal(data.Bytes(), &in)
	in.HeadSHA, _ = raw["head_sha"].(string)
	s.mu.Lock()
	c := &CheckRun{ID: s.id(), Repo: full, Name: in.Name, HeadSHA: in.HeadSHA, Status: in.Status, Conclusion: in.Conclusion,
		Title: in.Output.Title, Summary: in.Output.Summary, Annotations: in.Output.Annotations}
	s.runs = append(s.runs, c)
	s.mu.Unlock()
	writeJSON(w, 201, map[string]any{"id": c.ID})
}

// Deployment is a deployment recorded through the API.
type Deployment struct {
	ID          int64
	Repo        string
	Ref         string
	Environment string
	Production  bool
	// Statuses are the states reported, in order.
	Statuses []string
}

// Deployments returns the deployments recorded for a repository.
func (s *Server) Deployments(fullName string) []Deployment {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []Deployment
	for _, d := range s.deployments {
		if d.Repo == fullName {
			c := *d
			c.Statuses = append([]string(nil), d.Statuses...)
			out = append(out, c)
		}
	}
	return out
}

func (s *Server) createDeployment(w http.ResponseWriter, r *http.Request) {
	inst, ok := s.instAuth(w, r, "deployments", "write")
	if !ok {
		return
	}
	full := r.PathValue("owner") + "/" + r.PathValue("name")
	if !s.instHasRepo(inst, full) {
		deny(w, 404, "Not Found")
		return
	}
	var in struct {
		Ref                   string `json:"ref"`
		Environment           string `json:"environment"`
		ProductionEnvironment bool   `json:"production_environment"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil || in.Ref == "" {
		deny(w, 422, "Validation Failed")
		return
	}
	s.mu.Lock()
	d := &Deployment{ID: s.id(), Repo: full, Ref: in.Ref, Environment: in.Environment, Production: in.ProductionEnvironment}
	s.deployments = append(s.deployments, d)
	s.mu.Unlock()
	writeJSON(w, 201, map[string]any{"id": d.ID})
}

func (s *Server) createDeploymentStatus(w http.ResponseWriter, r *http.Request) {
	inst, ok := s.instAuth(w, r, "deployments", "write")
	if !ok {
		return
	}
	full := r.PathValue("owner") + "/" + r.PathValue("name")
	if !s.instHasRepo(inst, full) {
		deny(w, 404, "Not Found")
		return
	}
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	var in struct {
		State string `json:"state"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil || in.State == "" {
		deny(w, 422, "Validation Failed")
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, d := range s.deployments {
		if d.ID == id && d.Repo == full {
			d.Statuses = append(d.Statuses, in.State)
			writeJSON(w, 201, map[string]any{"id": s.id(), "state": in.State})
			return
		}
	}
	deny(w, 404, "Not Found")
}

func (s *Server) updateCheckRun(w http.ResponseWriter, r *http.Request) {
	inst, ok := s.instAuth(w, r, "checks", "write")
	if !ok {
		return
	}
	full := r.PathValue("owner") + "/" + r.PathValue("name")
	if !s.instHasRepo(inst, full) {
		deny(w, 404, "Not Found")
		return
	}
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	var in struct {
		Status, Conclusion string
		Output             struct {
			Title, Summary string
			Annotations    []map[string]any
		}
	}
	_ = json.NewDecoder(r.Body).Decode(&in)
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, c := range s.runs {
		if c.ID == id && c.Repo == full {
			c.Status, c.Conclusion, c.Title, c.Summary = in.Status, in.Conclusion, in.Output.Title, in.Output.Summary
			c.Annotations = in.Output.Annotations
			c.Updates++
			writeJSON(w, 200, map[string]any{"id": c.ID})
			return
		}
	}
	deny(w, 404, "Not Found")
}

func (s *Server) instHasRepo(inst *Installation, full string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	repo := s.byName[full]
	if repo == nil {
		return false
	}
	for _, id := range inst.Repos {
		if id == repo.ID {
			return true
		}
	}
	return false
}

func (s *Server) userFromToken(w http.ResponseWriter, r *http.Request) *User {
	s.mu.Lock()
	uid := s.utokens[bearer(r)]
	u := s.users[uid]
	s.mu.Unlock()
	if u == nil {
		deny(w, 401, "Bad credentials")
		return nil
	}
	s.record(r, "user", 0)
	return u
}

func (s *Server) getUser(w http.ResponseWriter, r *http.Request) {
	if u := s.userFromToken(w, r); u != nil {
		writeJSON(w, 200, map[string]any{"id": u.ID, "login": u.Login})
	}
}

func (s *Server) userInstallations(w http.ResponseWriter, r *http.Request) {
	u := s.userFromToken(w, r)
	if u == nil {
		return
	}
	s.mu.Lock()
	var list []map[string]any
	for id := range u.Installations {
		if i := s.insts[id]; i != nil && !i.Deleted {
			list = append(list, instJSON(i))
		}
	}
	s.mu.Unlock()
	writeJSON(w, 200, map[string]any{"total_count": len(list), "installations": list})
}

func (s *Server) authorize(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	if q.Get("client_id") != s.ClientID || q.Get("redirect_uri") == "" {
		http.Error(w, "bad client or redirect", http.StatusBadRequest)
		return
	}
	s.mu.Lock()
	uid := s.loginAs
	code := "code_" + randHex(12)
	if uid != 0 {
		s.codes[code] = uid
	}
	s.mu.Unlock()
	u, _ := url.Parse(q.Get("redirect_uri"))
	v := u.Query()
	if uid == 0 {
		v.Set("error", "access_denied")
	} else {
		v.Set("code", code)
	}
	v.Set("state", q.Get("state"))
	u.RawQuery = v.Encode()
	http.Redirect(w, r, u.String(), http.StatusFound)
}

func (s *Server) exchange(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	if r.PostForm.Get("client_id") != s.ClientID || r.PostForm.Get("client_secret") != s.ClientSecret {
		writeJSON(w, 200, map[string]string{"error": "incorrect_client_credentials"})
		return
	}
	s.mu.Lock()
	uid, ok := s.codes[r.PostForm.Get("code")]
	delete(s.codes, r.PostForm.Get("code"))
	tok := "ghu_" + randHex(16)
	if ok {
		s.utokens[tok] = uid
	}
	s.mu.Unlock()
	if !ok {
		writeJSON(w, 200, map[string]string{"error": "bad_verification_code"})
		return
	}
	writeJSON(w, 200, map[string]string{"access_token": tok, "token_type": "bearer"})
}

// installPage simulates installing the app and GitHub sending the browser back
// to the app's callback with the installation id, the state, and an OAuth code.
func (s *Server) installPage(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	id, uid := s.nextIns, s.loginAs
	code := "code_" + randHex(12)
	if uid != 0 {
		s.codes[code] = uid
	}
	s.mu.Unlock()
	if id == 0 || s.CallbackURL == "" {
		http.Error(w, "fake: nothing to install", http.StatusBadRequest)
		return
	}
	u, _ := url.Parse(s.CallbackURL)
	v := u.Query()
	v.Set("installation_id", strconv.FormatInt(id, 10))
	v.Set("setup_action", "install")
	v.Set("code", code)
	v.Set("state", r.URL.Query().Get("state"))
	u.RawQuery = v.Encode()
	http.Redirect(w, r, u.String(), http.StatusFound)
}

// git serves repositories over smart HTTP to holders of a valid installation token.
func (s *Server) git(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/")
	i := strings.Index(rest, ".git/")
	if i < 0 {
		http.NotFound(w, r)
		return
	}
	full := rest[:i]
	user, pass, ok := r.BasicAuth()
	s.mu.Lock()
	t := s.tokens[pass]
	var inst *Installation
	if t != nil {
		inst = s.insts[t.installation]
	}
	s.mu.Unlock()
	if !ok || user != "x-access-token" || t == nil || time.Now().After(t.expires) || inst == nil || inst.Deleted || inst.Suspended ||
		(t.perms["contents"] != "read" && t.perms["contents"] != "write") || !s.instHasRepo(inst, full) {
		s.record(r, "none", 0)
		w.Header().Set("WWW-Authenticate", `Basic realm="GitHub"`)
		http.Error(w, "Authentication required", http.StatusUnauthorized)
		return
	}
	s.record(r, "basic", inst.ID)
	h := &cgi.Handler{
		Path: s.gitBin, Root: "", Dir: s.root,
		Env:        []string{"GIT_PROJECT_ROOT=" + s.root, "GIT_HTTP_EXPORT_ALL=1", "GIT_CONFIG_NOSYSTEM=1"},
		InheritEnv: []string{"PATH"},
	}
	h.ServeHTTP(w, r)
}

// PushEvent is what a push webhook carries (the fields the control plane reads).
type PushEvent struct {
	Installation *Installation
	Repo         *Repo
	Ref          string
	Before       string
	After        string
	Message      string
	Pusher       string
	Deleted      bool
	Forced       bool
	DeliveryID   string // optional: reuse one to simulate a redelivery
}

// Delivery is the outcome of sending one webhook.
type Delivery struct {
	ID     string
	Status int
	Body   string
}

// SendPush syncs the hosted repository (so the new commits exist) and delivers a signed push event.
func (s *Server) SendPush(target string, e PushEvent) Delivery {
	e.Repo.Sync()
	payload := map[string]any{
		"ref": e.Ref, "before": e.Before, "after": e.After, "deleted": e.Deleted, "forced": e.Forced,
		"repository":   map[string]any{"id": e.Repo.ID, "full_name": e.Repo.FullName, "default_branch": e.Repo.DefaultBranch},
		"installation": map[string]any{"id": e.Installation.ID},
		"head_commit":  map[string]any{"message": e.Message},
		"pusher":       map[string]any{"name": e.Pusher},
	}
	return s.Send(target, "push", e.DeliveryID, payload)
}

// Send delivers any event with a valid signature. An empty delivery id is generated.
func (s *Server) Send(target, event, deliveryID string, payload any) Delivery {
	raw, err := json.Marshal(payload)
	if err != nil {
		s.t.Fatal(err)
	}
	return s.SendRaw(target, event, deliveryID, raw, gitprovider.Sign(s.WebhookSecret, raw))
}

// SendRaw delivers a body with an explicit signature header (possibly wrong).
func (s *Server) SendRaw(target, event, deliveryID string, body []byte, signature string) Delivery {
	if deliveryID == "" {
		deliveryID = fmt.Sprintf("%s-%s", randHex(4), randHex(4))
	}
	req, err := http.NewRequestWithContext(s.t.Context(), http.MethodPost, target+"/webhooks/github", bytes.NewReader(body))
	if err != nil {
		s.t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-GitHub-Event", event)
	req.Header.Set("X-GitHub-Delivery", deliveryID)
	if signature != "" {
		req.Header.Set("X-Hub-Signature-256", signature)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		s.t.Fatalf("deliver webhook: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	var buf bytes.Buffer
	_, _ = buf.ReadFrom(resp.Body)
	return Delivery{ID: deliveryID, Status: resp.StatusCode, Body: buf.String()}
}

func randHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}

// AppOption configures the control plane to use this fake as its GitHub, and
// points the fake's install and OAuth redirects at the control plane.
func (s *Server) AppOption() support.AppOption {
	return func(env map[string]string) {
		s.CallbackURL = env["CP_PUBLIC_URL"] + "/auth/github/callback"
		env["CP_GITHUB_APP_ID"] = strconv.FormatInt(s.AppID, 10)
		env["CP_GITHUB_APP_SLUG"] = s.AppSlug
		env["CP_GITHUB_PRIVATE_KEY"] = string(s.PrivateKeyPEM())
		env["CP_GITHUB_WEBHOOK_SECRET"] = string(s.WebhookSecret)
		env["CP_GITHUB_CLIENT_ID"] = s.ClientID
		env["CP_GITHUB_CLIENT_SECRET"] = s.ClientSecret
		env["CP_GITHUB_API_URL"] = s.URL
		env["CP_GITHUB_WEB_URL"] = s.URL
		env["CP_MIRROR_DIR"] = s.mirrorDir()
	}
}

func (s *Server) mirrorDir() string { return filepath.Join(s.t.TempDir(), "mirrors") }
