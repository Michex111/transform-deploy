package api

// Operations of the `deployments` area that the dashboard calls and this server does not serve yet.
// Each answers 501 until its phase of control-plane/PLAN.md (Round 5) replaces it with a handler file.

import (
	"context"

	"transform-deploy/control-plane/internal/api/apigen"
)

func (s *Server) WakeServiceEnv(ctx context.Context, request apigen.WakeServiceEnvRequestObject) (apigen.WakeServiceEnvResponseObject, error) {
	return nil, errNotImplemented("wakeServiceEnv")
}
