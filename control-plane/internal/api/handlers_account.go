package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/google/uuid"

	"transform-deploy/control-plane/internal/api/apigen"
	"transform-deploy/control-plane/internal/auth"
	"transform-deploy/control-plane/internal/store"
	"transform-deploy/control-plane/internal/store/db"
)

// reservedSlugs cannot be organization slugs: the slug becomes part of service
// hostnames, and these would look like platform infrastructure.
// The dashboard also serves pages at the root (/login, /pricing, /account, ...), which an organization's page
// (/{org}) must not hide: those names are in the list too (the union of this list and the createOrg contract).
var reservedSlugs = []string{
	"account", "admin", "api", "app", "assets", "auth", "billing", "cdn", "changelog", "dashboard", "design", "docs",
	"forgot-password",
	"git", "healthz", "help", "home", "internal", "login", "mail", "metrics", "new-team", "platform", "pricing", "registry", "reset-password",
	"root", "signup", "static", "status", "support", "system", "transform", "verify-email", "www",
}

func isReserved(slug string) bool { return slices.Contains(reservedSlugs, strings.ToLower(slug)) }

func (s *Server) GetMe(ctx context.Context, _ apigen.GetMeRequestObject) (apigen.GetMeResponseObject, error) {
	p, err := principal(ctx)
	if err != nil {
		return nil, err
	}
	u, err := s.Store.GetUser(ctx, p.UserID)
	if err != nil {
		return nil, err
	}
	orgs, err := s.Store.ListOrgsForUser(ctx, p.UserID)
	if err != nil {
		return nil, err
	}
	admin, err := s.Store.IsPlatformAdmin(ctx, p.UserID)
	if err != nil {
		return nil, err
	}
	out := apigen.Me{
		User: apigen.User{Id: u.ID, Username: u.Username, Email: u.Email, DisplayName: u.DisplayName},
		Orgs: make([]apigen.OrgMembership, 0, len(orgs)), AuthMethod: apigen.MeAuthMethod(p.Method),
		IsPlatformAdmin: admin,
	}
	for _, o := range orgs {
		if !p.InScope(o.ID) {
			continue
		}
		out.Orgs = append(out.Orgs, apigen.OrgMembership{
			Org:  apigen.Org{Id: o.ID, Slug: o.Slug, Name: o.Name, CreatedAt: o.CreatedAt, SuspendedAt: o.SuspendedAt, SuspendedReason: o.SuspendedReason},
			Role: apigen.Role(o.Role),
		})
	}
	if p.Method == auth.MethodSession {
		out.CsrfToken = &p.CSRF
	}
	if u.GithubLogin != nil && *u.GithubLogin != "" {
		out.Github = &struct {
			Login string `json:"login"`
		}{Login: *u.GithubLogin}
	}
	if slug, err := s.Store.GetDefaultOrgSlug(ctx, p.UserID); err == nil && p.OrgScope == uuid.Nil {
		out.DefaultOrg = &slug
	} else if err != nil && !errors.Is(store.NotFound(err), store.ErrNotFound) {
		return nil, err
	}
	return apigen.GetMe200JSONResponse(out), nil
}

// signedOut ends the response with 204 and clears the session cookie.
type signedOut struct{ s *auth.Sessions }

