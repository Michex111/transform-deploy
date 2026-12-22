package api

import (
	"context"
	"errors"
	"slices"
	"sort"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"transform-deploy/control-plane/internal/api/apigen"
	"transform-deploy/control-plane/internal/auth"
	"transform-deploy/control-plane/internal/deploy"
	"transform-deploy/control-plane/internal/store"
	"transform-deploy/control-plane/internal/store/db"
)

// Shared variables are sealed like a service's, under the organization and no service environment (uuid.Nil).

func (s *Server) sharedVar(ctx context.Context, org uuid.UUID, r db.SharedEnvVar, author string) (apigen.SharedEnvVar, error) {
	out := apigen.SharedEnvVar{Key: r.Key, Secret: r.IsSecret, Projects: r.Projects, UpdatedAt: r.UpdatedAt}
	if out.Projects == nil {
		out.Projects = []uuid.UUID{}
	}
	if author != "" {
		out.UpdatedBy = &author
	}
	if !r.IsSecret {
		plain, err := s.Vault.Open(ctx, org, uuid.Nil, r.Key, r.ValueEnc)
		if err != nil {
			return out, err
		}
		v := string(plain)
		out.Value = &v
	}
	return out, nil
}

// ListSharedEnv lists the team's shared variables.
func (s *Server) ListSharedEnv(ctx context.Context, req apigen.ListSharedEnvRequestObject) (apigen.ListSharedEnvResponseObject, error) {
	a, err := s.requireOrg(ctx, req.Org, auth.RoleViewer)
	if err != nil {
		return nil, err
	}
	if err := s.needVault(); err != nil {
		return nil, err
	}
	rows, err := s.Store.ListSharedEnvVars(ctx, a.Org.ID)
	if err != nil {
		return nil, err
	}
	out := apigen.SharedEnvList{Items: make([]apigen.SharedEnvVar, 0, len(rows))}
	for _, r := range rows {
		v, err := s.sharedVar(ctx, a.Org.ID, db.SharedEnvVar{Key: r.Key, ValueEnc: r.ValueEnc, IsSecret: r.IsSecret, Projects: r.Projects, UpdatedAt: r.UpdatedAt}, r.Author)
		if err != nil {
			return nil, err
		}
		out.Items = append(out.Items, v)
	}
	return apigen.ListSharedEnv200JSONResponse(out), nil
}

// restart tells every service of the projects that its variables changed, so that running ones pick them up.
func (s *Server) restartProjects(ctx context.Context, tx pgx.Tx, q *db.Queries, org uuid.UUID, projects []uuid.UUID) error {
	if len(projects) == 0 {
		return nil
	}
	ids, err := q.ListServiceEnvIDsOfProjects(ctx, db.ListServiceEnvIDsOfProjectsParams{OrgID: org, Projects: projects})
	if err != nil {
		return err
	}
	for _, id := range ids {
		if _, err := q.LockServiceEnv(ctx, id); err != nil {
			return err
		}
		se, err := q.BumpEnvVersion(ctx, db.BumpEnvVersionParams{OrgID: org, ID: id})
		if err != nil {
			return err
		}
		if s.Deploys != nil {
			if err := s.planEnvChange(ctx, tx, q, org, se); err != nil {
				return err
			}
		}
	}
	return nil
}

// SetSharedEnv adds or changes a shared variable.
func (s *Server) SetSharedEnv(ctx context.Context, req apigen.SetSharedEnvRequestObject) (apigen.SetSharedEnvResponseObject, error) {
	a, err := s.requireOrg(ctx, req.Org, auth.RoleAdmin)
	if err != nil {
		return nil, err
	}
	if err := s.needVault(); err != nil {
		return nil, err
	}
	if deploy.ReservedName(req.Key) {
		return nil, errUnprocessable("reserved_name", req.Key+" is set by the platform (PORT and names starting with TRANSFORM_)")
	}
	projects := slices.Clone(req.Body.Projects)
	for _, id := range projects {
		if _, err := s.activeProject(ctx, a.Org.ID, id); err != nil {
			return nil, err
		}
	}
	var row db.SharedEnvVar
	err = s.Store.WithPgxTx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		cur, err := q.GetSharedEnvVar(ctx, db.GetSharedEnvVarParams{OrgID: a.Org.ID, Key: req.Key})
		exists := err == nil
		if err != nil && !errors.Is(store.NotFound(err), store.ErrNotFound) {
			return err
		}
		var sealed []byte
		switch {
		case req.Body.Value != nil:
			if sealed, err = s.Vault.Seal(ctx, a.Org.ID, uuid.Nil, req.Key, []byte(*req.Body.Value)); err != nil {
				return err
			}
		case exists:
			sealed = cur.ValueEnc
			if cur.IsSecret && !req.Body.Secret {
				return errUnprocessable("value_required", "enter the value again to stop it being secret")
			}
		default:
			return errUnprocessable("value_required", "a new variable needs a value")
		}
		row, err = q.UpsertSharedEnvVar(ctx, db.UpsertSharedEnvVarParams{
			OrgID: a.Org.ID, Key: req.Key, ValueEnc: sealed, IsSecret: req.Body.Secret, Projects: projects, UpdatedBy: uuid.NullUUID{UUID: a.P.UserID, Valid: true},
		})
		if err != nil {
			return err
		}
		// Projects that lost the variable need telling as much as those that have it.
		affected := append(slices.Clone(projects), cur.Projects...)
		sort.Slice(affected, func(i, j int) bool { return affected[i].String() < affected[j].String() })
		if err := s.restartProjects(ctx, tx, q, a.Org.ID, slices.Compact(affected)); err != nil {
			return err
		}
		return s.audit(ctx, q, a.Org.ID, a.P, "env.shared.set", "shared_env", req.Key, map[string]any{"projects": len(projects)})
	})
	if err != nil {
		return nil, err
	}
	out, err := s.sharedVar(ctx, a.Org.ID, row, "")
	if err != nil {
		return nil, err
	}
	return apigen.SetSharedEnv200JSONResponse(out), nil
}

