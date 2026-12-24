package gitprovider

import (
	"bytes"
	"context"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	jose "github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
	"golang.org/x/sync/singleflight"
)

// GitHub implements Provider for a GitHub App.
type GitHub struct {
	AppID        int64
	AppSlug      string
	ClientID     string
	ClientSecret string
	APIURL       string // https://api.github.com
	WebURL       string // https://github.com
	HTTP         *http.Client
	Now          func() time.Time

	key *rsa.PrivateKey

	sf     singleflight.Group
	mu     sync.Mutex
	tokens map[tokenKey]Token
	jwt    Token
}

type tokenKey struct {
	installation int64
	scope        Scope
}

// Config configures a GitHub provider.
type Config struct {
	AppID         int64
	AppSlug       string
	ClientID      string
	ClientSecret  string
	APIURL        string
	WebURL        string
	PrivateKeyPEM []byte // PKCS#1 or PKCS#8
	HTTP          *http.Client
}

// NewGitHub parses the app's private key and builds the provider.
func NewGitHub(c Config) (*GitHub, error) {
	block, _ := pem.Decode(c.PrivateKeyPEM)
	if block == nil {
		return nil, errors.New("github private key is not PEM")
	}
	var key *rsa.PrivateKey
	if k, err := x509.ParsePKCS1PrivateKey(block.Bytes); err == nil {
		key = k
	} else if k8, err8 := x509.ParsePKCS8PrivateKey(block.Bytes); err8 == nil {
		rk, ok := k8.(*rsa.PrivateKey)
		if !ok {
			return nil, errors.New("github private key is not RSA")
		}
		key = rk
	} else {
		return nil, errors.New("github private key cannot be parsed")
	}
	g := &GitHub{
		AppID: c.AppID, AppSlug: c.AppSlug, ClientID: c.ClientID, ClientSecret: c.ClientSecret,
		APIURL: strings.TrimRight(c.APIURL, "/"), WebURL: strings.TrimRight(c.WebURL, "/"),
		HTTP: c.HTTP, key: key, tokens: map[tokenKey]Token{},
	}
	if g.HTTP == nil {
		g.HTTP = &http.Client{Timeout: 20 * time.Second}
	}
	return g, nil
}

func (g *GitHub) now() time.Time {
	if g.Now != nil {
		return g.Now()
	}
	return time.Now()
}

// appJWT returns a JWT that authenticates as the app, cached for most of its life.
func (g *GitHub) appJWT() (string, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	now := g.now()
	if g.jwt.Value != "" && now.Add(time.Minute).Before(g.jwt.ExpiresAt) {
		return g.jwt.Value, nil
	}
	sig, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: g.key}, (&jose.SignerOptions{}).WithType("JWT"))
	if err != nil {
		return "", err
	}
	exp := now.Add(9 * time.Minute) // GitHub allows at most 10
	raw, err := jwt.Signed(sig).Claims(jwt.Claims{
		Issuer:   strconv.FormatInt(g.AppID, 10),
		IssuedAt: jwt.NewNumericDate(now.Add(-time.Minute)), // tolerate clock drift
		Expiry:   jwt.NewNumericDate(exp),
	}).Serialize()
	if err != nil {
		return "", err
	}
	g.jwt = Token{Value: raw, ExpiresAt: exp}
	return raw, nil
}

var scopePermissions = map[Scope]map[string]string{
	ScopeResolve: {"metadata": "read", "contents": "read", "checks": "write"},
	ScopeBuild:   {"metadata": "read", "contents": "read"},
	ScopeDeploy:  {"metadata": "read", "deployments": "write"},
}

// InstallationToken implements Provider. Tokens are cached per installation and
// scope until five minutes before they expire; concurrent callers share one request.
func (g *GitHub) InstallationToken(ctx context.Context, installationID int64, scope Scope) (Token, error) {
	perms, ok := scopePermissions[scope]
	if !ok {
		return Token{}, fmt.Errorf("unknown token scope %q", scope)
	}
	k := tokenKey{installationID, scope}
	g.mu.Lock()
	t, ok := g.tokens[k]
	g.mu.Unlock()
	if ok && g.now().Add(5*time.Minute).Before(t.ExpiresAt) {
		return t, nil
	}
	v, err, _ := g.sf.Do(fmt.Sprintf("%d/%s", installationID, scope), func() (any, error) {
		jwtStr, err := g.appJWT()
		if err != nil {
			return nil, err
		}
		var out struct {
			Token     string    `json:"token"`
			ExpiresAt time.Time `json:"expires_at"`
		}
		path := fmt.Sprintf("/app/installations/%d/access_tokens", installationID)
		if err := g.call(context.WithoutCancel(ctx), http.MethodPost, path, jwtStr, map[string]any{"permissions": perms}, &out); err != nil {
			if errors.Is(err, ErrNotFound) {
				return nil, ErrInstallationGone
			}
			return nil, err
		}
		if out.Token == "" {
			return nil, errors.New("github returned an empty installation token")
		}
		tok := Token{Value: out.Token, ExpiresAt: out.ExpiresAt}
		g.mu.Lock()
		g.tokens[k] = tok
		g.mu.Unlock()
		return tok, nil
	})
	if err != nil {
		return Token{}, err
	}
	return v.(Token), nil
}

