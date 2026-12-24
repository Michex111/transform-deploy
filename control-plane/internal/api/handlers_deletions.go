package api

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"

	"transform-deploy/control-plane/internal/api/apigen"
	"transform-deploy/control-plane/internal/auth"
	"transform-deploy/control-plane/internal/background"
	"transform-deploy/control-plane/internal/billing"
	"transform-deploy/control-plane/internal/blob"
	"transform-deploy/control-plane/internal/edge"
	"transform-deploy/control-plane/internal/store"
	"transform-deploy/control-plane/internal/store/db"
)

// Deleting a project or an organization (migration 00042). The request marks it, so that it is gone for the API
// and the routers at once; the "deletions" task does the rest in an order that loses nothing on the hosts: it stops
// the services (and cancels what was about to deploy), has their disks deleted from their hosts, waits for that,
// deletes the files they left in object storage and their rows that have no foreign keys, and last deletes the rows,
// which takes everything else with them. Registry images are not deleted: the registry's own garbage collection
// frees them, as it does for any old build.

// diskWait is how long a deletion waits for its disks to be removed from their hosts before it goes on without them
// (a host that never comes back).
const diskWait = 24 * time.Hour

func notConfirmed(detail string) *Error {
	return titled(errBadRequest("not_confirmed", detail), "Not confirmed")
}

// DeleteProject implements apigen.StrictServerInterface.
func (s *Server) DeleteProject(ctx context.Context, req apigen.DeleteProjectRequestObject) (apigen.DeleteProjectResponseObject, error) {
	a, err := s.requireOrg(ctx, req.Org, auth.RoleAdmin)
	if err != nil {
		return nil, err
	}
	notFound := titled(errNotFound("project_not_found", "This project does not exist, or was deleted."), "Project not found")
	id, err := uuid.Parse(req.ProjectId)
	if err != nil {
		return nil, notFound
	}
	p, err := s.Store.GetProject(ctx, db.GetProjectParams{OrgID: a.Org.ID, ID: id})
	if errors.Is(store.NotFound(err), store.ErrNotFound) || (err == nil && p.DeletingAt != nil) {
		return nil, notFound
	}
	if err != nil {
		return nil, err
	}
	name := p.FullName
	if _, after, ok := strings.Cut(p.FullName, "/"); ok {
		name = after
	}
	if req.Body == nil || req.Body.Confirm != name {
		return nil, notConfirmed("Type the project name, " + name + ", to confirm.")
	}
	err = s.Store.WithTx(ctx, func(q *db.Queries) error {
		if _, err := q.MarkProjectDeleting(ctx, db.MarkProjectDeletingParams{OrgID: a.Org.ID, ID: id}); err != nil {
			if errors.Is(store.NotFound(err), store.ErrNotFound) {
				return notFound // deleted meanwhile
			}
			return err
		}
		if err := q.NotifyRoutes(ctx); err != nil {
			return err
		}
		return s.audit(ctx, q, a.Org.ID, a.P, "project.delete", "project", id.String(), map[string]any{"repo": p.FullName})
	})
	if err != nil {
		return nil, err
	}
	s.Log.InfoContext(ctx, "project marked for deletion", "project_id", id)
	return apigen.DeleteProject204Response{}, nil
}

// DeleteOrg implements apigen.StrictServerInterface.
func (s *Server) DeleteOrg(ctx context.Context, req apigen.DeleteOrgRequestObject) (apigen.DeleteOrgResponseObject, error) {
	a, err := s.requireOrg(ctx, req.Org, auth.RoleOwner)
	if err != nil {
		return nil, err
	}
	if req.Body == nil || req.Body.Confirm != a.Org.Slug {
		return nil, notConfirmed("Type the team's slug, " + a.Org.Slug + ", to confirm.")
	}
	// A subscription is stopped before anything else: a team that is being deleted is not charged again.
	plans, err := s.priceList(ctx)
	if err != nil {
		return nil, err
	}
	if free, ok := freePlan(plans); ok && a.Org.PlanID != free.ID {
		if err := s.billing().Cancel(ctx, billing.Org{ID: a.Org.ID, Slug: a.Org.Slug}); err != nil {
			return nil, errUnavailable("the subscription could not be canceled, so the team was not deleted: " + err.Error())
		}
	}
	err = s.Store.WithTx(ctx, func(q *db.Queries) error {
		if _, err := q.MarkOrgDeleting(ctx, a.Org.ID); err != nil {
			return err
		}
		if err := q.MarkOrgProjectsDeleting(ctx, a.Org.ID); err != nil {
			return err
		}
		if err := q.NotifyRoutes(ctx); err != nil {
			return err
		}
		return s.audit(ctx, q, a.Org.ID, a.P, "org.delete", "org", a.Org.ID.String(), map[string]any{"slug": a.Org.Slug})
	})
	if err != nil {
		return nil, err
	}
	s.Log.InfoContext(ctx, "organization marked for deletion", "org_id", a.Org.ID, "slug", a.Org.Slug)
	return apigen.DeleteOrg204Response{}, nil
}

