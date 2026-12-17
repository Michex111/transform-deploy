// Package billing is the seam where a payment provider will plug in. Today plans
// are assigned by hand, so the only implementation is Manual.
package billing

import (
	"context"

	"github.com/google/uuid"
)

// Provider moves an organization between plans on behalf of some payment system.
type Provider interface {
	// ChangePlan applies a plan change that has already been authorized. A paying
	// provider would charge or schedule it here and return an error to refuse.
	ChangePlan(ctx context.Context, org uuid.UUID, from, to string) error
}

// Manual is the provider for platforms with no billing: the change is always allowed.
type Manual struct{}

// ChangePlan implements Provider.
func (Manual) ChangePlan(context.Context, uuid.UUID, string, string) error { return nil }
