package api

import (
	"context"
	"errors"
	"strings"

	"github.com/google/uuid"

	"transform-deploy/control-plane/internal/api/apigen"
	"transform-deploy/control-plane/internal/events"
	"transform-deploy/control-plane/internal/store"
	"transform-deploy/control-plane/internal/store/db"
)

func toOrg(o db.Org) apigen.Org {
	return apigen.Org{Id: o.ID, Slug: o.Slug, Name: o.Name, CreatedAt: o.CreatedAt, SuspendedAt: o.SuspendedAt, SuspendedReason: o.SuspendedReason}
}

// platformOrg finds an organization for a platform administrator, who need not be a member of it.
func (s *Server) platformOrg(ctx context.Context, slug string) (db.Org, error) {
	org, err := s.Store.GetOrgBySlug(ctx, slug)
	if err != nil {
		if errors.Is(store.NotFound(err), store.ErrNotFound) {
			return db.Org{}, errNotFound("org_not_found", "no such organization")
		}
		return db.Org{}, err
	}
	return org, nil
}

// SuspendOrg stops an organization without touching its containers: the routers answer 503 for its sites,
// the API refuses every change from its members (see requireOrg), pushes and deploy hooks start nothing,
// queued builds end and running ones are told to stop, and open shells close. Resuming undoes all of it at
// once because nothing was torn down.
func (s *Server) SuspendOrg(ctx context.Context, req apigen.SuspendOrgRequestObject) (apigen.SuspendOrgResponseObject, error) {
	if err := s.requirePlatformAdmin(ctx); err != nil {
		return nil, err
	}
	p, err := principal(ctx)
	if err != nil {
		return nil, err
	}
	reason := strings.TrimSpace(req.Body.Reason)
	if reason == "" {
		e := errBadRequest("reason_required", "say why the organization is suspended")
		e.Fields = []FieldError{{Field: "reason", Message: "required"}}
		return nil, e
	}
	org, err := s.platformOrg(ctx, req.Org)
	if err != nil {
		return nil, err
	}
	var out db.Org
	var canceled int
	err = s.Store.WithTx(ctx, func(q *db.Queries) error {
		if out, err = q.SuspendOrg(ctx, db.SuspendOrgParams{ID: org.ID, SuspendedReason: &reason, SuspendedBy: uuidPtr(p.UserID)}); err != nil {
			return err
		}
		builds, err := q.CancelOrgBuilds(ctx, org.ID)
		if err != nil {
			return err
		}
		canceled = len(builds)
		if _, err := events.Record(ctx, q, events.Event{
			OrgID: org.ID, Kind: events.OrgSuspended, Actor: eventActor(p), Payload: map[string]any{"reason": reason},
		}); err != nil {
			return err
		}
		return s.audit(ctx, q, org.ID, p, "org.suspended", "org", org.ID.String(), map[string]any{"reason": reason, "builds_stopped": canceled})
	})
	if err != nil {
		return nil, err
	}
	return apigen.SuspendOrg200JSONResponse(toOrg(out)), nil
}

// ResumeOrg lifts a suspension.
func (s *Server) ResumeOrg(ctx context.Context, req apigen.ResumeOrgRequestObject) (apigen.ResumeOrgResponseObject, error) {
	if err := s.requirePlatformAdmin(ctx); err != nil {
		return nil, err
	}
	p, err := principal(ctx)
	if err != nil {
		return nil, err
	}
	org, err := s.platformOrg(ctx, req.Org)
	if err != nil {
		return nil, err
	}
	if org.SuspendedAt == nil {
		return nil, errConflict("org_not_suspended", "the organization is not suspended")
	}
	var out db.Org
	err = s.Store.WithTx(ctx, func(q *db.Queries) error {
		if out, err = q.ResumeOrg(ctx, org.ID); err != nil {
			return err
		}
		if _, err := events.Record(ctx, q, events.Event{OrgID: org.ID, Kind: events.OrgResumed, Actor: eventActor(p)}); err != nil {
			return err
		}
		return s.audit(ctx, q, org.ID, p, "org.resumed", "org", org.ID.String(), nil)
	})
	if err != nil {
		return nil, err
	}
	return apigen.ResumeOrg200JSONResponse(toOrg(out)), nil
}

func uuidPtr(id uuid.UUID) uuid.NullUUID { return uuid.NullUUID{UUID: id, Valid: true} }
