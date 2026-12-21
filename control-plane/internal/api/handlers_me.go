package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"transform-deploy/control-plane/internal/api/apigen"
	"transform-deploy/control-plane/internal/auth"
	"transform-deploy/control-plane/internal/store"
	"transform-deploy/control-plane/internal/store/db"
	"transform-deploy/control-plane/internal/webhooks"
)

// The signed-in person's own account: default team, personal access tokens, invitations, linked sign-in methods,
// notification preferences, deleting the account. Each sentence a refusal carries is the dashboard's.

// fullAccount refuses what a personal access token or an API key may not do to the account that owns it (mint more
// tokens, delete the account): those need a sign-in.
func fullAccount(p *auth.Principal) error {
	if p.Method == auth.MethodAPIKey {
		return errForbidden("sign_in_required", "this needs you to be signed in, not a token")
	}
	return nil
}

func (s *Server) UpdateMe(ctx context.Context, req apigen.UpdateMeRequestObject) (apigen.UpdateMeResponseObject, error) {
	p, err := principal(ctx)
	if err != nil {
		return nil, err
	}
	var org uuid.NullUUID
	if d := req.Body.DefaultOrg; d != nil && *d != "" {
		o, err := s.Store.GetOrgBySlug(ctx, *d)
		if err == nil && p.InScope(o.ID) {
			if _, rerr := s.Store.GetMemberRole(ctx, db.GetMemberRoleParams{OrgID: o.ID, UserID: p.UserID}); rerr == nil {
				org = uuid.NullUUID{UUID: o.ID, Valid: true}
			}
		}
		if !org.Valid {
			e := errUnprocessable("not_your_team", "Pick one of the teams you belong to.")
			e.Title = "Not your team"
			return nil, e
		}
	}
	if err := s.Store.SetDefaultOrg(ctx, db.SetDefaultOrgParams{ID: p.UserID, DefaultOrgID: org}); err != nil {
		return nil, err
	}
	me, err := s.GetMe(ctx, apigen.GetMeRequestObject{})
	if err != nil {
		return nil, err
	}
	return apigen.UpdateMe200JSONResponse(me.(apigen.GetMe200JSONResponse)), nil
}

// deletedAccount ends the response with 204 and clears the session cookie.
type deletedAccount struct{ s *auth.Sessions }

