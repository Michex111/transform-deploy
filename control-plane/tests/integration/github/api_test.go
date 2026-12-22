package github_test

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"transform-deploy/control-plane/tests/support"
	"transform-deploy/control-plane/tests/support/fakegithub"
	"transform-deploy/control-plane/tests/support/fakeoidc"
)

type person struct {
	Name, Email string
	ID          uuid.UUID
	*support.Bearer
}

func newPerson(t *testing.T, app *support.App, name string) *person {
	t.Helper()
	sub, email := "sub-"+name, name+"@example.test"
	app.IDP.AddUser(fakeoidc.User{Sub: sub, Username: name, Email: email})
	p := &person{Name: name, Email: email, Bearer: app.Bearer(app.IDP.Access(sub, fakeoidc.Claims{"username": name, "email": email}))}
	r := p.Do("GET", "/api/v1/me", nil)
	if r.Status != 200 {
		t.Fatalf("provision %s: %d %s", name, r.Status, r.Body)
	}
	var me struct {
		User struct {
			ID uuid.UUID `json:"id"`
		} `json:"user"`
	}
	r.JSON(&me)
	p.ID = me.User.ID
	return p
}

func (p *person) mustDo(t *testing.T, want int, method, path string, body any) *support.Reply {
	t.Helper()
	r := p.Do(method, path, body)
	if r.Status != want {
		t.Fatalf("%s %s as %s: %d, want %d\n%s", method, path, p.Name, r.Status, want, r.Body)
	}
	return r
}

// api is an app with GitHub, an org "acme" with every role, and an installation connected the real way.
type api struct {
	t                         *testing.T
	app                       *support.App
	gh                        *fakegithub.Server
	owner, admin, dev, viewer *person
	outsider                  *person
	inst                      *fakegithub.Installation
	instID                    uuid.UUID // control plane id of the connected installation
	repo                      *fakegithub.Repo
	src                       *support.Repo
}

func newAPI(t *testing.T) *api {
	t.Helper()
	gh := fakegithub.New(t)
	app := support.StartApp(t, gh.AppOption())
	a := &api{t: t, app: app, gh: gh}
	a.owner, a.admin = newPerson(t, app, "alice"), newPerson(t, app, "adam")
	a.dev, a.viewer, a.outsider = newPerson(t, app, "dana"), newPerson(t, app, "victor"), newPerson(t, app, "olive")
	a.owner.mustDo(t, 201, "POST", "/api/v1/orgs", map[string]string{"slug": "acme", "name": "Acme"})
	for p, role := range map[*person]string{a.admin: "admin", a.dev: "developer", a.viewer: "viewer"} {
		a.owner.mustDo(t, 201, "POST", "/api/v1/orgs/acme/members", map[string]string{"email": p.Email, "role": role})
	}
	a.inst = gh.AddInstallation("acme-inc", "Organization")
	a.src = support.NewMonorepo(t)
	a.repo = gh.AddRepo(a.inst, "acme/shop", a.src)
	a.instID = a.connect("acme", a.inst)
	a.linkGitHub(a.admin, 41001)
	return a
}

// linkGitHub records a GitHub account for a person, as signing in with GitHub would.
func (a *api) linkGitHub(p *person, githubID int64) {
	a.t.Helper()
	if _, err := a.app.Store.Pool.Exec(context.Background(),
		`update users set github_user_id=$2, github_login=$3 where id=$1`, p.ID, githubID, "gh-"+p.Name); err != nil {
		a.t.Fatal(err)
	}
}

