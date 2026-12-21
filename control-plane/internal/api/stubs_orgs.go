package api

// Operations of the `orgs` area that the dashboard calls and this server does not serve yet.
// Each answers 501 until its phase of control-plane/PLAN.md (Round 5) replaces it with a handler file.

import (
	"context"

	"transform-deploy/control-plane/internal/api/apigen"
)

func (s *Server) DeleteOrg(ctx context.Context, request apigen.DeleteOrgRequestObject) (apigen.DeleteOrgResponseObject, error) {
	return nil, errNotImplemented("deleteOrg")
}

func (s *Server) GetOrgUsage(ctx context.Context, request apigen.GetOrgUsageRequestObject) (apigen.GetOrgUsageResponseObject, error) {
	return nil, errNotImplemented("getOrgUsage")
}
