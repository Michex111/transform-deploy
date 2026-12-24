package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"transform-deploy/control-plane/internal/api/apigen"
	"transform-deploy/control-plane/internal/auth"
	"transform-deploy/control-plane/internal/deploy"
	"transform-deploy/control-plane/internal/events"
	"transform-deploy/control-plane/internal/gitprovider"
	"transform-deploy/control-plane/internal/hostinfo"
	"transform-deploy/control-plane/internal/secrets"
	"transform-deploy/control-plane/internal/store"
	"transform-deploy/control-plane/internal/store/db"
)

const maxEnvVars = 200

func errUnprocessable(code, detail string) *Error {
	return newErr(http.StatusUnprocessableEntity, code, "Unprocessable request", detail)
}

func (s *Server) needDeploys() error {
	if s.Deploys == nil {
		return errUnavailable("deployments are not configured on this control plane")
	}
	return nil
}

func (s *Server) needVault() error {
	if s.Vault == nil {
		return errUnavailable("secrets are not configured on this control plane (CP_SECRETS_KEYS)")
	}
	return nil
}

func toDeployment(d db.Deployment) apigen.Deployment {
	out := apigen.Deployment{
		Id: d.ID, ServiceEnvId: d.ServiceEnvID, BuildId: d.BuildID, Trigger: apigen.DeploymentTrigger(d.Trigger),
		Status: apigen.DeploymentStatus(d.Status), Error: d.Error, Sha: d.Sha, Force: d.Force,
		CancelRequested: d.CancelRequestedAt != nil, CreatedAt: d.CreatedAt, StartedAt: d.StartedAt, FinishedAt: d.FinishedAt,
	}
	if d.PushID.Valid {
		out.PushId = &d.PushID.UUID
	}
	return out
}

func (s *Server) serviceEnv(ctx context.Context, org, id uuid.UUID) (db.ServiceEnv, error) {
	se, err := s.Store.GetServiceEnvForOrg(ctx, db.GetServiceEnvForOrgParams{OrgID: org, ID: id})
	if err != nil {
		if errors.Is(store.NotFound(err), store.ErrNotFound) {
			return se, errNotFound("service_env_not_found", "no such service environment")
		}
		return se, err
	}
	return se, nil
}

func (s *Server) deployment(ctx context.Context, org, id uuid.UUID) (db.Deployment, error) {
	d, err := s.Store.GetDeploymentForOrg(ctx, db.GetDeploymentForOrgParams{OrgID: org, ID: id})
	if err != nil {
		if errors.Is(store.NotFound(err), store.ErrNotFound) {
			return d, errNotFound("deployment_not_found", "no such deployment")
		}
		return d, err
	}
	return d, nil
}

func toServiceEnv(v db.ListServiceEnvViewsRow) apigen.ServiceEnv {
	out := apigen.ServiceEnv{
		Id: v.ID, ServiceId: v.ServiceID, ServiceName: v.ServiceName, ServiceType: apigen.ServiceEnvServiceType(v.ServiceType),
		ServiceStatus: apigen.ServiceEnvServiceStatus(v.ServiceStatus), EnvironmentId: v.EnvironmentID, EnvironmentName: v.EnvironmentName,
		EnvVersion: v.EnvVersion, DeployedSha: v.LastDeployedSha, DeployedReleaseKey: v.DeployedReleaseKey, Host: v.HostName,
	}
	suspended, deleted := v.SuspendedAt != nil, v.DeletedAt != nil
	out.Suspended, out.Deleted = &suspended, &deleted
	sleeping := v.SleptAt != nil && v.ServiceType == "container"
	out.Sleeping, out.SleptAt = &sleeping, v.SleptAt
	if v.CurrentBuildID.Valid {
		out.CurrentBuildId = &v.CurrentBuildID.UUID
	}
	if v.CurrentDeploymentID.Valid {
		out.CurrentDeploymentId = &v.CurrentDeploymentID.UUID
	}
	if v.HostPort.Valid {
		p := int(v.HostPort.Int32)
		out.Port = &p
	}
	return out
}

func (s *Server) ListServiceEnvs(ctx context.Context, req apigen.ListServiceEnvsRequestObject) (apigen.ListServiceEnvsResponseObject, error) {
	a, err := s.requireOrg(ctx, req.Org, auth.RoleViewer)
	if err != nil {
		return nil, err
	}
	p, err := s.activeProject(ctx, a.Org.ID, req.ProjectId)
	if err != nil {
		return nil, err
	}
	rows, err := s.Store.ListServiceEnvViews(ctx, db.ListServiceEnvViewsParams{OrgID: a.Org.ID, ProjectID: uuid.NullUUID{UUID: p.ID, Valid: true},
		IncludeDeleted: req.Params.IncludeDeleted != nil && *req.Params.IncludeDeleted})
	if err != nil {
		return nil, err
	}
	out := apigen.ServiceEnvList{Items: make([]apigen.ServiceEnv, 0, len(rows))}
	for _, r := range rows {
		out.Items = append(out.Items, toServiceEnv(r))
	}
	return apigen.ListServiceEnvs200JSONResponse(out), nil
}

