package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"transform-deploy/control-plane/internal/api/apigen"
	"transform-deploy/control-plane/internal/auth"
	"transform-deploy/control-plane/internal/background"
	"transform-deploy/control-plane/internal/cdn"
	"transform-deploy/control-plane/internal/requestlog"
	"transform-deploy/control-plane/internal/store"
	"transform-deploy/control-plane/internal/store/db"
)

// The CDN of a service environment: its overview (from the request log), cache purges, redirects and routing rules
// with their history. Redirects and rules apply at once; the routers enforce them (internal/edge's cdn.go), and apply
// each purge to their edge caches.

func redirectView(r db.CdnRedirect) apigen.Redirect {
	return apigen.Redirect{Id: r.ID.String(), Source: r.Source, Destination: r.Destination, Status: apigen.RedirectStatus(r.Status), CaseSensitive: r.CaseSensitive}
}

func routeView(r db.CdnRoute) (apigen.RoutingRule, error) {
	out := apigen.RoutingRule{Id: r.ID.String(), Name: r.Name, Description: r.Description, Enabled: r.Enabled, CaseSensitive: r.CaseSensitive}
	if err := json.Unmarshal(r.Conditions, &out.Conditions); err != nil {
		return out, err
	}
	if err := json.Unmarshal(r.Actions, &out.Actions); err != nil {
		return out, err
	}
	if out.Conditions == nil {
		out.Conditions = apigen.ConditionGroups{}
	}
	return out, nil
}

func purgeView(p db.CdnPurge) apigen.Purge {
	targets := p.Targets
	if targets == nil {
		targets = []string{}
	}
	return apigen.Purge{Id: p.ID.String(), At: p.At, Actor: p.Actor, Kind: apigen.PurgeKind(p.Kind), Targets: targets, Layer: apigen.PurgeLayer(p.Layer)}
}

func (s *Server) GetCdnSummary(ctx context.Context, req apigen.GetCdnSummaryRequestObject) (apigen.GetCdnSummaryResponseObject, error) {
	a, env, err := s.firewallEnv(ctx, req.Org, req.ServiceEnvId, auth.RoleViewer)
	if err != nil {
		return nil, err
	}
	from, to, err := fwWindow(req.Params.From, req.Params.To)
	if err != nil {
		return nil, err
	}
	if s.RequestLog == nil {
		return nil, errUnavailable("the request log is not configured on this control plane")
	}
	sum, err := s.RequestLog.CdnSummary(ctx, requestlog.Scope{OrgID: a.Org.ID, ServiceEnvIDs: []uuid.UUID{env.ID}}, from, to)
	if err != nil {
		return nil, err
	}
	var out apigen.CdnSummary
	out.From, out.To = from.Unix(), to.Unix()
	shares := func(in []requestlog.Share) []apigen.CdnShare {
		list := make([]apigen.CdnShare, 0, len(in))
		for _, x := range in {
			list = append(list, apigen.CdnShare{Name: x.Name, Requests: x.Requests, Share: x.Share})
		}
		return list
	}
	out.Routers, out.Hosts = shares(sum.Routers), shares(sum.Hosts)
	ratio := func(n int64) float64 {
		if sum.Total == 0 {
			return 0
		}
		return float64(n) / float64(sum.Total)
	}
	out.Requests.Total, out.Requests.ErrorRate, out.Requests.TtfbP90 = sum.Total, ratio(sum.Errors), sum.TTFBP90
	out.Requests.Series, out.Requests.Errors, out.Requests.Ttfb = sum.Series[:], sum.ErrorSeries[:], sum.TTFB[:]
	out.Caching.HitRate, out.Caching.Hits, out.Caching.Misses, out.Caching.Bypasses = ratio(sum.Hits), sum.Hits, sum.Misses, sum.Bypasses
	out.Caching.HitSeries, out.Caching.MissSeries, out.Caching.BypassSeries = sum.HitSeries[:], sum.MissSeries[:], sum.BypassSeries[:]
	out.Static.Requests, out.Static.Bytes, out.Static.Series = sum.StaticRequests, sum.StaticBytes, sum.StaticSeries[:]
	for _, f := range sum.Top {
		out.Static.Top = append(out.Static.Top, struct {
			Bytes    int64  `json:"bytes"`
			Path     string `json:"path"`
			Requests int64  `json:"requests"`
		}{Bytes: f.Bytes, Path: f.Path, Requests: f.Requests})
	}
	if out.Static.Top == nil {
		out.Static.Top = []struct {
			Bytes    int64  `json:"bytes"`
			Path     string `json:"path"`
			Requests int64  `json:"requests"`
		}{}
	}
	return apigen.GetCdnSummary200JSONResponse(out), nil
}

