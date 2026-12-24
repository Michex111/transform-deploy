// Package compute describes the instance sizes a service can run on.
package compute

import (
	"encoding/json"
	"fmt"
	"sort"
)

// InstanceType is one size.
type InstanceType struct {
	ID     string  `json:"id"`
	Name   string  `json:"name"`
	CPU    float64 `json:"cpu"`    // cores
	Memory int64   `json:"memory"` // bytes
}

// Catalog is the set of instance types, smallest first. The zero value is empty.
type Catalog struct {
	types   []InstanceType
	byID    map[string]InstanceType
	aliases map[string]string
}

// Default returns the built-in catalog: the sizes the dashboard and the pricing page offer.
func Default() *Catalog {
	c, err := NewCatalog([]InstanceType{
		{ID: "nano", Name: "Nano", CPU: 0.25, Memory: 256 << 20},
		{ID: "small", Name: "Small", CPU: 0.5, Memory: 512 << 20},
		{ID: "medium", Name: "Medium", CPU: 1, Memory: 1 << 30},
		{ID: "large", Name: "Large", CPU: 2, Memory: 4 << 30},
	})
	if err != nil {
		panic(err)
	}
	// The names of the first catalogue, which transform.yaml files written before it may still use.
	c.aliases = map[string]string{"free": "nano", "starter": "small", "standard": "medium", "pro": "large"}
	return c
}

// ParseCatalog reads the JSON array an operator sets in CP_INSTANCE_TYPES.
func ParseCatalog(raw string) (*Catalog, error) {
	var types []InstanceType
	if err := json.Unmarshal([]byte(raw), &types); err != nil {
		return nil, fmt.Errorf("instance types: %w", err)
	}
	return NewCatalog(types)
}

// NewCatalog validates and orders types by size.
func NewCatalog(types []InstanceType) (*Catalog, error) {
	if len(types) == 0 {
		return nil, fmt.Errorf("instance types: at least one is required")
	}
	c := &Catalog{byID: map[string]InstanceType{}}
	for _, t := range types {
		switch {
		case t.ID == "":
			return nil, fmt.Errorf("instance types: an entry has no id")
		case t.CPU <= 0 || t.Memory <= 0:
			return nil, fmt.Errorf("instance types: %q needs a positive cpu and memory", t.ID)
		}
		if _, dup := c.byID[t.ID]; dup {
			return nil, fmt.Errorf("instance types: %q is listed twice", t.ID)
		}
		if t.Name == "" {
			t.Name = t.ID
		}
		c.byID[t.ID] = t
		c.types = append(c.types, t)
	}
	sort.SliceStable(c.types, func(i, j int) bool {
		a, b := c.types[i], c.types[j]
		if a.Memory != b.Memory {
			return a.Memory < b.Memory
		}
		return a.CPU < b.CPU
	})
	return c, nil
}

// Get returns the type with that id, or with the id an old name stands for.
func (c *Catalog) Get(id string) (InstanceType, bool) {
	t, ok := c.byID[id]
	if !ok && c.aliases != nil {
		if to, aliased := c.aliases[id]; aliased {
			t, ok = c.byID[to]
		}
	}
	return t, ok
}

// All returns every type, smallest first. The slice is a copy.
func (c *Catalog) All() []InstanceType { return append([]InstanceType(nil), c.types...) }

// Fits reports whether explicit limits stay within the type.
func (t InstanceType) Fits(cpu float64, memory int64) bool {
	return cpu <= t.CPU+1e-9 && memory <= t.Memory
}
