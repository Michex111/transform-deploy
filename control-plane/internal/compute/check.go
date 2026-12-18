package compute

import (
	"context"
	"fmt"
	"strings"

	"github.com/google/uuid"

	"transform-deploy/control-plane/internal/entitlements"
	"transform-deploy/core/spec"
)

// Want is the size and number of instances a service asks for.
type Want struct {
	// Type is the instance type; empty asks for none.
	Type string
	// Instances is how many copies; at least 1.
	Instances int
	// CPU and Memory are explicit limits the service sets itself (0 for none).
	CPU    float64
	Memory int64
	// DiskBytes is the size of the persistent disk the service asks for; 0 for none.
	DiskBytes int64
}

// WantOf reads what a service's run section asks for.
func WantOf(r spec.Run) Want {
	w := Want{Type: r.InstanceType, Instances: max(1, r.Instances), CPU: r.Resources.CPU}
	if r.Resources.Memory != "" {
		if n, err := spec.ParseMemory(r.Resources.Memory); err == nil {
			w.Memory = n
		}
	}
	if r.Disk != nil {
		if n, err := spec.ParseMemory(r.Disk.Size); err == nil {
			w.DiskBytes = n
		}
	}
	return w
}

// InvalidError is a request that no plan would allow: an instance type that does not exist, or limits larger
// than the type they are meant to fit in.
type InvalidError struct{ Msg string }

func (e *InvalidError) Error() string { return e.Msg }

// Check says whether the organization may run a service like this. It returns an *InvalidError for
// something that does not make sense, an *entitlements.RequiredError for something a bigger plan would
// allow, and any other error for a failure to find out (which must be treated as a refusal).
func (c *Catalog) Check(ctx context.Context, plans entitlements.Checker, org uuid.UUID, w Want) error {
	if c == nil {
		c = Default()
	}
	if w.Type != "" {
		t, ok := c.Get(w.Type)
		if !ok {
			names := make([]string, 0, len(c.types))
			for _, t := range c.types {
				names = append(names, t.ID)
			}
			return &InvalidError{Msg: fmt.Sprintf("%q is not an instance type (the choices are %s)", w.Type, strings.Join(names, ", "))}
		}
		if (w.CPU > 0 || w.Memory > 0) && !t.Fits(w.CPU, w.Memory) {
			return &InvalidError{Msg: fmt.Sprintf("run.resources do not fit the %s instance type (%.2g cores, %d MiB); leave them out to use the type's own, or pick a larger type",
				t.ID, t.CPU, t.Memory>>20)}
		}
		if err := plans.InstanceType(ctx, org, w.Type); err != nil {
			return err
		}
	}
	if w.DiskBytes > 0 {
		if err := plans.Require(ctx, org, entitlements.FeatureDisk); err != nil {
			return err
		}
		// The cap is for one disk, in whole gibibytes (rounded up: 1.5Gi needs 2).
		if err := plans.Limit(ctx, org, entitlements.LimitDiskGB, int((w.DiskBytes+1<<30-1)>>30)); err != nil {
			return err
		}
	}
	return plans.Limit(ctx, org, entitlements.LimitInstances, max(1, w.Instances))
}
