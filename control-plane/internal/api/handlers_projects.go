package api

import (
	"context"
	"errors"

	"transform-deploy/control-plane/internal/api/apigen"
	"transform-deploy/control-plane/internal/auth"
	"transform-deploy/control-plane/internal/store"
	"transform-deploy/control-plane/internal/store/db"
)

func toProject(p db.Project) apigen.Project {
	return apigen.Project{
		Id: p.ID, Provider: apigen.ProjectProvider(p.Provider), FullName: p.FullName,
		DefaultBranch: p.DefaultBranch, ConfigPath: p.ConfigPath, CreatedAt: p.CreatedAt,
	}
}

func (s *Server) ListProjects(ctx context.Context, req apigen.ListProjectsRequestObject) (apigen.ListProjectsResponseObject, error) {
	a, err := s.requireOrg(ctx, req.Org, auth.RoleViewer)
	if err != nil {
		return nil, err
	}
	after, ce := decodeCursor(req.Params.Cursor)
	if ce != nil {
		return nil, ce
	}
	limit := pageLimit(req.Params.Limit)
	rows, err := s.Store.ListProjects(ctx, db.ListProjectsParams{OrgID: a.Org.ID, Column2: after, Limit: limit + 1})
	if err != nil {
		return nil, err
	}
	var next *string
	if len(rows) > int(limit) {
		rows = rows[:limit]
		next = encodeCursor(rows[limit-1].FullName)
	}
	items := make([]apigen.Project, 0, len(rows))
	for _, p := range rows {
		items = append(items, toProject(p))
	}
	return apigen.ListProjects200JSONResponse{Items: items, NextCursor: next}, nil
}

func (s *Server) GetProject(ctx context.Context, req apigen.GetProjectRequestObject) (apigen.GetProjectResponseObject, error) {
	a, err := s.requireOrg(ctx, req.Org, auth.RoleViewer)
	if err != nil {
		return nil, err
	}
	// The organization id is part of every lookup: a project id from another
	// organization is indistinguishable from one that does not exist.
	p, err := s.Store.GetProject(ctx, db.GetProjectParams{OrgID: a.Org.ID, ID: req.ProjectId})
	if err != nil {
		if errors.Is(store.NotFound(err), store.ErrNotFound) {
			return nil, errNotFound("project_not_found", "no such project")
		}
		return nil, err
	}
	envs, err := s.Store.ListEnvironments(ctx, db.ListEnvironmentsParams{OrgID: a.Org.ID, ProjectID: p.ID})
	if err != nil {
		return nil, err
	}
	svcs, err := s.Store.ListServices(ctx, db.ListServicesParams{OrgID: a.Org.ID, ProjectID: p.ID})
	if err != nil {
		return nil, err
	}
	out := apigen.ProjectDetail{
		Project:      toProject(p),
		Environments: make([]apigen.Environment, 0, len(envs)),
		Services:     make([]apigen.Service, 0, len(svcs)),
	}
	for _, e := range envs {
		out.Environments = append(out.Environments, apigen.Environment{Id: e.ID, Name: e.Name, Branch: e.Branch})
	}
	for _, sv := range svcs {
		out.Services = append(out.Services, apigen.Service{
			Id: sv.ID, Name: sv.Name, Type: apigen.ServiceType(sv.Type), Status: apigen.ServiceStatus(sv.Status),
		})
	}
	return apigen.GetProject200JSONResponse(out), nil
}
