package api

// Operations of the `sandboxes` area that the dashboard calls and this server does not serve yet.
// Each answers 501 until its phase of control-plane/PLAN.md (Round 5) replaces it with a handler file.

import (
	"context"

	"transform-deploy/control-plane/internal/api/apigen"
)

func (s *Server) GetSandboxUsage(ctx context.Context, request apigen.GetSandboxUsageRequestObject) (apigen.GetSandboxUsageResponseObject, error) {
	return nil, errNotImplemented("getSandboxUsage")
}

func (s *Server) ListSandboxes(ctx context.Context, request apigen.ListSandboxesRequestObject) (apigen.ListSandboxesResponseObject, error) {
	return nil, errNotImplemented("listSandboxes")
}

func (s *Server) CreateSandbox(ctx context.Context, request apigen.CreateSandboxRequestObject) (apigen.CreateSandboxResponseObject, error) {
	return nil, errNotImplemented("createSandbox")
}

func (s *Server) DeleteSandbox(ctx context.Context, request apigen.DeleteSandboxRequestObject) (apigen.DeleteSandboxResponseObject, error) {
	return nil, errNotImplemented("deleteSandbox")
}

func (s *Server) GetSandbox(ctx context.Context, request apigen.GetSandboxRequestObject) (apigen.GetSandboxResponseObject, error) {
	return nil, errNotImplemented("getSandbox")
}

func (s *Server) SetSandboxEnv(ctx context.Context, request apigen.SetSandboxEnvRequestObject) (apigen.SetSandboxEnvResponseObject, error) {
	return nil, errNotImplemented("setSandboxEnv")
}

func (s *Server) ExtendSandbox(ctx context.Context, request apigen.ExtendSandboxRequestObject) (apigen.ExtendSandboxResponseObject, error) {
	return nil, errNotImplemented("extendSandbox")
}

func (s *Server) GetSandboxLogs(ctx context.Context, request apigen.GetSandboxLogsRequestObject) (apigen.GetSandboxLogsResponseObject, error) {
	return nil, errNotImplemented("getSandboxLogs")
}

func (s *Server) CreateSandboxShellTicket(ctx context.Context, request apigen.CreateSandboxShellTicketRequestObject) (apigen.CreateSandboxShellTicketResponseObject, error) {
	return nil, errNotImplemented("createSandboxShellTicket")
}

func (s *Server) SnapshotSandbox(ctx context.Context, request apigen.SnapshotSandboxRequestObject) (apigen.SnapshotSandboxResponseObject, error) {
	return nil, errNotImplemented("snapshotSandbox")
}

func (s *Server) StopSandbox(ctx context.Context, request apigen.StopSandboxRequestObject) (apigen.StopSandboxResponseObject, error) {
	return nil, errNotImplemented("stopSandbox")
}

func (s *Server) ListSnapshots(ctx context.Context, request apigen.ListSnapshotsRequestObject) (apigen.ListSnapshotsResponseObject, error) {
	return nil, errNotImplemented("listSnapshots")
}

func (s *Server) DeleteSnapshot(ctx context.Context, request apigen.DeleteSnapshotRequestObject) (apigen.DeleteSnapshotResponseObject, error) {
	return nil, errNotImplemented("deleteSnapshot")
}
