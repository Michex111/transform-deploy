package api

// Operations of the `analytics` area that the dashboard calls and this server does not serve yet.
// Each answers 501 until its phase of control-plane/PLAN.md (Round 5) replaces it with a handler file.

import (
	"context"

	"transform-deploy/control-plane/internal/api/apigen"
)

func (s *Server) GetAnalytics(ctx context.Context, request apigen.GetAnalyticsRequestObject) (apigen.GetAnalyticsResponseObject, error) {
	return nil, errNotImplemented("getAnalytics")
}

func (s *Server) GetAnalyticsConfig(ctx context.Context, request apigen.GetAnalyticsConfigRequestObject) (apigen.GetAnalyticsConfigResponseObject, error) {
	return nil, errNotImplemented("getAnalyticsConfig")
}

func (s *Server) PutAnalyticsConfig(ctx context.Context, request apigen.PutAnalyticsConfigRequestObject) (apigen.PutAnalyticsConfigResponseObject, error) {
	return nil, errNotImplemented("putAnalyticsConfig")
}
