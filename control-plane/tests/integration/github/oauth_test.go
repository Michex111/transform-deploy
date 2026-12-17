package github_test

import (
	"context"
	"net/url"
	"strings"
	"testing"

	"github.com/google/uuid"

	"transform-deploy/control-plane/internal/store/db"
	"transform-deploy/control-plane/tests/support"
	"transform-deploy/control-plane/tests/support/fakegithub"
	"transform-deploy/control-plane/tests/support/fakeoidc"
)

// stage is an app with a fake GitHub and nothing connected yet.
type stage struct {
	t   *testing.T
	app *support.App
	gh  *fakegithub.Server
}

func newStage(t *testing.T) *stage {
	t.Helper()
	gh := fakegithub.New(t)
	return &stage{t: t, app: support.StartApp(t, gh.AppOption()), gh: gh}
}

// member signs a browser in through identity and makes that user a member of an org.
func (s *stage) member(name, orgSlug, role string) (*support.Browser, db.User, db.Org) {
	s.t.Helper()
	ctx := context.Background()
	b := s.app.NewBrowser()
	sub := "sub-" + name
	if r := b.SignIn(fakeoidc.User{Sub: sub, Username: name, Email: name + "@example.test"}, "/"); r.Status != 302 {
		s.t.Fatalf("sign in: %d", r.Status)
	}
	u, err := s.app.Store.GetUserBySub(ctx, sub)
	if err != nil {
		s.t.Fatal(err)
	}
	org, err := s.app.Store.GetOrgBySlug(ctx, orgSlug)
	if err != nil {
		org, err = s.app.Store.CreateOrg(ctx, db.CreateOrgParams{Slug: orgSlug, Name: orgSlug})
		if err != nil {
			s.t.Fatal(err)
		}
	}
	if _, err := s.app.Store.AddMember(ctx, db.AddMemberParams{OrgID: org.ID, UserID: u.ID, Role: role}); err != nil {
		s.t.Fatal(err)
	}
	return b, u, org
}

func (s *stage) installations(orgID uuid.UUID) []db.GitInstallation {
	s.t.Helper()
	rows, err := s.app.Store.ListInstallations(context.Background(), orgID)
	if err != nil {
		s.t.Fatal(err)
	}
	return rows
}

func errorCode(r *support.Redirect) string {
	if r.Location == nil {
		return ""
	}
	return r.Location.Query().Get("github_error")
}

func TestInstallConnectsTheInstallationToTheOrg(t *testing.T) {
	s := newStage(t)
	b, user, org := s.member("alice", "acme", "owner")
	inst := s.gh.AddInstallation("acme-inc", "Organization")
	ghUser := s.gh.AddUser("alice-gh", inst)
	s.gh.LoginAs(ghUser)
	s.gh.InstallOnNext(inst)

	r := b.Follow(s.app.URL + "/auth/github/install?org=acme&return_to=" + url.QueryEscape("/orgs/acme/settings"))
	if r.Status != 302 || r.Location.Path != "/orgs/acme/settings" || errorCode(r) != "" {
		t.Fatalf("%d %v", r.Status, r.Location)
	}
	got := s.installations(org.ID)
	if len(got) != 1 || got[0].InstallationID != inst.ID || got[0].AccountLogin != "acme-inc" || got[0].AccountType != "Organization" {
		t.Fatalf("%+v", got)
	}
	// And the GitHub account is now linked to the user, as the connect flow promises.
	u, _ := s.app.Store.GetUser(context.Background(), user.ID)
	if u.GithubUserID == nil || *u.GithubUserID != ghUser.ID || u.GithubLogin == nil || *u.GithubLogin != "alice-gh" {
		t.Fatalf("not linked: %+v", u)
	}
}

