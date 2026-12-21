package api

// Operations of the `firewall` area that the dashboard calls and this server does not serve yet.
// Each answers 501 until its phase of control-plane/PLAN.md (Round 5) replaces it with a handler file.

import (
	"context"

	"transform-deploy/control-plane/internal/api/apigen"
)

func (s *Server) SetAttackMode(ctx context.Context, request apigen.SetAttackModeRequestObject) (apigen.SetAttackModeResponseObject, error) {
	return nil, errNotImplemented("setAttackMode")
}

func (s *Server) ListFirewallAudit(ctx context.Context, request apigen.ListFirewallAuditRequestObject) (apigen.ListFirewallAuditResponseObject, error) {
	return nil, errNotImplemented("listFirewallAudit")
}

func (s *Server) GetFirewallBots(ctx context.Context, request apigen.GetFirewallBotsRequestObject) (apigen.GetFirewallBotsResponseObject, error) {
	return nil, errNotImplemented("getFirewallBots")
}

func (s *Server) GetFirewallConfig(ctx context.Context, request apigen.GetFirewallConfigRequestObject) (apigen.GetFirewallConfigResponseObject, error) {
	return nil, errNotImplemented("getFirewallConfig")
}

func (s *Server) PutFirewallDraft(ctx context.Context, request apigen.PutFirewallDraftRequestObject) (apigen.PutFirewallDraftResponseObject, error) {
	return nil, errNotImplemented("putFirewallDraft")
}

func (s *Server) DiscardFirewallDraft(ctx context.Context, request apigen.DiscardFirewallDraftRequestObject) (apigen.DiscardFirewallDraftResponseObject, error) {
	return nil, errNotImplemented("discardFirewallDraft")
}

func (s *Server) ListPersistentActions(ctx context.Context, request apigen.ListPersistentActionsRequestObject) (apigen.ListPersistentActionsResponseObject, error) {
	return nil, errNotImplemented("listPersistentActions")
}

func (s *Server) RemovePersistentAction(ctx context.Context, request apigen.RemovePersistentActionRequestObject) (apigen.RemovePersistentActionResponseObject, error) {
	return nil, errNotImplemented("removePersistentAction")
}

func (s *Server) PublishFirewall(ctx context.Context, request apigen.PublishFirewallRequestObject) (apigen.PublishFirewallResponseObject, error) {
	return nil, errNotImplemented("publishFirewall")
}

func (s *Server) GetFirewallTraffic(ctx context.Context, request apigen.GetFirewallTrafficRequestObject) (apigen.GetFirewallTrafficResponseObject, error) {
	return nil, errNotImplemented("getFirewallTraffic")
}