func (s *Server) GetServiceEnv(ctx context.Context, req apigen.GetServiceEnvRequestObject) (apigen.GetServiceEnvResponseObject, error) {
	a, err := s.requireOrg(ctx, req.Org, auth.RoleViewer)
	if err != nil {
		return nil, err
	}
	rows, err := s.Store.ListServiceEnvViews(ctx, db.ListServiceEnvViewsParams{OrgID: a.Org.ID, ID: uuid.NullUUID{UUID: req.ServiceEnvId, Valid: true}, IncludeDeleted: true})
	if err != nil {
		return nil, err
	}
	if len(rows) != 1 {
		return nil, errNotFound("service_env_not_found", "no such service environment")
	}
	return apigen.GetServiceEnv200JSONResponse(toServiceEnv(rows[0])), nil
}

func (s *Server) ListDeployments(ctx context.Context, req apigen.ListDeploymentsRequestObject) (apigen.ListDeploymentsResponseObject, error) {
	a, err := s.requireOrg(ctx, req.Org, auth.RoleViewer)
	if err != nil {
		return nil, err
	}
	if _, err := s.serviceEnv(ctx, a.Org.ID, req.ServiceEnvId); err != nil {
		return nil, err
	}
	rows, err := s.Store.ListServiceEnvDeployments(ctx, db.ListServiceEnvDeploymentsParams{OrgID: a.Org.ID, ServiceEnvID: req.ServiceEnvId, Limit: pageLimit(req.Params.Limit)})
	if err != nil {
		return nil, err
	}
	out := apigen.DeploymentList{Items: make([]apigen.Deployment, 0, len(rows))}
	for _, d := range rows {
		out.Items = append(out.Items, toDeployment(d))
	}
	return apigen.ListDeployments200JSONResponse(out), nil
}

func (s *Server) GetDeployment(ctx context.Context, req apigen.GetDeploymentRequestObject) (apigen.GetDeploymentResponseObject, error) {
	a, err := s.requireOrg(ctx, req.Org, auth.RoleViewer)
	if err != nil {
		return nil, err
	}
	d, err := s.deployment(ctx, a.Org.ID, req.DeploymentId)
	if err != nil {
		return nil, err
	}
	targets, err := s.Store.ListDeploymentTargets(ctx, d.ID)
	if err != nil {
		return nil, err
	}
	events, err := s.Store.ListDeploymentEvents(ctx, db.ListDeploymentEventsParams{OrgID: a.Org.ID, DeploymentID: d.ID, Limit: 500})
	if err != nil {
		return nil, err
	}
	out := apigen.DeploymentDetail{Deployment: toDeployment(d), Targets: make([]apigen.DeploymentTarget, 0, len(targets)), Events: make([]apigen.DeploymentEvent, 0, len(events))}
	for _, t := range targets {
		dt := apigen.DeploymentTarget{Instance: int(t.Instance), Kept: t.Kept, HostId: t.HostID, HostName: t.HostName, Status: t.Status, ErrorCode: t.ErrorCode, Detail: t.Detail, LogTail: t.LogTail, FinishedAt: t.FinishedAt}
		if t.Port.Valid {
			p := int(t.Port.Int32)
			dt.Port = &p
		}
		out.Targets = append(out.Targets, dt)
	}
	for _, e := range events {
		out.Events = append(out.Events, apigen.DeploymentEvent{Id: e.ID, Kind: e.Kind, Message: e.Message, CreatedAt: e.CreatedAt})
	}
	return apigen.GetDeployment200JSONResponse(out), nil
}

func (s *Server) CancelDeployment(ctx context.Context, req apigen.CancelDeploymentRequestObject) (apigen.CancelDeploymentResponseObject, error) {
	a, err := s.requireOrg(ctx, req.Org, auth.RoleDeveloper)
	if err != nil {
		return nil, err
	}
	var out db.Deployment
	err = s.Store.WithTx(ctx, func(q *db.Queries) error {
		d, err := q.GetDeploymentForOrg(ctx, db.GetDeploymentForOrgParams{OrgID: a.Org.ID, ID: req.DeploymentId})
		if err != nil {
			if errors.Is(store.NotFound(err), store.ErrNotFound) {
				return errNotFound("deployment_not_found", "no such deployment")
			}
			return err
		}
		// The service environment's lock orders this against the deployment starting.
		if _, err := q.LockServiceEnv(ctx, d.ServiceEnvID); err != nil {
			return err
		}
		if d, err = q.GetDeployment(ctx, d.ID); err != nil {
			return err
		}
		if out, err = s.cancelDeployment(ctx, q, a.Org.ID, a.P, d); err != nil {
			return err
		}
		return s.audit(ctx, q, a.Org.ID, a.P, "deployment.cancel", "deployment", d.ID.String(), map[string]any{"service_env_id": d.ServiceEnvID.String()})
	})
	if err != nil {
		return nil, err
	}
	return apigen.CancelDeployment200JSONResponse(toDeployment(out)), nil
}

