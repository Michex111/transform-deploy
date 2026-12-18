package deploy_test

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestABuildQuotaThatIsSpentRecordsWhyInsteadOfBuilding(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	if _, err := w.app.Store.Pool.Exec(ctx, `update plans set limits = jsonb_set(limits, '{builds_per_day}', '1') where id = 'free'`); err != nil {
		t.Fatal(err)
	}
	_, p := w.pushHead(zero)
	if n := w.count(`select count(*) from builds`); n != 1 {
		t.Fatalf("%d builds were started on a plan of 1 a day", n)
	}
	refused := w.count(`select count(*) from decisions where push_id = $1 and outcome = 'error'
		and reason like 'not built: the Free plan allows 1 builds in 24 hours and 1 have started; the starter plan allows more'`, p.ID)
	if refused < 1 {
		t.Fatalf("the refused services should say why: %v", w.outcomes(p))
	}
	if n := w.count(`select count(*) from decisions where push_id = $1 and outcome = 'error' and build_id is not null`, p.ID); n != 0 {
		t.Fatalf("a refused build must not point at a build: %d", n)
	}

	// Builds started a day ago no longer count, and a bigger plan lifts the limit.
	if _, err := w.app.Store.Pool.Exec(ctx, `update builds set created_at = now() - interval '25 hours'`); err != nil {
		t.Fatal(err)
	}
	r := w.dev.Do("POST", w.deployPath(), map[string]any{"environment": "production"})
	if r.Status != 202 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	eventually(t, 60*time.Second, "the refused service to build once the old build left the window", func() bool {
		return w.count(`select count(*) from builds`) >= 2
	})
}

func TestACustomDomainBeyondThePlansOrganizationLimitIsRefusedWithThePlanThatAllowsIt(t *testing.T) {
	w := newWorld(t, withEnv("CP_EDGE_DOMAIN", platformDomain))
	h := w.addHost("host-1", capacity(8, 16384))
	_, _ = w.deployAPI(h, http.NotFoundHandler())
	if _, err := w.app.Store.Pool.Exec(context.Background(), `update plans set limits = jsonb_set(limits, '{max_domains}', '2') where id = 'free'`); err != nil {
		t.Fatal(err)
	}
	se := w.serviceEnv("api")
	base := "/api/v1/orgs/acme/service-envs/" + se.ID.String() + "/domains"
	for _, host := range []string{"one.customer.example.org", "two.customer.example.org"} {
		if r := w.owner.Do("POST", base, map[string]string{"hostname": host}); r.Status != 201 {
			t.Fatalf("%s: %d %s", host, r.Status, r.Body)
		}
	}
	r := w.owner.Do("POST", base, map[string]string{"hostname": "three.customer.example.org"})
	if r.Status != 402 || r.Code() != "plan_required" || !strings.Contains(r.Body, `"feature":"domains"`) || !strings.Contains(r.Body, `"required_plan":"starter"`) {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	// Removing one makes room again: the limit counts what the organization has now.
	var id string
	w.q(`select id::text from domains where hostname = 'one.customer.example.org'`).scan(&id)
	if r := w.owner.Do("DELETE", "/api/v1/orgs/acme/domains/"+id, nil); r.Status != 204 {
		t.Fatalf("delete: %d %s", r.Status, r.Body)
	}
	if r := w.owner.Do("POST", base, map[string]string{"hostname": "three.customer.example.org"}); r.Status != 201 {
		t.Fatalf("after freeing one: %d %s", r.Status, r.Body)
	}
}
