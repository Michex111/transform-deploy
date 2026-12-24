package api_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"transform-deploy/control-plane/internal/logstore"
	"transform-deploy/control-plane/internal/webhooks"
	"transform-deploy/control-plane/tests/support"
)

func TestATeamCanEndTheTokensMadeBeforeNow(t *testing.T) {
	w := newWorld(t)
	old := createToken(t, w.admin, map[string]any{"name": "old"})
	scoped := createToken(t, w.admin, map[string]any{"name": "ci", "scope": "alpha"})
	asOld := w.app.Bearer(old.Value)
	if r := asOld.Do("GET", "/api/v1/orgs/alpha/plan", nil); r.Status != 200 {
		t.Fatal(r.Status)
	}
	r := want(t, w.admin, 200, "GET", "/api/v1/orgs/alpha/security", nil)
	if !strings.Contains(r.Body, `"name":"old"`) || !strings.Contains(r.Body, `"scoped":false`) || strings.Contains(r.Body, old.Value) {
		t.Fatal(r.Body)
	}
	want(t, w.dev, 403, "GET", "/api/v1/orgs/alpha/security", nil)
	// An unscoped token is its owner's: the team cannot delete it, only refuse it.
	var view struct {
		Tokens []struct {
			ID     string
			Scoped bool
		}
	}
	r.JSON(&view)
	for _, tok := range view.Tokens {
		want(t, w.admin, map[bool]int{true: 204, false: 404}[tok.Scoped], "DELETE", "/api/v1/orgs/alpha/security/tokens/"+tok.ID, nil)
	}
	if r := w.app.Bearer(scoped.Value).Do("GET", "/api/v1/orgs/alpha/plan", nil); r.Status != 401 {
		t.Fatalf("deleted token: %d", r.Status)
	}
	want(t, w.admin, 403, "POST", "/api/v1/orgs/alpha/security/revoke-tokens", nil)
	want(t, w.owner, 200, "POST", "/api/v1/orgs/alpha/security/revoke-tokens", nil)
	if r := asOld.Do("GET", "/api/v1/orgs/alpha/plan", nil); r.Status != 403 || !strings.Contains(r.Body, "token_revoked") {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	time.Sleep(10 * time.Millisecond)
	fresh := createToken(t, w.admin, map[string]any{"name": "new"})
	if r := w.app.Bearer(fresh.Value).Do("GET", "/api/v1/orgs/alpha/plan", nil); r.Status != 200 {
		t.Fatalf("a token made after: %d %s", r.Status, r.Body)
	}
	want(t, w.owner, 200, "PATCH", "/api/v1/orgs/alpha/security", map[string]any{"require_verified_commits": true})
}

func TestTheTimelineFiltersByPersonAndDateAndNamesThem(t *testing.T) {
	w := newWorld(t)
	want(t, w.admin, 200, "PATCH", "/api/v1/orgs/alpha/projects/"+w.alphaProject.String(), map[string]any{"display_name": "Shop"})
	r := want(t, w.admin, 200, "GET", "/api/v1/orgs/alpha/audit", nil)
	if !strings.Contains(r.Body, `"actor_name":"`) {
		t.Fatal(r.Body)
	}
	want(t, w.viewer, 200, "GET", "/api/v1/orgs/alpha/events?actor="+uuid.NewString()+"&from=2000-01-01T00:00:00Z", nil)
	want(t, w.viewer, 200, "GET", "/api/v1/orgs/alpha/usage/history?days=7", nil)
}

func TestALogDrainGetsSignedBatchesAndTriesAgain(t *testing.T) {
	rec := newReceiver(t)
	w := newWorldWith(t, support.WithEnv("CP_WEBHOOK_ALLOW_PRIVATE", "true"), support.WithEnv("CP_WEBHOOK_CA_FILE", rec.caFile))
	se := support.SeedServiceEnv(t, w.app, w.alphaProject, "api", "production")
	var org uuid.UUID
	if err := w.app.App.Store.Pool.QueryRow(context.Background(), `select id from orgs where slug = 'alpha'`).Scan(&org); err != nil {
		t.Fatal(err)
	}
	want(t, w.dev, 403, "POST", "/api/v1/orgs/alpha/log-drains", map[string]any{"url": rec.srv.URL})
	want(t, w.admin, 422, "POST", "/api/v1/orgs/alpha/log-drains", map[string]any{"url": "http://example.com"})
	made := want(t, w.admin, 201, "POST", "/api/v1/orgs/alpha/log-drains", map[string]any{"url": rec.srv.URL + "/logs"})
	var created struct{ Secret string }
	made.JSON(&created)
	logs := logstore.New(w.app.App.Store.Pool)
	if _, _, err := logs.Append(context.Background(), []logstore.Line{{OrgID: org, ServiceEnvID: se, TS: time.Now().Add(-time.Minute), Text: "hello drain"}}); err != nil {
		t.Fatal(err)
	}
	run := func() {
		t.Helper()
		if err := w.app.App.Background.RunOnce(context.Background(), "log-drains"); err != nil {
			t.Fatal(err)
		}
	}
	rec.setStatus(500)
	run()
	if r := want(t, w.admin, 200, "GET", "/api/v1/orgs/alpha/log-drains", nil); !strings.Contains(r.Body, "answered 500") || strings.Contains(r.Body, created.Secret) {
		t.Fatal(r.Body)
	}
	rec.setStatus(200)
	run()
	run() // nothing new: nothing more is sent
	got := rec.all()
	if len(got) != 2 {
		t.Fatalf("a refused batch is sent again, an accepted one once: %d", len(got))
	}
	var body struct {
		Lines []struct{ Line, Service, Stream string }
	}
	if err := json.Unmarshal(got[1].Body, &body); err != nil || len(body.Lines) != 1 || body.Lines[0].Line != "hello drain" || body.Lines[0].Service != "api" || body.Lines[0].Stream != "stdout" {
		t.Fatalf("%v %s", err, got[1].Body)
	}
	if !webhooks.Verify(created.Secret, got[1].Body, got[1].Header.Get(webhooks.SignatureHeader)) {
		t.Fatal("the batch is not signed with the drain's secret")
	}
}
