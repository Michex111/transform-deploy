package metricstore

import (
	"context"
	"errors"

	"github.com/google/uuid"

	"transform-deploy/control-plane/internal/entitlements"
	"transform-deploy/control-plane/internal/store"
)

// PlanRetention reads an organization's retention from its plan: the plan's metrics_retention_days.
func PlanRetention(src entitlements.Source) Retention {
	return func(ctx context.Context, org uuid.UUID) (int, bool, error) {
		p, err := src.OrgPlan(ctx, org)
		if err != nil {
			if errors.Is(store.NotFound(err), store.ErrNotFound) {
				return 0, false, nil
			}
			return 0, false, err
		}
		days := p.Limits.MetricsRetentionDays
		if days == entitlements.Unlimited {
			return -1, true, nil
		}
		return max(days, 1), true, nil
	}
}