// cancelDeployment stops a deployment that has not finished, as the person who asked: a waiting one ends at
// once, a running one is asked to stop and its job tells the host. The service environment must be locked.
func (s *Server) cancelDeployment(ctx context.Context, q *db.Queries, org uuid.UUID, p *auth.Principal, d db.Deployment) (db.Deployment, error) {
	var out db.Deployment
	var err error
	switch d.Status {
	case "pending":
		msg := "canceled"
		if out, err = q.FinishDeployment(ctx, db.FinishDeploymentParams{ID: d.ID, Status: "canceled", Error: &msg}); err != nil {
			return out, err
		}
		if err := q.InsertDeploymentEvent(ctx, db.InsertDeploymentEventParams{OrgID: org, DeploymentID: d.ID, Kind: "canceled", Message: msg}); err != nil {
			return out, err
		}
		if _, err := events.Record(ctx, q, events.Event{
			OrgID: org, ServiceEnvID: d.ServiceEnvID, Kind: events.DeployCanceled, Actor: eventActor(p),
			Payload: map[string]any{"deployment_id": d.ID.String(), "build_id": d.BuildID.String(), "trigger": d.Trigger, "message": msg},
		}); err != nil {
			return out, err
		}
	case "in_progress":
		// Its job tells the host and records how it ended.
		if out, err = q.RequestDeploymentCancel(ctx, db.RequestDeploymentCancelParams{OrgID: org, ID: d.ID}); err != nil {
			return out, err
		}
	default:
		return out, errConflict("deployment_finished", "the deployment already "+d.Status)
	}
	return out, nil
}

func (s *Server) CreateDeployment(ctx context.Context, req apigen.CreateDeploymentRequestObject) (apigen.CreateDeploymentResponseObject, error) {
	a, err := s.requireOrg(ctx, req.Org, auth.RoleDeveloper)
	if err != nil {
		return nil, err
	}
	if err := s.needDeploys(); err != nil {
		return nil, err
	}
	se, err := s.serviceEnv(ctx, a.Org.ID, req.ServiceEnvId)
	if err != nil {
		return nil, err
	}
	var out db.Deployment
	err = s.Store.WithPgxTx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		cur, err := q.LockServiceEnv(ctx, se.ID)
		if err != nil {
			return err
		}
		in := deploy.PlanInput{ServiceEnvID: se.ID, Trigger: deploy.TriggerManual, Force: true,
			RequestedBy: uuid.NullUUID{UUID: a.P.UserID, Valid: true}}
		var base db.Deployment
		haveBase := false
		if cur.CurrentDeploymentID.Valid {
			if base, err = q.GetDeployment(ctx, cur.CurrentDeploymentID.UUID); err != nil {
				return err
			}
			haveBase = true
		}
		detail, err := q.GetServiceEnvDetail(ctx, se.ID)
		if err != nil {
			return err
		}
		if detail.ServiceStatus == "orphaned" {
			return errConflict("service_orphaned", "the service is no longer in transform.yaml")
		}
		if req.Body.BuildId == nil {
			if !haveBase {
				return errConflict("nothing_deployed", "nothing has been deployed to this service environment yet; push a commit, or deploy a build")
			}
			in.BuildID, in.Sha, in.Artifact, in.RuntimeSpec, in.ServiceType = base.BuildID, base.Sha, base.Artifact, base.RuntimeSpec, base.ServiceType
		} else {
			b, err := q.GetBuildForOrg(ctx, db.GetBuildForOrgParams{OrgID: a.Org.ID, ID: *req.Body.BuildId})
			if err != nil {
				if errors.Is(store.NotFound(err), store.ErrNotFound) || b.ServiceID != detail.ServiceID {
					return errNotFound("build_not_found", "no such build")
				}
				return err
			}
			if b.ServiceID != detail.ServiceID {
				return errNotFound("build_not_found", "no such build")
			}
			if b.Status != "succeeded" {
				return errConflict("build_not_deployable", "only a build that succeeded can be deployed (this one "+b.Status+")")
			}
			artifact := b.ArtifactSha256
			if b.ImageDigest != nil {
				artifact = b.ImageDigest
			}
			rs, err := q.LastRuntimeSpecForBuild(ctx, db.LastRuntimeSpecForBuildParams{ServiceEnvID: se.ID, BuildID: b.ID, ServiceID: detail.ServiceID, EnvironmentID: detail.EnvironmentID})
			switch {
			case err == nil:
				in.RuntimeSpec = rs
			case errors.Is(store.NotFound(err), store.ErrNotFound) && haveBase:
				in.RuntimeSpec = base.RuntimeSpec
			case errors.Is(store.NotFound(err), store.ErrNotFound):
				return errConflict("no_runtime_spec", "this build has no recorded runtime configuration to deploy with")
			default:
				return err
			}
			in.BuildID, in.Sha, in.Artifact, in.ServiceType = b.ID, b.Sha, *artifact, detail.ServiceType
			if !haveBase || base.BuildID != b.ID {
				in.Trigger = deploy.TriggerRollback
			}
		}
		if out, err = s.Deploys.PlanTx(ctx, tx, q, a.Org.ID, in); err != nil {
			return err
		}
		return s.audit(ctx, q, a.Org.ID, a.P, "deployment.create", "deployment", out.ID.String(),
			map[string]any{"service_env_id": se.ID.String(), "build_id": out.BuildID.String(), "trigger": out.Trigger})
	})
	if err != nil {
		return nil, err
	}
	return apigen.CreateDeployment202JSONResponse(toDeployment(out)), nil
}

