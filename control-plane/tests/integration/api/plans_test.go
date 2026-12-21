package api_test

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"transform-deploy/control-plane/internal/api"
	"transform-deploy/control-plane/internal/entitlements"
	"transform-deploy/control-plane/tests/support"
)

type planState struct {
	Plan struct {
		ID     string `json:"id"`
		Name   string `json:"name"`
		Rank   int    `json:"rank"`
		Limits struct {
			Shell            bool `json:"shell"`
			MaxInstances     int  `json:"max_instances"`
			MaxServices      int  `json:"max_services"`
			DiskMaxGb        int  `json:"disk_max_gb"`
			LogRetentionDays int  `json:"log_retention_days"`
			ConcurrentBuilds int  `json:"concurrent_builds"`
		} `json:"limits"`
	} `json:"plan"`
	Features      map[string]bool `json:"features"`
	InstanceTypes []struct {
		ID string `json:"id"`
	} `json:"instance_types"`
}

func typeIDs(p planState) []string {
	var ids []string
	for _, t := range p.InstanceTypes {
		ids = append(ids, t.ID)
	}
	return ids
}

func TestEveryOrganizationStartsOnHobby(t *testing.T) {
	w := newWorld(t)
	r := w.viewer.Do("GET", "/api/v1/orgs/alpha/plan", nil)
	if r.Status != 200 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	var p planState
	r.JSON(&p)
	// Hobby, as the dashboard and the pricing page describe it: no shell, one small disk, the nano size only.
	if p.Plan.ID != "hobby" || p.Plan.Name != "Hobby" || p.Features["shell"] || !p.Features["disk"] || p.Features["analytics"] {
		t.Errorf("a new organization should be on Hobby: %+v", p)
	}
	if ids := typeIDs(p); len(ids) != 1 || ids[0] != "nano" {
		t.Errorf("hobby plan instance types: %v", ids)
	}
	l := p.Plan.Limits
	if l.ConcurrentBuilds != 1 || l.MaxServices != 3 || l.DiskMaxGb != 1 || l.LogRetentionDays != 3 {
		t.Errorf("hobby limits: %+v", l)
	}
}

func TestPlanIsVisibleOnlyToMembers(t *testing.T) {
	w := newWorld(t)
	for name, c := range map[string]*actor{"owner": w.owner, "admin": w.admin, "developer": w.dev, "viewer": w.viewer} {
		if r := c.Do("GET", "/api/v1/orgs/alpha/plan", nil); r.Status != 200 {
			t.Errorf("%s: %d", name, r.Status)
		}
	}
	// Outsiders get the same 404 as for an organization that does not exist.
	code := func(r *support.Reply) string {
		var p struct {
			Code string `json:"code"`
		}
		r.JSON(&p)
		return p.Code
	}
	missing := w.outsider.Do("GET", "/api/v1/orgs/nosuchorg/plan", nil)
	if missing.Status != 404 {
		t.Fatalf("missing org: %d", missing.Status)
	}
	for name, c := range map[string]*actor{"outsider": w.outsider, "other org's owner": w.otherOwner} {
		r := c.Do("GET", "/api/v1/orgs/alpha/plan", nil)
		if r.Status != 404 || code(r) != code(missing) {
			t.Errorf("%s: %d %s", name, r.Status, r.Body)
		}
	}
	if r := w.app.Anonymous("GET", "/api/v1/orgs/alpha/plan", nil); r.Status != 401 {
		t.Errorf("anonymous: %d", r.Status)
	}
}