func (s *Server) ListPurges(ctx context.Context, req apigen.ListPurgesRequestObject) (apigen.ListPurgesResponseObject, error) {
	_, env, err := s.firewallEnv(ctx, req.Org, req.ServiceEnvId, auth.RoleViewer)
	if err != nil {
		return nil, err
	}
	rows, err := s.Store.ListPurges(ctx, env.ID)
	if err != nil {
		return nil, err
	}
	out := apigen.ListPurges200JSONResponse{Items: []apigen.Purge{}}
	for _, p := range rows {
		out.Items = append(out.Items, purgeView(p))
	}
	return out, nil
}

func (s *Server) PurgeCache(ctx context.Context, req apigen.PurgeCacheRequestObject) (apigen.PurgeCacheResponseObject, error) {
	a, env, err := s.firewallEnv(ctx, req.Org, req.ServiceEnvId, auth.RoleDeveloper)
	if err != nil {
		return nil, err
	}
	kind := string(req.Body.Kind)
	var targets []string
	switch kind {
	case "tag":
		if req.Body.Tags != nil {
			targets = cdn.SplitList(*req.Body.Tags)
		}
	case "path":
		if req.Body.Paths != nil {
			targets = cdn.SplitList(*req.Body.Paths)
		}
	case "all":
	default:
		return nil, titled(errBadRequest("bad_purge", "kind must be tag, path or all"), "Bad purge")
	}
	if e := cdn.PurgeError(kind, targets); e != "" {
		return nil, titled(errBadRequest("bad_purge", e), "Bad purge")
	}
	layer := "edge"
	if kind == "all" {
		if req.Body.Layer == nil || (*req.Body.Layer != "edge" && *req.Body.Layer != "origin") {
			return nil, titled(errBadRequest("bad_purge", "layer must be edge or origin"), "Bad purge")
		}
		layer = string(*req.Body.Layer)
	}
	if targets == nil {
		targets = []string{}
	}
	var row db.CdnPurge
	err = s.Store.WithTx(ctx, func(q *db.Queries) error {
		var err error
		row, err = q.InsertPurge(ctx, db.InsertPurgeParams{ServiceEnvID: env.ID, OrgID: a.Org.ID, Actor: s.actorName(ctx, q, a.P), Kind: kind, Targets: targets, Layer: layer})
		if err != nil {
			return err
		}
		return s.audit(ctx, q, a.Org.ID, a.P, "cdn.purged", "service_env", env.ID.String(), map[string]any{"kind": kind, "layer": layer, "targets": len(targets)})
	})
	if err != nil {
		return nil, err
	}
	return apigen.PurgeCache201JSONResponse(purgeView(row)), nil
}

// ------------------------------------------------------------------------------------------------- redirects

func (s *Server) redirectLimit(ctx context.Context, org uuid.UUID, n int64) error {
	p, err := s.plans().PlanOf(ctx, org)
	if err != nil {
		return err
	}
	if lim := p.Limits.Redirects; lim >= 0 && n > int64(lim) {
		if lim == 0 {
			return titled(errConflict("plan_limit", "Redirects are part of Pro."), "Limit reached")
		}
		return titled(errConflict("plan_limit", fmt.Sprintf("Your plan allows %d redirects.", lim)), "Limit reached")
	}
	return nil
}