func TestInstallCannotHijackSomeoneElsesInstallation(t *testing.T) {
	s := newStage(t)
	b, _, org := s.member("mallory", "evil", "owner")
	victim := s.gh.AddInstallation("victim-co", "Organization")
	own := s.gh.AddInstallation("mallory-gh", "User")
	mallory := s.gh.AddUser("mallory", own) // she can access her own installation only
	s.gh.LoginAs(mallory)

	// She starts a legitimate install, then swaps the installation id in the callback URL.
	r := b.Step(s.app.URL + "/auth/github/install?org=evil")
	if r.Status != 302 {
		t.Fatalf("%d", r.Status)
	}
	state := r.Location.Query().Get("state")
	// Walk the fake's install page by hand to reach the callback with her forged id.
	s.gh.InstallOnNext(victim)
	cb := b.Follow(r.Location.String())
	if code := errorCode(cb); code != "not_authorized" {
		t.Fatalf("code %q (%v) state=%s", code, cb.Location, state)
	}
	if n := len(s.installations(org.ID)); n != 0 {
		t.Fatalf("a stranger's installation was bound to her organization")
	}
}

func TestInstallRefusesAnInstallationOwnedByAnotherOrg(t *testing.T) {
	s := newStage(t)
	inst := s.gh.AddInstallation("shared", "Organization")
	gu := s.gh.AddUser("dev", inst)
	s.gh.LoginAs(gu)
	s.gh.InstallOnNext(inst)

	b1, _, org1 := s.member("one", "org-one", "owner")
	if r := b1.Follow(s.app.URL + "/auth/github/install?org=org-one"); errorCode(r) != "" {
		t.Fatalf("first connect: %v", r.Location)
	}
	// A second organization (whose admin can also access the installation on GitHub) must not take it over.
	b2, _, org2 := s.member("two", "org-two", "admin")
	r := b2.Follow(s.app.URL + "/auth/github/install?org=org-two")
	if code := errorCode(r); code != "installation_taken" {
		t.Fatalf("code %q", code)
	}
	if len(s.installations(org1.ID)) != 1 || len(s.installations(org2.ID)) != 0 {
		t.Fatal("the installation moved")
	}
	// Connecting again from the same org is fine (it is how a removed installation comes back).
	if _, err := s.app.Store.Pool.Exec(context.Background(), `update git_installations set deleted_at = now()`); err != nil {
		t.Fatal(err)
	}
	if r := b1.Follow(s.app.URL + "/auth/github/install?org=org-one"); errorCode(r) != "" {
		t.Fatalf("reconnect: %v", r.Location)
	}
	if got := s.installations(org1.ID); len(got) != 1 || got[0].DeletedAt != nil {
		t.Fatalf("%+v", got)
	}
}

func TestInstallNeedsAnAdminOfThatOrg(t *testing.T) {
	s := newStage(t)
	inst := s.gh.AddInstallation("acme-inc", "Organization")
	s.gh.LoginAs(s.gh.AddUser("dev", inst))
	s.gh.InstallOnNext(inst)

	for role, want := range map[string]int{"viewer": 404, "developer": 404, "admin": 302} {
		b, _, _ := s.member("u-"+role, "org-"+role, role)
		if r := b.Step(s.app.URL + "/auth/github/install?org=org-" + role); r.Status != want {
			t.Errorf("%s: %d, want %d", role, r.Status, want)
		}
	}
	// Someone who is not a member at all gets the same answer as for an organization that does not exist.
	b, _, _ := s.member("outsider", "somewhere-else", "owner")
	if r := b.Step(s.app.URL + "/auth/github/install?org=org-admin"); r.Status != 404 {
		t.Errorf("outsider: %d", r.Status)
	}
	if r := b.Step(s.app.URL + "/auth/github/install?org=nope"); r.Status != 404 {
		t.Errorf("unknown org: %d", r.Status)
	}
	// Signed out: sent to sign in, and nothing begins.
	anon := s.app.NewBrowser()
	r := anon.Step(s.app.URL + "/auth/github/install?org=org-admin")
	if r.Status != 302 || r.Location.Path != "/auth/login" {
		t.Errorf("anonymous: %d %v", r.Status, r.Location)
	}
}

