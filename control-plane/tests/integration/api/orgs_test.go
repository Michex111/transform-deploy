package api_test

import (
	"fmt"
	"strings"
	"sync"
	"testing"

	"transform-deploy/control-plane/tests/support"
)

func TestCreateOrgValidation(t *testing.T) {
	app := support.StartApp(t)
	u := newActor(t, app, "creator")
	cases := []struct {
		name string
		body map[string]string
		want int
		code string
	}{
		{"ok", map[string]string{"slug": "acme", "name": "Acme Inc"}, 201, ""},
		{"duplicate slug", map[string]string{"slug": "acme", "name": "Other"}, 409, "slug_taken"},
		{"reserved slug", map[string]string{"slug": "admin", "name": "x"}, 422, "slug_reserved"},
		{"reserved slug api", map[string]string{"slug": "api", "name": "x"}, 422, "slug_reserved"},
		// The dashboard's own pages at the root must not be hidden by an organization's page.
		{"reserved slug pricing", map[string]string{"slug": "pricing", "name": "x"}, 422, "slug_reserved"},
		{"reserved slug account", map[string]string{"slug": "account", "name": "x"}, 422, "slug_reserved"},
		{"reserved slug signup", map[string]string{"slug": "signup", "name": "x"}, 422, "slug_reserved"},
		{"double hyphen", map[string]string{"slug": "a--b", "name": "x"}, 400, "invalid_request"},
		{"uppercase", map[string]string{"slug": "Acme2", "name": "x"}, 400, "invalid_request"},
		{"too short", map[string]string{"slug": "ab", "name": "x"}, 400, "invalid_request"},
		{"too long", map[string]string{"slug": strings.Repeat("a", 31), "name": "x"}, 400, "invalid_request"},
		{"leading digit", map[string]string{"slug": "1abc", "name": "x"}, 400, "invalid_request"},
		{"trailing hyphen", map[string]string{"slug": "abc-", "name": "x"}, 400, "invalid_request"},
		{"underscore", map[string]string{"slug": "a_b_c", "name": "x"}, 400, "invalid_request"},
		{"blank name", map[string]string{"slug": "blankname", "name": "   "}, 400, "invalid_request"},
		{"empty name", map[string]string{"slug": "emptyname", "name": ""}, 400, "invalid_request"},
		{"name too long", map[string]string{"slug": "longname", "name": strings.Repeat("n", 101)}, 400, "invalid_request"},
		{"missing slug", map[string]string{"name": "x"}, 400, "invalid_request"},
		{"extra field", map[string]string{"slug": "extra", "name": "x", "owner": "someone"}, 400, "invalid_request"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := u.Do("POST", "/api/v1/orgs", tc.body)
			if r.Status != tc.want || (tc.code != "" && r.Code() != tc.code) {
				t.Fatalf("got %d %s, want %d %s", r.Status, r.Body, tc.want, tc.code)
			}
		})
	}
	// The creator is the owner and sees it in their list; the audit log has the creation.
	var l struct {
		Items []struct {
			Org  struct{ Slug, Name string }
			Role string
		}
	}
	u.Do("GET", "/api/v1/orgs", nil).JSON(&l)
	if len(l.Items) != 1 || l.Items[0].Org.Slug != "acme" || l.Items[0].Role != "owner" || l.Items[0].Org.Name != "Acme Inc" {
		t.Fatalf("%+v", l)
	}
	if r := u.Do("GET", "/api/v1/orgs/acme/audit", nil); !strings.Contains(r.Body, "org.created") {
		t.Fatalf("no audit entry: %s", r.Body)
	}
}

