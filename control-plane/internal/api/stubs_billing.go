package api

// Operations of the `billing` area that the dashboard calls and this server does not serve yet.
// Each answers 501 until its phase of control-plane/PLAN.md (Round 5) replaces it with a handler file.

import (
	"context"

	"transform-deploy/control-plane/internal/api/apigen"
)

func (s *Server) GetBilling(ctx context.Context, request apigen.GetBillingRequestObject) (apigen.GetBillingResponseObject, error) {
	return nil, errNotImplemented("getBilling")
}

func (s *Server) UpdateBilling(ctx context.Context, request apigen.UpdateBillingRequestObject) (apigen.UpdateBillingResponseObject, error) {
	return nil, errNotImplemented("updateBilling")
}

func (s *Server) CancelSubscription(ctx context.Context, request apigen.CancelSubscriptionRequestObject) (apigen.CancelSubscriptionResponseObject, error) {
	return nil, errNotImplemented("cancelSubscription")
}

func (s *Server) StartCheckout(ctx context.Context, request apigen.StartCheckoutRequestObject) (apigen.StartCheckoutResponseObject, error) {
	return nil, errNotImplemented("startCheckout")
}

func (s *Server) OpenBillingPortal(ctx context.Context, request apigen.OpenBillingPortalRequestObject) (apigen.OpenBillingPortalResponseObject, error) {
	return nil, errNotImplemented("openBillingPortal")
}

func (s *Server) GetSpend(ctx context.Context, request apigen.GetSpendRequestObject) (apigen.GetSpendResponseObject, error) {
	return nil, errNotImplemented("getSpend")
}

func (s *Server) SetSpend(ctx context.Context, request apigen.SetSpendRequestObject) (apigen.SetSpendResponseObject, error) {
	return nil, errNotImplemented("setSpend")
}

func (s *Server) ListInvoices(ctx context.Context, request apigen.ListInvoicesRequestObject) (apigen.ListInvoicesResponseObject, error) {
	return nil, errNotImplemented("listInvoices")
}

func (s *Server) GetInvoicePdf(ctx context.Context, request apigen.GetInvoicePdfRequestObject) (apigen.GetInvoicePdfResponseObject, error) {
	return nil, errNotImplemented("getInvoicePdf")
}
