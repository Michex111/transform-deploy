package compute_test

import (
	"strings"
	"testing"

	"transform-deploy/control-plane/internal/compute"
)

func TestDefaultCatalogIsOrderedAndComplete(t *testing.T) {
	all := compute.Default().All()
	want := []string{"free", "starter", "standard", "pro"}
	if len(all) != len(want) {
		t.Fatalf("got %d types", len(all))
	}
	for i, id := range want {
		if all[i].ID != id {
			t.Errorf("position %d: %s, want %s", i, all[i].ID, id)
		}
		if i > 0 && all[i].Memory < all[i-1].Memory {
			t.Errorf("%s is smaller than %s", all[i].ID, all[i-1].ID)
		}
	}
}

func TestParseCatalog(t *testing.T) {
	c, err := compute.ParseCatalog(`[{"id":"big","cpu":4,"memory":8589934592},{"id":"tiny","name":"Tiny","cpu":0.1,"memory":134217728}]`)
	if err != nil {
		t.Fatal(err)
	}
	all := c.All()
	if all[0].ID != "tiny" || all[1].ID != "big" {
		t.Errorf("not ordered by size: %+v", all)
	}
	if all[1].Name != "big" {
		t.Errorf("the name should default to the id: %q", all[1].Name)
	}
	if _, ok := c.Get("missing"); ok {
		t.Error("found a type that is not there")
	}
	// The returned slice is a copy.
	all[0].ID = "changed"
	if c.All()[0].ID != "tiny" {
		t.Error("All leaks the catalog's own slice")
	}
}

func TestParseCatalogRefusesNonsense(t *testing.T) {
	for name, raw := range map[string]string{
		"not json":     `nope`,
		"empty":        `[]`,
		"no id":        `[{"cpu":1,"memory":1}]`,
		"zero cpu":     `[{"id":"a","cpu":0,"memory":1}]`,
		"zero memory":  `[{"id":"a","cpu":1,"memory":0}]`,
		"negative cpu": `[{"id":"a","cpu":-1,"memory":1}]`,
		"duplicate":    `[{"id":"a","cpu":1,"memory":1},{"id":"a","cpu":2,"memory":2}]`,
	} {
		if _, err := compute.ParseCatalog(raw); err == nil {
			t.Errorf("%s: accepted", name)
		} else if !strings.Contains(err.Error(), "instance types") {
			t.Errorf("%s: error does not say what it is about: %v", name, err)
		}
	}
}

func TestFits(t *testing.T) {
	st, _ := compute.Default().Get("starter")
	if !st.Fits(0.5, 512<<20) {
		t.Error("exact fit refused")
	}
	if st.Fits(0.6, 512<<20) || st.Fits(0.5, 513<<20) {
		t.Error("over the type accepted")
	}
}