// ---------------------------------------------------------------- environment variables

func (s *Server) envState(ctx context.Context, org uuid.UUID, se db.ServiceEnv) (apigen.EnvState, error) {
	rows, err := s.Store.ListEnvVars(ctx, db.ListEnvVarsParams{OrgID: org, ServiceEnvID: se.ID})
	if err != nil {
		return apigen.EnvState{}, err
	}
	out := apigen.EnvState{Version: se.EnvVersion, Vars: make([]apigen.EnvVar, 0, len(rows))}
	if se.CurrentDeploymentID.Valid {
		dep, err := s.Store.GetDeployment(ctx, se.CurrentDeploymentID.UUID)
		if err != nil && !errors.Is(store.NotFound(err), store.ErrNotFound) {
			return apigen.EnvState{}, err
		}
		if err == nil {
			v := dep.EnvVersion
			out.DeployedVersion = &v
		}
	}
	for _, r := range rows {
		v := apigen.EnvVar{Key: r.Key, Secret: r.IsSecret, UpdatedAt: r.UpdatedAt}
		if !r.IsSecret {
			plain, err := s.Vault.Open(ctx, org, se.ID, r.Key, r.ValueEnc)
			if err != nil {
				return out, fmt.Errorf("variable %s: %w", r.Key, err)
			}
			val := string(plain)
			v.Value = &val
		}
		out.Vars = append(out.Vars, v)
	}
	authors, err := s.Store.ListEnvVarAuthors(ctx, db.ListEnvVarAuthorsParams{OrgID: org, ServiceEnvID: se.ID})
	if err != nil {
		return out, err
	}
	by := map[string]string{}
	for _, a := range authors {
		by[a.Key] = a.DisplayName
	}
	for i := range out.Vars {
		if name := by[out.Vars[i].Key]; name != "" {
			out.Vars[i].UpdatedBy = &name
		}
	}
	shared, err := s.Store.ListSharedEnvVarsForServiceEnv(ctx, db.ListSharedEnvVarsForServiceEnvParams{OrgID: org, ID: se.ID})
	if err != nil {
		return out, err
	}
	list := make([]struct {
		Key    string `json:"key"`
		Secret bool   `json:"secret"`
	}, 0, len(shared))
	for _, v := range shared {
		list = append(list, struct {
			Key    string `json:"key"`
			Secret bool   `json:"secret"`
		}{Key: v.Key, Secret: v.IsSecret})
	}
	out.Shared = &list
	return out, nil
}

func (s *Server) GetEnv(ctx context.Context, req apigen.GetEnvRequestObject) (apigen.GetEnvResponseObject, error) {
	a, err := s.requireOrg(ctx, req.Org, auth.RoleViewer)
	if err != nil {
		return nil, err
	}
	se, err := s.serviceEnv(ctx, a.Org.ID, req.ServiceEnvId)
	if err != nil {
		return nil, err
	}
	if err := s.needVault(); err != nil {
		return nil, err
	}
	out, err := s.envState(ctx, a.Org.ID, se)
	if err != nil {
		return nil, err
	}
	return apigen.GetEnv200JSONResponse(out), nil
}

