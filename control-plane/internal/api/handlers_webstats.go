package api

import (
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"transform-deploy/control-plane/internal/api/apigen"
	"transform-deploy/control-plane/internal/auth"
	"transform-deploy/control-plane/internal/background"
	"transform-deploy/control-plane/internal/entitlements"
	"transform-deploy/control-plane/internal/requestlog"
	"transform-deploy/control-plane/internal/store"
	"transform-deploy/control-plane/internal/store/db"
	"transform-deploy/control-plane/internal/webstats"
)

// Web Analytics (from the request log) and Speed Insights (from the routers' beacon) of a service environment.

const webStatsWindow = 7 * 24 * time.Hour

func (s *Server) webStats(ctx context.Context, se uuid.UUID) (db.WebStat, error) {
	row, err := s.Store.GetWebStats(ctx, se)
	if err != nil && errors.Is(store.NotFound(err), store.ErrNotFound) {
		return db.WebStat{ServiceEnvID: se}, nil
	}
	return row, err
}

func (s *Server) GetAnalyticsConfig(ctx context.Context, req apigen.GetAnalyticsConfigRequestObject) (apigen.GetAnalyticsConfigResponseObject, error) {
	_, env, err := s.firewallEnv(ctx, req.Org, req.ServiceEnvId, auth.RoleViewer)
	if err != nil {
		return nil, err
	}
	w, err := s.webStats(ctx, env.ID)
	if err != nil {
		return nil, err
	}
	return apigen.GetAnalyticsConfig200JSONResponse{Enabled: w.AnalyticsEnabled, Since: w.AnalyticsSince}, nil
}

func (s *Server) GetInsightsConfig(ctx context.Context, req apigen.GetInsightsConfigRequestObject) (apigen.GetInsightsConfigResponseObject, error) {
	_, env, err := s.firewallEnv(ctx, req.Org, req.ServiceEnvId, auth.RoleViewer)
	if err != nil {
		return nil, err
	}
	w, err := s.webStats(ctx, env.ID)
	if err != nil {
		return nil, err
	}
	return apigen.GetInsightsConfig200JSONResponse{Enabled: w.InsightsEnabled, Since: w.InsightsSince}, nil
}

// webStatsAllowed refuses turning a product on without it in the plan, with the dashboard's sentence.
func (s *Server) webStatsAllowed(ctx context.Context, org uuid.UUID, f entitlements.Feature, name string) error {
	if err := s.plans().Require(ctx, org, f); err != nil {
		if re, ok := entitlements.IsRequired(err); ok {
			e := errPlanRequired(re)
			e.Title, e.Detail = "Not in your plan", name+" is part of Pro."
			return e
		}
		return err
	}
	return nil
}

func (s *Server) PutAnalyticsConfig(ctx context.Context, req apigen.PutAnalyticsConfigRequestObject) (apigen.PutAnalyticsConfigResponseObject, error) {
	a, env, err := s.firewallEnv(ctx, req.Org, req.ServiceEnvId, auth.RoleAdmin)
	if err != nil {
		return nil, err
	}
	if req.Body.Enabled {
		if err := s.webStatsAllowed(ctx, a.Org.ID, entitlements.FeatureAnalytics, "Web Analytics"); err != nil {
			return nil, err
		}
	}
	var row db.WebStat
	err = s.Store.WithTx(ctx, func(q *db.Queries) error {
		var err error
		if row, err = q.SetAnalyticsEnabled(ctx, db.SetAnalyticsEnabledParams{ServiceEnvID: env.ID, OrgID: a.Org.ID, AnalyticsEnabled: req.Body.Enabled}); err != nil {
			return err
		}
		return s.audit(ctx, q, a.Org.ID, a.P, "analytics.changed", "service_env", env.ID.String(), map[string]any{"enabled": req.Body.Enabled})
	})
	if err != nil {
		return nil, err
	}
	return apigen.PutAnalyticsConfig200JSONResponse{Enabled: row.AnalyticsEnabled, Since: row.AnalyticsSince}, nil
}

