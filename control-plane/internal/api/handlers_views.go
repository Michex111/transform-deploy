package api

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"time"

	"github.com/google/uuid"

	"transform-deploy/control-plane/internal/api/apigen"
	"transform-deploy/control-plane/internal/auth"
	"transform-deploy/control-plane/internal/store"
	"transform-deploy/control-plane/internal/store/db"
)

// Views over what other areas keep: every disk of an organization (Drives), and a project's long-running services
// (Daemons). They read the same state as the per-service pages, so the two always agree.

// ListDisks implements apigen.StrictServerInterface.
func (s *Server) ListDisks(ctx context.Context, req apigen.ListDisksRequestObject) (apigen.ListDisksResponseObject, error) {
	a, err := s.requireOrg(ctx, req.Org, auth.RoleViewer)
	if err != nil {
		return nil, err
	}
	ids, err := s.Store.ListOrgDiskServiceEnvs(ctx, a.Org.ID)
	if err != nil {
		return nil, err
	}
	plan, err := s.plans().PlanOf(ctx, a.Org.ID)
	if err != nil {
		return nil, err
	}
	out := apigen.ListDisks200JSONResponse{Items: []apigen.DriveRow{}, LimitGb: plan.Limits.DiskMaxGB}
	projects := map[uuid.UUID]string{}
	for _, id := range ids {
		se, err := s.detail(ctx, a.Org.ID, id)
		if err != nil {
			if isNotFound(err) {
				continue
			}
			return nil, err
		}
		d, err := s.diskState(ctx, a.Org.ID, se)
		if err != nil {
			return nil, err
		}
		if d.Status == nil {
			continue
		}
		name, ok := projects[se.ProjectID]
		if !ok {
			p, err := s.Store.GetProjectByID(ctx, se.ProjectID)
			if err != nil {
				return nil, err
			}
			name, projects[se.ProjectID] = p.FullName, p.FullName
		}
		row := apigen.DriveRow{
			Attached: d.Attached, DeleteAfter: d.DeleteAfter, Driver: d.Driver, Host: d.Host, Limit: apigen.DriveRowLimit(d.Limit), MountPath: d.MountPath,
			SizeBytes: d.SizeBytes, UsedAt: d.UsedAt, UsedBytes: d.UsedBytes,
			ServiceEnvId: se.ID.String(), ProjectId: se.ProjectID.String(), ProjectName: name, ServiceName: se.ServiceName, EnvironmentName: se.EnvironmentName,
		}
		if d.Origin != nil {
			o := apigen.DriveRowOrigin(*d.Origin)
			row.Origin = &o
		}
		st := apigen.DriveRowStatus(*d.Status)
		row.Status = &st
		if d.Warning != nil {
			w := apigen.DriveRowWarning(*d.Warning)
			row.Warning = &w
		}
		if *d.Status != "removed" {
			out.ProvisionedBytes += ptrOr(d.SizeBytes, 0)
			out.UsedBytes += ptrOr(d.UsedBytes, 0)
		}
		out.Items = append(out.Items, row)
	}
	return out, nil
}

func isNotFound(err error) bool {
	var e *Error
	return errors.As(err, &e) && e.Status == 404
}