// DeleteSharedEnv removes a shared variable.
func (s *Server) DeleteSharedEnv(ctx context.Context, req apigen.DeleteSharedEnvRequestObject) (apigen.DeleteSharedEnvResponseObject, error) {
	a, err := s.requireOrg(ctx, req.Org, auth.RoleAdmin)
	if err != nil {
		return nil, err
	}
	err = s.Store.WithPgxTx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		row, err := q.DeleteSharedEnvVar(ctx, db.DeleteSharedEnvVarParams{OrgID: a.Org.ID, Key: req.Key})
		if errors.Is(store.NotFound(err), store.ErrNotFound) {
			return errNotFound("variable_not_found", "no such shared variable")
		}
		if err != nil {
			return err
		}
		if err := s.restartProjects(ctx, tx, q, a.Org.ID, row.Projects); err != nil {
			return err
		}
		return s.audit(ctx, q, a.Org.ID, a.P, "env.shared.delete", "shared_env", req.Key, nil)
	})
	if err != nil {
		return nil, err
	}
	return apigen.DeleteSharedEnv204Response{}, nil
}

// ListEnvWarnings finds secrets whose production value is used elsewhere too. Values are compared here and never sent.
func (s *Server) ListEnvWarnings(ctx context.Context, req apigen.ListEnvWarningsRequestObject) (apigen.ListEnvWarningsResponseObject, error) {
	a, err := s.requireOrg(ctx, req.Org, auth.RoleDeveloper)
	if err != nil {
		return nil, err
	}
	if _, err := s.activeProject(ctx, a.Org.ID, req.ProjectId); err != nil {
		return nil, err
	}
	if err := s.needVault(); err != nil {
		return nil, err
	}
	envs, err := s.Store.ListServiceEnvViews(ctx, db.ListServiceEnvViewsParams{OrgID: a.Org.ID, ProjectID: uuid.NullUUID{UUID: req.ProjectId, Valid: true}})
	if err != nil {
		return nil, err
	}
	type name struct{ service, key string }
	prod := map[name]string{}
	others := map[name]map[string]string{} // value by environment
	for _, e := range envs {
		vars, err := s.Store.ListEnvVars(ctx, db.ListEnvVarsParams{OrgID: a.Org.ID, ServiceEnvID: e.ID})
		if err != nil {
			return nil, err
		}
		for _, v := range vars {
			if !v.IsSecret {
				continue
			}
			plain, err := s.Vault.Open(ctx, a.Org.ID, e.ID, v.Key, v.ValueEnc)
			if err != nil {
				return nil, err
			}
			n := name{e.ServiceName, v.Key}
			if e.EnvironmentName == "production" {
				prod[n] = string(plain)
				continue
			}
			if others[n] == nil {
				others[n] = map[string]string{}
			}
			others[n][e.EnvironmentName] = string(plain)
		}
	}
	type item = struct {
		Environments []string `json:"environments"`
		Key          string   `json:"key"`
		Service      string   `json:"service"`
	}
	items := []item{}
	for n, value := range prod {
		var same []string
		for env, v := range others[n] {
			if v == value {
				same = append(same, env)
			}
		}
		if len(same) > 0 {
			sort.Strings(same)
			items = append(items, item{Environments: same, Key: n.key, Service: n.service})
		}
	}
	sort.Slice(items, func(i, j int) bool { return items[i].Service+items[i].Key < items[j].Service+items[j].Key })
	return apigen.ListEnvWarnings200JSONResponse(apigen.EnvWarningList{Items: items}), nil
}