func (s *Server) PutInsightsConfig(ctx context.Context, req apigen.PutInsightsConfigRequestObject) (apigen.PutInsightsConfigResponseObject, error) {
	a, env, err := s.firewallEnv(ctx, req.Org, req.ServiceEnvId, auth.RoleAdmin)
	if err != nil {
		return nil, err
	}
	if req.Body.Enabled {
		if err := s.webStatsAllowed(ctx, a.Org.ID, entitlements.FeatureSpeedInsights, "Speed Insights"); err != nil {
			return nil, err
		}
	}
	var row db.WebStat
	err = s.Store.WithTx(ctx, func(q *db.Queries) error {
		var err error
		if row, err = q.SetInsightsEnabled(ctx, db.SetInsightsEnabledParams{ServiceEnvID: env.ID, OrgID: a.Org.ID, InsightsEnabled: req.Body.Enabled}); err != nil {
			return err
		}
		return s.audit(ctx, q, a.Org.ID, a.P, "insights.changed", "service_env", env.ID.String(), map[string]any{"enabled": req.Body.Enabled})
	})
	if err != nil {
		return nil, err
	}
	return apigen.PutInsightsConfig200JSONResponse{Enabled: row.InsightsEnabled, Since: row.InsightsSince}, nil
}

func webWindow(from, to *int64) (time.Time, time.Time, error) {
	end := time.Now().UTC()
	if to != nil {
		end = time.Unix(*to, 0).UTC()
	}
	start := end.Add(-webStatsWindow)
	if from != nil {
		start = time.Unix(*from, 0).UTC()
	}
	if !end.After(start) {
		return start, end, titled(errBadRequest("bad_range", "to must be after from"), "Bad range")
	}
	if end.Sub(start) > 400*24*time.Hour {
		return start, end, titled(errBadRequest("bad_range", "A range is at most 400 days."), "Bad range")
	}
	return start, end, nil
}

func kpis(k requestlog.Kpis) apigen.KpiTotals {
	return apigen.KpiTotals{Visitors: k.Visitors, PageViews: k.PageViews, BounceRate: k.BounceRate}
}

func (s *Server) GetAnalytics(ctx context.Context, req apigen.GetAnalyticsRequestObject) (apigen.GetAnalyticsResponseObject, error) {
	a, env, err := s.firewallEnv(ctx, req.Org, req.ServiceEnvId, auth.RoleViewer)
	if err != nil {
		return nil, err
	}
	w, err := s.webStats(ctx, env.ID)
	if err != nil {
		return nil, err
	}
	if !w.AnalyticsEnabled {
		return nil, titled(errConflict("not_enabled", "Web Analytics is off for this service."), "Not enabled")
	}
	from, to, err := webWindow(req.Params.From, req.Params.To)
	if err != nil {
		return nil, err
	}
	var filters []requestlog.Filter
	if req.Params.Filter != nil {
		for _, part := range strings.Split(*req.Params.Filter, ",") {
			dim, value, ok := strings.Cut(part, ":")
			if _, known := requestlog.AnalyticsDimensions[dim]; !ok || !known {
				continue
			}
			if v, err := url.QueryUnescape(value); err == nil {
				value = v
			}
			filters = append(filters, requestlog.Filter{Dim: dim, Value: value})
		}
	}
	if s.RequestLog == nil {
		return nil, errUnavailable("the request log is not configured on this control plane")
	}
	since := time.Time{}
	if w.AnalyticsSince != nil {
		since = *w.AnalyticsSince
	}
	res, err := s.RequestLog.Analytics(ctx, requestlog.Scope{OrgID: a.Org.ID, ServiceEnvIDs: []uuid.UUID{env.ID}}, from, to, since, filters)
	if err != nil {
		return nil, err
	}
	out := apigen.Analytics{From: from.Unix(), To: to.Unix(), Totals: kpis(res.Totals), Previous: kpis(res.Previous), Rows: map[string][]struct {
		Key      string `json:"key"`
		Visitors int64  `json:"visitors"`
	}{}}
	for _, b := range res.Series {
		out.Series = append(out.Series, struct {
			BounceRate float64 `json:"bounce_rate"`
			PageViews  int64   `json:"page_views"`
			T          int64   `json:"t"`
			Visitors   int64   `json:"visitors"`
		}{BounceRate: b.BounceRate, PageViews: b.PageViews, T: b.T, Visitors: b.Visitors})
	}
	for d, rows := range res.Rows {
		list := make([]struct {
			Key      string `json:"key"`
			Visitors int64  `json:"visitors"`
		}, 0, len(rows))
		for _, r := range rows {
			list = append(list, struct {
				Key      string `json:"key"`
				Visitors int64  `json:"visitors"`
			}{Key: r.Key, Visitors: r.Visitors})
		}
		out.Rows[d] = list
	}
	return apigen.GetAnalytics200JSONResponse(out), nil
}

