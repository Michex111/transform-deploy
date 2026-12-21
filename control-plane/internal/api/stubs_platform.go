package api

// Operations of the `platform` area that the dashboard calls and this server does not serve yet.
// Each answers 501 until its phase of control-plane/PLAN.md (Round 5) replaces it with a handler file.

import (
	"context"

	"transform-deploy/control-plane/internal/api/apigen"
)

func (s *Server) GetPlatformLimits(ctx context.Context, request apigen.GetPlatformLimitsRequestObject) (apigen.GetPlatformLimitsResponseObject, error) {
	return nil, errNotImplemented("getPlatformLimits")
}

func (s *Server) GetEdgeSummary(ctx context.Context, request apigen.GetEdgeSummaryRequestObject) (apigen.GetEdgeSummaryResponseObject, error) {
	return nil, errNotImplemented("getEdgeSummary")
}