func TestInstallRoleIsRecheckedAtTheCallback(t *testing.T) {
	s := newStage(t)
	b, user, org := s.member("alice", "acme", "admin")
	inst := s.gh.AddInstallation("acme-inc", "Organization")
	s.gh.LoginAs(s.gh.AddUser("alice-gh", inst))
	s.gh.InstallOnNext(inst)

	r := b.Step(s.app.URL + "/auth/github/install?org=acme")
	// She is demoted while she is at GitHub.
	if _, err := s.app.Store.Pool.Exec(context.Background(), `update members set role='viewer' where user_id=$1`, user.ID); err != nil {
		t.Fatal(err)
	}
	cb := b.Follow(r.Location.String())
	if code := errorCode(cb); code != "not_authorized" || len(s.installations(org.ID)) != 0 {
		t.Fatalf("code %q installs %d", code, len(s.installations(org.ID)))
	}
}

func TestInstallAwaitingApprovalComesBackWithoutAnInstallation(t *testing.T) {
	s := newStage(t)
	b, _, _ := s.member("alice", "acme", "owner")
	r := b.Step(s.app.URL + "/auth/github/install?org=acme")
	state := r.Location.Query().Get("state")
	// GitHub sends the browser back with setup_action=request and no installation.
	cb := b.Follow(s.app.URL + "/auth/github/callback?setup_action=request&state=" + url.QueryEscape(state))
	if code := errorCode(cb); code != "install_pending" {
		t.Fatalf("code %q", code)
	}
}

func TestCallbackRejectsForgedAndReplayedState(t *testing.T) {
	s := newStage(t)
	b, _, _ := s.member("alice", "acme", "owner")
	inst := s.gh.AddInstallation("acme-inc", "Organization")
	s.gh.LoginAs(s.gh.AddUser("alice-gh", inst))

	start := b.Step(s.app.URL + "/auth/github/link")
	state := start.Location.Query().Get("state")

	// Wrong state: refused, and the attempt burns the cookie.
	if code := errorCode(b.Follow(s.app.URL + "/auth/github/callback?code=x&state=wrong")); code != "failed" {
		t.Fatalf("wrong state: %q", code)
	}
	// Even the right state no longer works: single use.
	if code := errorCode(b.Follow(s.app.URL + "/auth/github/callback?code=x&state=" + url.QueryEscape(state))); code != "failed" {
		t.Fatalf("replay: %q", code)
	}
	// No flow in progress at all (an attacker's link opened in a fresh browser).
	fresh := s.app.NewBrowser()
	if code := errorCode(fresh.Follow(s.app.URL + "/auth/github/callback?code=x&state=" + url.QueryEscape(state))); code != "failed" {
		t.Fatalf("fresh browser: %q", code)
	}
	// A cookie sealed for another purpose is not accepted as flow state.
	if r := b.Step(s.app.URL + "/auth/github/callback?state=x&code=y"); errorCode(r) != "failed" {
		t.Fatalf("%v", r.Location)
	}
}

// A valid code with a state that is not the one this browser started with must be refused,
// even though everything else about the callback is genuine.
func TestAValidCodeWithTheWrongStateIsRefused(t *testing.T) {
	s := newStage(t)
	ghUser := s.gh.AddUser("alice-gh")
	s.gh.LoginAs(ghUser)
	b, user, _ := s.member("alice", "acme", "owner")

	start := b.Step(s.app.URL + "/auth/github/link") // sets the state cookie, points at GitHub
	granted := b.Step(start.Location.String())       // GitHub "approves": redirects back with code and state
	q := granted.Location.Query()
	if q.Get("code") == "" || q.Get("state") == "" {
		t.Fatalf("fake did not grant: %v", granted.Location)
	}
	forged := s.app.URL + "/auth/github/callback?code=" + url.QueryEscape(q.Get("code")) + "&state=forged"
	if code := errorCode(b.Step(forged)); code != "failed" {
		t.Fatalf("code %q", code)
	}
	u, _ := s.app.Store.GetUser(context.Background(), user.ID)
	if u.GithubUserID != nil {
		t.Fatal("linked with a forged state")
	}
}