// RegisterDeletionTasks adds the "deletions" task, which finishes what deleteProject and deleteOrg started.
func (s *Server) RegisterDeletionTasks(r *background.Runner) {
	r.Add(background.Task{Name: "deletions", Every: 15 * time.Second, Run: s.deletionTick})
}

func (s *Server) deletionTick(ctx context.Context) error {
	projects, err := s.Store.ListDeletingProjects(ctx)
	if err != nil {
		return err
	}
	for _, p := range projects {
		if err := s.deleteProjectStep(ctx, p); err != nil {
			s.Log.ErrorContext(ctx, "delete a project", "project_id", p.ID, "err", err)
		}
	}
	orgs, err := s.Store.ListDeletingOrgs(ctx)
	if err != nil {
		return err
	}
	for _, o := range orgs {
		if err := s.deleteOrgStep(ctx, o); err != nil {
			s.Log.ErrorContext(ctx, "delete an organization", "org_id", o.ID, "err", err)
		}
	}
	return nil
}

// deleteProjectStep does what can be done now for a project being deleted; the rows go once its disks are gone.
func (s *Server) deleteProjectStep(ctx context.Context, p db.Project) error {
	// First time: stop everything and ask for the disks to be deleted.
	if _, err := s.Store.MarkProjectStopped(ctx, p.ID); err == nil {
		if err := s.stopProject(ctx, p); err != nil {
			return err
		}
	} else if !errors.Is(store.NotFound(err), store.ErrNotFound) {
		return err
	}
	left, err := s.Store.CountProjectVolumesLeft(ctx, p.ID)
	if err != nil {
		return err
	}
	if left > 0 && (p.DeletionStoppedAt == nil || time.Since(*p.DeletionStoppedAt) < diskWait) {
		return nil // the hosts have not removed the disks yet
	}
	ids, err := s.Store.ListProjectServiceEnvIDs(ctx, p.ID)
	if err != nil {
		return err
	}
	builds, err := s.Store.ListProjectBuildIDs(ctx, p.ID)
	if err != nil {
		return err
	}
	if s.Blob != nil {
		for _, b := range builds {
			if err := s.Blob.Delete(ctx, "logs/"+p.OrgID.String()+"/"+b.String()+".ndjson"); err != nil {
				return err
			}
		}
		for _, se := range ids {
			if err := s.deletePrefix(ctx, "logs/"+p.OrgID.String()+"/runtime/"+se.String()+"/"); err != nil {
				return err
			}
			if s.sitesInBlob() {
				if err := s.deletePrefix(ctx, edge.SiteKeyPrefix(s.Cfg.Deploy.SitesPrefix, p.OrgID, se)+"/"); err != nil {
					return err
				}
			}
		}
	}
	if len(ids) > 0 {
		if err := s.deleteUnkeyedRows(ctx, p.OrgID, ids); err != nil {
			return err
		}
	}
	if err := s.Store.DeleteProjectRow(ctx, p.ID); err != nil {
		return err
	}
	s.Log.InfoContext(ctx, "project deleted", "project_id", p.ID, "org_id", p.OrgID)
	return nil
}

// stopProject stops a project's services: what was about to deploy is canceled, the containers are removed and the
// disks are to be deleted now (the hosts are told by the disk janitor, which waits for the containers to go).
func (s *Server) stopProject(ctx context.Context, p db.Project) error {
	var ids []uuid.UUID
	err := s.Store.WithTx(ctx, func(q *db.Queries) error {
		var err error
		if ids, err = q.SoftDeleteProjectServiceEnvs(ctx, p.ID); err != nil {
			return err
		}
		for _, id := range ids {
			unfinished, err := q.ListUnfinishedDeployments(ctx, id)
			if err != nil {
				return err
			}
			for _, d := range unfinished {
				if _, err := s.cancelDeployment(ctx, q, p.OrgID, nil, d); err != nil {
					var e *Error
					if !errors.As(err, &e) {
						return err
					}
				}
			}
		}
		if err := q.RemoveProjectVolumesNow(ctx, p.ID); err != nil {
			return err
		}
		return q.NotifyRoutes(ctx)
	})
	if err != nil || s.Deploys == nil {
		return err
	}
	for _, id := range ids {
		if err := s.Deploys.StopRunning(ctx, id); err != nil {
			s.Log.WarnContext(ctx, "stop a deleted project's service", "service_env_id", id, "err", err)
		}
	}
	return nil
}