func (s *Server) UpdateEnv(ctx context.Context, req apigen.UpdateEnvRequestObject) (apigen.UpdateEnvResponseObject, error) {
	a, err := s.requireOrg(ctx, req.Org, auth.RoleDeveloper)
	if err != nil {
		return nil, err
	}
	se, err := s.serviceEnv(ctx, a.Org.ID, req.ServiceEnvId)
	if err != nil {
		return nil, err
	}
	if err := s.needVault(); err != nil {
		return nil, err
	}
	var set []apigen.EnvSet
	var unset []string
	if req.Body.Set != nil {
		set = *req.Body.Set
	}
	if req.Body.Unset != nil {
		unset = *req.Body.Unset
	}
	if len(set) == 0 && len(unset) == 0 {
		return nil, errUnprocessable("empty_update", "nothing to set or unset")
	}
	seen := map[string]bool{}
	for _, v := range set {
		if deploy.ReservedName(v.Key) {
			return nil, errUnprocessable("reserved_name", v.Key+" is set by the platform (PORT and names starting with TRANSFORM_)")
		}
		if seen[v.Key] {
			return nil, errUnprocessable("duplicate_key", v.Key+" appears twice")
		}
		seen[v.Key] = true
	}
	for _, k := range unset {
		if seen[k] {
			return nil, errUnprocessable("duplicate_key", k+" is both set and unset")
		}
		seen[k] = true
	}

	var final db.ServiceEnv
	err = s.Store.WithPgxTx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		cur, err := q.LockServiceEnv(ctx, se.ID)
		if err != nil {
			return err
		}
		existing, err := q.ListEnvVars(ctx, db.ListEnvVarsParams{OrgID: a.Org.ID, ServiceEnvID: se.ID})
		if err != nil {
			return err
		}
		have := map[string]bool{}
		for _, e := range existing {
			have[e.Key] = true
		}
		total := len(existing)
		for _, v := range set {
			if !have[v.Key] {
				total++
			}
		}
		for _, k := range unset {
			if have[k] {
				total--
			}
		}
		if total > maxEnvVars {
			return errUnprocessable("too_many_variables", fmt.Sprintf("a service environment holds at most %d variables", maxEnvVars))
		}
		for _, v := range set {
			sealed, err := s.Vault.Seal(ctx, a.Org.ID, se.ID, v.Key, []byte(v.Value))
			if err != nil {
				return err
			}
			secret := v.Secret != nil && *v.Secret
			if err := q.UpsertEnvVar(ctx, db.UpsertEnvVarParams{OrgID: a.Org.ID, ServiceEnvID: se.ID, Key: v.Key, ValueEnc: sealed, IsSecret: secret, UpdatedBy: uuid.NullUUID{UUID: a.P.UserID, Valid: true}}); err != nil {
				return err
			}
		}
		removed := []string{}
		for _, k := range unset {
			n, err := q.DeleteEnvVar(ctx, db.DeleteEnvVarParams{OrgID: a.Org.ID, ServiceEnvID: se.ID, Key: k})
			if err != nil {
				return err
			}
			if n > 0 {
				removed = append(removed, k)
			}
		}
		if len(set) == 0 && len(removed) == 0 {
			final = cur
			return nil
		}
		if cur, err = q.BumpEnvVersion(ctx, db.BumpEnvVersionParams{OrgID: a.Org.ID, ID: se.ID}); err != nil {
			return err
		}
		if s.Deploys != nil {
			if err := s.planEnvChange(ctx, tx, q, a.Org.ID, cur); err != nil {
				return err
			}
		}
		keys := make([]string, 0, len(set))
		for _, v := range set {
			keys = append(keys, v.Key)
		}
		sort.Strings(keys)
		sort.Strings(removed)
		// Keys only: values never reach the audit log.
		if err := s.audit(ctx, q, a.Org.ID, a.P, "env.update", "service_env", se.ID.String(),
			map[string]any{"set": keys, "unset": removed, "version": cur.EnvVersion}); err != nil {
			return err
		}
		final = cur
		return nil
	})
	if err != nil {
		if errors.Is(err, secrets.ErrUnavailable) {
			return nil, errUnavailable("secrets are not configured on this control plane (CP_SECRETS_KEYS)")
		}
		return nil, err
	}
	// Read after the commit: the state is what the database now holds.
	out, err := s.envState(ctx, a.Org.ID, final)
	if err != nil {
		return nil, err
	}
	return apigen.UpdateEnv200JSONResponse(out), nil
}