func TestLinkedAccountsAreOnePerUser(t *testing.T) {
	s := newStage(t)
	inst := s.gh.AddInstallation("acme-inc", "Organization")
	gh1 := s.gh.AddUser("gh-one", inst)
	gh2 := s.gh.AddUser("gh-two", inst)

	a, userA, _ := s.member("alice", "acme", "owner")
	bb, userB, _ := s.member("bob", "bobco", "owner")

	s.gh.LoginAs(gh1)
	if r := a.Follow(s.app.URL + "/auth/github/link?return_to=/settings"); r.Location.Path != "/settings" || errorCode(r) != "" {
		t.Fatalf("link: %v", r.Location)
	}
	// Bob cannot take Alice's GitHub account.
	if code := errorCode(bb.Follow(s.app.URL + "/auth/github/link")); code != "github_taken" {
		t.Fatalf("taken: %q", code)
	}
	// Alice cannot silently swap to another GitHub account either.
	s.gh.LoginAs(gh2)
	if code := errorCode(a.Follow(s.app.URL + "/auth/github/link")); code != "github_conflict" {
		t.Fatalf("conflict: %q", code)
	}
	ua, _ := s.app.Store.GetUser(context.Background(), userA.ID)
	ub, _ := s.app.Store.GetUser(context.Background(), userB.ID)
	if ua.GithubUserID == nil || *ua.GithubUserID != gh1.ID || ub.GithubUserID != nil {
		t.Fatalf("alice %v bob %v", ua.GithubUserID, ub.GithubUserID)
	}
	// Linking twice to the same account is idempotent.
	s.gh.LoginAs(gh1)
	if code := errorCode(a.Follow(s.app.URL + "/auth/github/link")); code != "" {
		t.Fatalf("relink: %q", code)
	}
}

func TestLinkingFollowsTheSignedInUserNotTheBrowserThatSwapped(t *testing.T) {
	s := newStage(t)
	s.gh.LoginAs(s.gh.AddUser("gh-one"))
	a, _, _ := s.member("alice", "acme", "owner")
	start := a.Step(s.app.URL + "/auth/github/link")
	// Between starting and finishing, the browser signs in as someone else.
	if r := a.SignIn(fakeoidc.User{Sub: "sub-eve", Username: "eve", Email: "eve@example.test"}, "/"); r.Status != 302 {
		t.Fatalf("%d", r.Status)
	}
	if code := errorCode(a.Follow(start.Location.String())); code != "failed" {
		t.Fatalf("code %q: a flow started by one user finished as another", code)
	}
	eve, _ := s.app.Store.GetUserBySub(context.Background(), "sub-eve")
	if eve.GithubUserID != nil {
		t.Fatal("eve got linked")
	}
}

func TestSignInWithGitHub(t *testing.T) {
	s := newStage(t)
	ghUser := s.gh.AddUser("alice-gh")
	s.gh.LoginAs(ghUser)

	// First time: no account is linked, so the browser goes through identity, and then it is linked.
	b := s.app.NewBrowser()
	s.app.IDP.AddUser(fakeoidc.User{Sub: "sub-alice", Username: "alice", Email: "alice@example.test"})
	s.app.IDP.LoginAs("sub-alice")
	r := b.Follow(s.app.URL + "/auth/github/login?return_to=" + url.QueryEscape("/dashboard"))
	if r.Status != 302 || r.Location.Path != "/dashboard" {
		t.Fatalf("first sign-in ended at %d %v", r.Status, r.Location)
	}
	alice, err := s.app.Store.GetUserBySub(context.Background(), "sub-alice")
	if err != nil || alice.GithubUserID == nil || *alice.GithubUserID != ghUser.ID {
		t.Fatalf("not linked after the first sign-in: %+v %v", alice, err)
	}
	if rep := b.Do("GET", "/api/v1/me", nil); rep.Status != 200 {
		t.Fatalf("not signed in: %d", rep.Status)
	}

	// Next time GitHub alone is enough, with no identity involved.
	s.app.IDP.LoginAs("") // identity would now refuse
	b2 := s.app.NewBrowser()
	r = b2.Follow(s.app.URL + "/auth/github/login")
	if r.Status != 302 || r.Location.Path != "/" || errorCode(r) != "" {
		t.Fatalf("second sign-in: %d %v", r.Status, r.Location)
	}
	rep := b2.Do("GET", "/api/v1/me", nil)
	if rep.Status != 200 || !strings.Contains(rep.Body, "alice@example.test") {
		t.Fatalf("%d %s", rep.Status, rep.Body)
	}
}

