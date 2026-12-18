package api_test

import (
	"context"
	"strings"
	"testing"

	"github.com/google/uuid"

	"transform-deploy/control-plane/internal/store/db"
	"transform-deploy/control-plane/tests/support"
)

func orgDoc(t *testing.T, a *actor, slug string) (suspendedAt *string, reason *string) {
	t.Helper()
	r := a.Do("GET", "/api/v1/orgs/"+slug, nil)
	if r.Status != 200 {
		t.Fatalf("get org: %d %s", r.Status, r.Body)
	}
	var m struct {
		Org struct {
			SuspendedAt     *string `json:"suspended_at"`
			SuspendedReason *string `json:"suspended_reason"`
		} `json:"org"`
	}
	r.JSON(&m)
	return m.Org.SuspendedAt, m.Org.SuspendedReason
}

func TestOnlyPlatformAdminsSuspendAndResumeAnOrganization(t *testing.T) {
	w := newWorldWith(t, support.WithEnv("CP_BOOTSTRAP_ADMIN_SUBS", "sub-root"))
	root := newActor(t, w.app, "root")
	body := map[string]string{"reason": "abuse report 42"}
	for name, c := range map[string]*actor{"owner": w.owner, "admin": w.admin, "developer": w.dev, "viewer": w.viewer, "other owner": w.otherOwner, "outsider": w.outsider} {
		if r := c.Do("POST", "/api/v1/orgs/alpha/suspend", body); r.Status != 403 {
			t.Errorf("%s suspended an organization: %d %s", name, r.Status, r.Body)
		}
		if r := c.Do("POST", "/api/v1/orgs/alpha/resume", nil); r.Status != 403 {
			t.Errorf("%s resumed an organization: %d", name, r.Status)
		}
	}
	if r := w.app.Anonymous("POST", "/api/v1/orgs/alpha/suspend", body); r.Status != 401 {
		t.Errorf("anonymous: %d", r.Status)
	}
	if at, _ := orgDoc(t, w.owner, "alpha"); at != nil {
		t.Fatal("a refused suspension took effect")
	}
	if r := root.Do("POST", "/api/v1/orgs/alpha/suspend", map[string]string{"reason": "  "}); r.Status != 400 {
		t.Errorf("a blank reason: %d %s", r.Status, r.Body)
	}
	if r := root.Do("POST", "/api/v1/orgs/alpha/suspend", map[string]string{"reason": strings.Repeat("x", 501)}); r.Status != 400 {
		t.Errorf("a reason over 500 characters: %d", r.Status)
	}
	if r := root.Do("POST", "/api/v1/orgs/nosuch/suspend", body); r.Status != 404 {
		t.Errorf("unknown organization: %d", r.Status)
	}
	if r := root.Do("POST", "/api/v1/orgs/alpha/resume", nil); r.Status != 409 || r.Code() != "org_not_suspended" {
		t.Errorf("resuming a running organization: %d %s", r.Status, r.Body)
	}
}

func TestASuspendedOrganizationCanBeReadButNotChanged(t *testing.T) {
	w := newWorldWith(t, support.WithEnv("CP_BOOTSTRAP_ADMIN_SUBS", "sub-root"))
	root := newActor(t, w.app, "root")
	// A bootstrap administrator exists without an address until someone gives them one.
	if _, err := w.app.Store.Pool.Exec(context.Background(), `update users set email = $2 where id = $1`, root.ID, root.Email); err != nil {
		t.Fatal(err)
	}
	addMember(t, w.owner, "alpha", root, "admin") // a platform admin who is also a member
	if r := root.Do("POST", "/api/v1/orgs/alpha/suspend", map[string]string{"reason": "abuse report 42"}); r.Status != 200 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}

	// Members see that and why, and can still read everything.
	for name, c := range map[string]*actor{"owner": w.owner, "admin": w.admin, "developer": w.dev, "viewer": w.viewer} {
		at, reason := orgDoc(t, c, "alpha")
		if at == nil || reason == nil || *reason != "abuse report 42" {
			t.Errorf("%s: suspended_at=%v reason=%v", name, at, reason)
		}
		for _, path := range []string{"/api/v1/orgs/alpha/plan", "/api/v1/orgs/alpha/members", "/api/v1/orgs/alpha/builds/" + w.alphaBuild.String()} {
			if r := c.Do("GET", path, nil); r.Status != 200 {
				t.Errorf("%s reading %s: %d %s", name, path, r.Status, r.Body)
			}
		}
	}
	var list struct {
		Items []struct {
			Org struct {
				Slug        string  `json:"slug"`
				SuspendedAt *string `json:"suspended_at"`
			} `json:"org"`
		} `json:"items"`
	}
	w.owner.Do("GET", "/api/v1/orgs", nil).JSON(&list)
	if len(list.Items) != 1 || list.Items[0].Org.SuspendedAt == nil {
		t.Errorf("the list of organizations does not say it is suspended: %+v", list)
	}

	// Nothing can be changed or started, by anyone in it, whatever their role (each is tried by those whose
	// role would otherwise allow it).
	writes := []struct {
		method, path string
		body         any
		roles        []string
	}{
		{"POST", "/api/v1/orgs/alpha/members", map[string]string{"email": "x@example.test", "role": "viewer"}, []string{"owner", "admin"}},
		{"POST", "/api/v1/orgs/alpha/builds/" + w.alphaBuild.String() + "/cancel", nil, []string{"owner", "admin", "developer"}},
		{"POST", "/api/v1/orgs/alpha/projects/" + w.alphaProject.String() + "/environments", map[string]any{"name": "staging", "branch": "staging"}, []string{"owner", "admin"}},
		{"DELETE", "/api/v1/orgs/alpha/projects/" + w.alphaProject.String(), nil, []string{"owner", "admin"}},
	}
	people := map[string]*actor{"owner": w.owner, "admin": w.admin, "developer": w.dev}
	for _, wr := range writes {
		for _, role := range wr.roles {
			r := people[role].Do(wr.method, wr.path, wr.body)
			if r.Status != 403 || r.Code() != "org_suspended" || !strings.Contains(r.Body, "abuse report 42") {
				t.Errorf("%s %s %s: %d %s", role, wr.method, wr.path, r.Status, r.Body)
			}
		}
	}
	// Other organizations are not affected.
	if r := w.otherOwner.Do("POST", "/api/v1/orgs/bravo/members", map[string]string{"email": w.spare[0].Email, "role": "viewer"}); r.Status != 201 {
		t.Errorf("another organization: %d %s", r.Status, r.Body)
	}
	// A platform administrator (who is a member) can still act, so they can clean up before resuming.
	if r := root.Do("POST", "/api/v1/orgs/alpha/members", map[string]string{"email": w.spare[1].Email, "role": "viewer"}); r.Status != 201 {
		t.Errorf("a platform admin was refused in a suspended organization: %d %s", r.Status, r.Body)
	}

	// Resuming gives it all back.
	if r := root.Do("POST", "/api/v1/orgs/alpha/resume", nil); r.Status != 200 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	if at, reason := orgDoc(t, w.owner, "alpha"); at != nil || reason != nil {
		t.Errorf("still marked suspended: %v %v", at, reason)
	}
	if r := w.owner.Do("POST", "/api/v1/orgs/alpha/members", map[string]string{"email": w.spare[2].Email, "role": "viewer"}); r.Status != 201 {
		t.Errorf("after resuming: %d %s", r.Status, r.Body)
	}

	// Both steps are in the audit log and the timeline, and the reason is in the first.
	audit := w.owner.Do("GET", "/api/v1/orgs/alpha/audit", nil).Body
	for _, want := range []string{"org.suspended", "org.resumed", "abuse report 42"} {
		if !strings.Contains(audit, want) {
			t.Errorf("the audit log lacks %q", want)
		}
	}
	var n int
	if err := w.app.Store.Pool.QueryRow(context.Background(), `select count(*) from service_events e join orgs o on o.id = e.org_id where o.slug = 'alpha' and e.kind in ('org.suspended', 'org.resumed')`).Scan(&n); err != nil || n != 2 {
		t.Errorf("timeline events: %d %v", n, err)
	}
}

