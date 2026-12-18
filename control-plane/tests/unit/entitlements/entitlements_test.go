package entitlements_test

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"

	"transform-deploy/control-plane/internal/entitlements"
)

type fakeSource struct {
	plans []entitlements.Plan
	of    map[uuid.UUID]string
	err   error
}

func (f fakeSource) OrgPlan(_ context.Context, org uuid.UUID) (entitlements.Plan, error) {
	if f.err != nil {
		return entitlements.Plan{}, f.err
	}
	for _, p := range f.plans {
		if p.ID == f.of[org] {
			return p, nil
		}
	}
	return entitlements.Plan{}, errors.New("no plan")
}

func (f fakeSource) Plans(context.Context) ([]entitlements.Plan, error) { return f.plans, f.err }

func plans() []entitlements.Plan {
	return []entitlements.Plan{
		{ID: "free", Name: "Free", Rank: 10, Limits: entitlements.Limits{MaxServices: 3, MaxInstances: 1, InstanceTypes: []string{"free"}}},
		{ID: "starter", Name: "Starter", Rank: 20, Limits: entitlements.Limits{
			MaxServices: 10, MaxInstances: 2, InstanceTypes: []string{"free", "starter"}, Shell: true, DiskMaxGB: 10}},
		{ID: "pro", Name: "Pro", Rank: 30, Limits: entitlements.Limits{
			MaxServices: entitlements.Unlimited, MaxInstances: 10, InstanceTypes: []string{"free", "starter", "pro"}, Shell: true, DiskMaxGB: 100}},
	}
}

func setup() (entitlements.Checker, map[string]uuid.UUID) {
	orgs := map[string]uuid.UUID{"free": uuid.New(), "starter": uuid.New(), "pro": uuid.New()}
	of := map[uuid.UUID]string{}
	for plan, id := range orgs {
		of[id] = plan
	}
	return entitlements.New(fakeSource{plans: plans(), of: of}), orgs
}

func TestFeatureMatrix(t *testing.T) {
	c, orgs := setup()
	ctx := context.Background()
	cases := []struct {
		plan     string
		feature  entitlements.Feature
		allowed  bool
		required string
	}{
		{"free", entitlements.FeatureShell, false, "starter"},
		{"starter", entitlements.FeatureShell, true, ""},
		{"pro", entitlements.FeatureShell, true, ""},
		{"free", entitlements.FeatureDisk, false, "starter"},
		{"starter", entitlements.FeatureDisk, true, ""},
		{"pro", entitlements.FeatureDisk, true, ""},
		{"pro", entitlements.Feature("no-such-feature"), false, ""},
	}
	for _, tc := range cases {
		err := c.Require(ctx, orgs[tc.plan], tc.feature)
		if tc.allowed {
			if err != nil {
				t.Errorf("%s/%s: %v", tc.plan, tc.feature, err)
			}
			continue
		}
		re, ok := entitlements.IsRequired(err)
		if !ok {
			t.Errorf("%s/%s: want a RequiredError, got %v", tc.plan, tc.feature, err)
			continue
		}
		if re.Required != tc.required || re.Current != tc.plan || re.What != string(tc.feature) {
			t.Errorf("%s/%s: got %+v", tc.plan, tc.feature, re)
		}
	}
}

func TestLimitsCountTheTotalAfterTheChange(t *testing.T) {
	c, orgs := setup()
	ctx := context.Background()
	// At the cap is fine; one over is refused.
	if err := c.Limit(ctx, orgs["free"], entitlements.LimitServices, 3); err != nil {
		t.Errorf("3 services on free: %v", err)
	}
	err := c.Limit(ctx, orgs["free"], entitlements.LimitServices, 4)
	re, ok := entitlements.IsRequired(err)
	if !ok || re.Required != "starter" {
		t.Errorf("4 services on free: %v", err)
	}
	// The smallest plan that fits is named, not the next one up.
	err = c.Limit(ctx, orgs["free"], entitlements.LimitServices, 11)
	if re, ok := entitlements.IsRequired(err); !ok || re.Required != "pro" {
		t.Errorf("11 services on free: %v", err)
	}
	// Unlimited never refuses.
	if err := c.Limit(ctx, orgs["pro"], entitlements.LimitServices, 1_000_000); err != nil {
		t.Errorf("unlimited services: %v", err)
	}
	// Nothing on the largest plan can help with 11 instances: no upgrade is named.
	err = c.Limit(ctx, orgs["pro"], entitlements.LimitInstances, 11)
	if re, ok := entitlements.IsRequired(err); !ok || re.Required != "" {
		t.Errorf("11 instances on pro: %v", err)
	}
	// An unknown limit allows nothing (a cap of zero), so a typo cannot grant access.
	if err := c.Limit(ctx, orgs["pro"], entitlements.Limit("typo"), 1); err == nil {
		t.Error("unknown limit allowed 1")
	}
}

