package api_test

import (
	"context"
	"fmt"
	"sync"
	"testing"

	"github.com/google/uuid"

	"transform-deploy/control-plane/tests/support"
)

// world is two organizations with every role in alpha, and people outside it.
type world struct {
	app                                   *support.App
	owner, admin, dev, viewer, otherOwner *actor
	outsider                              *actor
	alphaProject, bravoProject            uuid.UUID
	alphaService, alphaBuild              uuid.UUID
	spare                                 []*actor // users in no organization, for add-member calls
}

func newWorld(t *testing.T) *world { return newWorldWith(t) }

func newWorldWith(t *testing.T, opts ...support.AppOption) *world {
	t.Helper()
	app := support.StartApp(t, opts...)
	w := &world{app: app}
	w.owner = newActor(t, app, "alice")
	w.admin = newActor(t, app, "adam")
	w.dev = newActor(t, app, "dana")
	w.viewer = newActor(t, app, "victor")
	w.otherOwner = newActor(t, app, "bob")
	w.outsider = newActor(t, app, "olive")
	for i := range 12 {
		w.spare = append(w.spare, newActor(t, app, fmt.Sprintf("spare%d", i)))
	}
	createOrg(t, w.owner, "alpha")
	addMember(t, w.owner, "alpha", w.admin, "admin")
	addMember(t, w.owner, "alpha", w.dev, "developer")
	addMember(t, w.owner, "alpha", w.viewer, "viewer")
	createOrg(t, w.otherOwner, "bravo")
	_, w.alphaProject = seedProject(t, app, "alpha", "alpha/api", 1)
	_, w.bravoProject = seedProject(t, app, "bravo", "bravo/api", 2)
	err := app.Store.Pool.QueryRow(context.Background(), `select s.id from services s join orgs o on o.id = s.org_id where o.slug = 'alpha'`).Scan(&w.alphaService)
	if err == nil {
		err = app.Store.Pool.QueryRow(context.Background(),
			`insert into builds (org_id, service_id, content_key, sha, build_spec) select org_id, id, 'k', repeat('a', 40), '{}' from services where id = $1 returning id`, w.alphaService).Scan(&w.alphaBuild)
	}
	if err != nil {
		t.Fatal(err)
	}
	return w
}

