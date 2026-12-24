package compute_test

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"

	"transform-deploy/control-plane/internal/compute"
	"transform-deploy/control-plane/internal/entitlements"
	"transform-deploy/core/spec"
)

type plansByOrg struct {
	plans []entitlements.Plan
	of    map[uuid.UUID]string
}

func (p plansByOrg) OrgPlan(_ context.Context, org uuid.UUID) (entitlements.Plan, error) {
	for _, pl := range p.plans {
		if pl.ID == p.of[org] {
			return pl, nil
		}
	}
	return entitlements.Plan{}, errors.New("no plan")
}
func (p plansByOrg) Plans(context.Context) ([]entitlements.Plan, error) { return p.plans, nil }

func checker() (entitlements.Checker, uuid.UUID, uuid.UUID) {
	free, starter := uuid.New(), uuid.New()
	src := plansByOrg{of: map[uuid.UUID]string{free: "hobby", starter: "team"}, plans: []entitlements.Plan{
		{ID: "hobby", Rank: 10, Limits: entitlements.Limits{MaxInstances: 1, InstanceTypes: []string{"nano"}}},
		{ID: "team", Rank: 20, Limits: entitlements.Limits{MaxInstances: 2, InstanceTypes: []string{"nano", "small"}}},
		{ID: "scale", Rank: 30, Limits: entitlements.Limits{MaxInstances: 10, InstanceTypes: []string{"nano", "small", "medium", "large"}}},
	}}
	return entitlements.New(src), free, starter
}

func TestAServiceMayAskOnlyForWhatItsPlanAndTheCatalogOffer(t *testing.T) {
	plans, free, starter := checker()
	ctx := context.Background()
	cat := compute.Default()
	required := func(err error) string {
		re, ok := entitlements.IsRequired(err)
		if !ok {
			t.Fatalf("not a plan refusal: %v", err)
		}
		return re.Required
	}
	if err := cat.Check(ctx, plans, free, compute.Want{Instances: 1}); err != nil {
		t.Fatal(err)
	}
	if err := cat.Check(ctx, plans, free, compute.Want{Type: "nano", Instances: 1}); err != nil {
		t.Fatal(err)
	}
	if err := cat.Check(ctx, plans, free, compute.Want{Instances: 2}); required(err) != "team" {
		t.Fatalf("%v", err)
	}
	if err := cat.Check(ctx, plans, starter, compute.Want{Type: "medium"}); required(err) != "scale" {
		t.Fatalf("%v", err)
	}
	if err := cat.Check(ctx, plans, starter, compute.Want{Type: "small", Instances: 2}); err != nil {
		t.Fatal(err)
	}
	if err := cat.Check(ctx, plans, starter, compute.Want{Instances: 3}); required(err) != "scale" {
		t.Fatalf("%v", err)
	}
	var ie *compute.InvalidError
	if err := cat.Check(ctx, plans, starter, compute.Want{Type: "huge"}); !errors.As(err, &ie) {
		t.Fatalf("%v", err)
	}
	// Limits must fit the size they run in.
	if err := cat.Check(ctx, plans, starter, compute.Want{Type: "small", Memory: 1 << 30}); !errors.As(err, &ie) {
		t.Fatalf("%v", err)
	}
	if err := cat.Check(ctx, plans, starter, compute.Want{Type: "small", CPU: 2}); !errors.As(err, &ie) {
		t.Fatalf("%v", err)
	}
	if err := cat.Check(ctx, plans, starter, compute.Want{Type: "small", CPU: 0.5, Memory: 256 << 20}); err != nil {
		t.Fatal(err)
	}
	// Limits alone, with no size, are not for the catalog to judge.
	if err := cat.Check(ctx, plans, free, compute.Want{CPU: 8, Memory: 64 << 30}); err != nil {
		t.Fatal(err)
	}
	// No catalog means the built-in one.
	var none *compute.Catalog
	if err := none.Check(ctx, plans, free, compute.Want{Type: "nano"}); err != nil {
		t.Fatal(err)
	}
}