// deleteOrgStep stops the organization's sandboxes, waits for its projects to be deleted, then deletes what is left
// in object storage and its rows.
func (s *Server) deleteOrgStep(ctx context.Context, o db.Org) error {
	if _, err := s.Store.MarkOrgStopped(ctx, o.ID); err == nil {
		sandboxes, err := s.Store.ListSandboxes(ctx, o.ID)
		if err != nil {
			return err
		}
		for _, sb := range sandboxes {
			if sb.Sandbox.Status == "running" {
				if err := s.stopSandbox(ctx, nil, sb.Sandbox, "requested"); err != nil {
					return err
				}
			}
		}
	} else if !errors.Is(store.NotFound(err), store.ErrNotFound) {
		return err
	}
	if n, err := s.Store.CountOrgProjects(ctx, o.ID); err != nil || n > 0 {
		return err // its projects go first, each with its own disks
	}
	if s.Blob != nil {
		stores, err := s.Store.ListOrgBlobStoreIDs(ctx, o.ID)
		if err != nil {
			return err
		}
		for _, st := range stores {
			if err := s.deletePrefix(ctx, "blob-stores/"+st.String()+"/"); errors.Is(err, blob.ErrNoPrefixDelete) {
				objects, err := s.Store.ListBlobObjects(ctx, db.ListBlobObjectsParams{StoreID: st, Prefix: ""})
				if err != nil {
					return err
				}
				s.removeBlobBytes(st, objects)
			} else if err != nil {
				return err
			}
		}
		for _, prefix := range []string{"logs/" + o.ID.String() + "/", "archive/" + o.ID.String() + "/"} {
			if err := s.deletePrefix(ctx, prefix); err != nil && !errors.Is(err, blob.ErrNoPrefixDelete) {
				return err
			}
		}
	}
	if err := s.deleteUnkeyedRows(ctx, o.ID, nil); err != nil {
		return err
	}
	if err := s.Store.DeleteOrgRow(ctx, o.ID); err != nil {
		return err
	}
	s.Log.InfoContext(ctx, "organization deleted", "org_id", o.ID, "slug", o.Slug)
	return nil
}

// deletePrefix deletes what is under a prefix in the platform's object storage. A store that cannot do it is said
// in the log once per prefix and skipped: the files stay, nothing refers to them any more.
func (s *Server) deletePrefix(ctx context.Context, prefix string) error {
	_, err := blob.DeletePrefix(ctx, s.Blob, prefix)
	if errors.Is(err, blob.ErrNoPrefixDelete) {
		s.Log.WarnContext(ctx, "object storage cannot delete by prefix; files left behind", "prefix", prefix)
		return err
	}
	return err
}

// sitesInBlob is whether static sites are in the same object storage as the control plane's own files.
func (s *Server) sitesInBlob() bool {
	return s.Cfg.Deploy.SitesBucket == "" || s.Cfg.Deploy.SitesBucket == s.Cfg.Blob.S3Bucket
}

// deleteUnkeyedRows deletes the rows that have no foreign keys and so do not go with the rows they belong to: of the
// service environments listed, or of the whole organization when there are none.
func (s *Server) deleteUnkeyedRows(ctx context.Context, org uuid.UUID, ids []uuid.UUID) error {
	if ids == nil {
		ids = []uuid.UUID{}
	}
	q := s.Store.Queries
	for _, del := range []func() error{
		func() error { return q.DeleteRuntimeLogsOf(ctx, db.DeleteRuntimeLogsOfParams{OrgID: org, Ids: ids}) },
		func() error {
			return q.DeleteServiceMetricsOf(ctx, db.DeleteServiceMetricsOfParams{OrgID: org, Ids: ids})
		},
		func() error {
			return q.DeleteRequestMetricsOf(ctx, db.DeleteRequestMetricsOfParams{OrgID: org, Ids: ids})
		},
		func() error { return q.DeleteEdgeRequestsOf(ctx, db.DeleteEdgeRequestsOfParams{OrgID: org, Ids: ids}) },
		func() error { return q.DeleteSpansOf(ctx, db.DeleteSpansOfParams{OrgID: org, Ids: ids}) },
		func() error { return q.DeleteWebVitalsOf(ctx, db.DeleteWebVitalsOfParams{OrgID: org, Ids: ids}) },
	} {
		if err := del(); err != nil {
			return err
		}
	}
	return nil
}