func (r deletedAccount) VisitDeleteMeResponse(w http.ResponseWriter) error {
	if r.s != nil {
		r.s.ClearCookie(w)
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// DeleteMe closes the person's account here. The login itself belongs to transform-identity, which this server cannot
// tell, so the local account is disabled (it can never sign in to this platform again) rather than forgotten: its
// sessions, tokens and GitHub link go, it leaves every team it shares with others, and teams it alone belongs to stay
// with it until they are deleted.
func (s *Server) DeleteMe(ctx context.Context, req apigen.DeleteMeRequestObject) (apigen.DeleteMeResponseObject, error) {
	p, err := principal(ctx)
	if err != nil {
		return nil, err
	}
	if err := fullAccount(p); err != nil {
		return nil, err
	}
	u, err := s.Store.GetUser(ctx, p.UserID)
	if err != nil {
		return nil, err
	}
	if req.Body == nil || req.Body.Confirm != u.Username {
		e := errBadRequest("not_confirmed", "Type your username, "+u.Username+", to confirm.")
		e.Title = "Not confirmed"
		return nil, e
	}
	err = s.Store.WithTx(ctx, func(q *db.Queries) error {
		owned, err := q.ListSoleOwnedOrgsWithOthers(ctx, p.UserID)
		if err != nil {
			return err
		}
		if len(owned) > 0 {
			e := errConflict("sole_owner", "You are the only owner of a team that has other members. Hand it over or delete it first.")
			e.Title = "You own a team"
			return e
		}
		orgs, err := q.ListOrgsForUser(ctx, p.UserID)
		if err != nil {
			return err
		}
		for _, o := range orgs {
			if err := s.audit(ctx, q, o.ID, p, "member.left", "user", p.UserID.String(), map[string]any{"reason": "account deleted"}); err != nil {
				return err
			}
		}
		if err := q.LeaveSharedOrgs(ctx, p.UserID); err != nil {
			return err
		}
		if err := q.DeletePersonalTokensOfUser(ctx, p.UserID); err != nil {
			return err
		}
		if err := q.DeleteSessionsForUser(ctx, p.UserID); err != nil {
			return err
		}
		return q.DisableUser(ctx, p.UserID)
	})
	if err != nil {
		return nil, err
	}
	return deletedAccount{s: s.Sessions}, nil
}

// --------------------------------------------------------------------- personal access tokens

const maxTokenDays = 365

func toPersonalToken(t db.ListPersonalTokensRow) apigen.PersonalToken {
	scope := "full"
	if t.OrgSlug != nil {
		scope = *t.OrgSlug
	}
	return apigen.PersonalToken{Id: t.ID.String(), Name: t.Name, Scope: scope, Hint: t.TokenHint, CreatedAt: t.CreatedAt,
		LastUsedAt: t.LastUsedAt, ExpiresAt: t.ExpiresAt}
}

func (s *Server) ListPersonalTokens(ctx context.Context, _ apigen.ListPersonalTokensRequestObject) (apigen.ListPersonalTokensResponseObject, error) {
	p, err := principal(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := s.Store.ListPersonalTokens(ctx, p.UserID)
	if err != nil {
		return nil, err
	}
	out := apigen.ListPersonalTokens200JSONResponse{Items: make([]apigen.PersonalToken, 0, len(rows))}
	for _, r := range rows {
		out.Items = append(out.Items, toPersonalToken(r))
	}
	return out, nil
}

func (s *Server) CreatePersonalToken(ctx context.Context, req apigen.CreatePersonalTokenRequestObject) (apigen.CreatePersonalTokenResponseObject, error) {
	p, err := principal(ctx)
	if err != nil {
		return nil, err
	}
	if err := fullAccount(p); err != nil {
		return nil, err
	}
	name := strings.TrimSpace(req.Body.Name)
	if name == "" || len([]rune(name)) > 64 {
		return nil, titled(errUnprocessable("bad_name", "Give the token a name of up to 64 characters."), "Bad name")
	}
	var org uuid.NullUUID
	scope := "full"
	if req.Body.Scope != nil && *req.Body.Scope != "" && *req.Body.Scope != "full" {
		scope = *req.Body.Scope
		o, err := s.Store.GetOrgBySlug(ctx, scope)
		if err == nil {
			if _, rerr := s.Store.GetMemberRole(ctx, db.GetMemberRoleParams{OrgID: o.ID, UserID: p.UserID}); rerr == nil {
				org = uuid.NullUUID{UUID: o.ID, Valid: true}
			}
		}
		if !org.Valid {
			return nil, titled(errUnprocessable("bad_scope", "A token covers every team you belong to (full) or one of them."), "Bad scope")
		}
	}
	var expires *time.Time
	if d := req.Body.ExpiresInDays; d != nil {
		if *d < 1 || *d > maxTokenDays {
			return nil, titled(errUnprocessable("bad_expiry", "A token lasts 1 to 365 days, or does not expire."), "Bad expiry")
		}
		t := time.Now().UTC().Add(time.Duration(*d) * 24 * time.Hour)
		expires = &t
	}
	value, err := auth.NewPersonalToken()
	if err != nil {
		return nil, err
	}
	var row db.PersonalToken
	err = s.Store.WithTx(ctx, func(q *db.Queries) error {
		var err error
		row, err = q.InsertPersonalToken(ctx, db.InsertPersonalTokenParams{
			UserID: p.UserID, OrgID: org, Name: name, TokenHash: auth.HashPersonalToken(value), TokenHint: value[len(value)-4:], ExpiresAt: expires,
		})
		if err != nil {
			return err
		}
		// The token's value never reaches the audit log; its id and scope do.
		auditOrg := uuid.Nil
		if org.Valid {
			auditOrg = org.UUID
		}
		return s.audit(ctx, q, auditOrg, p, "token.created", "personal_token", row.ID.String(), map[string]any{"name": name, "scope": scope})
	})
	if err != nil {
		return nil, err
	}
	view := apigen.PersonalToken{Id: row.ID.String(), Name: row.Name, Scope: scope, Hint: row.TokenHint, CreatedAt: row.CreatedAt, ExpiresAt: row.ExpiresAt}
	return apigen.CreatePersonalToken201JSONResponse{Token: view, Value: value}, nil
}

func (s *Server) DeletePersonalToken(ctx context.Context, req apigen.DeletePersonalTokenRequestObject) (apigen.DeletePersonalTokenResponseObject, error) {
	p, err := principal(ctx)
	if err != nil {
		return nil, err
	}
	if err := fullAccount(p); err != nil {
		return nil, err
	}
	id, err := uuid.Parse(req.TokenId)
	notFound := titled(errNotFound("token_not_found", "There is no such token."), "Token not found")
	if err != nil {
		return nil, notFound
	}
	n, err := s.Store.DeletePersonalToken(ctx, db.DeletePersonalTokenParams{ID: id, UserID: p.UserID})
	if err != nil {
		return nil, err
	}
	if n == 0 {
		return nil, notFound
	}
	if err := s.audit(ctx, s.Store.Queries, uuid.Nil, p, "token.revoked", "personal_token", id.String(), nil); err != nil {
		return nil, err
	}
	return apigen.DeletePersonalToken204Response{}, nil
}

// --------------------------------------------------------------------- invitations

func (s *Server) ListMyInvites(ctx context.Context, _ apigen.ListMyInvitesRequestObject) (apigen.ListMyInvitesResponseObject, error) {
	p, err := principal(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := s.Store.ListOpenInvitesForUser(ctx, p.UserID)
	if err != nil {
		return nil, err
	}
	out := apigen.ListMyInvites200JSONResponse{Items: make([]apigen.Invite, 0, len(rows))}
	for _, r := range rows {
		iv := apigen.Invite{Id: r.ID.String(), Role: apigen.InviteRole(r.Role), InvitedBy: r.InvitedByName, CreatedAt: r.CreatedAt}
		iv.Org.Slug, iv.Org.Name = r.OrgSlug, r.OrgName
		out.Items = append(out.Items, iv)
	}
	return out, nil
}

var errInviteGone = titled(errNotFound("invite_not_found", "It may have been withdrawn."), "Invitation not found")

// answerInvite takes an open invitation addressed to the caller's e-mail and runs fn on it in a transaction.
func (s *Server) answerInvite(ctx context.Context, rawID string, fn func(q *db.Queries, p *auth.Principal, iv db.Invite) error) error {
	p, err := principal(ctx)
	if err != nil {
		return err
	}
	if err := fullAccount(p); err != nil {
		return err
	}
	id, err := uuid.Parse(rawID)
	if err != nil {
		return errInviteGone
	}
	return s.Store.WithTx(ctx, func(q *db.Queries) error {
		iv, err := q.GetOpenInviteForUser(ctx, db.GetOpenInviteForUserParams{ID: id, ID_2: p.UserID})
		if err != nil {
			if errors.Is(store.NotFound(err), store.ErrNotFound) {
				return errInviteGone
			}
			return err
		}
		return fn(q, p, iv)
	})
}

func (s *Server) AcceptInvite(ctx context.Context, req apigen.AcceptInviteRequestObject) (apigen.AcceptInviteResponseObject, error) {
	err := s.answerInvite(ctx, req.InviteId, func(q *db.Queries, p *auth.Principal, iv db.Invite) error {
		if _, err := q.AddMember(ctx, db.AddMemberParams{OrgID: iv.OrgID, UserID: p.UserID, Role: iv.Role}); err != nil &&
			!errors.Is(store.NotFound(err), store.ErrNotFound) { // already a member: accepting still closes the invitation
			return err
		}
		if err := q.AnswerInvite(ctx, db.AnswerInviteParams{ID: iv.ID, Accepted: pgtype.Bool{Bool: true, Valid: true}}); err != nil {
			return err
		}
		if err := s.audit(ctx, q, iv.OrgID, p, "member.join", "user", p.UserID.String(), map[string]any{"role": iv.Role, "invite": iv.ID.String()}); err != nil {
			return err
		}
		return webhooks.Emit(ctx, q, webhooks.Event{OrgID: iv.OrgID, Kind: webhooks.MemberAdded,
			Payload: map[string]any{"user_id": p.UserID.String(), "role": iv.Role}})
	})
	if err != nil {
		return nil, err
	}
	me, err := s.GetMe(ctx, apigen.GetMeRequestObject{})
	if err != nil {
		return nil, err
	}
	return apigen.AcceptInvite200JSONResponse(me.(apigen.GetMe200JSONResponse)), nil
}

func (s *Server) DeclineInvite(ctx context.Context, req apigen.DeclineInviteRequestObject) (apigen.DeclineInviteResponseObject, error) {
	err := s.answerInvite(ctx, req.InviteId, func(q *db.Queries, p *auth.Principal, iv db.Invite) error {
		if err := q.AnswerInvite(ctx, db.AnswerInviteParams{ID: iv.ID, Accepted: pgtype.Bool{Bool: false, Valid: true}}); err != nil {
			return err
		}
		return s.audit(ctx, q, iv.OrgID, p, "invite.declined", "user", p.UserID.String(), map[string]any{"invite": iv.ID.String()})
	})
	if err != nil {
		return nil, err
	}
	return apigen.DeclineInvite204Response{}, nil
}

// --------------------------------------------------------------------- linked sign-in methods

// The sign-in methods. GitHub is linked here (this server runs the GitHub sign-in); e-mail and Google belong to
// transform-identity, which this server reaches only through OpenID Connect: it shows the one the account was made with
// and sends the person to the identity site for the others.
var providers = []string{"github", "google", "email"}

func (s *Server) identities(ctx context.Context, userID uuid.UUID) (apigen.IdentityList, error) {
	u, err := s.Store.LinkedGitHub(ctx, userID)
	if err != nil {
		return apigen.IdentityList{}, err
	}
	out := apigen.IdentityList{Items: []apigen.Identity{}, Available: []apigen.IdentityListAvailable{}}
	if u.Email != nil && *u.Email != "" {
		out.Items = append(out.Items, apigen.Identity{Provider: apigen.IdentityProviderEmail, Label: *u.Email, LinkedAt: u.CreatedAt})
	}
	if u.GithubUserID != nil {
		linked := u.CreatedAt
		if u.GithubLinkedAt != nil {
			linked = *u.GithubLinkedAt
		}
		label := ""
		if u.GithubLogin != nil {
			label = *u.GithubLogin
		}
		out.Items = append(out.Items, apigen.Identity{Provider: apigen.IdentityProviderGithub, Label: label, LinkedAt: linked})
	}
	for _, pv := range providers {
		have := false
		for _, it := range out.Items {
			if string(it.Provider) == pv {
				have = true
			}
		}
		if !have {
			out.Available = append(out.Available, apigen.IdentityListAvailable(pv))
		}
	}
	return out, nil
}

func (s *Server) ListIdentities(ctx context.Context, _ apigen.ListIdentitiesRequestObject) (apigen.ListIdentitiesResponseObject, error) {
	p, err := principal(ctx)
	if err != nil {
		return nil, err
	}
	out, err := s.identities(ctx, p.UserID)
	if err != nil {
		return nil, err
	}
	return apigen.ListIdentities200JSONResponse(out), nil
}

func knownProvider(pv string) error {
	for _, k := range providers {
		if k == pv {
			return nil
		}
	}
	return titled(errNotFound("unknown_provider", "There is no such sign-in method."), "Unknown provider")
}

func (s *Server) LinkIdentity(ctx context.Context, req apigen.LinkIdentityRequestObject) (apigen.LinkIdentityResponseObject, error) {
	p, err := principal(ctx)
	if err != nil {
		return nil, err
	}
	if err := fullAccount(p); err != nil {
		return nil, err
	}
	if err := knownProvider(req.Provider); err != nil {
		return nil, err
	}
	have, err := s.identities(ctx, p.UserID)
	if err != nil {
		return nil, err
	}
	for _, it := range have.Items {
		if string(it.Provider) == req.Provider {
			return nil, titled(errConflict("already_linked", req.Provider+" is already linked to your account."), "Already linked")
		}
	}
	var to string
	switch req.Provider {
	case "github":
		if !s.Cfg.GitHub.Enabled() {
			return nil, errUnavailable("GitHub sign-in is not configured on this platform")
		}
		// The browser goes through GitHub's own consent and comes back to the Authentication page.
		to = "/auth/github/link?return_to=" + url.QueryEscape("/account/authentication")
	default:
		// E-mail and Google sign-ins are added at the identity provider; the next sign-in there carries them.
		to = s.Cfg.IssuerURL
	}
	return apigen.LinkIdentity200JSONResponse{Url: &to}, nil
}

func (s *Server) UnlinkIdentity(ctx context.Context, req apigen.UnlinkIdentityRequestObject) (apigen.UnlinkIdentityResponseObject, error) {
	p, err := principal(ctx)
	if err != nil {
		return nil, err
	}
	if err := fullAccount(p); err != nil {
		return nil, err
	}
	if err := knownProvider(req.Provider); err != nil {
		return nil, err
	}
	have, err := s.identities(ctx, p.UserID)
	if err != nil {
		return nil, err
	}
	linked := false
	for _, it := range have.Items {
		if string(it.Provider) == req.Provider {
			linked = true
		}
	}
	if !linked {
		return nil, titled(errNotFound("not_linked", req.Provider+" is not linked to your account."), "Not linked")
	}
	if len(have.Items) == 1 {
		return nil, titled(errConflict("last_sign_in", "This is the only way you can sign in. Link another one first."), "Last sign-in method")
	}
	if req.Provider != "github" {
		return nil, titled(errConflict("managed_by_identity", "This sign-in method belongs to Transform ID; remove it there."), "Managed by Transform ID")
	}
	err = s.Store.WithTx(ctx, func(q *db.Queries) error {
		if _, err := q.UnlinkGitHub(ctx, p.UserID); err != nil {
			return err
		}
		return s.audit(ctx, q, uuid.Nil, p, "identity.unlinked", "user", p.UserID.String(), map[string]any{"provider": "github"})
	})
	if err != nil {
		return nil, err
	}
	return apigen.UnlinkIdentity204Response{}, nil
}

// --------------------------------------------------------------------- notification preferences

// defaultPrefs is what a person gets before they choose: every notification in the dashboard, and by e-mail except
// invitations (which already arrive by e-mail to an address that has no account).
func defaultPrefs() apigen.NotificationPrefs {
	var out apigen.NotificationPrefs
	on := apigen.NotificationChannels{InApp: true, Email: true}
	out.Prefs.DeployFailed, out.Prefs.AlertFired, out.Prefs.Usage80 = on, on, on
	out.Prefs.Invite = apigen.NotificationChannels{InApp: true, Email: false}
	return out
}

// NotificationPrefsOf returns a person's preferences, or the defaults.
func (s *Server) NotificationPrefsOf(ctx context.Context, q *db.Queries, userID uuid.UUID) (apigen.NotificationPrefs, error) {
	raw, err := q.GetNotificationPrefs(ctx, userID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return defaultPrefs(), nil
		}
		return apigen.NotificationPrefs{}, err
	}
	out := defaultPrefs()
	if err := json.Unmarshal(raw, &out); err != nil {
		return defaultPrefs(), nil
	}
	return out, nil
}

func (s *Server) GetNotificationPrefs(ctx context.Context, _ apigen.GetNotificationPrefsRequestObject) (apigen.GetNotificationPrefsResponseObject, error) {
	p, err := principal(ctx)
	if err != nil {
		return nil, err
	}
	out, err := s.NotificationPrefsOf(ctx, s.Store.Queries, p.UserID)
	if err != nil {
		return nil, err
	}
	return apigen.GetNotificationPrefs200JSONResponse(out), nil
}

func (s *Server) SetNotificationPrefs(ctx context.Context, req apigen.SetNotificationPrefsRequestObject) (apigen.SetNotificationPrefsResponseObject, error) {
	p, err := principal(ctx)
	if err != nil {
		return nil, err
	}
	// The request validator has already required every kind with both channels.
	raw, err := json.Marshal(apigen.NotificationPrefs(*req.Body))
	if err != nil {
		return nil, err
	}
	if err := s.Store.SetNotificationPrefs(ctx, db.SetNotificationPrefsParams{UserID: p.UserID, Prefs: raw}); err != nil {
		return nil, err
	}
	return apigen.SetNotificationPrefs200JSONResponse(*req.Body), nil
}

// titled sets the title the dashboard shows above the detail.
func titled(e *Error, title string) *Error {
	e.Title = title
	return e
}
