package api

// Operations of the `account` area that the dashboard calls and this server does not serve yet.
// Each answers 501 until its phase of control-plane/PLAN.md (Round 5) replaces it with a handler file.

import (
	"context"

	"transform-deploy/control-plane/internal/api/apigen"
)

func (s *Server) AcceptInvite(ctx context.Context, request apigen.AcceptInviteRequestObject) (apigen.AcceptInviteResponseObject, error) {
	return nil, errNotImplemented("acceptInvite")
}

func (s *Server) DeclineInvite(ctx context.Context, request apigen.DeclineInviteRequestObject) (apigen.DeclineInviteResponseObject, error) {
	return nil, errNotImplemented("declineInvite")
}

func (s *Server) DeleteMe(ctx context.Context, request apigen.DeleteMeRequestObject) (apigen.DeleteMeResponseObject, error) {
	return nil, errNotImplemented("deleteMe")
}

func (s *Server) UpdateMe(ctx context.Context, request apigen.UpdateMeRequestObject) (apigen.UpdateMeResponseObject, error) {
	return nil, errNotImplemented("updateMe")
}

func (s *Server) ListIdentities(ctx context.Context, request apigen.ListIdentitiesRequestObject) (apigen.ListIdentitiesResponseObject, error) {
	return nil, errNotImplemented("listIdentities")
}

func (s *Server) UnlinkIdentity(ctx context.Context, request apigen.UnlinkIdentityRequestObject) (apigen.UnlinkIdentityResponseObject, error) {
	return nil, errNotImplemented("unlinkIdentity")
}

func (s *Server) LinkIdentity(ctx context.Context, request apigen.LinkIdentityRequestObject) (apigen.LinkIdentityResponseObject, error) {
	return nil, errNotImplemented("linkIdentity")
}

func (s *Server) ListMyInvites(ctx context.Context, request apigen.ListMyInvitesRequestObject) (apigen.ListMyInvitesResponseObject, error) {
	return nil, errNotImplemented("listMyInvites")
}

func (s *Server) GetNotificationPrefs(ctx context.Context, request apigen.GetNotificationPrefsRequestObject) (apigen.GetNotificationPrefsResponseObject, error) {
	return nil, errNotImplemented("getNotificationPrefs")
}

func (s *Server) SetNotificationPrefs(ctx context.Context, request apigen.SetNotificationPrefsRequestObject) (apigen.SetNotificationPrefsResponseObject, error) {
	return nil, errNotImplemented("setNotificationPrefs")
}

func (s *Server) ListPersonalTokens(ctx context.Context, request apigen.ListPersonalTokensRequestObject) (apigen.ListPersonalTokensResponseObject, error) {
	return nil, errNotImplemented("listPersonalTokens")
}

func (s *Server) CreatePersonalToken(ctx context.Context, request apigen.CreatePersonalTokenRequestObject) (apigen.CreatePersonalTokenResponseObject, error) {
	return nil, errNotImplemented("createPersonalToken")
}

func (s *Server) DeletePersonalToken(ctx context.Context, request apigen.DeletePersonalTokenRequestObject) (apigen.DeletePersonalTokenResponseObject, error) {
	return nil, errNotImplemented("deletePersonalToken")
}