func cleanRedirect(in apigen.RedirectInput) cdn.Redirect {
	r := cdn.Redirect{Source: strings.TrimSpace(in.Source), Destination: strings.TrimSpace(in.Destination), Status: 308}
	if in.Status != nil {
		r.Status = int(*in.Status)
	}
	if in.CaseSensitive != nil {
		r.CaseSensitive = *in.CaseSensitive
	}
	return r
}

func errRedirectNotFound() *Error {
	return titled(errNotFound("redirect_not_found", "This redirect does not exist, or was deleted."), "Redirect not found")
}

func errDuplicateRedirect(src string) *Error {
	return titled(errConflict("duplicate_redirect", src+" already has a redirect."), "Already redirected")
}

func (s *Server) ListRedirects(ctx context.Context, req apigen.ListRedirectsRequestObject) (apigen.ListRedirectsResponseObject, error) {
	a, env, err := s.firewallEnv(ctx, req.Org, req.ServiceEnvId, auth.RoleViewer)
	if err != nil {
		return nil, err
	}
	rows, err := s.Store.ListRedirects(ctx, env.ID)
	if err != nil {
		return nil, err
	}
	p, err := s.plans().PlanOf(ctx, a.Org.ID)
	if err != nil {
		return nil, err
	}
	lim := p.Limits.Redirects
	out := apigen.ListRedirects200JSONResponse{Items: []apigen.Redirect{}, Limit: &lim}
	for _, r := range rows {
		out.Items = append(out.Items, redirectView(r))
	}
	return out, nil
}

func (s *Server) CreateRedirect(ctx context.Context, req apigen.CreateRedirectRequestObject) (apigen.CreateRedirectResponseObject, error) {
	a, env, err := s.firewallEnv(ctx, req.Org, req.ServiceEnvId, auth.RoleDeveloper)
	if err != nil {
		return nil, err
	}
	r := cleanRedirect(*req.Body)
	if e := cdn.RedirectError(r); e != "" {
		return nil, titled(errBadRequest("bad_redirect", e), "Bad redirect")
	}
	var row db.CdnRedirect
	err = s.Store.WithTx(ctx, func(q *db.Queries) error {
		if err := q.LockCdn(ctx, env.ID); err != nil {
			return err
		}
		n, err := q.CountRedirects(ctx, env.ID)
		if err != nil {
			return err
		}
		if err := s.redirectLimit(ctx, a.Org.ID, n+1); err != nil {
			return err
		}
		row, err = q.InsertRedirect(ctx, db.InsertRedirectParams{ServiceEnvID: env.ID, OrgID: a.Org.ID, Source: r.Source, SourceKey: r.SourceKey(),
			Destination: r.Destination, Status: int32(r.Status), CaseSensitive: r.CaseSensitive}) //nolint:gosec // 301..308
		if err != nil {
			if errors.Is(store.NotFound(err), store.ErrNotFound) {
				return errDuplicateRedirect(r.Source)
			}
			return err
		}
		return s.audit(ctx, q, a.Org.ID, a.P, "cdn.redirect_created", "service_env", env.ID.String(), map[string]any{"source": r.Source})
	})
	if err != nil {
		return nil, err
	}
	return apigen.CreateRedirect201JSONResponse(redirectView(row)), nil
}

