package api

import (
	"context"
	"errors"
	"strings"

	"github.com/google/uuid"

	"transform-deploy/control-plane/internal/api/apigen"
	"transform-deploy/control-plane/internal/auth"
	"transform-deploy/control-plane/internal/store"
	"transform-deploy/control-plane/internal/store/db"
)

func toMember(r db.GetMemberDetailRow, showEmail bool) apigen.Member {
	m := apigen.Member{
		UserId: r.UserID, Username: r.Username, DisplayName: r.DisplayName,
		Role: apigen.Role(r.Role), JoinedAt: r.CreatedAt,
	}
	if showEmail {
		m.Email = r.Email
	}
	return m
}

func (s *Server) ListMembers(ctx context.Context, req apigen.ListMembersRequestObject) (apigen.ListMembersResponseObject, error) {
	a, err := s.requireOrg(ctx, req.Org, auth.RoleViewer)
	if err != nil {
		return nil, err
	}
	rows, err := s.Store.ListMembers(ctx, a.Org.ID)
	if err != nil {
		return nil, err
	}
	// Addresses are personal data: only people who manage membership see them.
	showEmail := a.Role.AtLeast(auth.RoleAdmin)
	items := make([]apigen.Member, 0, len(rows))
	for _, r := range rows {
		items = append(items, toMember(db.GetMemberDetailRow(r), showEmail))
	}
	return apigen.ListMembers200JSONResponse{Items: items}, nil
}

func (s *Server) AddMember(ctx context.Context, req apigen.AddMemberRequestObject) (apigen.AddMemberResponseObject, error) {
	a, err := s.requireOrg(ctx, req.Org, auth.RoleAdmin)
	if err != nil {
		return nil, err
	}
	role, ok := auth.ParseRole(string(req.Body.Role))
	if !ok {
		return nil, errBadRequest("invalid_role", "unknown role")
	}
	if role == auth.RoleOwner && a.Role != auth.RoleOwner {
		return nil, errForbidden("owner_required", "only an owner can add an owner")
	}
	email := strings.TrimSpace(req.Body.Email)
	target, err := s.Store.GetUserByEmail(ctx, email)
	if err != nil {
		if errors.Is(store.NotFound(err), store.ErrNotFound) {
			return nil, errNotFound("user_not_found", "no user with that email; they need to sign in once before they can be added")
		}
		return nil, err
	}

	var out db.GetMemberDetailRow
	err = s.Store.WithTx(ctx, func(q *db.Queries) error {
		added, err := q.AddMember(ctx, db.AddMemberParams{OrgID: a.Org.ID, UserID: target.ID, Role: string(role)})
		if err != nil {
			if errors.Is(store.NotFound(err), store.ErrNotFound) { // ON CONFLICT DO NOTHING returned no row
				return errConflict("already_member", "that user is already a member")
			}
			return err
		}
		if out, err = q.GetMemberDetail(ctx, db.GetMemberDetailParams{OrgID: a.Org.ID, UserID: added.UserID}); err != nil {
			return err
		}
		return s.audit(ctx, q, a.Org.ID, a.P, "member.added", "user", target.ID.String(), map[string]any{"role": string(role)})
	})
	if err != nil {
		return nil, err
	}
	return apigen.AddMember201JSONResponse(toMember(out, true)), nil
}

