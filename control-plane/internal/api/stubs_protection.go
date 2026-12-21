package api

// Operations of the `protection` area that the dashboard calls and this server does not serve yet.
// Each answers 501 until its phase of control-plane/PLAN.md (Round 5) replaces it with a handler file.

import (
	"context"

	"transform-deploy/control-plane/internal/api/apigen"
)

func (s *Server) GetProjectProtection(ctx context.Context, request apigen.GetProjectProtectionRequestObject) (apigen.GetProjectProtectionResponseObject, error) {
	return nil, errNotImplemented("getProjectProtection")
}

func (s *Server) SetProjectProtection(ctx context.Context, request apigen.SetProjectProtectionRequestObject) (apigen.SetProjectProtectionResponseObject, error) {
	return nil, errNotImplemented("setProjectProtection")
}

func (s *Server) GetProtection(ctx context.Context, request apigen.GetProtectionRequestObject) (apigen.GetProtectionResponseObject, error) {
	return nil, errNotImplemented("getProtection")
}

func (s *Server) SetProtection(ctx context.Context, request apigen.SetProtectionRequestObject) (apigen.SetProtectionResponseObject, error) {
	return nil, errNotImplemented("setProtection")
}
