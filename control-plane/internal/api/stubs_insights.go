package api

// Operations of the `insights` area that the dashboard calls and this server does not serve yet.
// Each answers 501 until its phase of control-plane/PLAN.md (Round 5) replaces it with a handler file.

import (
	"context"

	"transform-deploy/control-plane/internal/api/apigen"
)

func (s *Server) GetInsights(ctx context.Context, request apigen.GetInsightsRequestObject) (apigen.GetInsightsResponseObject, error) {
	return nil, errNotImplemented("getInsights")
}

func (s *Server) GetInsightsConfig(ctx context.Context, request apigen.GetInsightsConfigRequestObject) (apigen.GetInsightsConfigResponseObject, error) {
	return nil, errNotImplemented("getInsightsConfig")
}

func (s *Server) PutInsightsConfig(ctx context.Context, request apigen.PutInsightsConfigRequestObject) (apigen.PutInsightsConfigResponseObject, error) {
	return nil, errNotImplemented("putInsightsConfig")
}