func (s *Server) UpdateMember(ctx context.Context, req apigen.UpdateMemberRequestObject) (apigen.UpdateMemberResponseObject, error) {
	a, err := s.requireOrg(ctx, req.Org, auth.RoleAdmin)
	if err != nil {
		return nil, err
	}
	newRole, ok := auth.ParseRole(string(req.Body.Role))
	if !ok {
		return nil, errBadRequest("invalid_role", "unknown role")
	}

	var out db.GetMemberDetailRow
	err = s.Store.WithTx(ctx, func(q *db.Queries) error {
		// Lock the owners first so concurrent role changes cannot both see "two
		// owners" and each remove one.
		if _, err := q.LockOrgMembers(ctx, a.Org.ID); err != nil {
			return err
		}
		cur, err := q.GetMemberRole(ctx, db.GetMemberRoleParams{OrgID: a.Org.ID, UserID: req.UserId})
		if err != nil {
			if errors.Is(store.NotFound(err), store.ErrNotFound) {
				return errNotFound("member_not_found", "that user is not a member")
			}
			return err
		}
		old := auth.Role(cur)
		if (old == auth.RoleOwner || newRole == auth.RoleOwner) && a.Role != auth.RoleOwner {
			return errForbidden("owner_required", "only an owner can change ownership")
		}
		if old == auth.RoleOwner && newRole != auth.RoleOwner {
			if err := ensureAnotherOwner(ctx, q, a.Org.ID); err != nil {
				return err
			}
		}
		if old != newRole {
			if n, err := q.SetMemberRole(ctx, db.SetMemberRoleParams{OrgID: a.Org.ID, UserID: req.UserId, Role: string(newRole)}); err != nil {
				return err
			} else if n == 0 {
				return errNotFound("member_not_found", "that user is not a member")
			}
			if err := s.audit(ctx, q, a.Org.ID, a.P, "member.role_changed", "user", req.UserId.String(),
				map[string]any{"from": string(old), "to": string(newRole)}); err != nil {
				return err
			}
		}
		out, err = q.GetMemberDetail(ctx, db.GetMemberDetailParams{OrgID: a.Org.ID, UserID: req.UserId})
		return err
	})
	if err != nil {
		return nil, err
	}
	return apigen.UpdateMember200JSONResponse(toMember(out, true)), nil
}

func (s *Server) RemoveMember(ctx context.Context, req apigen.RemoveMemberRequestObject) (apigen.RemoveMemberResponseObject, error) {
	// Anyone may leave; removing someone else needs admin.
	a, err := s.requireOrg(ctx, req.Org, auth.RoleViewer)
	if err != nil {
		return nil, err
	}
	leaving := req.UserId == a.P.UserID
	if !leaving && !a.Role.AtLeast(auth.RoleAdmin) {
		return nil, errForbidden("insufficient_role", "this needs the admin role or higher")
	}

	err = s.Store.WithTx(ctx, func(q *db.Queries) error {
		if _, err := q.LockOrgMembers(ctx, a.Org.ID); err != nil {
			return err
		}
		cur, err := q.GetMemberRole(ctx, db.GetMemberRoleParams{OrgID: a.Org.ID, UserID: req.UserId})
		if err != nil {
			if errors.Is(store.NotFound(err), store.ErrNotFound) {
				return errNotFound("member_not_found", "that user is not a member")
			}
			return err
		}
		if auth.Role(cur) == auth.RoleOwner {
			if !leaving && a.Role != auth.RoleOwner {
				return errForbidden("owner_required", "only an owner can remove an owner")
			}
			if err := ensureAnotherOwner(ctx, q, a.Org.ID); err != nil {
				return err
			}
		}
		if _, err := q.RemoveMember(ctx, db.RemoveMemberParams{OrgID: a.Org.ID, UserID: req.UserId}); err != nil {
			return err
		}
		action := "member.removed"
		if leaving {
			action = "member.left"
		}
		return s.audit(ctx, q, a.Org.ID, a.P, action, "user", req.UserId.String(), map[string]any{"role": cur})
	})
	if err != nil {
		return nil, err
	}
	return apigen.RemoveMember204Response{}, nil
}

// ensureAnotherOwner fails unless the organization has an owner besides the one
// being demoted or removed. Call it with the owner rows locked.
func ensureAnotherOwner(ctx context.Context, q *db.Queries, org uuid.UUID) error {
	n, err := q.CountOwners(ctx, org)
	if err != nil {
		return err
	}
	if n < 2 {
		return errConflict("last_owner", "an organization must keep at least one owner; make someone else an owner first")
	}
	return nil
}