// planEnvChange redeploys what is running (or about to run) with the new values.
// Nothing happens for a service that has never been deployed: its first deployment reads them.
func (s *Server) planEnvChange(ctx context.Context, tx pgx.Tx, q *db.Queries, org uuid.UUID, se db.ServiceEnv) error {
	if pending, err := q.HasPendingDeployment(ctx, se.ID); err != nil {
		return err
	} else if pending {
		return nil // it reads the values when it starts
	}
	base, err := q.GetEnvChangeBase(ctx, se.ID)
	if errors.Is(store.NotFound(err), store.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	_, err = s.Deploys.PlanTx(ctx, tx, q, org, deploy.PlanInput{
		ServiceEnvID: se.ID, BuildID: base.BuildID, Trigger: deploy.TriggerEnvChange, Sha: base.Sha, Artifact: base.Artifact,
		RuntimeSpec: base.RuntimeSpec, ServiceType: base.ServiceType,
	})
	return err
}

// ---------------------------------------------------------------- projects and hosts

func (s *Server) DeployProject(ctx context.Context, req apigen.DeployProjectRequestObject) (apigen.DeployProjectResponseObject, error) {
	a, err := s.requireOrg(ctx, req.Org, auth.RoleDeveloper)
	if err != nil {
		return nil, err
	}
	if s.GitHub == nil || s.Jobs == nil {
		return nil, errUnavailable("the GitHub integration is not configured")
	}
	p, err := s.activeProject(ctx, a.Org.ID, req.ProjectId)
	if err != nil {
		return nil, err
	}
	envs, err := s.Store.ListEnvironments(ctx, db.ListEnvironmentsParams{OrgID: a.Org.ID, ProjectID: p.ID})
	if err != nil {
		return nil, err
	}
	var env *db.Environment
	for i := range envs {
		if envs[i].Name == req.Body.Environment {
			env = &envs[i]
		}
	}
	if env == nil {
		return nil, errNotFound("environment_not_found", "the project has no such environment")
	}
	md := manualDeploy{Force: req.Body.Force != nil && *req.Body.Force, Pusher: "manual", Message: "Deploy requested from the API"}
	if req.Body.Sha != nil {
		md.Sha = *req.Body.Sha
	}
	if req.Body.Services != nil {
		md.Services = *req.Body.Services
	}
	push, err := s.startManualDeploy(ctx, p, *env, md, func(q *db.Queries, push db.Push) error {
		meta := map[string]any{"environment": env.Name, "sha": push.AfterSha, "force": push.Force}
		if len(push.OnlyServices) > 0 {
			meta["services"] = push.OnlyServices
		}
		return s.audit(ctx, q, a.Org.ID, a.P, "project.deploy", "project", p.ID.String(), meta)
	})
	if err != nil {
		return nil, err
	}
	return apigen.DeployProject202JSONResponse(apigen.DeployProjectResponse{PushId: push.ID, Sha: push.AfterSha}), nil
}

// manualDeploy is a request to deploy one environment now, by a person or a hook.
type manualDeploy struct {
	Sha      string   // empty: the head of the environment's branch; otherwise a commit in its history
	Services []string // empty: every service the branch deploys
	Force    bool
	Pusher   string
	Message  string
}

// startManualDeploy records a push for an environment and starts resolving it. record runs in the same
// transaction, for the audit entry.
func (s *Server) startManualDeploy(ctx context.Context, p db.Project, env db.Environment, md manualDeploy, record func(q *db.Queries, push db.Push) error) (db.Push, error) {
	if len(md.Services) > 0 {
		known, err := s.Store.ListServices(ctx, db.ListServicesParams{OrgID: p.OrgID, ProjectID: p.ID})
		if err != nil {
			return db.Push{}, err
		}
		have := map[string]bool{}
		for _, k := range known {
			have[k.Name] = true
		}
		for _, name := range md.Services {
			if !have[name] {
				return db.Push{}, errUnprocessable("unknown_service", "the project has no service named "+name+"; it appears once a push has created it")
			}
		}
	}
	var sha string
	if md.Sha == "" {
		head, err := s.branchHead(ctx, p.OrgID, p, env.Branch)
		if err != nil {
			return db.Push{}, err
		}
		sha = head
	} else {
		inst, err := s.usableInstallation(ctx, p.OrgID, p.InstallationID)
		if err != nil {
			return db.Push{}, err
		}
		sha, err = s.GitHub.CommitOnBranch(ctx, inst.InstallationID, p.FullName, md.Sha, env.Branch)
		switch {
		case errors.Is(err, gitprovider.ErrNotFound):
			return db.Push{}, errNotFound("commit_not_found", "no commit "+md.Sha+" in "+p.FullName+" (or the branch is gone)")
		case errors.Is(err, gitprovider.ErrNotOnBranch):
			return db.Push{}, errUnprocessable("commit_not_on_branch", "commit "+md.Sha+" is not in the history of "+env.Branch+", so "+env.Name+" cannot deploy it")
		case err != nil:
			return db.Push{}, providerError(err)
		}
	}
	var only []string
	if len(md.Services) > 0 {
		only = slices.Clone(md.Services)
		slices.Sort(only)
		only = slices.Compact(only)
	}
	var push db.Push
	err := s.Store.WithPgxTx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		var err error
		push, err = q.InsertPush(ctx, db.InsertPushParams{
			OrgID: p.OrgID, ProjectID: p.ID, DeliveryID: "manual-" + uuid.NewString(),
			Ref: "refs/heads/" + env.Branch, BeforeSha: zeroSHA, AfterSha: sha, Pusher: md.Pusher,
			HeadMessage: md.Message, Source: "manual", Force: md.Force, OnlyServices: only,
		})
		if err != nil {
			return err
		}
		if err := s.Jobs.EnqueueResolve(ctx, tx, push.ID); err != nil {
			return err
		}
		return record(q, push)
	})
	return push, err
}

