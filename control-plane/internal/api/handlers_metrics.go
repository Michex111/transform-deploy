package api

import (
	"context"
	"errors"
	"time"

	"transform-deploy/control-plane/internal/api/apigen"
	"transform-deploy/control-plane/internal/auth"
	"transform-deploy/control-plane/internal/metricstore"
)

const defaultMetricsWindow = time.Hour

// GetServiceEnvMetrics reads a service's metrics series over a range.
func (s *Server) GetServiceEnvMetrics(ctx context.Context, req apigen.GetServiceEnvMetricsRequestObject) (apigen.GetServiceEnvMetricsResponseObject, error) {
	a, err := s.requireOrg(ctx, req.Org, auth.RoleViewer)
	if err != nil {
		return nil, err
	}
	se, err := s.serviceEnv(ctx, a.Org.ID, req.ServiceEnvId)
	if err != nil {
		return nil, err
	}
	if s.MetricStore == nil {
		return nil, errUnavailable("metrics are not enabled on this server")
	}
	p := req.Params
	now := time.Now().UTC()
	to := now
	if p.To != nil {
		to = time.Unix(*p.To, 0).UTC()
	}
	from := to.Add(-defaultMetricsWindow)
	if p.From != nil {
		from = time.Unix(*p.From, 0).UTC()
	}
	if !to.After(from) {
		return nil, errBadRequest("bad_range", "`to` must be after `from`")
	}
	// Nobody reads further back than their plan keeps.
	plan, err := s.plans().PlanOf(ctx, a.Org.ID)
	if err != nil {
		return nil, err
	}
	if days := plan.Limits.MetricsRetentionDays; days > 0 {
		if floor := now.Add(-time.Duration(days) * 24 * time.Hour); from.Before(floor) {
			from = floor
			if !to.After(from) {
				return nil, errBadRequest("beyond_retention", "that range is older than the plan keeps metrics for")
			}
		}
	}
	step := time.Duration(0)
	if p.Step != nil {
		step = time.Duration(*p.Step) * time.Second
	} else {
		step = to.Sub(from) / 200
	}
	var names []string
	if p.Series != nil {
		for _, n := range *p.Series {
			names = append(names, string(n))
		}
	}
	r := metricstore.Range{OrgID: a.Org.ID, ServiceEnvID: se.ID, From: from, To: to, Step: step}
	if p.Instance != nil {
		i := int32(*p.Instance) //nolint:gosec // bounded by the API schema
		r.Instance = &i
	}
	results, planned, err := s.MetricStore.Query(ctx, r, names)
	if errors.Is(err, metricstore.ErrBadRange) {
		return nil, errBadRequest("bad_range", err.Error())
	}
	if err != nil {
		return nil, err
	}
	out := apigen.MetricsResult{
		From: planned.From.Unix(), To: planned.To.Unix(), StepSeconds: int(planned.Step / time.Second),
		ResolutionSeconds: planned.Res, Series: make([]apigen.MetricSeries, 0, len(results)),
	}
	for _, res := range results {
		ms := apigen.MetricSeries{Name: apigen.MetricSeriesName(res.Name), Unit: res.Unit, Points: make([][]*float64, len(res.Points))}
		for i, pt := range res.Points {
			ts := float64(pt.TS.Unix())
			ms.Points[i] = []*float64{&ts, pt.V}
		}
		out.Series = append(out.Series, ms)
	}
	return apigen.GetServiceEnvMetrics200JSONResponse(out), nil
}
