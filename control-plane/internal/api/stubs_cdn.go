package api

// Operations of the `cdn` area that the dashboard calls and this server does not serve yet.
// Each answers 501 until its phase of control-plane/PLAN.md (Round 5) replaces it with a handler file.

import (
	"context"

	"transform-deploy/control-plane/internal/api/apigen"
)

func (s *Server) PurgeCache(ctx context.Context, request apigen.PurgeCacheRequestObject) (apigen.PurgeCacheResponseObject, error) {
	return nil, errNotImplemented("purgeCache")
}

func (s *Server) ListPurges(ctx context.Context, request apigen.ListPurgesRequestObject) (apigen.ListPurgesResponseObject, error) {
	return nil, errNotImplemented("listPurges")
}

func (s *Server) ListRedirects(ctx context.Context, request apigen.ListRedirectsRequestObject) (apigen.ListRedirectsResponseObject, error) {
	return nil, errNotImplemented("listRedirects")
}

func (s *Server) CreateRedirect(ctx context.Context, request apigen.CreateRedirectRequestObject) (apigen.CreateRedirectResponseObject, error) {
	return nil, errNotImplemented("createRedirect")
}

func (s *Server) ImportRedirects(ctx context.Context, request apigen.ImportRedirectsRequestObject) (apigen.ImportRedirectsResponseObject, error) {
	return nil, errNotImplemented("importRedirects")
}

func (s *Server) DeleteRedirect(ctx context.Context, request apigen.DeleteRedirectRequestObject) (apigen.DeleteRedirectResponseObject, error) {
	return nil, errNotImplemented("deleteRedirect")
}

func (s *Server) UpdateRedirect(ctx context.Context, request apigen.UpdateRedirectRequestObject) (apigen.UpdateRedirectResponseObject, error) {
	return nil, errNotImplemented("updateRedirect")
}

func (s *Server) ListRoutingRules(ctx context.Context, request apigen.ListRoutingRulesRequestObject) (apigen.ListRoutingRulesResponseObject, error) {
	return nil, errNotImplemented("listRoutingRules")
}

func (s *Server) CreateRoutingRule(ctx context.Context, request apigen.CreateRoutingRuleRequestObject) (apigen.CreateRoutingRuleResponseObject, error) {
	return nil, errNotImplemented("createRoutingRule")
}

func (s *Server) ListRoutingHistory(ctx context.Context, request apigen.ListRoutingHistoryRequestObject) (apigen.ListRoutingHistoryResponseObject, error) {
	return nil, errNotImplemented("listRoutingHistory")
}

func (s *Server) ReorderRoutingRules(ctx context.Context, request apigen.ReorderRoutingRulesRequestObject) (apigen.ReorderRoutingRulesResponseObject, error) {
	return nil, errNotImplemented("reorderRoutingRules")
}

func (s *Server) DeleteRoutingRule(ctx context.Context, request apigen.DeleteRoutingRuleRequestObject) (apigen.DeleteRoutingRuleResponseObject, error) {
	return nil, errNotImplemented("deleteRoutingRule")
}

func (s *Server) UpdateRoutingRule(ctx context.Context, request apigen.UpdateRoutingRuleRequestObject) (apigen.UpdateRoutingRuleResponseObject, error) {
	return nil, errNotImplemented("updateRoutingRule")
}

func (s *Server) GetCdnSummary(ctx context.Context, request apigen.GetCdnSummaryRequestObject) (apigen.GetCdnSummaryResponseObject, error) {
	return nil, errNotImplemented("getCdnSummary")
}