func TestTenantAndRoleMatrix(t *testing.T) {
	w := newWorld(t)

	type caller struct {
		name string
		do   func(method, path string, body any, h ...string) *support.Reply
	}
	callers := []caller{
		{"owner", w.owner.Do}, {"admin", w.admin.Do}, {"developer", w.dev.Do}, {"viewer", w.viewer.Do},
		{"other-org owner", w.otherOwner.Do}, {"no org", w.outsider.Do},
		{"anonymous", func(m, p string, b any, h ...string) *support.Reply { return w.app.Anonymous(m, p, b, h...) }},
	}

	alphaProj := "/api/v1/orgs/alpha/projects/" + w.alphaProject.String()
	bravoProjViaAlpha := "/api/v1/orgs/alpha/projects/" + w.bravoProject.String()
	bravoProjViaBravo := "/api/v1/orgs/bravo/projects/" + w.bravoProject.String()

	type route struct {
		name   string
		method string
		path   string
		body   func(caller int) any
		// expected status per caller, in the order of callers above
		want []int
	}
	member := func(n int) any { return nil }
	addBody := func(i int) any { return map[string]string{"email": w.spare[i].Email, "role": "viewer"} }
	envBody := func(i int) any {
		return map[string]string{"name": fmt.Sprintf("env-%d", i), "branch": fmt.Sprintf("branch-%d", i)}
	}
	routes := []route{
		{"get org", "GET", "/api/v1/orgs/alpha", member, []int{200, 200, 200, 200, 404, 404, 401}},
		{"list members", "GET", "/api/v1/orgs/alpha/members", member, []int{200, 200, 200, 200, 404, 404, 401}},
		{"add member", "POST", "/api/v1/orgs/alpha/members", addBody, []int{201, 201, 403, 403, 404, 404, 401}},
		{"list projects", "GET", "/api/v1/orgs/alpha/projects", member, []int{200, 200, 200, 200, 404, 404, 401}},
		{"get project", "GET", alphaProj, member, []int{200, 200, 200, 200, 404, 404, 401}},
		{"another org's project id through our org", "GET", bravoProjViaAlpha, member, []int{404, 404, 404, 404, 404, 404, 401}},
		{"our project through another org's path", "GET", "/api/v1/orgs/bravo/projects/" + w.alphaProject.String(), member, []int{404, 404, 404, 404, 404, 404, 401}},
		{"bravo's project in bravo", "GET", bravoProjViaBravo, member, []int{404, 404, 404, 404, 200, 404, 401}},
		{"push timeline", "GET", alphaProj + "/pushes", member, []int{200, 200, 200, 200, 404, 404, 401}},
		{"another org's push timeline through our org", "GET", bravoProjViaAlpha + "/pushes", member, []int{404, 404, 404, 404, 404, 404, 401}},
		{"add environment", "POST", alphaProj + "/environments", envBody, []int{201, 201, 403, 403, 404, 404, 401}},
		{"add environment to another org's project", "POST", bravoProjViaAlpha + "/environments", envBody, []int{404, 404, 403, 403, 404, 404, 401}},
		{"archive another org's project through our org", "DELETE", bravoProjViaAlpha, member, []int{404, 404, 403, 403, 404, 404, 401}},
		{"github installations (integration off)", "GET", "/api/v1/orgs/alpha/github/installations", member, []int{501, 501, 403, 403, 404, 404, 401}},
		{"get build", "GET", "/api/v1/orgs/alpha/builds/" + w.alphaBuild.String(), member, []int{200, 200, 200, 200, 404, 404, 401}},
		{"build logs", "GET", "/api/v1/orgs/alpha/builds/" + w.alphaBuild.String() + "/logs", member, []int{200, 200, 200, 200, 404, 404, 401}},
		{"a build through another org's path", "GET", "/api/v1/orgs/bravo/builds/" + w.alphaBuild.String(), member, []int{404, 404, 404, 404, 404, 404, 401}},
		{"a build's logs through another org's path", "GET", "/api/v1/orgs/bravo/builds/" + w.alphaBuild.String() + "/logs", member, []int{404, 404, 404, 404, 404, 404, 401}},
		{"list a service's builds", "GET", "/api/v1/orgs/alpha/services/" + w.alphaService.String() + "/builds", member, []int{200, 200, 200, 200, 404, 404, 401}},
		{"hosts need a platform admin", "GET", "/api/v1/hosts", member, []int{403, 403, 403, 403, 403, 403, 401}},
		{"disabling a host needs a platform admin", "POST", "/api/v1/hosts/" + uuid.NewString() + "/disable", member, []int{403, 403, 403, 403, 403, 403, 401}},
		{"suspending an organization needs a platform admin", "POST", "/api/v1/orgs/alpha/suspend", func(int) any { return map[string]string{"reason": "x"} }, []int{403, 403, 403, 403, 403, 403, 401}},
		{"resuming an organization needs a platform admin", "POST", "/api/v1/orgs/alpha/resume", member, []int{403, 403, 403, 403, 403, 403, 401}},
		{"audit log", "GET", "/api/v1/orgs/alpha/audit", member, []int{200, 200, 403, 403, 404, 404, 401}},
		{"unknown org", "GET", "/api/v1/orgs/no-such-org", member, []int{404, 404, 404, 404, 404, 404, 401}},
		{"list own orgs", "GET", "/api/v1/orgs", member, []int{200, 200, 200, 200, 200, 200, 401}},
		{"me", "GET", "/api/v1/me", member, []int{200, 200, 200, 200, 200, 200, 401}},
	}
	for _, rt := range routes {
		for ci, c := range callers {
			t.Run(rt.name+"/"+c.name, func(t *testing.T) {
				r := c.do(rt.method, rt.path, rt.body(ci))
				if r.Status != rt.want[ci] {
					t.Fatalf("%s %s as %s: got %d, want %d\n%s", rt.method, rt.path, c.name, r.Status, rt.want[ci], r.Body)
				}
			})
		}
	}
}

func TestOnlyAdminsArchiveProjects(t *testing.T) {
	w := newWorld(t)
	path := "/api/v1/orgs/alpha/projects/" + w.alphaProject.String()
	for name, a := range map[string]*actor{"developer": w.dev, "viewer": w.viewer} {
		if r := a.Do("DELETE", path, nil); r.Status != 403 {
			t.Fatalf("%s: %d", name, r.Status)
		}
	}
	if r := w.admin.Do("DELETE", path, nil); r.Status != 204 {
		t.Fatalf("admin: %d %s", r.Status, r.Body)
	}
	// Archived projects are gone from every read, and cannot be archived twice.
	for _, p := range []string{path, path + "/pushes"} {
		if r := w.owner.Do("GET", p, nil); r.Status != 404 {
			t.Fatalf("GET %s after archive: %d", p, r.Status)
		}
	}
	if r := w.owner.Do("DELETE", path, nil); r.Status != 404 {
		t.Fatalf("second archive: %d", r.Status)
	}
	if r := w.owner.Do("GET", "/api/v1/orgs/alpha/projects", nil); r.Status != 200 || containsAny(r.Body, "alpha/api") {
		t.Fatalf("listing still shows it: %s", r.Body)
	}
	if r := w.owner.Do("GET", "/api/v1/orgs/alpha/audit", nil); !containsAny(r.Body, "project.archive") {
		t.Fatalf("not audited: %s", r.Body)
	}
}

