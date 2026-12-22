package api

import (
	"context"
	"strings"
	"unicode/utf8"

	"transform-deploy/control-plane/internal/api/apigen"
	"transform-deploy/control-plane/internal/auth"
	"transform-deploy/control-plane/internal/store/db"
)

func toProject(p db.Project) apigen.Project {
	return apigen.Project{
		Id: p.ID, Provider: apigen.ProjectProvider(p.Provider), FullName: p.FullName,
		DefaultBranch: p.DefaultBranch, ConfigPath: p.ConfigPath, CreatedAt: p.CreatedAt,
		DisplayName: p.DisplayName, CommitChecks: &p.CommitChecks,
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
	p, err := s.activeProject(ctx, a.Org.ID, req.ProjectId)
	if err != nil {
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

// UpdateProject changes a project's own settings; a field left out stays as it is.
func (s *Server) UpdateProject(ctx context.Context, req apigen.UpdateProjectRequestObject) (apigen.UpdateProjectResponseObject, error) {
	a, err := s.requireOrg(ctx, req.Org, auth.RoleAdmin)
	if err != nil {
		return nil, err
	}
	p, err := s.activeProject(ctx, a.Org.ID, req.ProjectId)
	if err != nil {
		return nil, err
	}
	name, checks := p.DisplayName, p.CommitChecks
	if req.Body.DisplayName != nil {
		name = nil // an empty name goes back to the repository's
		if v := strings.TrimSpace(*req.Body.DisplayName); v != "" {
			if utf8.RuneCountInString(v) > 64 {
				return nil, errUnprocessable("name_too_long", "a project name has at most 64 characters")
			}
			name = &v
		}
	}
	if req.Body.CommitChecks != nil {
		checks = *req.Body.CommitChecks
	}
	var out db.Project
	err = s.Store.WithTx(ctx, func(q *db.Queries) error {
		if out, err = q.UpdateProjectSettings(ctx, db.UpdateProjectSettingsParams{OrgID: a.Org.ID, ID: p.ID, DisplayName: name, CommitChecks: checks}); err != nil {
			return err
		}
		return s.audit(ctx, q, a.Org.ID, a.P, "project.update", "project", p.ID.String(), map[string]any{"display_name": name, "commit_checks": checks})
	})
	if err != nil {
		return nil, err
	}
	return apigen.UpdateProject200JSONResponse(toProject(out)), nil
}
