package api

// Operations of the `traces` area that the dashboard calls and this server does not serve yet.
// Each answers 501 until its phase of control-plane/PLAN.md (Round 5) replaces it with a handler file.

import (
	"context"

	"transform-deploy/control-plane/internal/api/apigen"
)

func (s *Server) ListTraces(ctx context.Context, request apigen.ListTracesRequestObject) (apigen.ListTracesResponseObject, error) {
	return nil, errNotImplemented("listTraces")
}

func (s *Server) GetTrace(ctx context.Context, request apigen.GetTraceRequestObject) (apigen.GetTraceResponseObject, error) {
	return nil, errNotImplemented("getTrace")
}

func (s *Server) GetTracingConfig(ctx context.Context, request apigen.GetTracingConfigRequestObject) (apigen.GetTracingConfigResponseObject, error) {
	return nil, errNotImplemented("getTracingConfig")
}