func TestOrgNameIsTrimmed(t *testing.T) {
	app := support.StartApp(t)
	u := newActor(t, app, "trimmer")
	r := u.Do("POST", "/api/v1/orgs", map[string]string{"slug": "trimmed", "name": "  Padded  "})
	if r.Status != 201 || !strings.Contains(r.Body, `"name":"Padded"`) {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
}

func TestOwnedOrganizationLimit(t *testing.T) {
	app := support.StartApp(t)
	u := newActor(t, app, "collector")
	for i := range 10 {
		createOrg(t, u, fmt.Sprintf("collect-%d", i))
	}
	r := u.Do("POST", "/api/v1/orgs", map[string]string{"slug": "collect-x", "name": "x"})
	if r.Status != 403 || r.Code() != "org_limit" {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	// Membership in other people's organizations does not count against the limit.
	other := newActor(t, app, "bystander")
	createOrg(t, other, "theirs")
	addMember(t, other, "theirs", u, "viewer")
	if r := u.Do("POST", "/api/v1/orgs", map[string]string{"slug": "collect-y", "name": "x"}); r.Code() != "org_limit" {
		t.Fatalf("still over the limit: %d", r.Status)
	}
}

func TestConcurrentCreatesOfOneSlug(t *testing.T) {
	app := support.StartApp(t)
	users := make([]*actor, 8)
	for i := range users {
		users[i] = newActor(t, app, fmt.Sprintf("racer%d", i))
	}
	var wg sync.WaitGroup
	start := make(chan struct{})
	statuses := make([]int, len(users))
	for i, u := range users {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			statuses[i] = u.Do("POST", "/api/v1/orgs", map[string]string{"slug": "contested", "name": "c"}).Status
		}()
	}
	close(start)
	wg.Wait()
	created, conflicts := 0, 0
	for _, s := range statuses {
		switch s {
		case 201:
			created++
		case 409:
			conflicts++
		}
	}
	if created != 1 || conflicts != len(users)-1 {
		t.Fatalf("statuses %v: want one 201 and the rest 409", statuses)
	}
}

func TestProjectPagination(t *testing.T) {
	w := newWorld(t)
	// newWorld seeded alpha/api. Add more so several pages exist.
	for i := range 6 {
		seedProject(t, w.app, "alpha", fmt.Sprintf("alpha/svc-%02d", i), int64(100+i))
	}
	type page struct {
		Items []struct {
			FullName string `json:"full_name"`
		} `json:"items"`
		Next *string `json:"next_cursor"`
	}
	var seen []string
	cursor := ""
	for range 10 {
		path := "/api/v1/orgs/alpha/projects?limit=3"
		if cursor != "" {
			path += "&cursor=" + cursor
		}
		var p page
		r := w.owner.Do("GET", path, nil)
		if r.Status != 200 {
			t.Fatalf("%d %s", r.Status, r.Body)
		}
		r.JSON(&p)
		for _, it := range p.Items {
			seen = append(seen, it.FullName)
		}
		if p.Next == nil {
			break
		}
		cursor = *p.Next
	}
	want := []string{"alpha/api", "alpha/svc-00", "alpha/svc-01", "alpha/svc-02", "alpha/svc-03", "alpha/svc-04", "alpha/svc-05"}
	if fmt.Sprint(seen) != fmt.Sprint(want) {
		t.Fatalf("walked %v, want %v", seen, want)
	}
	for _, bad := range []string{"!!!", "bm90LWEtbnVtYmVy" /* decodes, valid for projects */} {
		r := w.owner.Do("GET", "/api/v1/orgs/alpha/projects?cursor="+bad, nil)
		if bad == "!!!" && r.Status != 400 {
			t.Errorf("garbage cursor: %d", r.Status)
		}
	}
	// limit is bounded by the schema.
	for _, lim := range []string{"0", "101", "-1", "abc"} {
		if r := w.owner.Do("GET", "/api/v1/orgs/alpha/projects?limit="+lim, nil); r.Status != 400 {
			t.Errorf("limit=%s: %d", lim, r.Status)
		}
	}
}

func TestAuditPaginationAndNoLeakAcrossOrgs(t *testing.T) {
	w := newWorld(t)
	for i := range 4 {
		w.owner.Do("PATCH", "/api/v1/orgs/alpha/members/"+w.dev.ID.String(), map[string]string{"role": []string{"viewer", "developer"}[i%2]})
	}
	var seen []int64
	cursor := ""
	for range 20 {
		path := "/api/v1/orgs/alpha/audit?limit=2"
		if cursor != "" {
			path += "&cursor=" + cursor
		}
		var p struct {
			Items []struct {
				ID int64 `json:"id"`
			} `json:"items"`
			Next *string `json:"next_cursor"`
		}
		w.owner.Do("GET", path, nil).JSON(&p)
		for _, it := range p.Items {
			seen = append(seen, it.ID)
		}
		if p.Next == nil {
			break
		}
		cursor = *p.Next
	}
	if len(seen) < 8 {
		t.Fatalf("only %d entries walked", len(seen))
	}
	for i := 1; i < len(seen); i++ {
		if seen[i] >= seen[i-1] {
			t.Fatalf("not strictly newest-first: %v", seen)
		}
	}
	// bravo's log holds only bravo's events.
	var p struct {
		Items []struct{ Action string } `json:"items"`
	}
	w.otherOwner.Do("GET", "/api/v1/orgs/bravo/audit", nil).JSON(&p)
	if len(p.Items) != 1 || p.Items[0].Action != "org.created" {
		t.Fatalf("bravo's audit log: %+v", p.Items)
	}
}

func TestProjectDetail(t *testing.T) {
	w := newWorld(t)
	var d struct {
		Project struct {
			FullName, Provider, DefaultBranch string `json:"-"`
		}
		Environments []struct{ Name, Branch string }
		Services     []struct{ Name, Type, Status string }
	}
	r := w.viewer.Do("GET", "/api/v1/orgs/alpha/projects/"+w.alphaProject.String(), nil)
	if r.Status != 200 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	if !strings.Contains(r.Body, `"full_name":"alpha/api"`) || !strings.Contains(r.Body, `"name":"production"`) ||
		!strings.Contains(r.Body, `"type":"container"`) || !strings.Contains(r.Body, `"status":"active"`) {
		t.Fatalf("unexpected detail: %s", r.Body)
	}
	_ = d
}
