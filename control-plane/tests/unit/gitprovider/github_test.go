package gitprovider_test

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"transform-deploy/control-plane/internal/gitprovider"
	"transform-deploy/control-plane/tests/support"
	"transform-deploy/control-plane/tests/support/fakegithub"
)

type env struct {
	gh   *fakegithub.Server
	p    *gitprovider.GitHub
	inst *fakegithub.Installation
	repo *fakegithub.Repo
}

func newEnv(t *testing.T) *env {
	t.Helper()
	gh := fakegithub.New(t)
	inst := gh.AddInstallation("acme", "Organization")
	repo := gh.AddRepo(inst, "acme/shop", support.NewMonorepo(t))
	return &env{gh: gh, p: gh.Provider(), inst: inst, repo: repo}
}

func TestInstallationTokenIsCachedAndScoped(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	for range 5 {
		if _, err := e.p.InstallationToken(ctx, e.inst.ID, gitprovider.ScopeResolve); err != nil {
			t.Fatal(err)
		}
	}
	if n := e.gh.TokensIssued(); n != 1 {
		t.Fatalf("%d tokens for 5 requests, want 1 (cached)", n)
	}
	// A different purpose is a different token with different permissions.
	build, err := e.p.InstallationToken(ctx, e.inst.ID, gitprovider.ScopeBuild)
	if err != nil {
		t.Fatal(err)
	}
	resolve, _ := e.p.InstallationToken(ctx, e.inst.ID, gitprovider.ScopeResolve)
	if build.Value == resolve.Value || e.gh.TokensIssued() != 2 {
		t.Fatal("scopes share a token")
	}
	if _, err := e.p.InstallationToken(ctx, e.inst.ID, "admin"); err == nil {
		t.Fatal("unknown scope accepted")
	}
}

func TestConcurrentTokenRequestsShareOneCall(t *testing.T) {
	e := newEnv(t)
	var wg sync.WaitGroup
	for range 30 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := e.p.InstallationToken(context.Background(), e.inst.ID, gitprovider.ScopeResolve); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if n := e.gh.TokensIssued(); n != 1 {
		t.Fatalf("%d tokens, want 1", n)
	}
}

func TestTokenIsRenewedBeforeItExpires(t *testing.T) {
	e := newEnv(t)
	e.gh.TokenTTL = 4 * time.Minute // inside the five-minute renewal margin
	ctx := context.Background()
	_, _ = e.p.InstallationToken(ctx, e.inst.ID, gitprovider.ScopeResolve)
	_, _ = e.p.InstallationToken(ctx, e.inst.ID, gitprovider.ScopeResolve)
	if n := e.gh.TokensIssued(); n != 2 {
		t.Fatalf("%d tokens; a token about to expire must not be reused", n)
	}
}

func TestAppJWTIsAcceptedByTheFake(t *testing.T) {
	// The fake verifies the signature, issuer, iat and exp the way GitHub does, so
	// a successful call proves our JWT is well-formed.
	e := newEnv(t)
	info, err := e.p.Installation(context.Background(), e.inst.ID)
	if err != nil {
		t.Fatal(err)
	}
	if info.AccountLogin != "acme" || info.AccountType != "Organization" || info.Suspended {
		t.Fatalf("%+v", info)
	}
}

func TestWrongPrivateKeyIsRejected(t *testing.T) {
	e := newEnv(t)
	forged, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	p, err := gitprovider.NewGitHub(gitprovider.Config{
		AppID: e.gh.AppID, APIURL: e.gh.URL, WebURL: e.gh.URL,
		PrivateKeyPEM: pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(forged)}),
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = p.Installation(context.Background(), e.inst.ID)
	var ae *gitprovider.APIError
	if !errors.As(err, &ae) || ae.Status != 401 {
		t.Fatalf("want a 401, got %v", err)
	}
}

