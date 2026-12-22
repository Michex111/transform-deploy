package api_test

import (
	"context"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"transform-deploy/control-plane/internal/protection"
	"transform-deploy/control-plane/tests/support"
	"transform-deploy/control-plane/tests/support/fakeoidc"
)

func (w *world) policies(t *testing.T) map[uuid.UUID]string {
	t.Helper()
	rows, err := w.app.Store.ListProtectionPolicies(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	out := map[uuid.UUID]string{}
	for _, r := range rows {
		out[r.ServiceEnvID] = r.Mode
	}
	return out
}

func (w *world) edgeKeys(t *testing.T) protection.Keys {
	t.Helper()
	var key []byte
	if err := w.app.Store.Pool.QueryRow(context.Background(), `select key from platform_keys where name = 'edge'`).Scan(&key); err != nil {
		t.Fatal(err)
	}
	return protection.NewKeys(key)
}

// The team's setting and each project's override: who may read and change them, the plan, passwords kept only as
// hashes, and what the routers are given to enforce.
func TestProtectionSettings(t *testing.T) {
	w := newWorld(t)
	base := "/api/v1/orgs/alpha/protection"
	if r := w.admin.Do("GET", base, nil); r.Status != 200 || r.Body != `{"mode":"off","password_set":false,"shareable_links":true}`+"\n" {
		t.Fatalf("default: %d %q", r.Status, r.Body)
	}
	if r := w.dev.Do("GET", base, nil); r.Status != 403 {
		t.Fatalf("developer read: %d", r.Status)
	}
	if r := w.admin.Do("PUT", base, map[string]any{"mode": "off", "shareable_links": true}); r.Status != 403 {
		t.Fatalf("admin changed it: %d", r.Status)
	}
	if r := w.owner.Do("PUT", base, map[string]any{"mode": "members", "shareable_links": true}); r.Status != 402 || !strings.Contains(r.Body, "Deployment protection is part of Pro.") {
		t.Fatalf("hobby: %d %s", r.Status, r.Body)
	}
	if r := w.owner.Do("PUT", base, map[string]any{"mode": "off", "shareable_links": false}); r.Status != 200 || !strings.Contains(r.Body, `"shareable_links":false`) {
		t.Fatalf("off on hobby: %d %s", r.Status, r.Body)
	}
	support.SetPlan(t, w.app, "alpha", "team")
	if r := w.owner.Do("PUT", base, map[string]any{"mode": "password", "shareable_links": true}); r.Status != 422 || !strings.Contains(r.Body, "Choose a password of 8 to 64 characters.") {
		t.Fatalf("no password: %d %s", r.Status, r.Body)
	}
	if r := w.owner.Do("PUT", base, map[string]any{"mode": "password", "password": "short", "shareable_links": true}); r.Status/100 != 4 {
		t.Fatalf("short password: %d", r.Status)
	}
	if r := w.owner.Do("PUT", base, map[string]any{"mode": "password", "password": "a good password", "shareable_links": true}); r.Status != 200 || !strings.Contains(r.Body, `"password_set":true`) {
		t.Fatalf("password: %d %s", r.Status, r.Body)
	}
	if n := w.count(`select count(*) from org_protection where password_hash like '$argon2id$%'`); n != 1 {
		t.Fatal("the password is not kept as an argon2id hash")
	}
	if n := w.count(`select count(*) from audit_log where action = 'protection.changed' and metadata::text like '%a good password%'`); n != 0 {
		t.Fatal("the password reached the audit log")
	}
	// Keeping password mode without sending a password keeps the password; another mode forgets it.
	if r := w.owner.Do("PUT", base, map[string]any{"mode": "password", "shareable_links": false}); r.Status != 200 || !strings.Contains(r.Body, `"password_set":true`) {
		t.Fatalf("keep: %d %s", r.Status, r.Body)
	}
	if r := w.owner.Do("PUT", base, map[string]any{"mode": "members", "shareable_links": true}); r.Status != 200 || !strings.Contains(r.Body, `"password_set":false`) {
		t.Fatalf("members: %d %s", r.Status, r.Body)
	}

	pbase := "/api/v1/orgs/alpha/projects/" + w.alphaProject.String() + "/protection"
	for _, bad := range []string{"/api/v1/orgs/alpha/projects/nope/protection", "/api/v1/orgs/alpha/projects/" + w.bravoProject.String() + "/protection"} {
		if r := w.admin.Do("GET", bad, nil); r.Status != 404 {
			t.Fatalf("%s: %d", bad, r.Status)
		}
	}
	if r := w.admin.Do("GET", pbase, nil); r.Status != 200 || !strings.Contains(r.Body, `"mode":"inherit"`) {
		t.Fatalf("project default: %d %s", r.Status, r.Body)
	}
	staging := support.SeedServiceEnv(t, w.app, w.alphaProject, "api", "staging")
	if got := w.policies(t)[staging]; got != "members" {
		t.Fatalf("staging follows the team: %q", got)
	}
	if r := w.admin.Do("PUT", pbase, map[string]any{"mode": "password"}); r.Status != 422 {
		t.Fatalf("project password missing: %d", r.Status)
	}
	if r := w.admin.Do("PUT", pbase, map[string]any{"mode": "password", "password": "project pass"}); r.Status != 200 || r.Body != `{"bypass_set":false,"mode":"password","password_set":true,"trusted_ips":[]}`+"\n" {
		t.Fatalf("project password: %d %q", r.Status, r.Body)
	}
	if got := w.policies(t)[staging]; got != "password" {
		t.Fatalf("staging follows its project: %q", got)
	}
	if r := w.admin.Do("PUT", pbase, map[string]any{"mode": "off"}); r.Status != 200 {
		t.Fatalf("project off: %d", r.Status)
	}
	if _, ok := w.policies(t)[staging]; ok {
		t.Fatal("a project turned off is still protected")
	}
	support.SetPlan(t, w.app, "alpha", "hobby")
	if r := w.admin.Do("PUT", pbase, map[string]any{"mode": "members"}); r.Status != 402 {
		t.Fatalf("project on hobby: %d", r.Status)
	}
	if r := w.admin.Do("PUT", pbase, map[string]any{"mode": "inherit"}); r.Status != 200 {
		t.Fatalf("inherit on hobby: %d", r.Status)
	}
}

// A member mints a shareable link for a non-production hostname; turning links off revokes every link. A members-only
// deployment sends visitors to sign in, and back with a token only when they are members.
func TestProtectionLinksAndMembersSignIn(t *testing.T) {
	w := newWorld(t)
	support.SetPlan(t, w.app, "alpha", "team")
	if r := w.owner.Do("PUT", "/api/v1/orgs/alpha/protection", map[string]any{"mode": "members", "shareable_links": true}); r.Status != 200 {
		t.Fatal(r.Body)
	}
	ctx := context.Background()
	staging := support.SeedServiceEnv(t, w.app, w.alphaProject, "api", "staging")
	prod := support.SeedServiceEnv(t, w.app, w.alphaProject, "api", "production")
	org := w.orgID(t, "alpha")
	for host, se := range map[string]uuid.UUID{"api-staging-alpha.apps.test": staging, "api-alpha.apps.test": prod} {
		if _, err := w.app.Store.Pool.Exec(ctx, `insert into domains (org_id, service_env_id, hostname, verification_token) values ($1, $2, $3, 't')`, org, se, host); err != nil {
			t.Fatal(err)
		}
	}
	links := "/api/v1/orgs/alpha/projects/" + w.alphaProject.String() + "/protection/links"
	r := w.dev.Do("POST", links, map[string]any{"host": "API-Staging-Alpha.apps.test", "hours": 2})
	if r.Status != 201 {
		t.Fatalf("link: %d %s", r.Status, r.Body)
	}
	var link struct {
		URL       string    `json:"url"`
		ExpiresAt time.Time `json:"expires_at"`
	}
	r.JSON(&link)
	u := mustURL(t, link.URL)
	keys := w.edgeKeys(t)
	c, err := keys.Verify(protection.PurposeLink, u.Query().Get(protection.LinkParam), "api-staging-alpha.apps.test", time.Now())
	if err != nil || u.Host != "api-staging-alpha.apps.test" || c.Mode != "link" || time.Until(link.ExpiresAt) > 2*time.Hour || time.Until(link.ExpiresAt) < 119*time.Minute {
		t.Fatalf("%v %s %+v", err, link.URL, c)
	}
	var key1 []byte
	_ = w.app.Store.Pool.QueryRow(ctx, `select link_key from org_protection`).Scan(&key1)
	if c.Tag != protection.Tag(key1) {
		t.Fatal("the link is not bound to the team's link key")
	}
	for _, tc := range []struct {
		by     *actor
		host   string
		status int
		says   string
	}{
		{w.viewer, "api-staging-alpha.apps.test", 403, ""},
		{w.dev, "api-alpha.apps.test", 409, "Production is never protected"},
		{w.dev, "unknown.apps.test", 422, "not a hostname of this project"},
		{w.otherOwner, "api-staging-alpha.apps.test", 404, ""},
	} {
		if r := tc.by.Do("POST", links, map[string]any{"host": tc.host}); r.Status != tc.status || !strings.Contains(r.Body, tc.says) {
			t.Fatalf("%s %s: %d %s", tc.by.Name, tc.host, r.Status, r.Body)
		}
	}
	if r := w.owner.Do("PUT", "/api/v1/orgs/alpha/protection", map[string]any{"mode": "members", "shareable_links": false}); r.Status != 200 {
		t.Fatal(r.Body)
	}
	if r := w.dev.Do("POST", links, map[string]any{"host": "api-staging-alpha.apps.test"}); r.Status != 409 || !strings.Contains(r.Body, "Shareable links are turned off") {
		t.Fatalf("links off: %d %s", r.Status, r.Body)
	}
	_ = w.owner.Do("PUT", "/api/v1/orgs/alpha/protection", map[string]any{"mode": "members", "shareable_links": true})
	var key2 []byte
	_ = w.app.Store.Pool.QueryRow(ctx, `select link_key from org_protection`).Scan(&key2)
	if protection.Tag(key2) == protection.Tag(key1) {
		t.Fatal("turning links back on brought old links back")
	}

	// The members round trip, as a router starts it.
	req, _ := keys.Sign(protection.PurposeRequest, protection.Claims{Host: "api-staging-alpha.apps.test", Expires: time.Now().Add(time.Minute).Unix(),
		OrgID: org, Back: "/reports?q=1", Scheme: "https"})
	authorize := w.app.URL + protection.AuthorizePath + "?" + url.Values{"host": {"api-staging-alpha.apps.test"}, "req": {req}}.Encode()
	b := w.app.NewBrowser()
	if st := b.Step(authorize); st.Status != 302 || st.Location.Path != "/auth/login" {
		t.Fatalf("anonymous: %+v", st)
	}
	back := b.SignIn(fakeoidc.User{Sub: w.dev.Sub, Username: w.dev.Name, Email: w.dev.Email}, strings.TrimPrefix(authorize, w.app.URL))
	if back.Location == nil || back.Location.Path != protection.AuthorizePath {
		t.Fatalf("after sign-in: %+v", back)
	}
	st := b.Step(back.Location.String())
	if st.Status != 302 || st.Location.Scheme != "https" || st.Location.Host != "api-staging-alpha.apps.test" || st.Location.Path != protection.CallbackPath {
		t.Fatalf("member: %+v", st)
	}
	cb, err := keys.Verify(protection.PurposeCallback, st.Location.Query().Get("token"), "api-staging-alpha.apps.test", time.Now())
	if err != nil || cb.User != w.dev.ID || cb.Back != "/reports?q=1" {
		t.Fatalf("%v %+v", err, cb)
	}
	stranger := w.app.NewBrowser()
	_ = stranger.SignIn(fakeoidc.User{Sub: w.outsider.Sub, Username: w.outsider.Name, Email: w.outsider.Email}, "/")
	if r := stranger.Do("GET", strings.TrimPrefix(authorize, w.app.URL), nil); r.Status != 403 || !strings.Contains(r.Body, "not a member") {
		t.Fatalf("stranger: %d %s", r.Status, r.Body)
	}
	if r := stranger.Do("GET", protection.AuthorizePath+"?host=api-staging-alpha.apps.test&req=forged.token", nil); r.Status != 400 {
		t.Fatalf("forged: %d", r.Status)
	}
}
