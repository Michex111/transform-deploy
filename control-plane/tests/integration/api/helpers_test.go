package api_test

import (
	"context"
	"encoding/base64"
	"net/url"
	"strings"
	"testing"

	"github.com/google/uuid"

	"transform-deploy/control-plane/tests/support"
	"transform-deploy/control-plane/tests/support/fakeoidc"
)

// actor is a person with a bearer token, created the way real users appear:
// the first authenticated request provisions their account.
type actor struct {
	Name  string
	Sub   string
	Email string
	ID    uuid.UUID
	*support.Bearer
}

func newActor(t *testing.T, app *support.App, name string) *actor {
	t.Helper()
	sub := "sub-" + name
	email := name + "@example.test"
	app.IDP.AddUser(fakeoidc.User{Sub: sub, Username: name, Email: email})
	tok := app.IDP.Access(sub, fakeoidc.Claims{"username": name, "email": email})
	a := &actor{Name: name, Sub: sub, Email: email, Bearer: app.Bearer(tok)}
	r := a.Do("GET", "/api/v1/me", nil)
	if r.Status != 200 {
		t.Fatalf("provision %s: %d %s", name, r.Status, r.Body)
	}
	var me struct {
		User struct {
			ID uuid.UUID `json:"id"`
		} `json:"user"`
	}
	r.JSON(&me)
	a.ID = me.User.ID
	return a
}

func createOrg(t *testing.T, owner *actor, slug string) {
	t.Helper()
	r := owner.Do("POST", "/api/v1/orgs", map[string]string{"slug": slug, "name": "Org " + slug})
	if r.Status != 201 {
		t.Fatalf("create org %s: %d %s", slug, r.Status, r.Body)
	}
}

func addMember(t *testing.T, by *actor, slug string, who *actor, role string) {
	t.Helper()
	r := by.Do("POST", "/api/v1/orgs/"+slug+"/members", map[string]string{"email": who.Email, "role": role})
	if r.Status != 201 {
		t.Fatalf("add %s as %s: %d %s", who.Name, role, r.Status, r.Body)
	}
}

// seedProject inserts a project (and its installation, environment and service)
// directly, since creating projects arrives with the GitHub integration.
func seedProject(t *testing.T, app *support.App, orgSlug, fullName string, repoID int64) (orgID, projectID uuid.UUID) {
	t.Helper()
	return support.SeedProject(t, app, orgSlug, fullName, repoID)
}

func mustURL(t *testing.T, s string) *url.URL {
	t.Helper()
	u, err := url.Parse(s)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func containsAny(s string, subs ...string) bool {
	for _, x := range subs {
		if strings.Contains(s, x) {
			return true
		}
	}
	return false
}

func apiKeyFor(sub, keyID string) fakeoidc.APIKey { return fakeoidc.APIKey{Sub: sub, KeyID: keyID} }

func b64(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }

// count runs a counting query.
func (w *world) count(sql string, args ...any) int {
	w.app.T.Helper()
	var n int
	if err := w.app.Store.Pool.QueryRow(context.Background(), sql, args...).Scan(&n); err != nil {
		w.app.T.Fatalf("%s: %v", sql, err)
	}
	return n
}