// branchHead is the commit a branch of the project points to on GitHub right now.
func (s *Server) branchHead(ctx context.Context, org uuid.UUID, p db.Project, branch string) (string, error) {
	inst, err := s.usableInstallation(ctx, org, p.InstallationID)
	if err != nil {
		return "", err
	}
	head, err := s.GitHub.BranchHead(ctx, inst.InstallationID, p.FullName, branch)
	if err != nil {
		if errors.Is(err, gitprovider.ErrNotFound) {
			return "", errConflict("branch_empty", "the branch has no commits yet")
		}
		return "", providerError(err)
	}
	return head, nil
}

func validSelector(m map[string]string) bool { return hostinfo.ValidLabels(m, true) }

func (s *Server) UpdateEnvironment(ctx context.Context, req apigen.UpdateEnvironmentRequestObject) (apigen.UpdateEnvironmentResponseObject, error) {
	a, err := s.requireOrg(ctx, req.Org, auth.RoleAdmin)
	if err != nil {
		return nil, err
	}
	if _, err := s.activeProject(ctx, a.Org.ID, req.ProjectId); err != nil {
		return nil, err
	}
	b := req.Body
	if b.Name == nil && b.Branch == nil && b.AutoDeploy == nil && b.HostSelector == nil {
		return nil, errUnprocessable("empty_update", "nothing to change")
	}
	p := db.UpdateEnvironmentParams{OrgID: a.Org.ID, ProjectID: req.ProjectId, ID: req.EnvironmentId, Name: b.Name, Branch: b.Branch}
	if b.AutoDeploy != nil {
		p.AutoDeploy = pgtype.Bool{Bool: *b.AutoDeploy, Valid: true}
	}
	changed := map[string]any{}
	if b.Name != nil {
		if !reEnvironmentName.MatchString(*b.Name) {
			return nil, errUnprocessable("invalid_name", "an environment name is lower case letters, digits and '-', starting with a letter, up to 31 characters")
		}
		changed["name"] = *b.Name
	}
	if b.Branch != nil {
		if !validBranch(*b.Branch) {
			e := errBadRequest("invalid_branch", "that is not a usable branch name")
			e.Fields = []FieldError{{Field: "branch", Message: "use a plain branch name such as main or release/2024"}}
			return nil, e
		}
		changed["branch"] = *b.Branch
	}
	if b.AutoDeploy != nil {
		changed["auto_deploy"] = *b.AutoDeploy
	}
	if b.HostSelector != nil {
		if !validSelector(*b.HostSelector) {
			return nil, errUnprocessable("invalid_host_selector", "labels are letters, digits, '.', '_', '-' and '/', up to 63 characters; at most 16")
		}
		p.HostSelector, _ = json.Marshal(*b.HostSelector)
		changed["host_selector"] = *b.HostSelector
	}
	var env db.Environment
	err = s.Store.WithTx(ctx, func(q *db.Queries) error {
		if env, err = q.UpdateEnvironment(ctx, p); err != nil {
			if errors.Is(store.NotFound(err), store.ErrNotFound) {
				return errNotFound("environment_not_found", "the project has no such environment")
			}
			return err
		}
		return s.audit(ctx, q, a.Org.ID, a.P, "environment.update", "environment", env.ID.String(), changed)
	})
	if err != nil {
		if isUniqueViolation(err, "") {
			return nil, errConflict("environment_exists", "the project already has an environment with that name or branch")
		}
		return nil, err
	}
	return apigen.UpdateEnvironment200JSONResponse(toEnvironment(env)), nil
}

var reEnvironmentName = regexp.MustCompile(`^[a-z][a-z0-9-]{0,30}$`)