// withToken runs fn with an installation token. A 401 means the cached token was
// revoked or expired early: it is dropped and fn runs once more with a fresh
// one. A second 401 means the installation itself is unusable.
func (g *GitHub) withToken(ctx context.Context, installationID int64, scope Scope, fn func(token string) error) error {
	for attempt := 0; ; attempt++ {
		tok, err := g.InstallationToken(ctx, installationID, scope)
		if err != nil {
			return err
		}
		err = fn(tok.Value)
		var ae *APIError
		if err == nil || !errors.As(err, &ae) || ae.Status != http.StatusUnauthorized {
			return err
		}
		g.forget(installationID, scope, tok.Value)
		if attempt == 1 {
			return ErrInstallationGone
		}
	}
}

// forget drops a cached token, but only if it is still the one that failed.
func (g *GitHub) forget(installationID int64, scope Scope, value string) {
	k := tokenKey{installationID, scope}
	g.mu.Lock()
	if g.tokens[k].Value == value {
		delete(g.tokens, k)
	}
	g.mu.Unlock()
}

// Installation implements Provider.
func (g *GitHub) Installation(ctx context.Context, installationID int64) (InstallationInfo, error) {
	jwtStr, err := g.appJWT()
	if err != nil {
		return InstallationInfo{}, err
	}
	var out ghInstallation
	if err := g.call(ctx, http.MethodGet, fmt.Sprintf("/app/installations/%d", installationID), jwtStr, nil, &out); err != nil {
		return InstallationInfo{}, err
	}
	return out.info(), nil
}

type ghInstallation struct {
	ID      int64 `json:"id"`
	Account struct {
		Login string `json:"login"`
		Type  string `json:"type"`
	} `json:"account"`
	SuspendedAt *time.Time `json:"suspended_at"`
}

func (i ghInstallation) info() InstallationInfo {
	return InstallationInfo{ID: i.ID, AccountLogin: i.Account.Login, AccountType: i.Account.Type, Suspended: i.SuspendedAt != nil}
}

type ghRepo struct {
	ID            int64  `json:"id"`
	FullName      string `json:"full_name"`
	DefaultBranch string `json:"default_branch"`
	CloneURL      string `json:"clone_url"`
	Private       bool   `json:"private"`
	Archived      bool   `json:"archived"`
}

func (r ghRepo) repo() Repo {
	return Repo(r)
}

const (
	pageSize = 100
	maxPages = 50 // 5000 repositories per installation
)

// Repos implements Provider.
func (g *GitHub) Repos(ctx context.Context, installationID int64) ([]Repo, error) {
	var all []Repo
	err := g.withToken(ctx, installationID, ScopeResolve, func(token string) error {
		all = all[:0]
		for page := 1; page <= maxPages; page++ {
			var out struct {
				Repositories []ghRepo `json:"repositories"`
			}
			path := fmt.Sprintf("/installation/repositories?per_page=%d&page=%d", pageSize, page)
			if err := g.call(ctx, http.MethodGet, path, token, nil, &out); err != nil {
				return err
			}
			for _, r := range out.Repositories {
				all = append(all, r.repo())
			}
			if len(out.Repositories) < pageSize {
				break
			}
		}
		return nil
	})
	return all, err
}

// Repo implements Provider.
func (g *GitHub) Repo(ctx context.Context, installationID, repoID int64) (Repo, error) {
	var out ghRepo
	err := g.withToken(ctx, installationID, ScopeResolve, func(token string) error {
		return g.call(ctx, http.MethodGet, fmt.Sprintf("/repositories/%d", repoID), token, nil, &out)
	})
	if err != nil {
		return Repo{}, err
	}
	return out.repo(), nil
}

