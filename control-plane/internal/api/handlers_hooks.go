package api

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"transform-deploy/control-plane/internal/api/apigen"
	"transform-deploy/control-plane/internal/auth"
	"transform-deploy/control-plane/internal/store"
	"transform-deploy/control-plane/internal/store/db"
)

const (
	hookTokenPrefix = "dh_"
	// hookMinInterval is the least time between two calls of one hook: a loop on the caller's side cannot
	// flood the queue, and a leaked address cannot be used to.
	hookMinInterval = 10 * time.Second
)

var reHookToken = regexp.MustCompile(`^dh_[A-Za-z0-9_-]{43}$`)

func hashHookToken(token string) []byte {
	h := sha256.Sum256([]byte(token))
	return h[:]
}

func toDeployHook(id uuid.UUID, name, env, hint string, created time.Time, used *time.Time) apigen.DeployHook {
	return apigen.DeployHook{Id: id, Name: name, Environment: env, Hint: hint, CreatedAt: created, LastUsedAt: used}
}

func (s *Server) ListDeployHooks(ctx context.Context, req apigen.ListDeployHooksRequestObject) (apigen.ListDeployHooksResponseObject, error) {
	a, err := s.requireOrg(ctx, req.Org, auth.RoleDeveloper)
	if err != nil {
		return nil, err
	}
	p, err := s.activeProject(ctx, a.Org.ID, req.ProjectId)
	if err != nil {
		return nil, err
	}
	rows, err := s.Store.ListDeployHooks(ctx, db.ListDeployHooksParams{OrgID: a.Org.ID, ProjectID: p.ID})
	if err != nil {
		return nil, err
	}
	out := apigen.DeployHookList{Items: make([]apigen.DeployHook, 0, len(rows))}
	for _, r := range rows {
		out.Items = append(out.Items, toDeployHook(r.ID, r.Name, r.EnvironmentName, r.TokenHint, r.CreatedAt, r.LastUsedAt))
	}
	return apigen.ListDeployHooks200JSONResponse(out), nil
}

func (s *Server) CreateDeployHook(ctx context.Context, req apigen.CreateDeployHookRequestObject) (apigen.CreateDeployHookResponseObject, error) {
	a, err := s.requireOrg(ctx, req.Org, auth.RoleAdmin)
	if err != nil {
		return nil, err
	}
	p, err := s.activeProject(ctx, a.Org.ID, req.ProjectId)
	if err != nil {
		return nil, err
	}
	name := strings.TrimSpace(req.Body.Name)
	if name == "" || len(name) > 60 {
		return nil, errUnprocessable("invalid_name", "give the hook a name of 1 to 60 characters")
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
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return nil, err
	}
	token := hookTokenPrefix + base64.RawURLEncoding.EncodeToString(raw)
	var row db.DeployHook
	err = s.Store.WithTx(ctx, func(q *db.Queries) error {
		n, err := q.CountDeployHooks(ctx, p.ID)
		if err != nil {
			return err
		}
		if limit := s.Cfg.Limits.MaxDeployHooks; limit > 0 && n >= int64(limit) {
			return errConflict("too_many_hooks", "a project can have "+strconv.Itoa(limit)+" deploy hooks; revoke one first")
		}
		row, err = q.InsertDeployHook(ctx, db.InsertDeployHookParams{
			OrgID: a.Org.ID, ProjectID: p.ID, EnvironmentID: env.ID, Name: name, TokenHash: hashHookToken(token),
			TokenHint: token[len(token)-4:], CreatedBy: uuid.NullUUID{UUID: a.P.UserID, Valid: true},
		})
		if err != nil {
			return err
		}
		// The address is never written down: not in the audit log, not in an event.
		return s.audit(ctx, q, a.Org.ID, a.P, "deploy_hook.create", "deploy_hook", row.ID.String(), map[string]any{"name": name, "environment": env.Name})
	})
	if err != nil {
		return nil, err
	}
	return apigen.CreateDeployHook201JSONResponse(apigen.CreatedDeployHook{
		Hook: toDeployHook(row.ID, row.Name, env.Name, row.TokenHint, row.CreatedAt, nil),
		Url:  s.Cfg.Origin() + "/hooks/deploy/" + token,
	}), nil
}

