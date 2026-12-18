package api

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"transform-deploy/control-plane/internal/api/apigen"
	"transform-deploy/control-plane/internal/auth"
	"transform-deploy/control-plane/internal/deploy"
	"transform-deploy/control-plane/internal/events"
	"transform-deploy/control-plane/internal/store"
	"transform-deploy/control-plane/internal/store/db"
)

// lifecycleOp is one way of changing whether a service in an environment is in use. The four share
// one transaction shape: lock it, check it can go from where it is, change it, stop what must stop
// or start what must start, and say so on the timeline and in the audit log.
type lifecycleOp struct {
	action string // audit action, "service.<action>"
	kind   events.Kind
	role   auth.Role
	// from says whether the service can go through this change as it is now; it returns the reason if not.
	from func(se db.ServiceEnv) *Error
	// apply changes the row.
	apply func(ctx context.Context, q *db.Queries, org, id uuid.UUID) (db.ServiceEnv, error)
	// stops: nothing may keep running; starts: bring back what was running.
	stops, starts bool
}

var (
	opSuspend = lifecycleOp{action: "suspend", kind: events.ServiceSuspended, role: auth.RoleDeveloper, stops: true,
		from: func(se db.ServiceEnv) *Error {
			switch {
			case se.DeletedAt != nil:
				return errConflict("service_deleted", "the service is deleted; restore it first")
			case se.SuspendedAt != nil:
				return errConflict("already_suspended", "the service is already suspended")
			case !se.CurrentDeploymentID.Valid:
				return errConflict("nothing_running", "nothing is running in this environment, so there is nothing to suspend")
			}
			return nil
		},
		apply: func(ctx context.Context, q *db.Queries, org, id uuid.UUID) (db.ServiceEnv, error) {
			return q.SetServiceEnvSuspended(ctx, db.SetServiceEnvSuspendedParams{OrgID: org, ID: id, Suspended: true})
		}}
	opResume = lifecycleOp{action: "resume", kind: events.ServiceResumed, role: auth.RoleDeveloper, starts: true,
		from: func(se db.ServiceEnv) *Error {
			if se.SuspendedAt == nil {
				return errConflict("not_suspended", "the service is not suspended")
			}
			return nil
		},
		apply: func(ctx context.Context, q *db.Queries, org, id uuid.UUID) (db.ServiceEnv, error) {
			return q.SetServiceEnvSuspended(ctx, db.SetServiceEnvSuspendedParams{OrgID: org, ID: id, Suspended: false})
		}}
	opDelete = lifecycleOp{action: "delete", kind: events.ServiceDeleted, role: auth.RoleAdmin, stops: true,
		from: func(se db.ServiceEnv) *Error {
			if se.DeletedAt != nil {
				return errConflict("already_deleted", "the service is already deleted")
			}
			return nil
		},
		apply: func(ctx context.Context, q *db.Queries, org, id uuid.UUID) (db.ServiceEnv, error) {
			return q.SetServiceEnvDeleted(ctx, db.SetServiceEnvDeletedParams{OrgID: org, ID: id, Deleted: true})
		}}
	opRestore = lifecycleOp{action: "restore", kind: events.ServiceRestored, role: auth.RoleAdmin, starts: true,
		from: func(se db.ServiceEnv) *Error {
			if se.DeletedAt == nil {
				return errConflict("not_deleted", "the service is not deleted")
			}
			return nil
		},
		apply: func(ctx context.Context, q *db.Queries, org, id uuid.UUID) (db.ServiceEnv, error) {
			return q.SetServiceEnvDeleted(ctx, db.SetServiceEnvDeletedParams{OrgID: org, ID: id, Deleted: false})
		}}
)

func (s *Server) SuspendServiceEnv(ctx context.Context, req apigen.SuspendServiceEnvRequestObject) (apigen.SuspendServiceEnvResponseObject, error) {
	out, err := s.lifecycle(ctx, req.Org, req.ServiceEnvId, opSuspend)
	if err != nil {
		return nil, err
	}
	return apigen.SuspendServiceEnv200JSONResponse(out), nil
}

func (s *Server) ResumeServiceEnv(ctx context.Context, req apigen.ResumeServiceEnvRequestObject) (apigen.ResumeServiceEnvResponseObject, error) {
	out, err := s.lifecycle(ctx, req.Org, req.ServiceEnvId, opResume)
	if err != nil {
		return nil, err
	}
	return apigen.ResumeServiceEnv200JSONResponse(out), nil
}