func TestAnOrganizationYouAreNotInLooksLikeOneThatDoesNotExist(t *testing.T) {
	w := newWorld(t)
	norm := func(r *support.Reply) string {
		var p map[string]any
		r.JSON(&p)
		delete(p, "request_id")
		return fmt.Sprint(p, r.Status, r.Header.Get("Content-Type"))
	}
	missing := norm(w.outsider.Do("GET", "/api/v1/orgs/definitely-not-real", nil))
	foreign := norm(w.outsider.Do("GET", "/api/v1/orgs/alpha", nil))
	if missing != foreign {
		t.Fatalf("an existing org is distinguishable from a missing one:\n  %s\n  %s", missing, foreign)
	}
	for _, p := range []string{"/members", "/projects", "/audit"} {
		a := norm(w.outsider.Do("GET", "/api/v1/orgs/alpha"+p, nil))
		b := norm(w.outsider.Do("GET", "/api/v1/orgs/definitely-not-real"+p, nil))
		if a != b {
			t.Errorf("%s distinguishes existing from missing orgs", p)
		}
	}
}

func TestOnlyAdminsSeeMemberEmails(t *testing.T) {
	w := newWorld(t)
	type list struct {
		Items []struct {
			Email *string `json:"email"`
		} `json:"items"`
	}
	for _, tc := range []struct {
		who  *actor
		want bool
	}{{w.owner, true}, {w.admin, true}, {w.dev, false}, {w.viewer, false}} {
		var l list
		tc.who.Do("GET", "/api/v1/orgs/alpha/members", nil).JSON(&l)
		if len(l.Items) != 4 {
			t.Fatalf("%s sees %d members", tc.who.Name, len(l.Items))
		}
		for _, m := range l.Items {
			if (m.Email != nil) != tc.want {
				t.Errorf("%s: email visible=%v, want %v", tc.who.Name, m.Email != nil, tc.want)
			}
		}
	}
}

