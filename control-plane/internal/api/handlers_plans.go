package api

import (
	"context"
	"errors"
	"time"

	"transform-deploy/control-plane/internal/api/apigen"
	"transform-deploy/control-plane/internal/auth"
	"transform-deploy/control-plane/internal/entitlements"
	"transform-deploy/control-plane/internal/events"
	"transform-deploy/control-plane/internal/store"
	"transform-deploy/control-plane/internal/store/db"
)

func toPlanLimits(l entitlements.Limits) apigen.PlanLimits {
	types := l.InstanceTypes
	if types == nil {
		types = []string{}
	}
	return apigen.PlanLimits{
		MaxServices: l.MaxServices, MaxInstances: l.MaxInstances, InstanceTypes: types, Shell: l.Shell,
		DiskMaxGb: l.DiskMaxGB, LogRetentionDays: l.LogRetentionDays,
		MetricsRetentionDays: l.MetricsRetentionDays, ConcurrentBuilds: l.ConcurrentBuilds,
		BuildsPerDay: l.BuildsPerDay, MaxDomains: l.MaxDomains, EdgeRequestsPerSec: l.EdgeRequestsPerSec, EventRetentionDays: l.EventRetentionDays,
	}
}

func toPlan(p entitlements.Plan) apigen.Plan {
	return apigen.Plan{Id: p.ID, Name: p.Name, Rank: p.Rank, Limits: toPlanLimits(p.Limits)}
}

// planState is what the dashboard needs to decide what to offer: the plan, the
// flags and the instance types the plan may use.
func (s *Server) planState(p entitlements.Plan) apigen.PlanState {
	features := make(map[string]bool, len(entitlements.Features))
	for _, f := range entitlements.Features {
		features[string(f)] = p.Limits.Allows(f)
	}
	types := []apigen.InstanceType{}
	for _, t := range s.instances().All() {
		if p.Limits.AllowsInstanceType(t.ID) {
			types = append(types, apigen.InstanceType{Id: t.ID, Name: t.Name, Cpu: float32(t.CPU), MemoryBytes: t.Memory})
		}
	}
	return apigen.PlanState{Plan: toPlan(p), Features: features, InstanceTypes: types}
}

func (s *Server) GetOrgPlan(ctx context.Context, req apigen.GetOrgPlanRequestObject) (apigen.GetOrgPlanResponseObject, error) {
	a, err := s.requireOrg(ctx, req.Org, auth.RoleViewer)
	if err != nil {
		return nil, err
	}
	p, err := s.plans().PlanOf(ctx, a.Org.ID)
	if err != nil {
		return nil, err
	}
	return apigen.GetOrgPlan200JSONResponse(s.planState(p)), nil
}

func (s *Server) ListPlans(ctx context.Context, _ apigen.ListPlansRequestObject) (apigen.ListPlansResponseObject, error) {
	if _, err := principal(ctx); err != nil {
		return nil, err
	}
	rows, err := s.Store.ListPlans(ctx)
	if err != nil {
		return nil, err
	}
	items := make([]apigen.Plan, 0, len(rows))
	for _, r := range rows {
		p, err := entitlements.FromRow(r)
		if err != nil {
			return nil, err
		}
		items = append(items, toPlan(p))
	}
	return apigen.ListPlans200JSONResponse{Items: items}, nil
}

func (s *Server) SetOrgPlan(ctx context.Context, req apigen.SetOrgPlanRequestObject) (apigen.SetOrgPlanResponseObject, error) {
	// Plans are the platform's to hand out, so organization roles, even owner, do not suffice.
	if err := s.requirePlatformAdmin(ctx); err != nil {
		return nil, err
	}
	p, err := principal(ctx)
	if err != nil {
		return nil, err
	}
	org, err := s.Store.GetOrgBySlug(ctx, req.Org)
	if err != nil {
		if errors.Is(store.NotFound(err), store.ErrNotFound) {
			return nil, errNotFound("org_not_found", "no such organization")
		}
		return nil, err
	}
	row, err := s.Store.GetPlan(ctx, req.Body.Plan)
	if err != nil {
		if errors.Is(store.NotFound(err), store.ErrNotFound) {
			e := errBadRequest("unknown_plan", "there is no plan with that id")
			e.Fields = []FieldError{{Field: "plan", Message: "unknown plan"}}
			return nil, e
		}
		return nil, err
	}
	target, err := entitlements.FromRow(row)
	if err != nil {
		return nil, err
	}
	if org.PlanID != target.ID {
		if err := s.billing().ChangePlan(ctx, org.ID, org.PlanID, target.ID); err != nil {
			return nil, err
		}
	}
	err = s.Store.WithTx(ctx, func(q *db.Queries) error { return s.applyPlan(ctx, q, org, target, p, nil) })
	if err != nil {
		return nil, err
	}
	return apigen.SetOrgPlan200JSONResponse(s.planState(target)), nil
}