func TestWantReadsTheRunSection(t *testing.T) {
	w := compute.WantOf(spec.Run{InstanceType: "small", Instances: 3, Resources: spec.Resources{CPU: 0.5, Memory: "512Mi"}})
	if w.Type != "small" || w.Instances != 3 || w.CPU != 0.5 || w.Memory != 512<<20 {
		t.Fatalf("%+v", w)
	}
	if w := compute.WantOf(spec.Run{}); w.Instances != 1 || w.Type != "" {
		t.Fatalf("%+v", w)
	}
}

func TestADiskNeedsAPlanThatHasThemAndIsCappedInWholeGibibytesPerDisk(t *testing.T) {
	free, starter, pro := uuid.New(), uuid.New(), uuid.New()
	src := plansByOrg{of: map[uuid.UUID]string{free: "hobby", starter: "team", pro: "scale"}, plans: []entitlements.Plan{
		{ID: "hobby", Rank: 10, Limits: entitlements.Limits{MaxInstances: 1, DiskMaxGB: 0}},
		{ID: "team", Rank: 20, Limits: entitlements.Limits{MaxInstances: 2, DiskMaxGB: 10}},
		{ID: "scale", Rank: 30, Limits: entitlements.Limits{MaxInstances: 10, DiskMaxGB: entitlements.Unlimited}},
	}}
	plans, ctx, cat := entitlements.New(src), context.Background(), compute.Default()
	required := func(err error) string {
		re, ok := entitlements.IsRequired(err)
		if !ok {
			t.Fatalf("not a plan refusal: %v", err)
		}
		return re.Required
	}
	const gi = 1 << 30
	if err := cat.Check(ctx, plans, free, compute.Want{Instances: 1}); err != nil {
		t.Fatalf("no disk on free: %v", err)
	}
	if err := cat.Check(ctx, plans, free, compute.Want{Instances: 1, DiskBytes: gi}); required(err) != "team" {
		t.Fatalf("a disk on free: %v", err)
	} else if re, _ := entitlements.IsRequired(err); re.What != "disk" {
		t.Fatalf("a plan without disks should be refused for the feature, not for a size of 0: %q", re.What)
	}
	if err := cat.Check(ctx, plans, starter, compute.Want{Instances: 1, DiskBytes: 10 * gi}); err != nil {
		t.Fatalf("10Gi on starter: %v", err)
	}
	if err := cat.Check(ctx, plans, starter, compute.Want{Instances: 1, DiskBytes: 10*gi + 1}); required(err) != "scale" {
		t.Fatalf("10Gi and a byte on starter (counts as 11): %v", err)
	}
	if err := cat.Check(ctx, plans, pro, compute.Want{Instances: 1, DiskBytes: 1 << 44}); err != nil {
		t.Fatalf("a big disk on an unlimited plan: %v", err)
	}
	// The size is read from the service the way the settings and the pipeline read it.
	w := compute.WantOf(spec.Run{Disk: &spec.Disk{MountPath: "/data", Size: "1.5Gi"}})
	if w.DiskBytes != 3*gi/2 {
		t.Fatalf("%d", w.DiskBytes)
	}
	if err := cat.Check(ctx, plans, starter, compute.WantOf(spec.Run{Disk: &spec.Disk{MountPath: "/data", Size: "10Gi"}})); err != nil {
		t.Fatal(err)
	}
	if w := compute.WantOf(spec.Run{}); w.DiskBytes != 0 {
		t.Fatalf("%d", w.DiskBytes)
	}
}

// A transform.yaml written for the first catalogue still names its sizes; they are read as the sizes that replaced
// them, and the plan is asked about the new name.
func TestOldInstanceTypeNamesAreReadAsTheirReplacements(t *testing.T) {
	plans, free, _ := checker()
	cat := compute.Default()
	for old, now := range map[string]string{"free": "nano", "starter": "small", "standard": "medium", "pro": "large"} {
		got, ok := cat.Get(old)
		if !ok || got.ID != now {
			t.Errorf("%s: got %+v %v, want %s", old, got, ok, now)
		}
	}
	if err := cat.Check(context.Background(), plans, free, compute.Want{Type: "free", Instances: 1}); err != nil {
		t.Fatalf("an old name allowed by the plan under its new name was refused: %v", err)
	}
	for _, t2 := range cat.All() {
		if t2.ID == "free" || t2.ID == "starter" {
			t.Errorf("old names are not offered: %s", t2.ID)
		}
	}
}