func (s *Server) ImportRedirects(ctx context.Context, req apigen.ImportRedirectsRequestObject) (apigen.ImportRedirectsResponseObject, error) {
	a, env, err := s.firewallEnv(ctx, req.Org, req.ServiceEnvId, auth.RoleDeveloper)
	if err != nil {
		return nil, err
	}
	if len(req.Body.Items) == 0 {
		return nil, titled(errBadRequest("bad_redirect", "There are no redirects to import."), "Nothing to import")
	}
	if len(req.Body.Items) > 5000 {
		return nil, titled(errBadRequest("bad_redirect", "Import at most 5000 redirects at a time."), "Too many")
	}
	items := make([]cdn.Redirect, 0, len(req.Body.Items))
	for i, in := range req.Body.Items {
		r := cleanRedirect(in)
		if e := cdn.RedirectError(r); e != "" {
			return nil, titled(errBadRequest("bad_redirect", fmt.Sprintf("Redirect %d: %s", i+1, e)), "Bad redirect")
		}
		items = append(items, r)
	}
	var added, skipped int
	err = s.Store.WithTx(ctx, func(q *db.Queries) error {
		if err := q.LockCdn(ctx, env.ID); err != nil {
			return err
		}
		have, err := q.ListRedirects(ctx, env.ID)
		if err != nil {
			return err
		}
		seen := map[string]bool{}
		for _, h := range have {
			seen[h.SourceKey] = true
		}
		var fresh []cdn.Redirect
		for _, r := range items {
			if seen[r.SourceKey()] {
				skipped++
				continue
			}
			seen[r.SourceKey()] = true
			fresh = append(fresh, r)
		}
		if err := s.redirectLimit(ctx, a.Org.ID, int64(len(have)+len(fresh))); err != nil {
			return err
		}
		for _, r := range fresh {
			if _, err := q.InsertRedirect(ctx, db.InsertRedirectParams{ServiceEnvID: env.ID, OrgID: a.Org.ID, Source: r.Source, SourceKey: r.SourceKey(),
				Destination: r.Destination, Status: int32(r.Status), CaseSensitive: r.CaseSensitive}); err != nil { //nolint:gosec // 301..308
				return err
			}
		}
		added = len(fresh)
		return s.audit(ctx, q, a.Org.ID, a.P, "cdn.redirects_imported", "service_env", env.ID.String(), map[string]any{"added": added, "skipped": skipped})
	})
	if err != nil {
		return nil, err
	}
	return apigen.ImportRedirects201JSONResponse{Added: added, Skipped: skipped}, nil
}

func (s *Server) UpdateRedirect(ctx context.Context, req apigen.UpdateRedirectRequestObject) (apigen.UpdateRedirectResponseObject, error) {
	_, env, err := s.firewallEnv(ctx, req.Org, req.ServiceEnvId, auth.RoleDeveloper)
	if err != nil {
		return nil, err
	}
	id, err := uuid.Parse(req.RedirectId)
	if err != nil {
		return nil, errRedirectNotFound()
	}
	r := cleanRedirect(*req.Body)
	if e := cdn.RedirectError(r); e != "" {
		return nil, titled(errBadRequest("bad_redirect", e), "Bad redirect")
	}
	row, err := s.Store.UpdateRedirect(ctx, db.UpdateRedirectParams{ServiceEnvID: env.ID, ID: id, Source: r.Source, SourceKey: r.SourceKey(),
		Destination: r.Destination, Status: int32(r.Status), CaseSensitive: r.CaseSensitive}) //nolint:gosec // 301..308
	if err != nil {
		switch {
		case isUniqueViolation(err, "cdn_redirects_source"):
			return nil, errDuplicateRedirect(r.Source)
		case errors.Is(store.NotFound(err), store.ErrNotFound):
			return nil, errRedirectNotFound()
		}
		return nil, err
	}
	return apigen.UpdateRedirect200JSONResponse(redirectView(row)), nil
}

func (s *Server) DeleteRedirect(ctx context.Context, req apigen.DeleteRedirectRequestObject) (apigen.DeleteRedirectResponseObject, error) {
	_, env, err := s.firewallEnv(ctx, req.Org, req.ServiceEnvId, auth.RoleDeveloper)
	if err != nil {
		return nil, err
	}
	id, err := uuid.Parse(req.RedirectId)
	if err != nil {
		return nil, errRedirectNotFound()
	}
	n, err := s.Store.DeleteRedirect(ctx, db.DeleteRedirectParams{ServiceEnvID: env.ID, ID: id})
	if err != nil {
		return nil, err
	}
	if n == 0 {
		return nil, errRedirectNotFound()
	}
	return apigen.DeleteRedirect204Response{}, nil
}