func (s *Server) GetInsights(ctx context.Context, req apigen.GetInsightsRequestObject) (apigen.GetInsightsResponseObject, error) {
	_, env, err := s.firewallEnv(ctx, req.Org, req.ServiceEnvId, auth.RoleViewer)
	if err != nil {
		return nil, err
	}
	w, err := s.webStats(ctx, env.ID)
	if err != nil {
		return nil, err
	}
	if !w.InsightsEnabled {
		return nil, titled(errConflict("not_enabled", "Speed Insights is off for this service."), "Not enabled")
	}
	from, to, err := webWindow(req.Params.From, req.Params.To)
	if err != nil {
		return nil, err
	}
	p := req.Params
	device, metric, pct, nav := "desktop", "res", 75, "all"
	if p.Device != nil {
		device = string(*p.Device)
	}
	if p.Metric != nil {
		metric = string(*p.Metric)
	}
	if p.Pct != nil {
		pct = int(*p.Pct)
	}
	if p.Nav != nil {
		nav = string(*p.Nav)
	}
	switch {
	case device != "desktop" && device != "mobile":
		return nil, titled(errBadRequest("bad_device", "device must be desktop or mobile"), "Bad device")
	case !slices.Contains(webstats.AllMetrics, metric):
		return nil, titled(errBadRequest("bad_metric", "metric must be one of res, fcp, lcp, inp, cls, ttfb"), "Bad metric")
	case !slices.Contains(webstats.Percentiles, pct):
		return nil, titled(errBadRequest("bad_percentile", "pct must be one of 75, 90, 95, 99"), "Bad percentile")
	case nav != "all" && nav != "hard" && nav != "soft":
		return nil, titled(errBadRequest("bad_nav", "nav must be one of all, hard, soft"), "Bad navigation type")
	}
	start := from
	if w.InsightsSince != nil && w.InsightsSince.After(start) {
		start = *w.InsightsSince
	}
	rows, err := s.Store.ListVitals(ctx, db.ListVitalsParams{ServiceEnvID: env.ID, Ts: start, Ts_2: to, Device: device, Nav: nav})
	if err != nil {
		return nil, err
	}
	reports := make([]webstats.Report, 0, len(rows))
	for _, r := range rows {
		vals := map[string]float64{}
		for m, v := range map[string]pgtype.Float8{"fcp": r.Fcp, "lcp": r.Lcp, "inp": r.Inp, "cls": r.Cls, "ttfb": r.Ttfb} {
			if v.Valid {
				vals[m] = v.Float64
			}
		}
		reports = append(reports, webstats.Report{T: r.Ts, Route: r.Route, Path: r.Path, Country: r.Country, Values: vals})
	}
	sum := webstats.Summarize(reports, metric, pct, from, to)
	out := apigen.Insights{From: from.Unix(), To: to.Unix(), Device: apigen.InsightsDevice(device), Metric: apigen.InsightsMetricName(metric),
		Pct: apigen.InsightsPct(pct), Samples: sum.Samples, Routes: rowsOf(sum.Routes), Paths: rowsOf(sum.Paths), Countries: rowsOf(sum.Countries)}
	for _, m := range sum.Metrics {
		im := apigen.InsightsMetric{Id: apigen.InsightsMetricId(m.ID), Value: m.Value, Score: m.Score}
		im.Dist.Good, im.Dist.Ni, im.Dist.Poor = m.Good, m.NI, m.Poor
		out.Metrics = append(out.Metrics, im)
	}
	for _, pt := range sum.Series {
		out.Series = append(out.Series, struct {
			T     int64    `json:"t"`
			Value *float64 `json:"value"`
		}{T: pt.T, Value: pt.Value})
	}
	return apigen.GetInsights200JSONResponse(out), nil
}