func (s *Server) DeleteServiceEnv(ctx context.Context, req apigen.DeleteServiceEnvRequestObject) (apigen.DeleteServiceEnvResponseObject, error) {
	out, err := s.lifecycle(ctx, req.Org, req.ServiceEnvId, opDelete)
	if err != nil {
		return nil, err
	}
	return apigen.DeleteServiceEnv200JSONResponse(out), nil
}

func (s *Server) RestoreServiceEnv(ctx context.Context, req apigen.RestoreServiceEnvRequestObject) (apigen.RestoreServiceEnvResponseObject, error) {
	out, err := s.lifecycle(ctx, req.Org, req.ServiceEnvId, opRestore)
	if err != nil {
		return nil, err
	}
	return apigen.RestoreServiceEnv200JSONResponse(out), nil
}

func (s *Server) lifecycle(ctx context.Context, orgSlug string, id uuid.UUID, op lifecycleOp) (apigen.ServiceEnv, error) {
	a, err := s.requireOrg(ctx, orgSlug, op.role)
	if err != nil {
		return apigen.ServiceEnv{}, err
	}
	if _, err := s.serviceEnv(ctx, a.Org.ID, id); err != nil {
		return apigen.ServiceEnv{}, err
	}
	if (op.stops || op.starts) && s.Deploys == nil {
		return apigen.ServiceEnv{}, errUnavailable("deployments are not configured on this control plane")
	}
	var stopped bool
	err = s.Store.WithPgxTx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		se, err := q.LockServiceEnv(ctx, id)
		if err != nil {
			return err
		}
		if why := op.from(se); why != nil {
			return why
		}
		if se, err = op.apply(ctx, q, a.Org.ID, id); err != nil {
			return err
		}
		switch op.action {
		case "delete":
			if err := s.retainDisk(ctx, q, id); err != nil {
				return err
			}
		case "restore":
			if err := q.KeepVolume(ctx, id); err != nil {
				return err
			}
		}
		if op.stops {
			// What is waiting or running must not start the service again behind the person's back.
			unfinished, err := q.ListUnfinishedDeployments(ctx, id)
			if err != nil {
				return err
			}
			for _, d := range unfinished {
				if _, err := s.cancelDeployment(ctx, q, a.Org.ID, a.P, d); err != nil {
					return err
				}
			}
			stopped = true
		}
		if op.starts && se.CurrentDeploymentID.Valid {
			base, err := q.GetDeployment(ctx, se.CurrentDeploymentID.UUID)
			if err != nil {
				return err
			}
			// The release that was running, deployed again whether or not it looks already running.
			if _, err := s.Deploys.PlanTx(ctx, tx, q, a.Org.ID, deploy.PlanInput{
				ServiceEnvID: id, BuildID: base.BuildID, Trigger: deploy.TriggerManual, Force: true, Sha: base.Sha, Artifact: base.Artifact,
				RuntimeSpec: base.RuntimeSpec, ServiceType: base.ServiceType, RequestedBy: uuid.NullUUID{UUID: a.P.UserID, Valid: true},
			}); err != nil {
				return err
			}
		}
		if _, err := events.Record(ctx, q, events.Event{OrgID: a.Org.ID, ServiceEnvID: id, Kind: op.kind, Actor: eventActor(a.P), Payload: map[string]any{}}); err != nil {
			return err
		}
		return s.audit(ctx, q, a.Org.ID, a.P, "service."+op.action, "service_env", id.String(), nil)
	})
	if err != nil {
		return apigen.ServiceEnv{}, err
	}
	if stopped {
		// After the commit: the host is told once the database says the service is stopped. A host that is
		// away gets the command when it returns.
		if err := s.Deploys.StopRunning(ctx, id); err != nil && !errors.Is(err, store.ErrNotFound) {
			s.Log.ErrorContext(ctx, "stop a service", "service_env_id", id.String(), "err", err)
		}
	}
	rows, err := s.Store.ListServiceEnvViews(ctx, db.ListServiceEnvViewsParams{OrgID: a.Org.ID, ID: uuid.NullUUID{UUID: id, Valid: true}, IncludeDeleted: true})
	if err != nil || len(rows) != 1 {
		return apigen.ServiceEnv{}, errors.Join(err, errors.New("the service environment disappeared"))
	}
	return toServiceEnv(rows[0]), nil
}