// ------------------------------------------------------------------------------------------------- routing rules

func errRouteNotFound() *Error {
	return titled(errNotFound("routing_rule_not_found", "This routing rule does not exist, or was deleted."), "Routing rule not found")
}

// cleanRoute turns the input into a rule and checks it; it returns the rule's stored JSON parts.
func cleanRoute(in apigen.RoutingRuleInput) (cdn.Rule, []byte, []byte, error) {
	r := cdn.Rule{Name: strings.TrimSpace(in.Name), Enabled: in.Enabled == nil || *in.Enabled}
	if in.Description != nil {
		r.Description = *in.Description
	}
	if in.CaseSensitive != nil {
		r.CaseSensitive = *in.CaseSensitive
	}
	conds, err := json.Marshal(in.Conditions)
	if err != nil {
		return r, nil, nil, err
	}
	acts, err := json.Marshal(in.Actions)
	if err != nil {
		return r, nil, nil, err
	}
	if err := json.Unmarshal(conds, &r.Conditions); err != nil {
		return r, nil, nil, titled(errBadRequest("bad_rule", "The conditions could not be read."), "Bad rule")
	}
	if err := json.Unmarshal(acts, &r.Actions); err != nil {
		return r, nil, nil, titled(errBadRequest("bad_rule", "The actions could not be read."), "Bad rule")
	}
	if e := cdn.RuleError(r); e != "" {
		return r, nil, nil, titled(errBadRequest("bad_rule", e), "Bad rule")
	}
	if string(conds) == "null" {
		conds = []byte("[]")
	}
	return r, conds, acts, nil
}