func (s *Server) RevokeDeployHook(ctx context.Context, req apigen.RevokeDeployHookRequestObject) (apigen.RevokeDeployHookResponseObject, error) {
	a, err := s.requireOrg(ctx, req.Org, auth.RoleAdmin)
	if err != nil {
		return nil, err
	}
	err = s.Store.WithTx(ctx, func(q *db.Queries) error {
		n, err := q.RevokeDeployHook(ctx, db.RevokeDeployHookParams{OrgID: a.Org.ID, ProjectID: req.ProjectId, ID: req.HookId})
		if err != nil {
			return err
		}
		if n == 0 {
			return errNotFound("hook_not_found", "the project has no such deploy hook")
		}
		return s.audit(ctx, q, a.Org.ID, a.P, "deploy_hook.revoke", "deploy_hook", req.HookId.String(), nil)
	})
	if err != nil {
		return nil, err
	}
	return apigen.RevokeDeployHook204Response{}, nil
}

// DeployHook serves POST /hooks/deploy/{token}. The token is the whole credential, so the request is
// not authenticated any other way, and every failure to find the hook looks the same.
func (s *Server) DeployHook(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	ctx := r.Context()
	token := r.PathValue("token")
	if !reHookToken.MatchString(token) {
		writeProblem(w, r, errNotFound("hook_not_found", "no such deploy hook"))
		return
	}
	hook, err := s.Store.GetDeployHookByToken(ctx, hashHookToken(token))
	if err != nil {
		if errors.Is(store.NotFound(err), store.ErrNotFound) {
			writeProblem(w, r, errNotFound("hook_not_found", "no such deploy hook"))
			return
		}
		s.WriteError(w, r, err)
		return
	}
	if sus, err := s.Store.OrgSuspension(ctx, hook.OrgID); err != nil {
		s.WriteError(w, r, err)
		return
	} else if sus.SuspendedAt != nil {
		writeProblem(w, r, errOrgSuspended(sus.SuspendedReason))
		return
	}
	if s.GitHub == nil || s.Jobs == nil {
		writeProblem(w, r, errUnavailable("the GitHub integration is not configured"))
		return
	}
	q := r.URL.Query()
	md := manualDeploy{Sha: q.Get("sha"), Services: q["service"], Force: q.Get("force") == "true", Pusher: "deploy hook " + hook.Name, Message: "Deploy requested by the deploy hook " + hook.Name}
	if md.Sha != "" && !reCommitRef.MatchString(md.Sha) {
		writeProblem(w, r, errUnprocessable("invalid_sha", "sha is a commit id of 7 to 64 hexadecimal characters"))
		return
	}
	if len(md.Services) > 50 {
		writeProblem(w, r, errUnprocessable("too_many_services", "name at most 50 services"))
		return
	}
	p, err := s.activeProject(ctx, hook.OrgID, hook.ProjectID)
	if err != nil {
		writeProblem(w, r, errNotFound("hook_not_found", "no such deploy hook"))
		return
	}
	env, err := s.Store.GetEnvironment(ctx, db.GetEnvironmentParams{OrgID: hook.OrgID, ProjectID: hook.ProjectID, ID: hook.EnvironmentID})
	if err != nil {
		writeProblem(w, r, errNotFound("hook_not_found", "no such deploy hook"))
		return
	}
	if _, err := s.Store.TouchDeployHook(ctx, db.TouchDeployHookParams{ID: hook.ID, MinIntervalSeconds: hookMinInterval.Seconds()}); err != nil {
		if errors.Is(store.NotFound(err), store.ErrNotFound) {
			e := newErr(http.StatusTooManyRequests, "hook_rate_limited", "Too many requests", "this hook was called a moment ago; try again in a few seconds")
			e.Headers = map[string]string{"Retry-After": strconv.Itoa(int(hookMinInterval.Seconds()))}
			writeProblem(w, r, e)
			return
		}
		s.WriteError(w, r, err)
		return
	}
	push, err := s.startManualDeploy(ctx, p, env, md, func(qs *db.Queries, push db.Push) error {
		meta, _ := json.Marshal(map[string]any{"hook": hook.Name, "environment": env.Name, "sha": push.AfterSha})
		return qs.InsertAudit(ctx, db.InsertAuditParams{
			OrgID: uuid.NullUUID{UUID: hook.OrgID, Valid: true}, ActorKind: "system", Action: "project.deploy_by_hook",
			TargetKind: "project", TargetID: p.ID.String(), Metadata: meta,
		})
	})
	if err != nil {
		s.WriteError(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusAccepted)
	_ = json.NewEncoder(w).Encode(map[string]any{"push_id": push.ID, "sha": push.AfterSha, "environment": env.Name})
}

var reCommitRef = regexp.MustCompile(`^[0-9a-f]{7,64}$`)