// CommitVerified implements Provider.
func (g *GitHub) CommitVerified(ctx context.Context, installationID int64, repoFullName, sha string) (bool, error) {
	if !validRepoName(repoFullName) || sha == "" || len(sha) > 64 {
		return false, ErrNotFound
	}
	var out struct {
		Commit struct {
			Verification struct {
				Verified bool `json:"verified"`
			} `json:"verification"`
		} `json:"commit"`
	}
	err := g.withToken(ctx, installationID, ScopeResolve, func(token string) error {
		return g.call(ctx, http.MethodGet, "/repos/"+repoFullName+"/commits/"+url.PathEscape(sha), token, nil, &out)
	})
	return out.Commit.Verification.Verified, err
}

// File implements Provider.
func (g *GitHub) File(ctx context.Context, installationID int64, repoFullName, ref, path string) ([]byte, error) {
	if !validRepoName(repoFullName) || ref == "" || path == "" || len(path) > 500 {
		return nil, ErrNotFound
	}
	segs := strings.Split(path, "/")
	for i, s := range segs {
		if s == "" || s == "." || s == ".." {
			return nil, ErrNotFound
		}
		segs[i] = url.PathEscape(s)
	}
	var raw json.RawMessage
	err := g.withToken(ctx, installationID, ScopeResolve, func(token string) error {
		return g.call(ctx, http.MethodGet, "/repos/"+repoFullName+"/contents/"+strings.Join(segs, "/")+"?ref="+url.QueryEscape(ref), token, nil, &raw)
	})
	if err != nil {
		return nil, err
	}
	var out struct {
		Type     string `json:"type"`
		Encoding string `json:"encoding"`
		Content  string `json:"content"`
	}
	// A directory comes back as a list, which does not decode into this.
	if json.Unmarshal(raw, &out) != nil || out.Type != "file" || out.Encoding != "base64" {
		return nil, ErrNotFound
	}
	data, err := base64.StdEncoding.DecodeString(strings.ReplaceAll(out.Content, "\n", ""))
	if err != nil {
		return nil, fmt.Errorf("github contents: %w", err)
	}
	return data, nil
}

// BranchHead implements Provider.
func (g *GitHub) BranchHead(ctx context.Context, installationID int64, repoFullName, branch string) (string, error) {
	if !validRepoName(repoFullName) || branch == "" || len(branch) > 255 {
		return "", ErrNotFound
	}
	var out struct {
		Commit struct {
			SHA string `json:"sha"`
		} `json:"commit"`
	}
	path := "/repos/" + repoFullName + "/branches/" + url.PathEscape(branch)
	err := g.withToken(ctx, installationID, ScopeResolve, func(token string) error {
		return g.call(ctx, http.MethodGet, path, token, nil, &out)
	})
	if err != nil {
		return "", err
	}
	return out.Commit.SHA, nil
}

// CommitOnBranch implements Provider. GitHub's compare of ref...branch says whether the branch is ahead
// of (or at) the commit, which is the same as the commit being in the branch's history.
func (g *GitHub) CommitOnBranch(ctx context.Context, installationID int64, repoFullName, ref, branch string) (string, error) {
	if !validRepoName(repoFullName) || branch == "" || len(branch) > 255 || !validCommitRef(ref) {
		return "", ErrNotFound
	}
	var out struct {
		Status     string `json:"status"`
		BaseCommit struct {
			SHA string `json:"sha"`
		} `json:"base_commit"`
	}
	path := "/repos/" + repoFullName + "/compare/" + ref + "..." + url.PathEscape(branch) + "?per_page=1"
	err := g.withToken(ctx, installationID, ScopeResolve, func(token string) error {
		return g.call(ctx, http.MethodGet, path, token, nil, &out)
	})
	if err != nil {
		return "", err
	}
	switch out.Status {
	case "ahead", "identical":
		return out.BaseCommit.SHA, nil
	}
	return "", ErrNotOnBranch
}

// validCommitRef accepts a hexadecimal commit id of 7 to 64 characters, so nothing else can reach a request path.
func validCommitRef(s string) bool {
	if len(s) < 7 || len(s) > 64 {
		return false
	}
	for _, r := range s {
		if (r < '0' || r > '9') && (r < 'a' || r > 'f') {
			return false
		}
	}
	return true
}

