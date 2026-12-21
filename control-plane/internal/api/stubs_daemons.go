package api

// Operations of the `daemons` area that the dashboard calls and this server does not serve yet.
// Each answers 501 until its phase of control-plane/PLAN.md (Round 5) replaces it with a handler file.

import (
	"context"

	"transform-deploy/control-plane/internal/api/apigen"
)

func (s *Server) ListDaemons(ctx context.Context, request apigen.ListDaemonsRequestObject) (apigen.ListDaemonsResponseObject, error) {
	return nil, errNotImplemented("listDaemons")
}