func (r signedOut) VisitDeleteSessionResponse(w http.ResponseWriter) error {
	r.s.ClearCookie(w)
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (s *Server) DeleteSession(ctx context.Context, _ apigen.DeleteSessionRequestObject) (apigen.DeleteSessionResponseObject, error) {
	p, err := principal(ctx)
	if err != nil {
		return nil, err
	}
	if p.Method == auth.MethodSession {
		if err := s.Store.DeleteSessionByID(ctx, db.DeleteSessionByIDParams{ID: p.SessionID, UserID: p.UserID}); err != nil {
			return nil, err
		}
	}
	return signedOut{s: s.Sessions}, nil
}

func (s *Server) ListOrgs(ctx context.Context, _ apigen.ListOrgsRequestObject) (apigen.ListOrgsResponseObject, error) {
	p, err := principal(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := s.Store.ListOrgsForUser(ctx, p.UserID)
	if err != nil {
		return nil, err
	}
	items := make([]apigen.OrgMembership, 0, len(rows))
	for _, o := range rows {
		if !p.InScope(o.ID) {
			continue
		}
		items = append(items, apigen.OrgMembership{
			Org:  apigen.Org{Id: o.ID, Slug: o.Slug, Name: o.Name, CreatedAt: o.CreatedAt, SuspendedAt: o.SuspendedAt, SuspendedReason: o.SuspendedReason},
			Role: apigen.Role(o.Role),
		})
	}
	return apigen.ListOrgs200JSONResponse{Items: items}, nil
}

func (s *Server) CreateOrg(ctx context.Context, req apigen.CreateOrgRequestObject) (apigen.CreateOrgResponseObject, error) {
	p, err := principal(ctx)
	if err != nil {
		return nil, err
	}
	if p.OrgScope != uuid.Nil {
		return nil, errForbidden("token_scope", "this token is limited to one team and cannot create another")
	}
	name := strings.TrimSpace(req.Body.Name)
	if name == "" {
		e := errBadRequest("invalid_request", "the name must not be blank")
		e.Fields = []FieldError{{Field: "name", Message: "must not be blank"}}
		return nil, e
	}
	slug := req.Body.Slug
	if strings.Contains(slug, "--") {
		e := errBadRequest("invalid_request", "the slug must not contain two hyphens in a row")
		e.Fields = []FieldError{{Field: "slug", Message: "must not contain '--'"}}
		return nil, e
	}
	if isReserved(slug) {
		e := errUnprocessable("slug_reserved", "that slug is reserved")
		e.Fields = []FieldError{{Field: "slug", Message: "reserved"}}
		return nil, e
	}

	var out db.Org
	err = s.Store.WithTx(ctx, func(q *db.Queries) error {
		owned, err := q.CountOrgsOwnedBy(ctx, p.UserID)
		if err != nil {
			return err
		}
		if limit := s.Cfg.Limits.MaxOwnedOrgs; limit > 0 && owned >= int64(limit) {
			return errForbidden("org_limit", fmt.Sprintf("you can own at most %d organizations", limit))
		}
		org, err := q.CreateOrg(ctx, db.CreateOrgParams{Slug: slug, Name: name, CreatedBy: nullUUID(p.UserID)})
		if err != nil {
			return err
		}
		if _, err := q.AddMember(ctx, db.AddMemberParams{OrgID: org.ID, UserID: p.UserID, Role: string(auth.RoleOwner)}); err != nil {
			return err
		}
		out = org
		return s.audit(ctx, q, org.ID, p, "org.created", "org", org.ID.String(), map[string]any{"slug": org.Slug})
	})
	if err != nil {
		if isUniqueViolation(err, "orgs_slug_key") {
			return nil, errConflict("slug_taken", "that slug is already in use")
		}
		return nil, err
	}
	return apigen.CreateOrg201JSONResponse{
		Org:  toOrg(out),
		Role: apigen.Role(auth.RoleOwner),
	}, nil
}

func (s *Server) GetOrg(ctx context.Context, req apigen.GetOrgRequestObject) (apigen.GetOrgResponseObject, error) {
	a, err := s.requireOrg(ctx, req.Org, auth.RoleViewer)
	if err != nil {
		return nil, err
	}
	return apigen.GetOrg200JSONResponse{
		Org:  toOrg(a.Org),
		Role: apigen.Role(a.Role),
	}, nil
}

func (s *Server) ListAudit(ctx context.Context, req apigen.ListAuditRequestObject) (apigen.ListAuditResponseObject, error) {
	a, err := s.requireOrg(ctx, req.Org, auth.RoleAdmin)
	if err != nil {
		return nil, err
	}
	after, ce := decodeIntCursor(req.Params.Cursor)
	if ce != nil {
		return nil, ce
	}
	limit := pageLimit(req.Params.Limit)
	rows, err := s.Store.ListAudit(ctx, db.ListAuditParams{OrgID: nullUUID(a.Org.ID), Column2: after, Limit: limit + 1})
	if err != nil {
		return nil, err
	}
	var next *string
	if len(rows) > int(limit) {
		rows = rows[:limit]
		next = encodeCursor(itoa(rows[limit-1].ID))
	}
	items := make([]apigen.AuditEntry, 0, len(rows))
	for _, r := range rows {
		e := apigen.AuditEntry{
			Id: r.ID, ActorKind: apigen.AuditEntryActorKind(r.ActorKind), Action: r.Action,
			TargetKind: r.TargetKind, TargetId: r.TargetID, CreatedAt: r.CreatedAt, Metadata: map[string]any{},
		}
		if r.ActorUserID.Valid {
			id := r.ActorUserID.UUID
			e.ActorUserId = &id
		}
		_ = unmarshalJSON(r.Metadata, &e.Metadata)
		items = append(items, e)
	}
	var ids []uuid.UUID
	for _, e := range items {
		if e.ActorUserId != nil {
			ids = append(ids, *e.ActorUserId)
		}
	}
	names, err := s.userNames(ctx, ids)
	if err != nil {
		return nil, err
	}
	for i := range items {
		if items[i].ActorUserId != nil {
			if n := names[*items[i].ActorUserId]; n != "" {
				items[i].ActorName = &n
			}
		}
	}
	return apigen.ListAudit200JSONResponse{Items: items, NextCursor: next}, nil
}
