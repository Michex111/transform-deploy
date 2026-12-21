package api

// Operations of the `webhooks` area that the dashboard calls and this server does not serve yet.
// Each answers 501 until its phase of control-plane/PLAN.md (Round 5) replaces it with a handler file.

import (
	"context"

	"transform-deploy/control-plane/internal/api/apigen"
)

func (s *Server) ListWebhooks(ctx context.Context, request apigen.ListWebhooksRequestObject) (apigen.ListWebhooksResponseObject, error) {
	return nil, errNotImplemented("listWebhooks")
}

func (s *Server) CreateWebhook(ctx context.Context, request apigen.CreateWebhookRequestObject) (apigen.CreateWebhookResponseObject, error) {
	return nil, errNotImplemented("createWebhook")
}

func (s *Server) DeleteWebhook(ctx context.Context, request apigen.DeleteWebhookRequestObject) (apigen.DeleteWebhookResponseObject, error) {
	return nil, errNotImplemented("deleteWebhook")
}

func (s *Server) UpdateWebhook(ctx context.Context, request apigen.UpdateWebhookRequestObject) (apigen.UpdateWebhookResponseObject, error) {
	return nil, errNotImplemented("updateWebhook")
}

func (s *Server) ListWebhookDeliveries(ctx context.Context, request apigen.ListWebhookDeliveriesRequestObject) (apigen.ListWebhookDeliveriesResponseObject, error) {
	return nil, errNotImplemented("listWebhookDeliveries")
}

func (s *Server) TestWebhook(ctx context.Context, request apigen.TestWebhookRequestObject) (apigen.TestWebhookResponseObject, error) {
	return nil, errNotImplemented("testWebhook")
}
