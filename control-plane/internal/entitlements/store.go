package entitlements

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/google/uuid"

	"transform-deploy/control-plane/internal/store/db"
)

// StoreSource reads plans from Postgres.
type StoreSource struct{ Q *db.Queries }

var _ Source = StoreSource{}

// OrgPlan implements Source.
func (s StoreSource) OrgPlan(ctx context.Context, org uuid.UUID) (Plan, error) {
	row, err := s.Q.GetOrgPlan(ctx, org)
	if err != nil {
		return Plan{}, err
	}
	return FromRow(row)
}

// Plans implements Source.
func (s StoreSource) Plans(ctx context.Context) ([]Plan, error) {
	rows, err := s.Q.ListPlans(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]Plan, 0, len(rows))
	for _, r := range rows {
		p, err := FromRow(r)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, nil
}

// FromRow converts a plans row.
func FromRow(r db.Plan) (Plan, error) {
	p := Plan{ID: r.ID, Name: r.Name, Rank: int(r.Rank)}
	if err := json.Unmarshal(r.Limits, &p.Limits); err != nil {
		return Plan{}, fmt.Errorf("plan %q has unreadable limits: %w", r.ID, err)
	}
	return p, nil
}