func rowsOf(rs []webstats.Row) []apigen.InsightsRow {
	out := make([]apigen.InsightsRow, 0, len(rs))
	for _, r := range rs {
		out = append(out, apigen.InsightsRow{Key: r.Key, Value: r.Value, Score: r.Score, Samples: r.Samples})
	}
	return out
}

// EdgeVitals takes the Speed Insights reports a router collected (POST /internal/edge/vitals); reports for a service
// environment whose Speed Insights is off are dropped.
func (s *Server) EdgeVitals(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.authenticateEdge(w, r, "vitals"); !ok {
		return
	}
	var body io.Reader = http.MaxBytesReader(w, r.Body, 4<<20)
	if r.Header.Get("Content-Encoding") == "gzip" {
		zr, err := gzip.NewReader(body)
		if err != nil {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		defer func() { _ = zr.Close() }()
		body = io.LimitReader(zr, 32<<20)
	}
	var batch webstats.Batch
	if err := json.NewDecoder(body).Decode(&batch); err != nil || len(batch.Vitals) > 50_000 {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	on, err := s.Store.ListInsightsEnabled(r.Context())
	if err != nil {
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
		return
	}
	ids := map[uuid.UUID]bool{}
	for _, id := range on {
		ids[id] = true
	}
	var want []uuid.UUID
	for _, v := range batch.Vitals {
		if ids[v.ServiceEnvID] && !slices.Contains(want, v.ServiceEnvID) {
			want = append(want, v.ServiceEnvID)
		}
	}
	orgs, err := s.serviceEnvOrgs(r, want)
	if err != nil {
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
		return
	}
	stored := 0
	for _, v := range batch.Vitals {
		org, ok := orgs[v.ServiceEnvID]
		if !ok || (v.Device != "desktop" && v.Device != "mobile") || len(v.Path) > 512 || len(v.Route) > 512 {
			continue
		}
		nav := v.Nav
		if nav != "soft" {
			nav = "hard"
		}
		val := func(m string) *float64 {
			if x, ok := v.Values[m]; ok {
				return &x
			}
			return nil
		}
		if _, err := s.Store.Pool.Exec(r.Context(), `insert into web_vitals (org_id, service_env_id, ts, route, path, country, device, nav, fcp, lcp, inp, cls, ttfb)
			values ($1, $2, to_timestamp($3::float8 / 1000), $4, $5, $6, $7, $8, $9, $10, $11, $12, $13)`,
			org, v.ServiceEnvID, v.TS, v.Route, v.Path, clipCountry(v.Country), v.Device, nav, val("fcp"), val("lcp"), val("inp"), val("cls"), val("ttfb")); err != nil {
			s.Log.ErrorContext(r.Context(), "edge vitals: store", "err", err)
			http.Error(w, "unavailable", http.StatusServiceUnavailable)
			return
		}
		stored++
	}
	writeJSON(w, http.StatusOK, map[string]int{"stored": stored})
}

func clipCountry(c string) string {
	if len(c) > 2 {
		return ""
	}
	return strings.ToUpper(c)
}

// RegisterWebStatsTasks adds the retention of Speed Insights reports.
func (s *Server) RegisterWebStatsTasks(r *background.Runner) {
	r.Add(background.Task{Name: "vitals-prune", Every: time.Hour, Run: func(ctx context.Context) error {
		_, err := s.Store.PruneVitals(ctx)
		return err
	}})
}