// connect runs the browser install flow for an org and returns the installation's id.
func (a *api) connect(org string, inst *fakegithub.Installation) uuid.UUID {
	a.t.Helper()
	b := a.app.NewBrowser()
	sub := "sub-connector-" + org
	b.SignIn(fakeoidc.User{Sub: sub, Username: "c-" + org, Email: "c-" + org + "@example.test"}, "/")
	u, err := a.app.Store.GetUserBySub(context.Background(), sub)
	if err != nil {
		a.t.Fatal(err)
	}
	var orgID uuid.UUID
	if err := a.app.Store.Pool.QueryRow(context.Background(), `select id from orgs where slug=$1`, org).Scan(&orgID); err != nil {
		a.t.Fatal(err)
	}
	if _, err := a.app.Store.Pool.Exec(context.Background(),
		`insert into members (org_id, user_id, role) values ($1,$2,'admin') on conflict do nothing`, orgID, u.ID); err != nil {
		a.t.Fatal(err)
	}
	a.gh.LoginAs(a.gh.AddUser("gh-"+org, inst))
	a.gh.InstallOnNext(inst)
	if r := b.Follow(a.app.URL + "/auth/github/install?org=" + org); errorCode(r) != "" {
		a.t.Fatalf("connect %s: %v", org, r.Location)
	}
	var id uuid.UUID
	if err := a.app.Store.Pool.QueryRow(context.Background(),
		`select id from git_installations where installation_id=$1`, inst.ID).Scan(&id); err != nil {
		a.t.Fatal(err)
	}
	return id
}

func (a *api) importBody() map[string]any {
	return map[string]any{"installation_id": a.instID, "repo_id": a.repo.ID}
}

type imported struct {
	Project struct {
		ID            uuid.UUID `json:"id"`
		FullName      string    `json:"full_name"`
		DefaultBranch string    `json:"default_branch"`
		ConfigPath    string    `json:"config_path"`
	} `json:"project"`
	Environments []struct {
		Name, Branch string
	} `json:"environments"`
	PushID *uuid.UUID `json:"push_id"`
}

func (a *api) pushes(project uuid.UUID) []map[string]any {
	a.t.Helper()
	r := a.viewer.mustDo(a.t, 200, "GET", "/api/v1/orgs/acme/projects/"+project.String()+"/pushes", nil)
	var out struct {
		Items []map[string]any `json:"items"`
	}
	r.JSON(&out)
	return out.Items
}

