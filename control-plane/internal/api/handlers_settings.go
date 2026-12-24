package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"transform-deploy/control-plane/internal/api/apigen"
	"transform-deploy/control-plane/internal/auth"
	"transform-deploy/control-plane/internal/compute"
	"transform-deploy/control-plane/internal/entitlements"
	"transform-deploy/control-plane/internal/events"
	"transform-deploy/control-plane/internal/store"
	"transform-deploy/control-plane/internal/store/db"
	"transform-deploy/core/spec"
)

// settingsOf is what a service environment's settings are, as the API shows them: each value with
// the layer it comes from. Before the first push has been resolved there is no base to show.
func (s *Server) settingsOf(ctx context.Context, org uuid.UUID, se db.GetServiceEnvDetailRow) (apigen.ServiceSettings, error) {
	out := apigen.ServiceSettings{ServiceEnvId: se.ID, Settings: []apigen.SettingValue{}, Overrides: map[string]string{}}
	row, err := s.Store.GetServiceEnvSettings(ctx, db.GetServiceEnvSettingsParams{OrgID: org, ServiceEnvID: se.ID})
	switch {
	case err == nil:
		out.Version = row.Version
		if err := json.Unmarshal(row.Overrides, &out.Overrides); err != nil {
			return out, err
		}
	case !errors.Is(store.NotFound(err), store.ErrNotFound):
		return out, err
	}
	if se.BaseSpec == nil {
		return out, nil
	}
	var base spec.Service
	if err := json.Unmarshal(se.BaseSpec, &base); err != nil {
		return out, err
	}
	for _, v := range spec.Describe(&base, out.Overrides) {
		sv := apigen.SettingValue{Key: v.Key, Kind: apigen.SettingValueKind(v.Kind), Doc: v.Doc, Value: v.Value, From: apigen.SettingValueFrom(v.From)}
		if v.File != "" {
			f := v.File
			sv.File = &f
		}
		out.Settings = append(out.Settings, sv)
	}
	return out, nil
}

func (s *Server) detail(ctx context.Context, org, id uuid.UUID) (db.GetServiceEnvDetailRow, error) {
	if _, err := s.serviceEnv(ctx, org, id); err != nil { // the organization check: another organization's id is "not found"
		return db.GetServiceEnvDetailRow{}, err
	}
	return s.Store.GetServiceEnvDetail(ctx, id)
}

func (s *Server) GetServiceSettings(ctx context.Context, req apigen.GetServiceSettingsRequestObject) (apigen.GetServiceSettingsResponseObject, error) {
	a, err := s.requireOrg(ctx, req.Org, auth.RoleViewer)
	if err != nil {
		return nil, err
	}
	se, err := s.detail(ctx, a.Org.ID, req.ServiceEnvId)
	if err != nil {
		return nil, err
	}
	out, err := s.settingsOf(ctx, a.Org.ID, se)
	if err != nil {
		return nil, err
	}
	return apigen.GetServiceSettings200JSONResponse(out), nil
}

const maxOverrides = 20