// validRepoName accepts owner/name with GitHub's character set, so a value that
// came from stored data can never add path segments to a request.
func validRepoName(s string) bool {
	owner, name, ok := strings.Cut(s, "/")
	if !ok || owner == "" || name == "" || len(s) > 200 || strings.Contains(name, "/") {
		return false
	}
	for _, part := range []string{owner, name} {
		for _, r := range part {
			if (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (r < '0' || r > '9') && r != '-' && r != '_' && r != '.' {
				return false
			}
		}
	}
	return owner != "." && owner != ".." && name != "." && name != ".."
}

const (
	maxAnnotations  = 50    // GitHub's limit per request
	maxSummaryBytes = 60000 // GitHub's limit is 65535
)

func checkRunBody(run CheckRun, create bool) map[string]any {
	summary := run.Summary
	if len(summary) > maxSummaryBytes {
		summary = summary[:maxSummaryBytes] + "\n\n_(truncated)_"
	}
	output := map[string]any{"title": clip(run.Title, 250), "summary": summary}
	if len(run.Annotations) > 0 {
		var anns []map[string]any
		for _, a := range run.Annotations {
			if len(anns) == maxAnnotations {
				break
			}
			end := a.EndLine
			if end < a.StartLine {
				end = a.StartLine
			}
			anns = append(anns, map[string]any{
				"path": a.Path, "start_line": a.StartLine, "end_line": end,
				"annotation_level": a.Level, "title": clip(a.Title, 255), "message": clip(a.Message, 60000),
			})
		}
		output["annotations"] = anns
	}
	body := map[string]any{"status": run.Status, "output": output}
	if create {
		body["name"], body["head_sha"] = run.Name, run.HeadSHA
	}
	if run.Status == "completed" {
		body["conclusion"] = run.Conclusion
	}
	if run.DetailsURL != "" {
		body["details_url"] = run.DetailsURL
	}
	return body
}

func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}

// CreateCheckRun implements Provider.
func (g *GitHub) CreateCheckRun(ctx context.Context, installationID int64, repoFullName string, run CheckRun) (int64, error) {
	var out struct {
		ID int64 `json:"id"`
	}
	err := g.withToken(ctx, installationID, ScopeResolve, func(token string) error {
		return g.call(ctx, http.MethodPost, "/repos/"+repoPath(repoFullName)+"/check-runs", token, checkRunBody(run, true), &out)
	})
	return out.ID, err
}

// UpdateCheckRun implements Provider.
func (g *GitHub) UpdateCheckRun(ctx context.Context, installationID int64, repoFullName string, id int64, run CheckRun) error {
	path := fmt.Sprintf("/repos/%s/check-runs/%d", repoPath(repoFullName), id)
	return g.withToken(ctx, installationID, ScopeResolve, func(token string) error {
		return g.call(ctx, http.MethodPatch, path, token, checkRunBody(run, false), nil)
	})
}

// CreateDeployment implements Provider.
func (g *GitHub) CreateDeployment(ctx context.Context, installationID int64, repoFullName string, d Deployment) (int64, error) {
	var out struct {
		ID int64 `json:"id"`
	}
	body := map[string]any{
		"ref": d.SHA, "environment": d.Environment, "description": clip(d.Description, 140), "auto_merge": false,
		"required_contexts": []string{}, "production_environment": d.Production, "transient_environment": !d.Production,
	}
	err := g.withToken(ctx, installationID, ScopeDeploy, func(token string) error {
		return g.call(ctx, http.MethodPost, "/repos/"+repoPath(repoFullName)+"/deployments", token, body, &out)
	})
	return out.ID, err
}

// SetDeploymentStatus implements Provider.
func (g *GitHub) SetDeploymentStatus(ctx context.Context, installationID int64, repoFullName string, id int64, st DeploymentStatus) error {
	body := map[string]any{"state": st.State, "description": clip(st.Description, 140)}
	if st.LogURL != "" {
		body["log_url"] = st.LogURL
	}
	if st.EnvironmentURL != "" {
		body["environment_url"] = st.EnvironmentURL
	}
	path := fmt.Sprintf("/repos/%s/deployments/%d/statuses", repoPath(repoFullName), id)
	return g.withToken(ctx, installationID, ScopeDeploy, func(token string) error {
		return g.call(ctx, http.MethodPost, path, token, body, nil)
	})
}

// repoPath escapes an "owner/name" pair segment by segment.
func repoPath(full string) string {
	owner, name, _ := strings.Cut(full, "/")
	return url.PathEscape(owner) + "/" + url.PathEscape(name)
}

// AuthorizeURL implements Provider.
func (g *GitHub) AuthorizeURL(state, redirectURI string) string {
	q := url.Values{"client_id": {g.ClientID}, "redirect_uri": {redirectURI}, "state": {state}}
	return g.WebURL + "/login/oauth/authorize?" + q.Encode()
}

// InstallURL implements Provider.
func (g *GitHub) InstallURL(state string) string {
	return g.WebURL + "/apps/" + url.PathEscape(g.AppSlug) + "/installations/new?" + url.Values{"state": {state}}.Encode()
}