func TestInstanceTypes(t *testing.T) {
	c, orgs := setup()
	ctx := context.Background()
	if err := c.InstanceType(ctx, orgs["free"], "free"); err != nil {
		t.Error(err)
	}
	err := c.InstanceType(ctx, orgs["free"], "pro")
	if re, ok := entitlements.IsRequired(err); !ok || re.Required != "pro" {
		t.Errorf("pro size on free: %v", err)
	}
	if err := c.InstanceType(ctx, orgs["starter"], "starter"); err != nil {
		t.Error(err)
	}
}

// A failure to find out must never read as permission.
func TestFailureToLookUpRefuses(t *testing.T) {
	boom := errors.New("database down")
	c := entitlements.New(fakeSource{err: boom})
	org := uuid.New()
	for name, err := range map[string]error{
		"require":  c.Require(context.Background(), org, entitlements.FeatureShell),
		"limit":    c.Limit(context.Background(), org, entitlements.LimitServices, 1),
		"instance": c.InstanceType(context.Background(), org, "free"),
	} {
		if !errors.Is(err, boom) {
			t.Errorf("%s: got %v", name, err)
		}
		if _, isRequired := entitlements.IsRequired(err); isRequired {
			t.Errorf("%s: an outage was reported as a plan problem", name)
		}
	}
}

func TestMissingKeysReadAsNothingAllowed(t *testing.T) {
	var l entitlements.Limits
	if l.Allows(entitlements.FeatureShell) || l.Allows(entitlements.FeatureDisk) {
		t.Error("an empty plan allows a feature")
	}
	if l.AllowsInstanceType("free") {
		t.Error("an empty plan allows an instance type")
	}
}

func TestDailyBuildsAndDomainsAreLimitsOfThePlan(t *testing.T) {
	ps := plans()
	ps[0].Limits.BuildsPerDay, ps[0].Limits.MaxDomains = 50, 10
	ps[1].Limits.BuildsPerDay, ps[1].Limits.MaxDomains = 300, 50
	ps[2].Limits.BuildsPerDay, ps[2].Limits.MaxDomains = entitlements.Unlimited, 200
	orgs := map[string]uuid.UUID{"free": uuid.New(), "starter": uuid.New(), "pro": uuid.New()}
	of := map[uuid.UUID]string{}
	for plan, id := range orgs {
		of[id] = plan
	}
	c := entitlements.New(fakeSource{plans: ps, of: of})
	ctx := context.Background()

	if err := c.Limit(ctx, orgs["free"], entitlements.LimitBuildsPerDay, 50); err != nil {
		t.Errorf("the 50th build of the day on free: %v", err)
	}
	err := c.Limit(ctx, orgs["free"], entitlements.LimitBuildsPerDay, 51)
	if re, ok := entitlements.IsRequired(err); !ok || re.Required != "starter" || re.What != "builds_per_day" {
		t.Errorf("the 51st build on free: %v", err)
	}
	if err := c.Limit(ctx, orgs["pro"], entitlements.LimitBuildsPerDay, 1_000_000); err != nil {
		t.Errorf("unlimited builds: %v", err)
	}
	err = c.Limit(ctx, orgs["free"], entitlements.LimitDomains, 11)
	if re, ok := entitlements.IsRequired(err); !ok || re.Required != "starter" || re.What != "domains" {
		t.Errorf("the 11th domain on free: %v", err)
	}
	if err := c.Limit(ctx, orgs["starter"], entitlements.LimitDomains, 50); err != nil {
		t.Errorf("the 50th domain on starter: %v", err)
	}
	// A plan written before these limits existed reads them as zero: nothing allowed.
	var old entitlements.Limits
	if old.Cap(entitlements.LimitBuildsPerDay) != 0 || old.Cap(entitlements.LimitDomains) != 0 {
		t.Error("missing keys must read as zero")
	}
}
