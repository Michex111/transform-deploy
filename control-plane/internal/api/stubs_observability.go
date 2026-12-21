package api

// Operations of the `observability` area that the dashboard calls and this server does not serve yet.
// Each answers 501 until its phase of control-plane/PLAN.md (Round 5) replaces it with a handler file.

import (
	"context"

	"transform-deploy/control-plane/internal/api/apigen"
)

func (s *Server) ListAlerts(ctx context.Context, request apigen.ListAlertsRequestObject) (apigen.ListAlertsResponseObject, error) {
	return nil, errNotImplemented("listAlerts")
}

func (s *Server) CreateAlert(ctx context.Context, request apigen.CreateAlertRequestObject) (apigen.CreateAlertResponseObject, error) {
	return nil, errNotImplemented("createAlert")
}

func (s *Server) DeleteAlert(ctx context.Context, request apigen.DeleteAlertRequestObject) (apigen.DeleteAlertResponseObject, error) {
	return nil, errNotImplemented("deleteAlert")
}

func (s *Server) UpdateAlert(ctx context.Context, request apigen.UpdateAlertRequestObject) (apigen.UpdateAlertResponseObject, error) {
	return nil, errNotImplemented("updateAlert")
}

func (s *Server) ListNotebooks(ctx context.Context, request apigen.ListNotebooksRequestObject) (apigen.ListNotebooksResponseObject, error) {
	return nil, errNotImplemented("listNotebooks")
}

func (s *Server) CreateNotebook(ctx context.Context, request apigen.CreateNotebookRequestObject) (apigen.CreateNotebookResponseObject, error) {
	return nil, errNotImplemented("createNotebook")
}

func (s *Server) DeleteNotebook(ctx context.Context, request apigen.DeleteNotebookRequestObject) (apigen.DeleteNotebookResponseObject, error) {
	return nil, errNotImplemented("deleteNotebook")
}

func (s *Server) GetNotebook(ctx context.Context, request apigen.GetNotebookRequestObject) (apigen.GetNotebookResponseObject, error) {
	return nil, errNotImplemented("getNotebook")
}

func (s *Server) UpdateNotebook(ctx context.Context, request apigen.UpdateNotebookRequestObject) (apigen.UpdateNotebookResponseObject, error) {
	return nil, errNotImplemented("updateNotebook")
}

func (s *Server) RunObservabilityQuery(ctx context.Context, request apigen.RunObservabilityQueryRequestObject) (apigen.RunObservabilityQueryResponseObject, error) {
	return nil, errNotImplemented("runObservabilityQuery")
}

func (s *Server) GetObservabilitySummary(ctx context.Context, request apigen.GetObservabilitySummaryRequestObject) (apigen.GetObservabilitySummaryResponseObject, error) {
	return nil, errNotImplemented("getObservabilitySummary")
}