func (a *api) waitPushes(project uuid.UUID, n int) []map[string]any {
	a.t.Helper()
	deadline := time.Now().Add(45 * time.Second)
	for {
		items := a.pushes(project)
		settled := len(items) >= n
		for _, it := range items {
			if s := it["status"]; s == "received" || s == "resolving" {
				settled = false
			}
		}
		if settled {
			return items
		}
		if time.Now().After(deadline) {
			a.t.Fatalf("pushes did not settle: %v", items)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func TestListInstallationsAndRepos(t *testing.T) {
	a := newAPI(t)
	r := a.admin.mustDo(t, 200, "GET", "/api/v1/orgs/acme/github/installations", nil)
	if !strings.Contains(r.Body, `"account_login":"acme-inc"`) || !strings.Contains(r.Body, `"connect_path":"/auth/github/install?org=acme"`) || !strings.Contains(r.Body, `"state":"active"`) {
		t.Fatal(r.Body)
	}
	repos := a.admin.mustDo(t, 200, "GET", "/api/v1/orgs/acme/github/installations/"+a.instID.String()+"/repos", nil)
	if !strings.Contains(repos.Body, `"full_name":"acme/shop"`) || !strings.Contains(repos.Body, `"project_id":null`) {
		t.Fatal(repos.Body)
	}
	// Once imported, the listing says so.
	var imp imported
	a.admin.mustDo(t, 201, "POST", "/api/v1/orgs/acme/projects", a.importBody()).JSON(&imp)
	repos = a.admin.mustDo(t, 200, "GET", "/api/v1/orgs/acme/github/installations/"+a.instID.String()+"/repos", nil)
	if !strings.Contains(repos.Body, imp.Project.ID.String()) {
		t.Fatal(repos.Body)
	}
	// Developers and viewers manage neither installations nor imports.
	for _, p := range []*person{a.dev, a.viewer} {
		p.mustDo(t, 403, "GET", "/api/v1/orgs/acme/github/installations", nil)
		p.mustDo(t, 403, "GET", "/api/v1/orgs/acme/github/installations/"+a.instID.String()+"/repos", nil)
		p.mustDo(t, 403, "POST", "/api/v1/orgs/acme/projects", a.importBody())
	}
	a.outsider.mustDo(t, 404, "GET", "/api/v1/orgs/acme/github/installations", nil)
	// A suspended installation cannot be used.
	if _, err := a.app.Store.Pool.Exec(context.Background(), `update git_installations set suspended_at = now()`); err != nil {
		t.Fatal(err)
	}
	a.admin.mustDo(t, 409, "GET", "/api/v1/orgs/acme/github/installations/"+a.instID.String()+"/repos", nil)
	if r := a.admin.mustDo(t, 200, "GET", "/api/v1/orgs/acme/github/installations", nil); !strings.Contains(r.Body, `"state":"suspended"`) {
		t.Fatal(r.Body)
	}
}

func TestImportNeedsALinkedGitHubAccount(t *testing.T) {
	a := newAPI(t)
	if r := a.owner.mustDo(t, 200, "GET", "/api/v1/me", nil); !strings.Contains(r.Body, `"github":null`) {
		t.Fatal(r.Body)
	}
	if r := a.owner.mustDo(t, 403, "POST", "/api/v1/orgs/acme/projects", a.importBody()); !strings.Contains(r.Body, "github_required") {
		t.Fatal(r.Body)
	}
	a.linkGitHub(a.owner, 41002)
	if r := a.owner.mustDo(t, 200, "GET", "/api/v1/me", nil); !strings.Contains(r.Body, `"github":{"login":"gh-`) {
		t.Fatal(r.Body)
	}
	a.owner.mustDo(t, 201, "POST", "/api/v1/orgs/acme/projects", a.importBody())
}

func TestInspectShowsTheServicesBeforeImport(t *testing.T) {
	a := newAPI(t)
	base := "/api/v1/orgs/acme/github/installations/" + a.instID.String() + "/repos/" + strconv.FormatInt(a.repo.ID, 10) + "/config"
	var got struct {
		Found    bool
		Errors   []string
		Services []struct{ Name, Type string }
	}
	a.admin.mustDo(t, 200, "GET", base, nil).JSON(&got)
	if !got.Found || len(got.Errors) != 0 || len(got.Services) == 0 || got.Services[0].Name == "" || got.Services[0].Type == "" {
		t.Fatalf("%+v", got)
	}
	if r := a.admin.mustDo(t, 200, "GET", base+"?path=nowhere.yaml", nil); !strings.Contains(r.Body, `"found":false`) {
		t.Fatal(r.Body)
	}
	a.admin.mustDo(t, 400, "GET", base+"?path=../secret", nil)
	a.dev.mustDo(t, 403, "GET", base, nil)
	a.outsider.mustDo(t, 404, "GET", base, nil)
}

func TestImportCreatesTheProjectAndResolvesTheBranchHead(t *testing.T) {
	a := newAPI(t)
	var imp imported
	a.admin.mustDo(t, 201, "POST", "/api/v1/orgs/acme/projects", a.importBody()).JSON(&imp)

	if imp.Project.FullName != "acme/shop" || imp.Project.DefaultBranch != "main" || imp.Project.ConfigPath != "transform.yaml" {
		t.Fatalf("%+v", imp.Project)
	}
	if len(imp.Environments) != 1 || imp.Environments[0].Name != "production" || imp.Environments[0].Branch != "main" || imp.PushID == nil {
		t.Fatalf("%+v", imp)
	}
	items := a.waitPushes(imp.Project.ID, 1)
	push := items[0]
	if push["status"] != "resolved" || push["source"] != "import" || push["after_sha"] != a.src.Head() || push["id"] != imp.PushID.String() {
		t.Fatalf("%v", push)
	}
	ds := push["decisions"].([]any)
	if len(ds) != 3 {
		t.Fatalf("%d decisions: %v", len(ds), ds)
	}
	first := ds[0].(map[string]any)
	if first["service"] != "api" || first["environment"] != "production" || first["outcome"] != "build" || first["reason"] == "" {
		t.Fatalf("%v", first)
	}
	if _, ok := first["matched_files"].(map[string]any); !ok {
		t.Fatalf("no explanation: %v", first)
	}
	// The project detail lists what the first resolve discovered.
	r := a.viewer.mustDo(t, 200, "GET", "/api/v1/orgs/acme/projects/"+imp.Project.ID.String(), nil)
	for _, svc := range []string{`"name":"api"`, `"name":"worker"`, `"name":"web"`} {
		if !strings.Contains(r.Body, svc) {
			t.Fatalf("missing %s: %s", svc, r.Body)
		}
	}
	// And it was audited.
	if r := a.owner.mustDo(t, 200, "GET", "/api/v1/orgs/acme/audit", nil); !strings.Contains(r.Body, "project.import") || !strings.Contains(r.Body, "acme/shop") {
		t.Fatal(r.Body)
	}
}

func TestImportRefusals(t *testing.T) {
	a := newAPI(t)

	t.Run("a repository the installation cannot see", func(t *testing.T) {
		other := a.gh.AddInstallation("other-co", "Organization")
		secret := a.gh.AddRepo(other, "other-co/secret", support.NewMonorepo(t))
		body := a.importBody()
		body["repo_id"] = secret.ID
		a.admin.mustDo(t, 404, "POST", "/api/v1/orgs/acme/projects", body)
		body["repo_id"] = 999999
		a.admin.mustDo(t, 404, "POST", "/api/v1/orgs/acme/projects", body)
	})
	t.Run("an installation of another organization", func(t *testing.T) {
		bravo := newPerson(t, a.app, "bob")
		bravo.mustDo(t, 201, "POST", "/api/v1/orgs", map[string]string{"slug": "bravo", "name": "Bravo"})
		// Bob knows acme's installation id but it is not his.
		bravo.mustDo(t, 404, "POST", "/api/v1/orgs/bravo/projects", a.importBody())
		bravo.mustDo(t, 404, "GET", "/api/v1/orgs/bravo/github/installations/"+a.instID.String()+"/repos", nil)
		a.admin.mustDo(t, 404, "POST", "/api/v1/orgs/acme/projects", map[string]any{"installation_id": uuid.New(), "repo_id": a.repo.ID})
	})
	t.Run("config path", func(t *testing.T) {
		for _, bad := range []string{"../x.yaml", "/etc/passwd", "a/../../b.yaml", "a\\b.yaml", ".git/config", "a//b.yaml", "./transform.yaml", strings.Repeat("a", 201), "a\x00b"} {
			body := a.importBody()
			body["config_path"] = bad
			r := a.admin.Do("POST", "/api/v1/orgs/acme/projects", body)
			if r.Status != 400 {
				t.Errorf("%q: %d %s", bad, r.Status, r.Body)
			}
		}
		if n := a.count(`select count(*) from projects`); n != 0 {
			t.Fatalf("%d projects created by refused imports", n)
		}
	})
	t.Run("malformed bodies", func(t *testing.T) {
		for _, body := range []any{
			map[string]any{}, map[string]any{"installation_id": "nope", "repo_id": 1},
			map[string]any{"installation_id": a.instID, "repo_id": 0}, map[string]any{"installation_id": a.instID, "repo_id": 1, "extra": true},
		} {
			a.admin.mustDo(t, 400, "POST", "/api/v1/orgs/acme/projects", body)
		}
	})
}

func (a *api) count(q string, args ...any) int {
	a.t.Helper()
	var n int
	if err := a.app.Store.Pool.QueryRow(context.Background(), q, args...).Scan(&n); err != nil {
		a.t.Fatal(err)
	}
	return n
}

func TestARepositoryBelongsToOneProject(t *testing.T) {
	a := newAPI(t)
	var imp imported
	a.admin.mustDo(t, 201, "POST", "/api/v1/orgs/acme/projects", a.importBody()).JSON(&imp)
	a.admin.mustDo(t, 409, "POST", "/api/v1/orgs/acme/projects", a.importBody())

	// A second organization with its own installation that can also see the repository cannot import it.
	bob := newPerson(t, a.app, "bob")
	bob.mustDo(t, 201, "POST", "/api/v1/orgs", map[string]string{"slug": "bravo", "name": "Bravo"})
	a.linkGitHub(bob, 41003)
	inst2 := a.gh.AddInstallation("bravo-co", "Organization")
	inst2.Repos = append(inst2.Repos, a.repo.ID)
	id2 := a.connect("bravo", inst2)
	bob.mustDo(t, 201, "POST", "/api/v1/orgs/bravo/members", map[string]string{"email": a.owner.Email, "role": "viewer"}) // unrelated, keeps bob an owner
	r := bob.Do("POST", "/api/v1/orgs/bravo/projects", map[string]any{"installation_id": id2, "repo_id": a.repo.ID})
	if r.Status != 409 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}

	// Archiving frees nothing for others, but the owner can import it again and gets the same project back.
	a.admin.mustDo(t, 204, "DELETE", "/api/v1/orgs/acme/projects/"+imp.Project.ID.String(), nil)
	if r := bob.Do("POST", "/api/v1/orgs/bravo/projects", map[string]any{"installation_id": id2, "repo_id": a.repo.ID}); r.Status != 409 {
		t.Fatalf("another org took an archived repository: %d", r.Status)
	}
	var again imported
	a.admin.mustDo(t, 201, "POST", "/api/v1/orgs/acme/projects", a.importBody()).JSON(&again)
	if again.Project.ID != imp.Project.ID || again.PushID == nil {
		t.Fatalf("%+v", again)
	}
	if n := a.count(`select count(*) from environments where project_id=$1`, imp.Project.ID); n != 1 {
		t.Fatalf("%d environments after reviving, want 1", n)
	}
}

func TestEnvironmentsDeployTheirOwnBranch(t *testing.T) {
	a := newAPI(t)
	var imp imported
	a.admin.mustDo(t, 201, "POST", "/api/v1/orgs/acme/projects", a.importBody()).JSON(&imp)
	a.waitPushes(imp.Project.ID, 1)
	base := "/api/v1/orgs/acme/projects/" + imp.Project.ID.String() + "/environments"

	a.admin.mustDo(t, 201, "POST", base, map[string]string{"name": "staging", "branch": "release/staging"})
	a.admin.mustDo(t, 409, "POST", base, map[string]string{"name": "staging", "branch": "other"})
	a.admin.mustDo(t, 409, "POST", base, map[string]string{"name": "again", "branch": "release/staging"})
	a.admin.mustDo(t, 409, "POST", base, map[string]string{"name": "production", "branch": "elsewhere"})
	for _, bad := range []map[string]string{
		{"name": "Staging", "branch": "x"}, {"name": "a b", "branch": "x"}, {"name": "", "branch": "x"}, {"name": strings.Repeat("a", 32), "branch": "x"},
		{"name": "ok", "branch": ""}, {"name": "ok", "branch": "a..b"}, {"name": "ok", "branch": "-rf"}, {"name": "ok", "branch": "a b"},
		{"name": "ok", "branch": "x.lock"}, {"name": "ok", "branch": "refs/../x"}, {"name": "ok", "branch": "a~1"}, {"name": "ok", "branch": "a:b"},
		{"name": "ok", "branch": "/x"}, {"name": "ok", "branch": "x/"}, {"name": "ok", "branch": "a@{b"}, {"name": "ok", "branch": "-"},
	} {
		if r := a.admin.Do("POST", base, bad); r.Status != 400 {
			t.Errorf("%v: %d %s", bad, r.Status, r.Body)
		}
	}

	// A push to that branch reaches the new environment, and only it.
	a.src.Git("checkout", "-q", "-b", "release/staging")
	a.src.Write("services/api/main.go", "package main // staging\n")
	c := a.src.Commit("api for staging")
	a.repo.Sync()
	if d := a.gh.SendPush(a.app.URL, fakegithub.PushEvent{Installation: a.inst, Repo: a.repo, Ref: "refs/heads/release/staging", Before: zero, After: c, Pusher: "dev"}); d.Status != http.StatusAccepted {
		t.Fatalf("%d %s", d.Status, d.Body)
	}
	items := a.waitPushes(imp.Project.ID, 2)
	newest := items[0]
	if newest["ref"] != "refs/heads/release/staging" || newest["status"] != "resolved" {
		t.Fatalf("%v", newest)
	}
	for _, d := range newest["decisions"].([]any) {
		if d.(map[string]any)["environment"] != "staging" {
			t.Fatalf("a staging push decided for %v", d)
		}
	}
}

func TestPushTimelinePaginatesNewestFirst(t *testing.T) {
	a := newAPI(t)
	var imp imported
	a.admin.mustDo(t, 201, "POST", "/api/v1/orgs/acme/projects", a.importBody()).JSON(&imp)
	for i := range 5 {
		a.src.Write("README.md", fmt.Sprintf("# v%d\n", i))
		c := a.src.Commit("docs")
		a.repo.Sync()
		a.gh.SendPush(a.app.URL, fakegithub.PushEvent{Installation: a.inst, Repo: a.repo, Ref: "refs/heads/main", Before: zero, After: c, Pusher: "dev"})
	}
	all := a.waitPushes(imp.Project.ID, 6)
	for i := 1; i < len(all); i++ {
		if all[i-1]["seq"].(float64) <= all[i]["seq"].(float64) {
			t.Fatalf("not newest first: %v", all)
		}
	}
	// Page through two at a time.
	var seen []float64
	path := "/api/v1/orgs/acme/projects/" + imp.Project.ID.String() + "/pushes?limit=2"
	for range 5 {
		var page struct {
			Items      []map[string]any `json:"items"`
			NextCursor *string          `json:"next_cursor"`
		}
		a.viewer.mustDo(t, 200, "GET", path, nil).JSON(&page)
		for _, it := range page.Items {
			seen = append(seen, it["seq"].(float64))
		}
		if page.NextCursor == nil {
			break
		}
		path = "/api/v1/orgs/acme/projects/" + imp.Project.ID.String() + "/pushes?limit=2&cursor=" + *page.NextCursor
	}
	if len(seen) != 6 {
		t.Fatalf("paged through %v", seen)
	}
	a.viewer.mustDo(t, 400, "GET", "/api/v1/orgs/acme/projects/"+imp.Project.ID.String()+"/pushes?cursor=!!!", nil)
	a.viewer.mustDo(t, 400, "GET", "/api/v1/orgs/acme/projects/"+imp.Project.ID.String()+"/pushes?limit=0", nil)
}

func TestATeamThatRequiresVerifiedCommitsRefusesUnsignedOnes(t *testing.T) {
	a := newAPI(t)
	a.owner.mustDo(t, 200, "PATCH", "/api/v1/orgs/acme/security", map[string]any{"require_verified_commits": true})
	a.gh.SetUnsigned(true)
	var imp imported
	a.admin.mustDo(t, 201, "POST", "/api/v1/orgs/acme/projects", a.importBody()).JSON(&imp)
	items := a.waitPushes(imp.Project.ID, 1)
	if items[0]["status"] != "failed" || !strings.Contains(fmt.Sprint(items[0]["error"], items[0]["note"]), "verified signature") {
		t.Fatalf("%v", items[0])
	}
}