func TestSuspendingAnOrganizationEndsItsQueuedBuildsAndRefusesNewClaims(t *testing.T) {
	w := newWorldWith(t, support.WithEnv("CP_BOOTSTRAP_ADMIN_SUBS", "sub-root"))
	root := newActor(t, w.app, "root")
	ctx := context.Background()
	var running, bravoBuild uuid.UUID
	if err := w.app.Store.Pool.QueryRow(ctx, `insert into builds (org_id, service_id, content_key, sha, build_spec, status, worker, heartbeat_at) select org_id, id, 'k2', repeat('b', 40), '{}', 'running', 'w1', now() from services where id = $1 returning id`, w.alphaService).Scan(&running); err != nil {
		t.Fatal(err)
	}
	if err := w.app.Store.Pool.QueryRow(ctx, `insert into builds (org_id, service_id, content_key, sha, build_spec) select s.org_id, s.id, 'k', repeat('c', 40), '{}' from services s join orgs o on o.id = s.org_id where o.slug = 'bravo' returning id`).Scan(&bravoBuild); err != nil {
		t.Fatal(err)
	}
	if r := root.Do("POST", "/api/v1/orgs/alpha/suspend", map[string]string{"reason": "r"}); r.Status != 200 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	status := func(id uuid.UUID) (st string, cancel bool, msg string) {
		var e *string
		if err := w.app.Store.Pool.QueryRow(ctx, `select status, cancel_requested_at is not null, error from builds where id = $1`, id).Scan(&st, &cancel, &e); err != nil {
			t.Fatal(err)
		}
		if e != nil {
			msg = *e
		}
		return
	}
	if st, _, msg := status(w.alphaBuild); st != "canceled" || !strings.Contains(msg, "suspended") {
		t.Errorf("the queued build: %s %q", st, msg)
	}
	if st, cancel, _ := status(running); st != "running" || !cancel {
		t.Errorf("a running build must be told to stop: %s cancel=%v", st, cancel)
	}
	if st, cancel, _ := status(bravoBuild); st != "queued" || cancel {
		t.Errorf("another organization's build was touched: %s %v", st, cancel)
	}

	// A build that gets in anyway (queued just before the suspension) cannot be claimed by a worker.
	var late uuid.UUID
	if err := w.app.Store.Pool.QueryRow(ctx, `insert into builds (org_id, service_id, content_key, sha, build_spec) select org_id, id, 'k3', repeat('d', 40), '{}' from services where id = $1 returning id`, w.alphaService).Scan(&late); err != nil {
		t.Fatal(err)
	}
	worker := "w2"
	if _, err := w.app.Store.ClaimBuild(ctx, db.ClaimBuildParams{ID: late, Worker: &worker, Column3: 60}); err == nil {
		t.Fatal("a worker claimed a build of a suspended organization")
	}
	if r := root.Do("POST", "/api/v1/orgs/alpha/resume", nil); r.Status != 200 {
		t.Fatalf("%d", r.Status)
	}
	if _, err := w.app.Store.ClaimBuild(ctx, db.ClaimBuildParams{ID: late, Worker: &worker, Column3: 60}); err != nil {
		t.Fatalf("after resuming the build is claimable: %v", err)
	}
}