// eventActor is who an event is attributed to.
func eventActor(p *auth.Principal) events.Actor {
	if p.Method == auth.MethodAPIKey {
		return events.Actor{Kind: "api_key", ID: p.UserID}
	}
	return events.Actor{Kind: "user", ID: p.UserID}
}

// toPlatformLimits is what a plan includes of the platform areas, as the dashboard reads it.
func toPlatformLimits(l entitlements.Limits) apigen.PlatformLimits {
	out := apigen.PlatformLimits{
		RoutingRules: l.RoutingRules, Redirects: l.Redirects, Notebooks: l.Notebooks, Alerts: l.Alerts,
		BlobStores: l.BlobStores, Sandboxes: l.Sandboxes, SandboxMaxMin: l.SandboxMaxMin,
		ProRanges: l.ProRanges, ObservabilityPlus: l.ObservabilityPlus, Analytics: l.Analytics,
		SpeedInsights: l.SpeedInsights, AlwaysOn: l.AlwaysOn, SleepAfterMaxMin: l.SleepAfterMaxMin,
		DeploymentProtection: l.DeploymentProtection,
	}
	out.Firewall.Rules, out.Firewall.RateLimits = l.Firewall.Rules, l.Firewall.RateLimits
	out.Firewall.IpBlocks, out.Firewall.Bypasses = l.Firewall.IPBlocks, l.Firewall.Bypasses
	return out
}

func (s *Server) GetPlatformLimits(ctx context.Context, req apigen.GetPlatformLimitsRequestObject) (apigen.GetPlatformLimitsResponseObject, error) {
	a, err := s.requireOrg(ctx, req.Org, auth.RoleViewer)
	if err != nil {
		return nil, err
	}
	p, err := s.plans().PlanOf(ctx, a.Org.ID)
	if err != nil {
		return nil, err
	}
	return apigen.GetPlatformLimits200JSONResponse{Plan: p.ID, Limits: toPlatformLimits(p.Limits)}, nil
}

// usageStaleAfter is how old a running build's heartbeat may be and still count as running (the build runner's own
// default), so the Usage page counts the builds the concurrency limit counts.
const usageStaleAfter = 60.0

func (s *Server) GetOrgUsage(ctx context.Context, req apigen.GetOrgUsageRequestObject) (apigen.GetOrgUsageResponseObject, error) {
	a, err := s.requireOrg(ctx, req.Org, auth.RoleViewer)
	if err != nil {
		return nil, err
	}
	org := a.Org.ID
	services, err := s.Store.CountActiveServices(ctx, org)
	if err != nil {
		return nil, err
	}
	instances, err := s.Store.SumOrgDesiredInstances(ctx, org)
	if err != nil {
		return nil, err
	}
	domains, err := s.Store.CountOrgCustomDomains(ctx, org)
	if err != nil {
		return nil, err
	}
	builds, err := s.Store.CountBuildsInLastDay(ctx, org)
	if err != nil {
		return nil, err
	}
	running, err := s.Store.CountOrgBuildsRunningNow(ctx, db.CountOrgBuildsRunningNowParams{OrgID: org, StaleSecs: usageStaleAfter})
	if err != nil {
		return nil, err
	}
	disk, err := s.Store.LargestOrgDiskBytes(ctx, org)
	if err != nil {
		return nil, err
	}
	return apigen.GetOrgUsage200JSONResponse{
		Services: int(services), Instances: int(instances), Domains: int(domains), BuildsToday: int(builds),
		ConcurrentBuilds: int(running), LargestDiskBytes: disk, AsOf: time.Now().UTC(),
	}, nil
}

// applyPlan moves the organization to a plan, with the timeline event and the audit entry, in the caller's
// transaction. actor nil is the platform itself (a payment provider's webhook); extra goes into the audit entry.
func (s *Server) applyPlan(ctx context.Context, q *db.Queries, org db.Org, target entitlements.Plan, actor *auth.Principal, extra map[string]any) error {
	if _, err := q.SetOrgPlan(ctx, db.SetOrgPlanParams{ID: org.ID, PlanID: target.ID}); err != nil {
		return err
	}
	ev := events.System
	if actor != nil {
		ev = eventActor(actor)
	}
	if _, err := events.Record(ctx, q, events.Event{
		OrgID: org.ID, Kind: events.PlanChanged, Actor: ev, Payload: map[string]any{"from": org.PlanID, "to": target.ID},
	}); err != nil {
		return err
	}
	meta := map[string]any{"from": org.PlanID, "to": target.ID}
	for k, v := range extra {
		meta[k] = v
	}
	if actor == nil {
		return s.auditSystem(ctx, q, org.ID, "org.plan_changed", "org", org.ID.String(), meta)
	}
	return s.audit(ctx, q, org.ID, actor, "org.plan_changed", "org", org.ID.String(), meta)
}