// ListDaemons implements apigen.StrictServerInterface.
func (s *Server) ListDaemons(ctx context.Context, req apigen.ListDaemonsRequestObject) (apigen.ListDaemonsResponseObject, error) {
	a, err := s.requireOrg(ctx, req.Org, auth.RoleViewer)
	if err != nil {
		return nil, err
	}
	pid, err := uuid.Parse(req.ProjectId)
	if err != nil {
		return nil, errNotFound("project_not_found", "no such project")
	}
	proj, err := s.Store.GetProjectByID(ctx, pid)
	if errors.Is(store.NotFound(err), store.ErrNotFound) || (err == nil && proj.OrgID != a.Org.ID) {
		return nil, errNotFound("project_not_found", "no such project")
	}
	if err != nil {
		return nil, err
	}
	to := time.Now()
	if req.Params.To != nil {
		to = time.Unix(*req.Params.To, 0)
	}
	from := to.Add(-12 * time.Hour)
	if req.Params.From != nil {
		from = time.Unix(*req.Params.From, 0)
	}
	if !to.After(from) {
		return nil, titled(errBadRequest("bad_range", "to must be after from"), "Bad range")
	}
	envs, err := s.Store.ListServiceEnvsForProject(ctx, db.ListServiceEnvsForProjectParams{OrgID: a.Org.ID, ProjectID: pid})
	if err != nil {
		return nil, err
	}
	out := apigen.ListDaemons200JSONResponse{Items: []apigen.Daemon{}}
	for _, e := range envs {
		if e.DeletedAt != nil || (req.Params.Environment != nil && *req.Params.Environment != e.EnvironmentName) {
			continue
		}
		se, err := s.detail(ctx, a.Org.ID, e.ID)
		if err != nil {
			if isNotFound(err) {
				continue
			}
			return nil, err
		}
		if se.ServiceType != "container" || se.ServiceStatus != "active" {
			continue
		}
		d, err := s.daemonOf(ctx, a, se, from, to)
		if err != nil {
			return nil, err
		}
		out.Items = append(out.Items, d)
	}
	slices.SortFunc(out.Items, func(x, y apigen.Daemon) int {
		return cmp.Or(cmp.Compare(x.ServiceName, y.ServiceName), cmp.Compare(x.EnvironmentName, y.EnvironmentName))
	})
	return out, nil
}

// daemonOf is one long-running service: what its instances page says, summed up.
func (s *Server) daemonOf(ctx context.Context, a *orgAccess, se db.GetServiceEnvDetailRow, from, to time.Time) (apigen.Daemon, error) {
	d := apigen.Daemon{ServiceEnvId: se.ID.String(), ServiceName: se.ServiceName, EnvironmentName: se.EnvironmentName}
	resp, err := s.GetServiceEnvInstances(ctx, apigen.GetServiceEnvInstancesRequestObject{Org: a.Org.Slug, ServiceEnvId: se.ID})
	if err != nil {
		return d, err
	}
	inst, ok := resp.(apigen.GetServiceEnvInstances200JSONResponse)
	if !ok {
		return d, errors.New("instances: unexpected answer")
	}
	d.InstanceType = inst.InstanceType
	d.InstancesDesired = inst.Deployed
	if inst.Desired != nil {
		d.InstancesDesired = *inst.Desired
	}
	for _, i := range inst.Instances {
		if i.Draining || (i.State != "running" && i.State != "sleeping") {
			continue
		}
		d.InstancesRunning++
		if i.RunningSince != nil && (d.RunningSince == nil || i.RunningSince.Before(*d.RunningSince)) {
			t := *i.RunningSince
			d.RunningSince = &t
		}
	}
	if se.CurrentDeploymentID.Valid {
		dep, err := s.Store.GetDeployment(ctx, se.CurrentDeploymentID.UUID)
		if err != nil && !errors.Is(store.NotFound(err), store.ErrNotFound) {
			return d, err
		}
		if err == nil {
			at := dep.CreatedAt
			if dep.FinishedAt != nil {
				at = *dep.FinishedAt
			}
			d.LastDeployAt, d.LastDeploySha = &at, &dep.Sha
		}
	}
	switch {
	case se.SuspendedAt != nil || d.InstancesDesired == 0 && inst.DeploymentId == nil:
		d.State, d.InstancesDesired = "stopped", 0
	case inst.DeploymentId != nil:
		d.State = "building"
	case d.InstancesRunning < d.InstancesDesired:
		d.State = "degraded"
	default:
		d.State = "running"
	}
	if d.State == "stopped" {
		d.RunningSince = nil
	}
	n, err := s.Store.CountRestarts(ctx, db.CountRestartsParams{OrgID: a.Org.ID, ServiceEnvID: uuid.NullUUID{UUID: se.ID, Valid: true}, From: from, To: to})
	if err != nil {
		return d, err
	}
	d.Restarts = int(n)
	return d, nil
}
