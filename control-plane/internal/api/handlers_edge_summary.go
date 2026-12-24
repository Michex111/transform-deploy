package api

import (
	"context"
	"slices"
	"time"

	"github.com/google/uuid"

	"transform-deploy/control-plane/internal/api/apigen"
	"transform-deploy/control-plane/internal/auth"
	"transform-deploy/control-plane/internal/requestlog"
	"transform-deploy/control-plane/internal/store/db"
)

// defaultSummaryWindow is the range a summary covers when the caller names none.
const defaultSummaryWindow = 12 * time.Hour

// summaryRange reads from and to (Unix seconds) with the defaults both summaries share.
func summaryRange(from, to *int64) (time.Time, time.Time, error) {
	end := time.Now().UTC()
	if to != nil {
		end = time.Unix(*to, 0).UTC()
	}
	start := end.Add(-defaultSummaryWindow)
	if from != nil {
		start = time.Unix(*from, 0).UTC()
	}
	if !end.After(start) {
		return start, end, errBadRequest("bad_range", "to must be after from")
	}
	return start, end, nil
}

func summaryLimit(l *int) int {
	if l == nil || *l <= 0 {
		return 50
	}
	return min(*l, 200)
}

func toEdgeSummary(sum requestlog.Summary) apigen.EdgeSummary {
	out := apigen.EdgeSummary{
		From: sum.From.Unix(), To: sum.To.Unix(), Step: int(sum.Step.Seconds()), Total: sum.Total, Group: sum.Group,
		Series: make([]apigen.EdgeBucket, len(sum.Series)), Groups: make([]apigen.EdgeGroupRow, 0, len(sum.Groups)),
	}
	for i, b := range sum.Series {
		out.Series[i] = apigen.EdgeBucket{T: b.T, Requests: b.Requests, S2xx: b.S2xx, S3xx: b.S3xx, S4xx: b.S4xx, S5xx: b.S5xx,
			Hit: b.Hit, Miss: b.Miss, Bypass: b.Bypass, BytesOut: b.BytesOut, BytesIn: b.BytesIn}
	}
	for _, g := range sum.Groups {
		out.Groups = append(out.Groups, apigen.EdgeGroupRow{Key: g.Key, Requests: g.Requests, Errors: g.Errors, Cached: g.Cached,
			Miss: g.Miss, Bypass: g.Bypass, BytesOut: g.BytesOut, BytesIn: g.BytesIn, P75Ms: g.P75MS, Series: g.Series[:]})
	}
	return out
}

func (s *Server) GetEdgeSummary(ctx context.Context, req apigen.GetEdgeSummaryRequestObject) (apigen.GetEdgeSummaryResponseObject, error) {
	a, err := s.requireOrg(ctx, req.Org, auth.RoleViewer)
	if err != nil {
		return nil, err
	}
	se, err := s.serviceEnv(ctx, a.Org.ID, req.ServiceEnvId)
	if err != nil {
		return nil, err
	}
	from, to, err := summaryRange(req.Params.From, req.Params.To)
	if err != nil {
		return nil, err
	}
	group := "route"
	if req.Params.Group != nil {
		group = string(*req.Params.Group)
	}
	sum, err := s.RequestLog.Summary(ctx, requestlog.Scope{OrgID: a.Org.ID, ServiceEnvIDs: []uuid.UUID{se.ID}}, from, to, group, summaryLimit(req.Params.Limit))
	if err != nil {
		return nil, err
	}
	return apigen.GetEdgeSummary200JSONResponse(toEdgeSummary(sum)), nil
}

// serviceLabel is how a service environment is named in a summary: "api · production".
func serviceLabel(e db.ListOrgServiceEnvLabelsRow) string {
	return e.ServiceName + " · " + e.EnvironmentName
}

func (s *Server) GetObservabilitySummary(ctx context.Context, req apigen.GetObservabilitySummaryRequestObject) (apigen.GetObservabilitySummaryResponseObject, error) {
	a, err := s.requireOrg(ctx, req.Org, auth.RoleViewer)
	if err != nil {
		return nil, err
	}
	p := req.Params
	from, to, err := summaryRange(p.From, p.To)
	if err != nil {
		return nil, err
	}
	group := "route"
	if p.Group != nil {
		group = string(*p.Group)
	}
	envs, err := s.Store.ListOrgServiceEnvLabels(ctx, a.Org.ID)
	if err != nil {
		return nil, err
	}
	names := []string{}
	inScope := []db.ListOrgServiceEnvLabelsRow{}
	ids := []uuid.UUID{}
	for _, e := range envs {
		if !slices.Contains(names, e.EnvironmentName) {
			names = append(names, e.EnvironmentName)
		}
		if p.ServiceEnv != nil && *p.ServiceEnv != e.ID.String() {
			continue
		}
		if p.Env != nil && *p.Env != e.EnvironmentName {
			continue
		}
		inScope = append(inScope, e)
		ids = append(ids, e.ID)
	}
	slices.Sort(names)
	sum, err := s.RequestLog.Summary(ctx, requestlog.Scope{OrgID: a.Org.ID, ServiceEnvIDs: ids}, from, to, group, summaryLimit(p.Limit))
	if err != nil {
		return nil, err
	}
	out := toEdgeSummary(sum)
	out.Environments = &names
	if group == "service" {
		byID := map[string]db.ListOrgServiceEnvLabelsRow{}
		for _, e := range inScope {
			byID[e.ID.String()] = e
		}
		have := map[string]bool{}
		for i := range out.Groups {
			id := out.Groups[i].Key
			have[id] = true
			ref := id
			out.Groups[i].Ref = &ref
			if e, ok := byID[id]; ok {
				out.Groups[i].Key = serviceLabel(e)
				pid := e.ProjectID.String()
				out.Groups[i].ProjectId = &pid
			}
		}
		// A service with no traffic still has a row.
		for _, e := range inScope {
			if have[e.ID.String()] {
				continue
			}
			ref, pid := e.ID.String(), e.ProjectID.String()
			out.Groups = append(out.Groups, apigen.EdgeGroupRow{Key: serviceLabel(e), Ref: &ref, ProjectId: &pid, Series: make([]int64, 12)})
		}
	}
	return apigen.GetObservabilitySummary200JSONResponse(out), nil
}