func TestPrivateKeyParsing(t *testing.T) {
	for name, pem := range map[string]string{
		"empty": "", "not pem": "hello", "bad body": "-----BEGIN RSA PRIVATE KEY-----\nAAAA\n-----END RSA PRIVATE KEY-----\n",
	} {
		if _, err := gitprovider.NewGitHub(gitprovider.Config{PrivateKeyPEM: []byte(pem)}); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
}

func TestInstallationStates(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.gh.Suspend(e.inst, true)
	if _, err := e.p.InstallationToken(ctx, e.inst.ID, gitprovider.ScopeResolve); !errors.Is(err, gitprovider.ErrInstallationGone) && err == nil {
		t.Fatalf("suspended: %v", err)
	}
	e.gh.Suspend(e.inst, false)
	if _, err := e.p.InstallationToken(ctx, e.inst.ID, gitprovider.ScopeResolve); err != nil {
		t.Fatalf("resumed: %v", err)
	}
	e.gh.Delete(e.inst)
	e.gh.ExpireTokens()
	if _, err := e.p.Repos(ctx, e.inst.ID); !errors.Is(err, gitprovider.ErrInstallationGone) {
		t.Fatalf("deleted installation: want ErrInstallationGone, got %v", err)
	}
}

func TestRevokedCachedTokenIsReplacedOnce(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	if _, err := e.p.Repos(ctx, e.inst.ID); err != nil {
		t.Fatal(err)
	}
	e.gh.ExpireTokens() // GitHub revoked the cached token behind our back
	repos, err := e.p.Repos(ctx, e.inst.ID)
	if err != nil || len(repos) != 1 {
		t.Fatalf("a revoked cached token should be replaced transparently: %v %v", repos, err)
	}
	if n := e.gh.TokensIssued(); n != 2 {
		t.Fatalf("%d tokens issued, want 2", n)
	}
}

func TestReposAndRepoLookup(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	repos, err := e.p.Repos(ctx, e.inst.ID)
	if err != nil || len(repos) != 1 || repos[0].FullName != "acme/shop" || repos[0].DefaultBranch != "main" {
		t.Fatalf("%v %v", repos, err)
	}
	if repos[0].CloneURL != e.gh.CloneURL(e.repo) {
		t.Fatalf("clone url %q", repos[0].CloneURL)
	}
	r, err := e.p.Repo(ctx, e.inst.ID, repos[0].ID)
	if err != nil || r.FullName != "acme/shop" {
		t.Fatalf("%v %v", r, err)
	}
	if _, err := e.p.Repo(ctx, e.inst.ID, 999999); !errors.Is(err, gitprovider.ErrNotFound) {
		t.Fatalf("unknown repo: %v", err)
	}
}

func TestReposArePaginated(t *testing.T) {
	e := newEnv(t)
	e.gh.AddPhantomRepos(e.inst, 250)
	repos, err := e.p.Repos(context.Background(), e.inst.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(repos) != 251 {
		t.Fatalf("%d repos, want 251", len(repos))
	}
	seen := map[int64]bool{}
	for _, r := range repos {
		if seen[r.ID] {
			t.Fatalf("repo %d listed twice", r.ID)
		}
		seen[r.ID] = true
	}
}

func TestCheckRuns(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	id, err := e.p.CreateCheckRun(ctx, e.inst.ID, "acme/shop", gitprovider.CheckRun{
		Name: "transform", HeadSHA: strings.Repeat("a", 40), Status: "in_progress", Title: "Resolving", Summary: "working",
	})
	if err != nil || id == 0 {
		t.Fatalf("%d %v", id, err)
	}
	many := make([]gitprovider.Annotation, 80)
	for i := range many {
		many[i] = gitprovider.Annotation{Path: "transform.yaml", StartLine: i + 1, Level: "failure", Message: "bad"}
	}
	err = e.p.UpdateCheckRun(ctx, e.inst.ID, "acme/shop", id, gitprovider.CheckRun{
		Status: "completed", Conclusion: "failure", Title: "Invalid", Summary: strings.Repeat("x", 100000), Annotations: many,
	})
	if err != nil {
		t.Fatal(err)
	}
	runs := e.gh.CheckRuns("acme/shop")
	if len(runs) != 1 {
		t.Fatalf("%d runs", len(runs))
	}
	r := runs[0]
	if r.Name != "transform" || r.HeadSHA != strings.Repeat("a", 40) || r.Status != "completed" || r.Conclusion != "failure" || r.Updates != 1 {
		t.Fatalf("%+v", r)
	}
	if len(r.Annotations) != 50 {
		t.Fatalf("%d annotations sent, GitHub accepts at most 50", len(r.Annotations))
	}
	if len(r.Summary) > 65535 || !strings.HasSuffix(r.Summary, "_(truncated)_") {
		t.Fatalf("summary of %d bytes not truncated", len(r.Summary))
	}
	// Another installation's repository is not reachable.
	other := e.gh.AddInstallation("other", "User")
	if _, err := e.p.CreateCheckRun(ctx, other.ID, "acme/shop", gitprovider.CheckRun{Name: "x", HeadSHA: "a", Status: "queued"}); !errors.Is(err, gitprovider.ErrNotFound) {
		t.Fatalf("cross-installation check run: %v", err)
	}
}

func TestAPIFailures(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	if _, err := e.p.Repos(ctx, e.inst.ID); err != nil {
		t.Fatal(err)
	}

	e.gh.FailNext("/installation/repositories", 500, 1, nil)
	_, err := e.p.Repos(ctx, e.inst.ID)
	var ae *gitprovider.APIError
	if !errors.As(err, &ae) || ae.Status != 500 {
		t.Fatalf("500: %v", err)
	}

	e.gh.FailNext("/installation/repositories", 429, 1, http.Header{"Retry-After": {"17"}})
	_, err = e.p.Repos(ctx, e.inst.ID)
	var rl *gitprovider.RateLimitError
	if !errors.As(err, &rl) || rl.RetryAfter != 17*time.Second || !errors.Is(err, gitprovider.ErrRateLimited) {
		t.Fatalf("429: %v", err)
	}

	e.gh.FailNext("/installation/repositories", 403, 1, http.Header{"X-RateLimit-Remaining": {"0"}, "X-RateLimit-Reset": {"9999999999"}})
	_, err = e.p.Repos(ctx, e.inst.ID)
	if !errors.Is(err, gitprovider.ErrRateLimited) {
		t.Fatalf("secondary limit 403: %v", err)
	}
}

func TestErrorsNeverContainTokens(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	tok, _ := e.p.InstallationToken(ctx, e.inst.ID, gitprovider.ScopeResolve)
	e.gh.FailNext("/installation/repositories", 500, 1, nil)
	_, err := e.p.Repos(ctx, e.inst.ID)
	if err == nil || strings.Contains(err.Error(), tok.Value) || strings.Contains(err.Error(), "ghs_") {
		t.Fatalf("error leaks a token: %v", err)
	}
}

func TestOAuthAndUserInstallations(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	other := e.gh.AddInstallation("somebody-else", "User")
	u := e.gh.AddUser("octocat", e.inst) // can access acme, not somebody-else
	_ = other
	e.gh.LoginAs(u)

	b := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, e.p.AuthorizeURL("st", "http://app/cb"), nil)
	resp, err := b.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	loc, _ := resp.Location()
	if loc.Query().Get("state") != "st" || loc.Query().Get("code") == "" {
		t.Fatalf("authorize redirect %v", loc)
	}

	token, err := e.p.ExchangeCode(ctx, loc.Query().Get("code"), "http://app/cb")
	if err != nil {
		t.Fatal(err)
	}
	// A code works once.
	if _, err := e.p.ExchangeCode(ctx, loc.Query().Get("code"), "http://app/cb"); !errors.Is(err, gitprovider.ErrUnauthorized) {
		t.Fatalf("code reuse: %v", err)
	}
	user, err := e.p.User(ctx, token)
	if err != nil || user.Login != "octocat" || user.ID != u.ID {
		t.Fatalf("%+v %v", user, err)
	}
	ins, err := e.p.UserInstallations(ctx, token)
	if err != nil || len(ins) != 1 || ins[0].ID != e.inst.ID {
		t.Fatalf("the user can access exactly one installation: %v %v", ins, err)
	}
	for name, call := range map[string]func() error{
		"user":          func() error { _, err := e.p.User(ctx, "ghu_bogus"); return err },
		"installations": func() error { _, err := e.p.UserInstallations(ctx, "ghu_bogus"); return err },
		"bad code":      func() error { _, err := e.p.ExchangeCode(ctx, "nope", "http://app/cb"); return err },
	} {
		if err := call(); !errors.Is(err, gitprovider.ErrUnauthorized) {
			t.Errorf("%s with a bad credential: %v", name, err)
		}
	}
}

func TestURLs(t *testing.T) {
	e := newEnv(t)
	if got := e.p.InstallURL("a b&c"); !strings.HasSuffix(got, "/apps/transform-test/installations/new?state=a+b%26c") {
		t.Errorf("install url %q", got)
	}
	got := e.p.AuthorizeURL("s", "https://cp.example/auth/github/callback")
	for _, want := range []string{"client_id=Iv1.fake", "state=s", "redirect_uri=https%3A%2F%2Fcp.example%2Fauth%2Fgithub%2Fcallback"} {
		if !strings.Contains(got, want) {
			t.Errorf("authorize url lacks %s: %s", want, got)
		}
	}
}

func TestWebhookSignatures(t *testing.T) {
	secret := []byte("0123456789abcdef")
	body := []byte(`{"zen":"Keep it logically awesome."}`)
	good := gitprovider.Sign(secret, body)
	if !gitprovider.VerifySignature(secret, good, body) {
		t.Fatal("valid signature rejected")
	}
	flipped := []byte(`{"zen":"Keep it logically awesomE."}`)
	for name, tc := range map[string]struct {
		secret []byte
		header string
		body   []byte
	}{
		"empty header":     {secret, "", body},
		"missing prefix":   {secret, good[len("sha256="):], body},
		"sha1 header":      {secret, "sha1=" + good[len("sha256="):], body},
		"not hex":          {secret, "sha256=zzzz", body},
		"short":            {secret, good[:len(good)-2], body},
		"long":             {secret, good + "00", body},
		"body altered":     {secret, good, flipped},
		"wrong secret":     {[]byte("another-secret-value"), good, body},
		"empty secret":     {nil, gitprovider.Sign(nil, body), body},
		"uppercase prefix": {secret, "SHA256=" + good[len("sha256="):], body},
	} {
		if gitprovider.VerifySignature(tc.secret, tc.header, tc.body) {
			t.Errorf("%s accepted", name)
		}
	}
}

func TestBranchHead(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	got, err := e.p.BranchHead(ctx, e.inst.ID, "acme/shop", "main")
	if err != nil || got != e.repo.HeadSHA() {
		t.Fatalf("%q %v, want %q", got, err, e.repo.HeadSHA())
	}
	// A missing branch, another installation's repository, and names that would
	// alter the request path are all just "not found", and never reach GitHub.
	other := e.gh.AddInstallation("other", "Organization")
	e.gh.AddRepo(other, "other/private", support.NewMonorepo(t))
	before := len(e.gh.Requests())
	for name, args := range map[string][2]string{
		"missing branch": {"acme/shop", "nope"}, "foreign repo": {"other/private", "main"},
		"path traversal": {"acme/../other/private", "main"}, "extra segment": {"acme/shop/extra", "main"},
		"empty branch": {"acme/shop", ""}, "no owner": {"shop", "main"}, "query injection": {"acme/shop?x=1", "main"},
	} {
		if _, err := e.p.BranchHead(ctx, e.inst.ID, args[0], args[1]); !errors.Is(err, gitprovider.ErrNotFound) {
			t.Errorf("%s: %v, want ErrNotFound", name, err)
		}
	}
	for _, r := range e.gh.Requests()[before:] {
		if strings.Contains(r.Path, "..") || strings.Contains(r.Path, "?x=1") {
			t.Errorf("a hostile name reached the wire: %s", r.Path)
		}
	}
}

func TestCommitOnBranch(t *testing.T) {
	gh := fakegithub.New(t)
	inst := gh.AddInstallation("acme", "Organization")
	src := support.NewMonorepo(t)
	repo := gh.AddRepo(inst, "acme/shop", src)
	p := gh.Provider()
	ctx := context.Background()

	first := src.Head()
	src.Write("README.md", "second\n")
	second := src.Commit("second")
	src.Git("checkout", "-q", "-b", "side", first)
	src.Write("README.md", "side\n")
	side := src.Commit("side only")
	src.Git("checkout", "-q", "main")
	repo.Sync()

	// An older commit, the head itself, and an abbreviation all resolve to the full id.
	for name, tc := range map[string]struct{ ref, want string }{
		"older": {first, first}, "head": {second, second}, "abbreviated": {first[:9], first},
	} {
		got, err := p.CommitOnBranch(ctx, inst.ID, "acme/shop", tc.ref, "main")
		if err != nil || got != tc.want {
			t.Errorf("%s: %q %v, want %q", name, got, err, tc.want)
		}
	}
	// A commit that exists but is not in the branch's history is a different answer from one that does not exist.
	if _, err := p.CommitOnBranch(ctx, inst.ID, "acme/shop", side, "main"); !errors.Is(err, gitprovider.ErrNotOnBranch) {
		t.Errorf("another branch's commit: %v", err)
	}
	if _, err := p.CommitOnBranch(ctx, inst.ID, "acme/shop", second, "side"); !errors.Is(err, gitprovider.ErrNotOnBranch) {
		t.Errorf("a commit the side branch lacks: %v", err)
	}
	if _, err := p.CommitOnBranch(ctx, inst.ID, "acme/shop", "deadbeefdeadbeef", "main"); !errors.Is(err, gitprovider.ErrNotFound) {
		t.Errorf("an unknown commit: %v", err)
	}
	// Anything that is not a hexadecimal commit id, or that could change the request path, never reaches GitHub.
	before := len(gh.Requests())
	for name, args := range map[string][3]string{
		"a ref name": {"acme/shop", "main", "main"}, "traversal": {"acme/shop", "../../x", "main"}, "too short": {"acme/shop", "abc", "main"},
		"upper case": {"acme/shop", strings.ToUpper(first), "main"}, "query": {"acme/shop", first + "?x=1", "main"},
		"empty branch": {"acme/shop", first, ""}, "bad repo": {"acme/../x", first, "main"},
	} {
		if _, err := p.CommitOnBranch(ctx, inst.ID, args[0], args[1], args[2]); !errors.Is(err, gitprovider.ErrNotFound) {
			t.Errorf("%s: %v, want ErrNotFound", name, err)
		}
	}
	if n := len(gh.Requests()) - before; n != 0 {
		t.Errorf("%d requests were made for names that are refused before sending", n)
	}
}