func (s *Server) UpdateServiceSettings(ctx context.Context, req apigen.UpdateServiceSettingsRequestObject) (apigen.UpdateServiceSettingsResponseObject, error) {
	a, err := s.requireOrg(ctx, req.Org, auth.RoleDeveloper)
	if err != nil {
		return nil, err
	}
	se, err := s.detail(ctx, a.Org.ID, req.ServiceEnvId)
	if err != nil {
		return nil, err
	}
	var set map[string]string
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
	for _, k := range unset {
		if _, both := set[k]; both {
			return nil, errUnprocessable("duplicate_key", k+" is both set and unset")
		}
	}
	if se.BaseSpec == nil {
		return nil, errConflict("not_resolved", "this service has not been through a push yet, so there is nothing to override; push first")
	}
	var base spec.Service
	if err := json.Unmarshal(se.BaseSpec, &base); err != nil {
		return nil, err
	}

	// A service that has been deployed is re-resolved at the head of its branch. The head is asked for
	// first: if GitHub cannot say, nothing has been changed yet. Settings the edge and the control plane read
	// themselves (sleep) need no deployment.
	var head string
	redeploy := se.LastDeployedSha != nil && spec.NeedsDeploy(append(keysOf(set), unset...))
	if redeploy {
		if s.GitHub == nil || s.Jobs == nil {
			return nil, errUnavailable("the GitHub integration is not configured")
		}
		p, err := s.activeProject(ctx, a.Org.ID, se.ProjectID)
		if err != nil {
			return nil, err
		}
		if head, err = s.branchHead(ctx, a.Org.ID, p, se.EnvironmentBranch); err != nil {
			return nil, err
		}
	}

	var out apigen.UpdateSettingsResponse
	err = s.Store.WithPgxTx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		if _, err := q.LockServiceEnv(ctx, se.ID); err != nil {
			return err
		}
		overrides := map[string]string{}
		row, err := q.GetServiceEnvSettings(ctx, db.GetServiceEnvSettingsParams{OrgID: a.Org.ID, ServiceEnvID: se.ID})
		switch {
		case err == nil:
			if err := json.Unmarshal(row.Overrides, &overrides); err != nil {
				return err
			}
		case !errors.Is(store.NotFound(err), store.ErrNotFound):
			return err
		}
		for _, k := range unset {
			if _, ok := overrides[k]; !ok {
				return errUnprocessable("not_overridden", k+" is not overridden, so there is nothing to restore")
			}
			delete(overrides, k)
		}
		for k, v := range set {
			overrides[k] = v
		}
		if len(overrides) > maxOverrides {
			return errUnprocessable("too_many_overrides", "at most 20 settings can be overridden")
		}
		eff, err := spec.ApplyOverrides(se.ServiceName, &base, overrides)
		if err != nil {
			return errUnprocessable("invalid_settings", err.Error())
		}
		if eff.Type == spec.TypeContainer {
			// The size and the number of copies are what a plan allows; everything else is free.
			if err := s.Instances.Check(ctx, s.plans(), a.Org.ID, compute.WantOf(eff.Run)); err != nil {
				var ie *compute.InvalidError
				if errors.As(err, &ie) {
					return errUnprocessable("invalid_settings", ie.Error())
				}
				return err
			}
			if err := s.diskNotSmaller(ctx, q, se.ID, eff); err != nil {
				return err
			}
			if err := s.sleepAllowed(ctx, a.Org.ID, set); err != nil {
				return err
			}
		}
		raw, _ := json.Marshal(overrides)
		if _, err := q.UpsertServiceEnvSettings(ctx, db.UpsertServiceEnvSettingsParams{
			OrgID: a.Org.ID, ServiceEnvID: se.ID, Overrides: raw, UpdatedBy: uuid.NullUUID{UUID: a.P.UserID, Valid: a.P.UserID != uuid.Nil}}); err != nil {
			return err
		}
		setKeys, unsetKeys := keysOf(set), append([]string{}, unset...)
		sort.Strings(unsetKeys)
		// Names only: a start command may carry a token, so values never reach events or the audit log.
		changed := map[string]any{"set": setKeys, "unset": unsetKeys}
		if _, err := events.Record(ctx, q, events.Event{
			OrgID: a.Org.ID, ServiceEnvID: se.ID, Kind: events.SettingsChanged, Actor: eventActor(a.P), Payload: changed,
		}); err != nil {
			return err
		}
		if err := s.audit(ctx, q, a.Org.ID, a.P, "service.settings", "service_env", se.ID.String(), changed); err != nil {
			return err
		}
		if redeploy {
			only := se.EnvironmentName
			push, err := q.InsertPush(ctx, db.InsertPushParams{
				OrgID: a.Org.ID, ProjectID: se.ProjectID, DeliveryID: "settings-" + uuid.NewString(),
				Ref: "refs/heads/" + se.EnvironmentBranch, BeforeSha: zeroSHA, AfterSha: head, Pusher: "settings",
				HeadMessage: "Settings of " + se.ServiceName + " (" + se.EnvironmentName + ") changed", Source: "manual",
				OnlyServices: []string{se.ServiceName}, OnlyEnvironment: &only,
			})
			if err != nil {
				return err
			}
			if err := s.Jobs.EnqueueResolve(ctx, tx, push.ID); err != nil {
				return err
			}
			out.PushId = &push.ID
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	// Read after the commit: what the database now holds is what is shown.
	if out.Settings, err = s.settingsOf(ctx, a.Org.ID, se); err != nil {
		return nil, err
	}
	return apigen.UpdateServiceSettings200JSONResponse(out), nil
}

func keysOf(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// sleepAllowed refuses the sleep settings the plan does not allow, as the dashboard words it: turning sleep off needs
// always-on, and the longest wait is the plan's. A setting the plan stops allowing later (a downgrade) is capped where it
// is read, not refused here.
func (s *Server) sleepAllowed(ctx context.Context, org uuid.UUID, set map[string]string) error {
	if v, ok := set["run.sleep.enabled"]; ok && v == "false" {
		if err := s.plans().Require(ctx, org, entitlements.FeatureAlwaysOn); err != nil {
			if re, ok := entitlements.IsRequired(err); ok {
				e := errPlanRequired(re)
				e.Detail = "Always-on is part of Pro. Your plan's services sleep when idle."
				return e
			}
			return err
		}
	}
	if v, ok := set["run.sleep.after"]; ok {
		n, err := strconv.Atoi(v)
		if err != nil {
			return nil // ApplyOverrides already refused it
		}
		if err := s.plans().Limit(ctx, org, entitlements.LimitSleepAfterMin, n); err != nil {
			if re, ok := entitlements.IsRequired(err); ok {
				p, perr := s.plans().PlanOf(ctx, org)
				if perr != nil {
					return perr
				}
				e := errPlanRequired(re)
				e.Detail = fmt.Sprintf("Your plan allows sleeping after at most %d minutes.", p.Limits.SleepAfterMaxMin)
				return e
			}
			return err
		}
	}
	return nil
}