func TestOnlyPlatformAdminsChangePlans(t *testing.T) {
	w := newWorldWith(t, support.WithEnv("CP_BOOTSTRAP_ADMIN_SUBS", "sub-root"))
	root := newActor(t, w.app, "root")
	body := map[string]string{"plan": "team"}

	// Not even the organization's owner may pick their own plan.
	for name, c := range map[string]*actor{"owner": w.owner, "admin": w.admin, "developer": w.dev, "viewer": w.viewer, "other owner": w.otherOwner} {
		if r := c.Do("PUT", "/api/v1/orgs/alpha/plan", body); r.Status != 403 {
			t.Errorf("%s changed the plan: %d %s", name, r.Status, r.Body)
		}
	}
	if r := w.app.Anonymous("PUT", "/api/v1/orgs/alpha/plan", body); r.Status != 401 {
		t.Errorf("anonymous: %d", r.Status)
	}
	var cur planState
	w.owner.Do("GET", "/api/v1/orgs/alpha/plan", nil).JSON(&cur)
	if cur.Plan.ID != "hobby" {
		t.Fatalf("a refused change took effect: %s", cur.Plan.ID)
	}

	r := root.Do("PUT", "/api/v1/orgs/alpha/plan", body)
	if r.Status != 200 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	var p planState
	r.JSON(&p)
	if p.Plan.ID != "team" || !p.Features["shell"] || !p.Features["disk"] {
		t.Errorf("team should include shell and disk: %+v", p)
	}
	if ids := typeIDs(p); len(ids) != 3 || ids[0] != "nano" || ids[2] != "medium" {
		t.Errorf("team instance types: %v", ids)
	}

	// Only that organization moved.
	var other planState
	w.otherOwner.Do("GET", "/api/v1/orgs/bravo/plan", nil).JSON(&other)
	if other.Plan.ID != "hobby" {
		t.Errorf("another organization changed plan: %s", other.Plan.ID)
	}

	// The change is in the audit log, with before and after.
	var audit struct {
		Items []struct {
			Action   string         `json:"action"`
			Metadata map[string]any `json:"metadata"`
		} `json:"items"`
	}
	w.owner.Do("GET", "/api/v1/orgs/alpha/audit", nil).JSON(&audit)
	found := false
	for _, e := range audit.Items {
		if e.Action == "org.plan_changed" && e.Metadata["from"] == "hobby" && e.Metadata["to"] == "team" {
			found = true
		}
	}
	if !found {
		t.Errorf("no org.plan_changed entry in %+v", audit.Items)
	}

	// ...and on the organization's timeline, attributed to the administrator who did it.
	var tl struct {
		Items []struct {
			Kind      string         `json:"kind"`
			ActorKind string         `json:"actor_kind"`
			ActorID   string         `json:"actor_id"`
			Payload   map[string]any `json:"payload"`
		} `json:"items"`
	}
	w.viewer.Do("GET", "/api/v1/orgs/alpha/events?kind=org.plan_changed", nil).JSON(&tl)
	if len(tl.Items) != 1 || tl.Items[0].ActorKind != "user" || tl.Items[0].ActorID != root.ID.String() ||
		tl.Items[0].Payload["from"] != "hobby" || tl.Items[0].Payload["to"] != "team" {
		t.Errorf("plan change on the timeline: %+v", tl.Items)
	}

	if r := root.Do("PUT", "/api/v1/orgs/alpha/plan", map[string]string{"plan": "enterprise"}); r.Status != 400 {
		t.Errorf("unknown plan: %d %s", r.Status, r.Body)
	}
	if r := root.Do("PUT", "/api/v1/orgs/nosuchorg/plan", body); r.Status != 404 {
		t.Errorf("unknown org: %d", r.Status)
	}
}

func TestPlanListIsOrderedForAnySignedInUser(t *testing.T) {
	w := newWorld(t)
	r := w.outsider.Do("GET", "/api/v1/plans", nil)
	if r.Status != 200 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	var out struct {
		Items []struct {
			ID   string `json:"id"`
			Rank int    `json:"rank"`
		} `json:"items"`
	}
	r.JSON(&out)
	var ids []string
	for i, p := range out.Items {
		ids = append(ids, p.ID)
		if i > 0 && p.Rank <= out.Items[i-1].Rank {
			t.Errorf("plans are not in rank order: %+v", out.Items)
		}
	}
	if len(ids) != 3 || ids[0] != "hobby" || ids[1] != "team" || ids[2] != "scale" {
		t.Errorf("plans: %v", ids)
	}
	if r := w.app.Anonymous("GET", "/api/v1/plans", nil); r.Status != 401 {
		t.Errorf("anonymous: %d", r.Status)
	}
}

// A plan refusal reaches the client as 402 with the feature and the plan to upgrade to, and
// never as a 500 or a bare 403.
func TestPlanRefusalsAreReportedAs402(t *testing.T) {
	s := &api.Server{Log: slog.New(slog.DiscardHandler)}
	rec := httptest.NewRecorder()
	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/x", nil)
	s.WriteError(rec, req, &entitlements.RequiredError{What: "shell", Current: "hobby", Required: "team", Detail: "shell is not part of the Hobby plan"})
	if rec.Code != http.StatusPaymentRequired {
		t.Fatalf("status %d", rec.Code)
	}
	var p struct {
		Code, Feature, Detail string
		RequiredPlan          string `json:"required_plan"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &p); err != nil {
		t.Fatal(err)
	}
	if p.Code != "plan_required" || p.Feature != "shell" || p.RequiredPlan != "team" {
		t.Errorf("%+v", p)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/problem+json" {
		t.Errorf("content type %q", ct)
	}

	// A failure to look the plan up is an internal error, never a polite upsell or a free pass.
	rec = httptest.NewRecorder()
	s.WriteError(rec, req, errors.New("database down"))
	if rec.Code != http.StatusInternalServerError {
		t.Errorf("lookup failure: %d", rec.Code)
	}
}