func (s *Server) DeleteEnvironment(ctx context.Context, req apigen.DeleteEnvironmentRequestObject) (apigen.DeleteEnvironmentResponseObject, error) {
	a, err := s.requireOrg(ctx, req.Org, auth.RoleAdmin)
	if err != nil {
		return nil, err
	}
	if _, err := s.activeProject(ctx, a.Org.ID, req.ProjectId); err != nil {
		return nil, err
	}
	err = s.Store.WithTx(ctx, func(q *db.Queries) error {
		env, err := q.GetEnvironment(ctx, db.GetEnvironmentParams{OrgID: a.Org.ID, ProjectID: req.ProjectId, ID: req.EnvironmentId})
		if err != nil {
			if errors.Is(store.NotFound(err), store.ErrNotFound) {
				return errNotFound("environment_not_found", "the project has no such environment")
			}
			return err
		}
		live, err := q.CountLiveServiceEnvsInEnvironment(ctx, env.ID)
		if err != nil {
			return err
		}
		if live > 0 {
			return errConflict("environment_in_use", fmt.Sprintf("%d service(s) still run in %s; delete or suspend them first", live, env.Name))
		}
		if _, err := q.DeleteEnvironment(ctx, db.DeleteEnvironmentParams{OrgID: a.Org.ID, ProjectID: req.ProjectId, ID: env.ID}); err != nil {
			return err
		}
		return s.audit(ctx, q, a.Org.ID, a.P, "environment.delete", "environment", env.ID.String(), map[string]any{"name": env.Name})
	})
	if err != nil {
		return nil, err
	}
	return apigen.DeleteEnvironment204Response{}, nil
}

func toEnvironment(e db.Environment) apigen.Environment {
	sel := map[string]string{}
	_ = json.Unmarshal(e.HostSelector, &sel)
	return apigen.Environment{Id: e.ID, Name: e.Name, Branch: e.Branch, AutoDeploy: &e.AutoDeploy, HostSelector: &sel}
}

func (s *Server) UpdateHost(ctx context.Context, req apigen.UpdateHostRequestObject) (apigen.UpdateHostResponseObject, error) {
	if err := s.requirePlatformAdmin(ctx); err != nil {
		return nil, err
	}
	p, _ := principal(ctx)
	h, err := s.host(ctx, req.HostId)
	if err != nil {
		return nil, err
	}
	labels := map[string]string{}
	_ = json.Unmarshal(h.Labels, &labels)
	if req.Body.Labels != nil {
		if !validSelector(*req.Body.Labels) {
			return nil, errUnprocessable("invalid_labels", "labels are letters, digits, '.', '_', '-' and '/', up to 63 characters; at most 16")
		}
		labels = *req.Body.Labels
	}
	// A value set here is the administrator's and the host's own report no longer replaces it;
	// clearing a value (0 or "") hands the field back to the host.
	overridden := map[string]bool{}
	for _, f := range h.Overridden {
		overridden[f] = true
	}
	cpus, mem, ip := h.Cpus, h.MemTotal, h.PrivateIp
	if req.Body.Labels != nil {
		overridden[hostinfo.FieldLabels] = true
	}
	if req.Body.Cpus != nil {
		cpus.Int32, cpus.Valid = int32(min(*req.Body.Cpus, 4096)), *req.Body.Cpus > 0 //nolint:gosec // bounded by the schema
		overridden[hostinfo.FieldCPUs] = cpus.Valid
	}
	if req.Body.MemTotal != nil {
		if *req.Body.MemTotal > 0 {
			v := *req.Body.MemTotal
			mem = &v
		} else {
			mem = nil
		}
		overridden[hostinfo.FieldMemTotal] = mem != nil
	}
	if req.Body.PrivateIp != nil {
		if *req.Body.PrivateIp == "" {
			ip = nil
		} else {
			addr, err := netip.ParseAddr(strings.TrimSpace(*req.Body.PrivateIp))
			if err != nil {
				return nil, errUnprocessable("invalid_private_ip", "that is not an IP address")
			}
			ip = &addr
		}
		overridden[hostinfo.FieldPrivateIP] = ip != nil
	}
	names := make([]string, 0, len(overridden))
	for f, on := range overridden {
		if on {
			names = append(names, f)
		}
	}
	sort.Strings(names)
	raw, _ := json.Marshal(labels)
	var out db.Host
	err = s.Store.WithTx(ctx, func(q *db.Queries) error {
		var err error
		if out, err = q.UpdateHostSettings(ctx, db.UpdateHostSettingsParams{ID: h.ID, Labels: raw, Cpus: cpus, MemTotal: mem, PrivateIp: ip, Overridden: names}); err != nil {
			return err
		}
		return s.audit(ctx, q, uuid.Nil, p, "host.update", "host", h.ID.String(), map[string]any{"name": h.Name, "labels": labels})
	})
	if err != nil {
		return nil, err
	}
	return apigen.UpdateHost200JSONResponse(toHost(out)), nil
}