func TestMemberRoleRules(t *testing.T) {
	w := newWorld(t)
	base := "/api/v1/orgs/alpha/members"
	role := func(r string) map[string]string { return map[string]string{"role": r} }

	t.Run("only an owner can add an owner", func(t *testing.T) {
		r := w.admin.Do("POST", base, map[string]string{"email": w.spare[0].Email, "role": "owner"})
		if r.Status != 403 || r.Code() != "owner_required" {
			t.Fatalf("%d %s", r.Status, r.Body)
		}
		if r := w.owner.Do("POST", base, map[string]string{"email": w.spare[0].Email, "role": "owner"}); r.Status != 201 {
			t.Fatalf("owner adding owner: %d %s", r.Status, r.Body)
		}
	})
	t.Run("an admin cannot touch an owner", func(t *testing.T) {
		for _, req := range []struct{ m, body string }{{"PATCH", "viewer"}, {"DELETE", ""}} {
			var r *support.Reply
			if req.m == "PATCH" {
				r = w.admin.Do("PATCH", base+"/"+w.spare[0].ID.String(), role(req.body))
			} else {
				r = w.admin.Do("DELETE", base+"/"+w.spare[0].ID.String(), nil)
			}
			if r.Status != 403 || r.Code() != "owner_required" {
				t.Fatalf("%s: %d %s", req.m, r.Status, r.Body)
			}
		}
	})
	t.Run("an admin cannot make themselves owner", func(t *testing.T) {
		r := w.admin.Do("PATCH", base+"/"+w.admin.ID.String(), role("owner"))
		if r.Status != 403 || r.Code() != "owner_required" {
			t.Fatalf("%d %s", r.Status, r.Body)
		}
	})
	t.Run("an admin can manage developers and viewers", func(t *testing.T) {
		if r := w.admin.Do("PATCH", base+"/"+w.dev.ID.String(), role("viewer")); r.Status != 200 {
			t.Fatalf("%d %s", r.Status, r.Body)
		}
		if r := w.admin.Do("PATCH", base+"/"+w.dev.ID.String(), role("developer")); r.Status != 200 {
			t.Fatalf("%d %s", r.Status, r.Body)
		}
	})
	t.Run("developers and viewers cannot manage anyone", func(t *testing.T) {
		for _, a := range []*actor{w.dev, w.viewer} {
			if r := a.Do("PATCH", base+"/"+w.viewer.ID.String(), role("admin")); r.Status != 403 {
				t.Fatalf("%s PATCH: %d", a.Name, r.Status)
			}
			if r := a.Do("DELETE", base+"/"+w.admin.ID.String(), nil); r.Status != 403 {
				t.Fatalf("%s DELETE: %d", a.Name, r.Status)
			}
		}
	})
	t.Run("input errors", func(t *testing.T) {
		for name, tc := range map[string]struct {
			method, path string
			body         any
			want         int
			code         string
		}{
			"unknown role":        {"PATCH", base + "/" + w.dev.ID.String(), role("superuser"), 400, "invalid_request"},
			"missing role":        {"PATCH", base + "/" + w.dev.ID.String(), map[string]string{}, 400, "invalid_request"},
			"unknown field":       {"PATCH", base + "/" + w.dev.ID.String(), map[string]string{"role": "viewer", "x": "y"}, 400, "invalid_request"},
			"member not found":    {"PATCH", base + "/" + uuid.NewString(), role("viewer"), 404, "member_not_found"},
			"not a uuid":          {"PATCH", base + "/not-a-uuid", role("viewer"), 400, "invalid_request"},
			"remove non-member":   {"DELETE", base + "/" + uuid.NewString(), nil, 404, "member_not_found"},
			"add unknown email":   {"POST", base, map[string]string{"email": "ghost@example.test", "role": "viewer"}, 404, "user_not_found"},
			"add existing member": {"POST", base, map[string]string{"email": w.viewer.Email, "role": "viewer"}, 409, "already_member"},
			"add with bad role":   {"POST", base, map[string]string{"email": w.spare[1].Email, "role": "root"}, 400, "invalid_request"},
		} {
			t.Run(name, func(t *testing.T) {
				r := w.owner.Do(tc.method, tc.path, tc.body)
				if r.Status != tc.want || r.Code() != tc.code {
					t.Fatalf("got %d %s, want %d %s", r.Status, r.Body, tc.want, tc.code)
				}
			})
		}
	})
	t.Run("a disabled user cannot be added", func(t *testing.T) {
		if _, err := w.app.Store.Pool.Exec(t.Context(), `update users set disabled_at = now() where id = $1`, w.spare[2].ID); err != nil {
			t.Fatal(err)
		}
		r := w.owner.Do("POST", base, map[string]string{"email": w.spare[2].Email, "role": "viewer"})
		if r.Status != 404 {
			t.Fatalf("%d %s", r.Status, r.Body)
		}
	})
}

func TestLeavingAndTheLastOwner(t *testing.T) {
	w := newWorld(t)
	base := "/api/v1/orgs/alpha/members/"

	// Anyone may leave, and afterwards the organization no longer exists for them.
	if r := w.viewer.Do("DELETE", base+w.viewer.ID.String(), nil); r.Status != 204 {
		t.Fatalf("viewer leaving: %d %s", r.Status, r.Body)
	}
	if r := w.viewer.Do("GET", "/api/v1/orgs/alpha", nil); r.Status != 404 {
		t.Fatalf("after leaving: %d", r.Status)
	}

	// The sole owner can neither leave, be removed, nor be demoted.
	for name, r := range map[string]*support.Reply{
		"leave":  w.owner.Do("DELETE", base+w.owner.ID.String(), nil),
		"demote": w.owner.Do("PATCH", base+w.owner.ID.String(), map[string]string{"role": "admin"}),
	} {
		if r.Status != 409 || r.Code() != "last_owner" {
			t.Fatalf("sole owner %s: %d %s", name, r.Status, r.Body)
		}
	}

	// With a second owner either may step down; the other then cannot.
	addMember(t, w.owner, "alpha", w.spare[0], "owner")
	if r := w.owner.Do("DELETE", base+w.owner.ID.String(), nil); r.Status != 204 {
		t.Fatalf("owner leaving with a co-owner: %d %s", r.Status, r.Body)
	}
	if r := w.spare[0].Do("DELETE", base+w.spare[0].ID.String(), nil); r.Status != 409 || r.Code() != "last_owner" {
		t.Fatalf("remaining owner leaving: %d %s", r.Status, r.Body)
	}
}