// ExchangeCode implements Provider.
func (g *GitHub) ExchangeCode(ctx context.Context, code, redirectURI string) (string, error) {
	form := url.Values{
		"client_id": {g.ClientID}, "client_secret": {g.ClientSecret}, "code": {code}, "redirect_uri": {redirectURI},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, g.WebURL+"/login/oauth/access_token", strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	resp, err := g.HTTP.Do(req)
	if err != nil {
		return "", fmt.Errorf("exchange github code: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	var out struct {
		AccessToken string `json:"access_token"`
		Error       string `json:"error"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&out); err != nil {
		return "", fmt.Errorf("exchange github code: status %d, unreadable response", resp.StatusCode)
	}
	if out.AccessToken == "" {
		// GitHub answers 200 with {"error":"bad_verification_code"}. Only the code is kept.
		return "", fmt.Errorf("%w: %s", ErrUnauthorized, clip(out.Error, 60))
	}
	return out.AccessToken, nil
}

// User implements Provider.
func (g *GitHub) User(ctx context.Context, userToken string) (User, error) {
	var out struct {
		ID    int64  `json:"id"`
		Login string `json:"login"`
	}
	if err := g.call(ctx, http.MethodGet, "/user", userToken, nil, &out); err != nil {
		return User{}, g.userErr(err)
	}
	if out.ID == 0 {
		return User{}, ErrUnauthorized
	}
	return User{ID: out.ID, Login: out.Login}, nil
}

// UserInstallations implements Provider.
func (g *GitHub) UserInstallations(ctx context.Context, userToken string) ([]InstallationInfo, error) {
	var all []InstallationInfo
	for page := 1; page <= maxPages; page++ {
		var out struct {
			Installations []ghInstallation `json:"installations"`
		}
		path := fmt.Sprintf("/user/installations?per_page=%d&page=%d", pageSize, page)
		if err := g.call(ctx, http.MethodGet, path, userToken, nil, &out); err != nil {
			return nil, g.userErr(err)
		}
		for _, i := range out.Installations {
			all = append(all, i.info())
		}
		if len(out.Installations) < pageSize {
			break
		}
	}
	return all, nil
}

func (g *GitHub) userErr(err error) error {
	var ae *APIError
	if errors.As(err, &ae) && (ae.Status == http.StatusUnauthorized || ae.Status == http.StatusForbidden) {
		return ErrUnauthorized
	}
	return err
}

// call performs one API request. bearer is the token for this call. A nil out
// discards the body. Errors never include the response body or the token.
func (g *GitHub) call(ctx context.Context, method, path, bearer string, in, out any) error {
	var body io.Reader
	if in != nil {
		raw, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, g.APIURL+path, body)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+bearer)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	req.Header.Set("User-Agent", "transform-control-plane")
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := g.HTTP.Do(req)
	if err != nil {
		return fmt.Errorf("github %s %s: %w", method, pathOnly(path), err)
	}
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return fmt.Errorf("github %s %s: read: %w", method, pathOnly(path), err)
	}
	switch {
	case resp.StatusCode >= 200 && resp.StatusCode < 300:
		if out != nil && len(data) > 0 {
			if err := json.Unmarshal(data, out); err != nil {
				return fmt.Errorf("github %s %s: decode: %w", method, pathOnly(path), err)
			}
		}
		return nil
	case resp.StatusCode == http.StatusNotFound:
		return fmt.Errorf("github %s %s: %w", method, pathOnly(path), ErrNotFound)
	case isRateLimited(resp):
		return &RateLimitError{RetryAfter: g.retryAfter(resp)}
	default:
		return &APIError{Method: method, Path: pathOnly(path), Status: resp.StatusCode}
	}
}

func pathOnly(p string) string {
	if i := strings.IndexByte(p, '?'); i >= 0 {
		return p[:i]
	}
	return p
}

func isRateLimited(resp *http.Response) bool {
	if resp.StatusCode == http.StatusTooManyRequests {
		return true
	}
	return resp.StatusCode == http.StatusForbidden &&
		(resp.Header.Get("X-RateLimit-Remaining") == "0" || resp.Header.Get("Retry-After") != "")
}

func (g *GitHub) retryAfter(resp *http.Response) time.Duration {
	if s := resp.Header.Get("Retry-After"); s != "" {
		if n, err := strconv.Atoi(s); err == nil && n >= 0 {
			return time.Duration(min(n, 3600)) * time.Second
		}
	}
	if s := resp.Header.Get("X-RateLimit-Reset"); s != "" {
		if n, err := strconv.ParseInt(s, 10, 64); err == nil {
			d := time.Unix(n, 0).Sub(g.now())
			return min(max(d, time.Second), time.Hour)
		}
	}
	return time.Minute
}
