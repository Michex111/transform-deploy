package logstore

import (
	"context"
	"errors"

	"github.com/google/uuid"

	"transform-deploy/control-plane/internal/entitlements"
	"transform-deploy/control-plane/internal/store"
)

// PlanRetention reads an organization's retention from its plan: the plan's log_retention_days.
// A plan with no cap (entitlements.Unlimited) keeps everything.
func PlanRetention(src entitlements.Source) Retention {
	return func(ctx context.Context, org uuid.UUID) (int, bool, error) {
		p, err := src.OrgPlan(ctx, org)
		if err != nil {
			if errors.Is(store.NotFound(err), store.ErrNotFound) {
				return 0, false, nil
			}
			return 0, false, err
		}
		days := p.Limits.LogRetentionDays
		if days == entitlements.Unlimited {
			return -1, true, nil
		}
		// A plan that says nothing keeps the shortest time there is, rather than nothing.
		return max(days, 1), true, nil
	}
}