func TestConcurrentOwnerChangesNeverOrphanAnOrganization(t *testing.T) {
	app := support.StartApp(t)
	for iter := range 12 {
		a := newActor(t, app, fmt.Sprintf("race-a-%d", iter))
		b := newActor(t, app, fmt.Sprintf("race-b-%d", iter))
		slug := fmt.Sprintf("race-%d", iter)
		createOrg(t, a, slug)
		addMember(t, a, slug, b, "owner")

		// Each owner tries to remove (or demote) the other at the same instant.
		var wg sync.WaitGroup
		start := make(chan struct{})
		results := make([]int, 2)
		call := func(i int, who, other *actor) {
			defer wg.Done()
			<-start
			if iter%2 == 0 {
				results[i] = who.Do("DELETE", "/api/v1/orgs/"+slug+"/members/"+other.ID.String(), nil).Status
			} else {
				results[i] = who.Do("PATCH", "/api/v1/orgs/"+slug+"/members/"+other.ID.String(), map[string]string{"role": "viewer"}).Status
			}
		}
		wg.Add(2)
		go call(0, a, b)
		go call(1, b, a)
		close(start)
		wg.Wait()

		var owners int
		if err := app.Store.Pool.QueryRow(t.Context(),
			`select count(*) from members m join orgs o on o.id=m.org_id where o.slug=$1 and m.role='owner'`, slug).Scan(&owners); err != nil {
			t.Fatal(err)
		}
		if owners != 1 {
			t.Fatalf("iteration %d: %d owners left (results %v), want exactly 1", iter, owners, results)
		}
		ok, conflict := 0, 0
		for _, s := range results {
			switch s {
			case 200, 204:
				ok++
			case 409, 404, 403: // the loser may see a conflict, or that the winner already removed them
				conflict++
			}
		}
		if ok != 1 || conflict != 1 {
			t.Fatalf("iteration %d: results %v, want exactly one success", iter, results)
		}
	}
}

func TestAuditTrailRecordsWhoDidWhat(t *testing.T) {
	w := newWorld(t)
	w.owner.Do("PATCH", "/api/v1/orgs/alpha/members/"+w.dev.ID.String(), map[string]string{"role": "admin"})
	w.owner.Do("DELETE", "/api/v1/orgs/alpha/members/"+w.viewer.ID.String(), nil)

	var page struct {
		Items []struct {
			Action    string         `json:"action"`
			ActorKind string         `json:"actor_kind"`
			ActorID   *uuid.UUID     `json:"actor_user_id"`
			TargetID  string         `json:"target_id"`
			Metadata  map[string]any `json:"metadata"`
		} `json:"items"`
	}
	r := w.admin.Do("GET", "/api/v1/orgs/alpha/audit", nil)
	r.JSON(&page)
	var actions []string
	for _, e := range page.Items {
		actions = append(actions, e.Action)
		if e.ActorID == nil || e.ActorKind != "user" {
			t.Errorf("%s has no actor", e.Action)
		}
	}
	want := []string{"member.removed", "member.role_changed", "member.added", "member.added", "member.added", "org.created"}
	if fmt.Sprint(actions) != fmt.Sprint(want) {
		t.Fatalf("newest-first actions = %v, want %v", actions, want)
	}
	// Personal data stays out of the log.
	for _, addr := range []string{"@example.test"} {
		if containsAny(r.Body, addr) {
			t.Fatalf("audit log contains an email address: %s", r.Body)
		}
	}
	if page.Items[1].Metadata["from"] != "developer" || page.Items[1].Metadata["to"] != "admin" {
		t.Fatalf("role change metadata: %v", page.Items[1].Metadata)
	}
}

func TestAPIKeyActionsAreAuditedAsKeys(t *testing.T) {
	app := support.StartApp(t)
	owner := newActor(t, app, "keyowner")
	createOrg(t, owner, "keyorg")
	key := apiKey("auditkey")
	app.IDP.AddAPIKey(key, apiKeyFor("sub-keyowner", "key-123"))
	r := app.Bearer(key).Do("POST", "/api/v1/orgs/keyorg/members", map[string]string{"email": "nobody@example.test", "role": "viewer"})
	if r.Status != 404 { // no such user: nothing to audit, but the key itself is accepted
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	other := newActor(t, app, "keytarget")
	if r := app.Bearer(key).Do("POST", "/api/v1/orgs/keyorg/members", map[string]string{"email": other.Email, "role": "viewer"}); r.Status != 201 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	var kind, keyID string
	if err := app.Store.Pool.QueryRow(t.Context(),
		`select actor_kind, metadata->>'api_key_id' from audit_log where action='member.added'`).Scan(&kind, &keyID); err != nil {
		t.Fatal(err)
	}
	if kind != "api_key" || keyID != "key-123" {
		t.Fatalf("kind=%q key=%q", kind, keyID)
	}
}