func (s *Server) routesView(rows []db.CdnRoute) ([]apigen.RoutingRule, error) {
	out := make([]apigen.RoutingRule, 0, len(rows))
	for _, r := range rows {
		v, err := routeView(r)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, nil
}

func (s *Server) ListRoutingRules(ctx context.Context, req apigen.ListRoutingRulesRequestObject) (apigen.ListRoutingRulesResponseObject, error) {
	a, env, err := s.firewallEnv(ctx, req.Org, req.ServiceEnvId, auth.RoleViewer)
	if err != nil {
		return nil, err
	}
	rows, err := s.Store.ListRoutingRules(ctx, env.ID)
	if err != nil {
		return nil, err
	}
	items, err := s.routesView(rows)
	if err != nil {
		return nil, err
	}
	p, err := s.plans().PlanOf(ctx, a.Org.ID)
	if err != nil {
		return nil, err
	}
	lim := p.Limits.RoutingRules
	return apigen.ListRoutingRules200JSONResponse{Items: items, Limit: &lim}, nil
}

func (s *Server) ListRoutingHistory(ctx context.Context, req apigen.ListRoutingHistoryRequestObject) (apigen.ListRoutingHistoryResponseObject, error) {
	_, env, err := s.firewallEnv(ctx, req.Org, req.ServiceEnvId, auth.RoleViewer)
	if err != nil {
		return nil, err
	}
	rows, err := s.Store.ListCdnHistory(ctx, env.ID)
	if err != nil {
		return nil, err
	}
	out := apigen.ListRoutingHistory200JSONResponse{Items: []apigen.RoutingHistoryEntry{}}
	for _, h := range rows {
		out.Items = append(out.Items, apigen.RoutingHistoryEntry{Id: h.ID.String(), At: h.At, Actor: h.Actor, Text: h.Text})
	}
	return out, nil
}

func (s *Server) history(ctx context.Context, q *db.Queries, a *orgAccess, env uuid.UUID, text string) error {
	return q.InsertCdnHistory(ctx, db.InsertCdnHistoryParams{ServiceEnvID: env, OrgID: a.Org.ID, Actor: s.actorName(ctx, q, a.P), Text: text})
}

func (s *Server) CreateRoutingRule(ctx context.Context, req apigen.CreateRoutingRuleRequestObject) (apigen.CreateRoutingRuleResponseObject, error) {
	a, env, err := s.firewallEnv(ctx, req.Org, req.ServiceEnvId, auth.RoleDeveloper)
	if err != nil {
		return nil, err
	}
	r, conds, acts, err := cleanRoute(*req.Body)
	if err != nil {
		return nil, err
	}
	var row db.CdnRoute
	err = s.Store.WithTx(ctx, func(q *db.Queries) error {
		if err := q.LockCdn(ctx, env.ID); err != nil {
			return err
		}
		have, err := q.ListRoutingRules(ctx, env.ID)
		if err != nil {
			return err
		}
		p, err := s.plans().PlanOf(ctx, a.Org.ID)
		if err != nil {
			return err
		}
		if lim := p.Limits.RoutingRules; lim >= 0 && len(have)+1 > lim {
			return titled(errConflict("plan_limit", fmt.Sprintf("Your plan allows %d routing rules.", lim)), "Limit reached")
		}
		row, err = q.InsertRoute(ctx, db.InsertRouteParams{ServiceEnvID: env.ID, OrgID: a.Org.ID, Name: r.Name, Description: r.Description,
			Enabled: r.Enabled, Conditions: conds, CaseSensitive: r.CaseSensitive, Actions: acts})
		if err != nil {
			return err
		}
		if err := s.history(ctx, q, a, env.ID, "You created rule “"+r.Name+"”"); err != nil {
			return err
		}
		return s.audit(ctx, q, a.Org.ID, a.P, "cdn.route_created", "service_env", env.ID.String(), map[string]any{"name": r.Name})
	})
	if err != nil {
		return nil, err
	}
	v, err := routeView(row)
	if err != nil {
		return nil, err
	}
	return apigen.CreateRoutingRule201JSONResponse(v), nil
}

func (s *Server) UpdateRoutingRule(ctx context.Context, req apigen.UpdateRoutingRuleRequestObject) (apigen.UpdateRoutingRuleResponseObject, error) {
	a, env, err := s.firewallEnv(ctx, req.Org, req.ServiceEnvId, auth.RoleDeveloper)
	if err != nil {
		return nil, err
	}
	id, err := uuid.Parse(req.RouteId)
	if err != nil {
		return nil, errRouteNotFound()
	}
	r, conds, acts, err := cleanRoute(*req.Body)
	if err != nil {
		return nil, err
	}
	var row db.CdnRoute
	err = s.Store.WithTx(ctx, func(q *db.Queries) error {
		if err := q.LockCdn(ctx, env.ID); err != nil {
			return err
		}
		have, err := q.ListRoutingRules(ctx, env.ID)
		if err != nil {
			return err
		}
		var cur *db.CdnRoute
		for i := range have {
			if have[i].ID == id {
				cur = &have[i]
			}
		}
		if cur == nil {
			return errRouteNotFound()
		}
		row, err = q.UpdateRoute(ctx, db.UpdateRouteParams{ServiceEnvID: env.ID, ID: id, Name: r.Name, Description: r.Description,
			Enabled: r.Enabled, Conditions: conds, CaseSensitive: r.CaseSensitive, Actions: acts})
		if err != nil {
			return err
		}
		// The dashboard's two sentences: an edit and a switch are logged apart.
		same := func(a, b []byte) bool { return jsonEqual(a, b) }
		edited := cur.Name != r.Name || cur.Description != r.Description || cur.CaseSensitive != r.CaseSensitive ||
			!same(cur.Conditions, conds) || !same(cur.Actions, acts)
		if edited {
			if err := s.history(ctx, q, a, env.ID, "You updated rule “"+r.Name+"”"); err != nil {
				return err
			}
		}
		if cur.Enabled != r.Enabled {
			verb := "disabled"
			if r.Enabled {
				verb = "enabled"
			}
			if err := s.history(ctx, q, a, env.ID, "You "+verb+" rule “"+r.Name+"”"); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	v, err := routeView(row)
	if err != nil {
		return nil, err
	}
	return apigen.UpdateRoutingRule200JSONResponse(v), nil
}

func (s *Server) DeleteRoutingRule(ctx context.Context, req apigen.DeleteRoutingRuleRequestObject) (apigen.DeleteRoutingRuleResponseObject, error) {
	a, env, err := s.firewallEnv(ctx, req.Org, req.ServiceEnvId, auth.RoleDeveloper)
	if err != nil {
		return nil, err
	}
	id, err := uuid.Parse(req.RouteId)
	if err != nil {
		return nil, errRouteNotFound()
	}
	err = s.Store.WithTx(ctx, func(q *db.Queries) error {
		if err := q.LockCdn(ctx, env.ID); err != nil {
			return err
		}
		name, err := q.DeleteRoute(ctx, db.DeleteRouteParams{ServiceEnvID: env.ID, ID: id})
		if err != nil {
			if errors.Is(store.NotFound(err), store.ErrNotFound) {
				return errRouteNotFound()
			}
			return err
		}
		return s.history(ctx, q, a, env.ID, "You deleted rule “"+name+"”")
	})
	if err != nil {
		return nil, err
	}
	return apigen.DeleteRoutingRule204Response{}, nil
}

func (s *Server) ReorderRoutingRules(ctx context.Context, req apigen.ReorderRoutingRulesRequestObject) (apigen.ReorderRoutingRulesResponseObject, error) {
	a, env, err := s.firewallEnv(ctx, req.Org, req.ServiceEnvId, auth.RoleDeveloper)
	if err != nil {
		return nil, err
	}
	bad := titled(errBadRequest("bad_order", "List every routing rule exactly once."), "Bad order")
	var rows []db.CdnRoute
	err = s.Store.WithTx(ctx, func(q *db.Queries) error {
		if err := q.LockCdn(ctx, env.ID); err != nil {
			return err
		}
		have, err := q.ListRoutingRules(ctx, env.ID)
		if err != nil {
			return err
		}
		ids := req.Body.Ids
		if len(ids) != len(have) {
			return bad
		}
		known := map[string]bool{}
		for _, r := range have {
			known[r.ID.String()] = true
		}
		seen := map[string]bool{}
		for _, id := range ids {
			if !known[id] || seen[id] {
				return bad
			}
			seen[id] = true
		}
		for i, id := range ids {
			if err := q.SetRoutePosition(ctx, db.SetRoutePositionParams{ServiceEnvID: env.ID, ID: uuid.MustParse(id), Position: int32(i + 1)}); err != nil { //nolint:gosec // bounded by the rule count
				return err
			}
		}
		if err := s.history(ctx, q, a, env.ID, "You changed the order of the routing rules"); err != nil {
			return err
		}
		rows, err = q.ListRoutingRules(ctx, env.ID)
		return err
	})
	if err != nil {
		return nil, err
	}
	items, err := s.routesView(rows)
	if err != nil {
		return nil, err
	}
	return apigen.ReorderRoutingRules200JSONResponse{Items: items}, nil
}

// jsonEqual compares two JSON documents by value.
func jsonEqual(a, b []byte) bool {
	var x, y any
	if json.Unmarshal(a, &x) != nil || json.Unmarshal(b, &y) != nil {
		return string(a) == string(b)
	}
	ra, _ := json.Marshal(x)
	rb, _ := json.Marshal(y)
	return string(ra) == string(rb)
}

// RegisterCdnTasks adds the CDN's periodic work.
func (s *Server) RegisterCdnTasks(r *background.Runner) {
	r.Add(background.Task{Name: "cdn-prune", Every: time.Hour, Run: func(ctx context.Context) error {
		return s.Store.PruneCdn(ctx, time.Now().Add(-90*24*time.Hour))
	}})
}