func TestSignInWithGitHubRefusesDisabledAccountsAndDeniedAuthorization(t *testing.T) {
	s := newStage(t)
	ghUser := s.gh.AddUser("alice-gh")
	_, user, _ := s.member("alice", "acme", "owner")
	login := ghUser.Login
	if _, err := s.app.Store.LinkGitHubAccount(context.Background(), db.LinkGitHubAccountParams{ID: user.ID, GithubUserID: &ghUser.ID, GithubLogin: &login}); err != nil {
		t.Fatal(err)
	}
	s.gh.LoginAs(ghUser)
	if _, err := s.app.Store.Pool.Exec(context.Background(), `update users set disabled_at = now() where id = $1`, user.ID); err != nil {
		t.Fatal(err)
	}
	b := s.app.NewBrowser()
	if code := errorCode(b.Follow(s.app.URL + "/auth/github/login")); code != "access_denied" {
		t.Fatalf("disabled: %q", code)
	}
	if rep := b.Do("GET", "/api/v1/me", nil); rep.Status != 401 {
		t.Fatalf("a disabled account got a session: %d", rep.Status)
	}

	// The user declines on GitHub's page.
	s.gh.LoginAs(nil)
	b2 := s.app.NewBrowser()
	if code := errorCode(b2.Follow(s.app.URL + "/auth/github/login")); code != "access_denied" {
		t.Fatalf("declined: %q", code)
	}
}

func TestReturnToCannotBeAnOpenRedirect(t *testing.T) {
	s := newStage(t)
	ghUser := s.gh.AddUser("alice-gh")
	s.gh.LoginAs(ghUser)
	_, user, _ := s.member("alice", "acme", "owner")
	login := ghUser.Login
	if _, err := s.app.Store.LinkGitHubAccount(context.Background(), db.LinkGitHubAccountParams{ID: user.ID, GithubUserID: &ghUser.ID, GithubLogin: &login}); err != nil {
		t.Fatal(err)
	}
	for _, evil := range []string{"https://evil.example/", "//evil.example/x", "/\\evil.example", "javascript:alert(1)"} {
		b := s.app.NewBrowser()
		r := b.Follow(s.app.URL + "/auth/github/login?return_to=" + url.QueryEscape(evil))
		if r.Location == nil || r.Location.Host != s.app.Server.Listener.Addr().String() || r.Location.Path != "/" {
			t.Errorf("%q redirected to %v", evil, r.Location)
		}
	}
}

func TestGitHubFlowsLogNoSecrets(t *testing.T) {
	s := newStage(t)
	inst := s.gh.AddInstallation("acme-inc", "Organization")
	s.gh.LoginAs(s.gh.AddUser("alice-gh", inst))
	s.gh.InstallOnNext(inst)
	b, _, _ := s.member("alice", "acme", "owner")
	b.Follow(s.app.URL + "/auth/github/install?org=acme")
	b.Follow(s.app.URL + "/auth/github/callback?code=SECRETCODE&state=SECRETSTATE")
	logs := s.app.Logs.String()
	for _, secret := range []string{"SECRETCODE", "SECRETSTATE", "ghu_", "ghs_", s.gh.ClientSecret, "code_"} {
		if strings.Contains(logs, secret) {
			t.Errorf("logs contain %q", secret)
		}
	}
}

func TestGitHubRoutesAre404WhenTheIntegrationIsOff(t *testing.T) {
	app := support.StartApp(t) // no GitHub configured
	b := app.NewBrowser()
	for _, p := range []string{"/auth/github/login", "/auth/github/callback", "/auth/github/install?org=x", "/auth/github/link"} {
		if r := b.Step(app.URL + p); r.Status != 404 {
			t.Errorf("%s: %d", p, r.Status)
		}
	}
	if rep := app.Anonymous("POST", "/webhooks/github", "{}"); rep.Status != 404 && rep.Status != 405 {
		t.Errorf("webhook: %d", rep.Status)
	}
}
