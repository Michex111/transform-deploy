package pipeline

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"transform-deploy/control-plane/internal/compute"
	"transform-deploy/control-plane/internal/deploy"
	"transform-deploy/control-plane/internal/entitlements"
	"transform-deploy/control-plane/internal/gitprovider"
	"transform-deploy/control-plane/internal/store"
	"transform-deploy/control-plane/internal/store/db"
	"transform-deploy/core/gitmirror"
	"transform-deploy/core/spec"
	"transform-deploy/core/watch"
)

// Enqueuer schedules follow-up jobs inside the transaction that records why.
type Enqueuer interface {
	EnqueueBuild(ctx context.Context, tx pgx.Tx, buildID uuid.UUID) error
}

// Resolver resolves pushes.
type Resolver struct {
	Store    *store.Store
	Provider gitprovider.Provider
	Mirror   *gitmirror.Mirror
	Jobs     Enqueuer
	// Deploys plans the deployment of decisions that need no build. Nil leaves deploying to the caller.
	Deploys *deploy.Deployer
	// Plans decides whether the organization's plan allows another service; nil allows any number.
	Plans entitlements.Checker
	// Instances is the catalog of instance types; the built-in one when nil.
	Instances *compute.Catalog
	Log       *slog.Logger
}

var supersededCheck = checkOutcome{
	conclusion: "neutral", title: "Superseded",
	summary: "A newer push to this branch is already being processed, so this one was skipped.",
}

const (
	checkName          = "transform"
	skipMarker         = "[skip deploy]"
	zeroSHA            = "0000000000000000000000000000000000000000"
	maxPermanentErrors = 400 // bytes of error text kept on the push row
)

// ResolvePush resolves one push. It returns nil when the push reached a final
// state (resolved, ignored or failed), a *SnoozeError when GitHub asked us to
// wait, and any other error when a retry may succeed. lastAttempt makes a
// transient failure final instead.
func (r *Resolver) ResolvePush(ctx context.Context, pushID uuid.UUID, lastAttempt bool) error {
	push, err := r.Store.GetPush(ctx, pushID)
	if err != nil {
		if errors.Is(store.NotFound(err), store.ErrNotFound) {
			return nil // deleted with its project; nothing left to do
		}
		return err
	}
	switch push.Status {
	case "resolved", "ignored", "failed":
		return nil // a retry after success, or a duplicate job
	}

	err = r.resolve(ctx, push)
	if err == nil {
		return nil
	}
	var perm *permanent
	if errors.As(err, &perm) {
		r.fail(ctx, push, perm)
		return nil
	}
	var rl *gitprovider.RateLimitError
	if errors.As(err, &rl) {
		return &SnoozeError{After: rl.RetryAfter, Err: err}
	}
	if lastAttempt {
		r.Log.ErrorContext(ctx, "resolving a push gave up", "push_id", push.ID.String(), "err", err)
		r.fail(ctx, push, permanentf("could not be resolved after several attempts; please push again"))
		return nil
	}
	return err
}

type pushCtx struct {
	push     db.Push
	project  db.Project
	inst     db.GitInstallation
	repoInfo gitprovider.Repo
	token    string
	checkID  int64
	branch   string
}

func (r *Resolver) resolve(ctx context.Context, push db.Push) error {
	project, err := r.Store.GetProjectByID(ctx, push.ProjectID)
	if err != nil {
		if errors.Is(store.NotFound(err), store.ErrNotFound) {
			return permanentf("the project no longer exists")
		}
		return err
	}
	inst, err := r.Store.GetInstallationByID(ctx, project.InstallationID)
	if err != nil {
		return err
	}
	if err := r.Store.SetPushStatus(ctx, db.SetPushStatusParams{ID: push.ID, Status: "resolving"}); err != nil {
		return err
	}
	pc := &pushCtx{push: push, project: project, inst: inst}

	if project.ArchivedAt != nil {
		return r.finish(ctx, pc, "ignored", "the project is archived", nil)
	}
	if sus, err := r.Store.OrgSuspension(ctx, project.OrgID); err != nil {
		return err
	} else if sus.SuspendedAt != nil {
		return r.finish(ctx, pc, "ignored", "the organization is suspended: nothing is built or deployed until the platform resumes it", nil)
	}
	if inst.DeletedAt != nil || inst.SuspendedAt != nil {
		return permanentf("the GitHub installation was removed or suspended")
	}
	branch, ok := strings.CutPrefix(push.Ref, "refs/heads/")
	if !ok {
		return r.finish(ctx, pc, "ignored", "not a branch push", nil)
	}
	pc.branch = branch
	if push.AfterSha == zeroSHA {
		return r.finish(ctx, pc, "ignored", "the branch was deleted", nil)
	}
	envs, err := r.Store.ListEnvironmentsForBranch(ctx, db.ListEnvironmentsForBranchParams{ProjectID: project.ID, Branch: branch})
	if err != nil {
		return err
	}
	if len(envs) == 0 {
		// Feature branches are the common case: no check run, no noise.
		return r.finish(ctx, pc, "ignored", fmt.Sprintf("branch %q is not deployed by any environment", branch), nil)
	}
	// An environment that holds its pushes back is deployed by hand only (a manual deploy, a settings change).
	if push.Source == "webhook" {
		var held []string
		kept := envs[:0:0]
		for _, e := range envs {
			if e.AutoDeploy {
				kept = append(kept, e)
			} else {
				held = append(held, e.Name)
			}
		}
		if len(kept) == 0 {
			return r.finish(ctx, pc, "ignored", fmt.Sprintf("auto-deploy is off for %s; deploy it by hand when ready", strings.Join(held, ", ")), nil)
		}
		envs = kept
	}
	newer, err := r.Store.HasNewerStartedPush(ctx, db.HasNewerStartedPushParams{ProjectID: project.ID, Ref: push.Ref, Seq: push.Seq})
	if err != nil {
		return err
	}
	if newer {
		return r.finish(ctx, pc, "ignored", "superseded by a newer push to this branch", &supersededCheck)
	}
	sec, err := r.Store.GetOrgSecurity(ctx, project.OrgID)
	if err != nil {
		return err
	}
	if sec.RequireVerifiedCommits {
		ok, err := r.Provider.CommitVerified(ctx, inst.InstallationID, project.FullName, push.AfterSha)
		if err != nil {
			return err
		}
		if !ok {
			return permanentf("commit %.7s has no verified signature, which this team requires: sign your commits and push again", push.AfterSha)
		}
	}
	if strings.Contains(strings.ToLower(push.HeadMessage), skipMarker) {
		return r.finish(ctx, pc, "ignored", "the head commit message contains "+skipMarker, &checkOutcome{
			conclusion: "neutral", title: "Skipped", summary: "The head commit message contains `" + skipMarker + "`, so nothing was deployed.",
		})
	}

	// Everything below needs GitHub.
	if pc.repoInfo, err = r.Provider.Repo(ctx, inst.InstallationID, project.RepoID); err != nil {
		return r.providerErr(err, "the repository is no longer accessible to the GitHub installation")
	}
	tok, err := r.Provider.InstallationToken(ctx, inst.InstallationID, gitprovider.ScopeResolve)
	if err != nil {
		return r.providerErr(err, "")
	}
	pc.token = tok.Value
	if pc.repoInfo.FullName != project.FullName || pc.repoInfo.DefaultBranch != project.DefaultBranch {
		if err := r.Store.UpdateProjectRepo(ctx, db.UpdateProjectRepoParams{ID: project.ID, FullName: pc.repoInfo.FullName, DefaultBranch: pc.repoInfo.DefaultBranch}); err != nil {
			return err
		}
	}
	r.startCheck(ctx, pc)

	mirrorKey := fmt.Sprintf("github/%d", project.RepoID)
	repo, err := r.Mirror.Open(ctx, mirrorKey, pc.repoInfo.CloneURL, gitmirror.Auth{Token: pc.token}, push.AfterSha)
	if err != nil {
		if errors.Is(err, gitmirror.ErrNotFound) {
			return permanentf("commit %s is not on GitHub any more (it was probably force-pushed away)", push.AfterSha[:12])
		}
		return fmt.Errorf("fetch %s: %w", push.AfterSha[:12], err)
	}

	res, perm, err := loadSpec(ctx, repo, push.AfterSha, project.ConfigPath)
	if err != nil {
		return err
	}
	if perm != nil {
		return perm
	}
	entries, err := repo.ListTree(ctx, push.AfterSha)
	if err != nil {
		return fmt.Errorf("list files: %w", err)
	}
	issues := watch.Lint(res.File, entries, res.Position)
	var lintErrs []spec.Issue
	for _, i := range issues {
		if i.Severity == spec.Error {
			lintErrs = append(lintErrs, i)
		}
	}
	if len(lintErrs) > 0 {
		return &permanent{msg: fmt.Sprintf("%s has %d error(s)", project.ConfigPath, len(lintErrs)), issues: append(lintErrs, res.Warnings()...)}
	}
	warnings := append(res.Warnings(), warningsOf(issues)...)

	rows, err := r.evaluate(ctx, pc, res, entries, envs, mirrorKey, repo)
	if errors.Is(err, errSuperseded) {
		return r.finish(ctx, pc, "ignored", "superseded by a newer push to this branch", &supersededCheck)
	}
	if err != nil {
		return err
	}
	return r.finishResolved(ctx, pc, rows, warnings)
}

func warningsOf(issues []spec.Issue) []spec.Issue {
	var out []spec.Issue
	for _, i := range issues {
		if i.Severity == spec.Warning {
			out = append(out, i)
		}
	}
	return out
}

// providerErr maps provider failures to permanent or retryable ones.
func (r *Resolver) providerErr(err error, notFoundMsg string) error {
	switch {
	case errors.Is(err, gitprovider.ErrInstallationGone):
		return permanentf("the GitHub installation was removed or suspended")
	case errors.Is(err, gitprovider.ErrNotFound) && notFoundMsg != "":
		return permanentf("%s", notFoundMsg)
	}
	return err
}

// loadSpec reads and parses the spec file at sha. A missing or invalid file is a
// permanent failure of the push (returned as the second value), not an error.
func loadSpec(ctx context.Context, repo *gitmirror.Repo, sha, path string) (*spec.Result, *permanent, error) {
	data, err := repo.Show(ctx, sha, path, spec.MaxFileBytes)
	switch {
	case errors.Is(err, gitmirror.ErrNotFound):
		return nil, permanentf("%s was not found at the pushed commit", path), nil
	case errors.Is(err, gitmirror.ErrTooLarge):
		return nil, permanentf("%s is larger than %d KiB", path, spec.MaxFileBytes>>10), nil
	case err != nil:
		var ge *gitmirror.Error
		if errors.As(err, &ge) {
			return nil, nil, fmt.Errorf("read %s: %w", path, err)
		}
		// Not a regular file (a symlink or directory) and similar: the user's to fix.
		return nil, permanentf("%s cannot be read: %v", path, err), nil
	}
	res := spec.Parse(data)
	if res.HasErrors() {
		errs := res.Errors()
		return nil, &permanent{msg: fmt.Sprintf("%s has %d error(s)", path, len(errs)), issues: append(errs, res.Warnings()...)}, nil
	}
	return res, nil, nil
}

// row is one service in one environment, for the report and the API.
type row struct {
	service, env string
	outcome      string
	reason       string
	files        []string // up to a few inputs that changed, for the check run
	more         int
}

// matched is the JSON stored in decisions.matched_files.
type matched struct {
	Files       []matchedFile `json:"files"`
	Total       int           `json:"total"`
	Truncated   bool          `json:"truncated"`
	SpecChanged bool          `json:"spec_changed"`
	BaseMissing bool          `json:"base_missing"`
}

type matchedFile struct {
	Path     string `json:"path"`
	Status   string `json:"status"`
	Pattern  string `json:"pattern,omitempty"`
	Implicit bool   `json:"implicit,omitempty"`
}

func (r *Resolver) evaluate(ctx context.Context, pc *pushCtx, res *spec.Result, entries []gitmirror.Entry,
	envs []db.Environment, mirrorKey string, head *gitmirror.Repo) ([]row, error) {

	names := res.File.Names()
	isDefault := pc.branch == pc.project.DefaultBranch
	bases := newBaseCache(r, pc, mirrorKey, head)

	type planned struct {
		env      db.Environment
		name     string
		svc      *spec.Service
		matcher  *watch.Matcher
		key      string
		serviceE db.ServiceEnv
		service  db.Service
		decision watch.Decision
		expl     watch.Explanation
		cached   *db.Build
		baseSHA  string
	}
	var plans []planned
	var rows []row

	err := r.Store.WithPgxTx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		// Pushes to one branch decide one at a time, and each re-checks inside the
		// lock whether a newer push has begun. Without this, an older push could
		// pass the earlier check, lose the race to a newer one that cancels builds,
		// and then commit a build nobody would ever cancel.
		if _, err := tx.Exec(ctx, `select pg_advisory_xact_lock(hashtextextended($1, 0))`,
			pc.project.ID.String()+":"+pc.push.Ref); err != nil {
			return err
		}
		newer, err := q.HasNewerStartedPush(ctx, db.HasNewerStartedPushParams{ProjectID: pc.project.ID, Ref: pc.push.Ref, Seq: pc.push.Seq})
		if err != nil {
			return err
		}
		if newer {
			return errSuperseded
		}
		// Services first: they exist even if a later step fails, and a later
		// retry upserts them again.
		for _, name := range names {
			if !pc.wantsService(name) {
				continue
			}
			file := res.File.Services[name]
			if r.Plans != nil {
				// A service the plan has no room for is not created: it would be a name nobody can deploy. The
				// push says so, and every service that fits is handled as usual.
				cur, err := q.GetServiceByName(ctx, db.GetServiceByNameParams{ProjectID: pc.project.ID, Name: name})
				switch {
				case err == nil && cur.Status == "active":
				case err != nil && !errors.Is(store.NotFound(err), store.ErrNotFound):
					return err
				default:
					n, err := q.CountActiveServices(ctx, pc.project.OrgID)
					if err != nil {
						return err
					}
					if err := r.Plans.Limit(ctx, pc.project.OrgID, entitlements.LimitServices, int(n)+1); err != nil {
						re, ok := entitlements.IsRequired(err)
						if !ok {
							return err
						}
						reason := "not created: " + re.Detail
						if re.Required != "" {
							reason += "; the " + re.Required + " plan has room"
						}
						rows = append(rows, row{service: name, env: "", outcome: "error", reason: reason})
						continue
					}
				}
			}
			s, err := q.UpsertService(ctx, db.UpsertServiceParams{OrgID: pc.project.OrgID, ProjectID: pc.project.ID, Name: name, Type: file.Type})
			if err != nil {
				return err
			}
			for _, env := range envs {
				if !pc.wantsEnvironment(env.Name) {
					continue
				}
				se, err := q.UpsertServiceEnv(ctx, db.UpsertServiceEnvParams{
					OrgID: pc.project.OrgID, ProjectID: pc.project.ID, ServiceID: s.ID, EnvironmentID: env.ID})
				if err != nil {
					return err
				}
				if se.DeletedAt != nil {
					// Deleted on purpose: a service still in the file does not bring it back. Restoring it does.
					reason := "the service was deleted in this environment; restore it to deploy again"
					rows = append(rows, row{service: name, env: env.Name, outcome: "skip", reason: reason})
					if _, err := q.UpsertDecision(ctx, db.UpsertDecisionParams{
						OrgID: pc.project.OrgID, PushID: pc.push.ID, ServiceID: s.ID, EnvironmentID: env.ID,
						Outcome: "skip", Reason: reason, MatchedFiles: []byte("{}")}); err != nil {
						return err
					}
					continue
				}
				// transform.yaml is the base; what was set for this environment is layered on top. The
				// base is kept so edits can be checked against it and shown next to it.
				base, _ := json.Marshal(file)
				if err := q.SetServiceEnvBaseSpec(ctx, db.SetServiceEnvBaseSpecParams{ID: se.ID, BaseSpec: base}); err != nil {
					return err
				}
				svc, invalid, err := effectiveService(ctx, q, pc.project.OrgID, se.ID, name, file)
				if err != nil {
					return err
				}
				if invalid != nil {
					// The override no longer fits the file (a port override on what is now a static site, say):
					// say so for this service and leave what is running alone.
					reason := "settings for this environment cannot be applied: " + invalid.Error()
					rows = append(rows, row{service: name, env: env.Name, outcome: "error", reason: reason})
					if _, err := q.UpsertDecision(ctx, db.UpsertDecisionParams{
						OrgID: pc.project.OrgID, PushID: pc.push.ID, ServiceID: s.ID, EnvironmentID: env.ID,
						Outcome: "error", Reason: reason, MatchedFiles: []byte("{}")}); err != nil {
						return err
					}
					continue
				}
				if r.Plans != nil && svc.Type == spec.TypeContainer {
					// What the plan does not allow (a size or a number of copies) is not deployed. What is
					// running is left alone, and the push says why.
					if err := r.Instances.Check(ctx, r.Plans, pc.project.OrgID, compute.WantOf(svc.Run)); err != nil {
						reason := "not deployed: " + err.Error()
						var ie *compute.InvalidError
						switch re, ok := entitlements.IsRequired(err); {
						case ok:
							reason = "not deployed: " + re.Detail
							if re.Required != "" {
								reason += "; the " + re.Required + " plan allows it"
							}
						case errors.As(err, &ie):
						default:
							return err
						}
						rows = append(rows, row{service: name, env: env.Name, outcome: "error", reason: reason})
						if _, err := q.UpsertDecision(ctx, db.UpsertDecisionParams{
							OrgID: pc.project.OrgID, PushID: pc.push.ID, ServiceID: s.ID, EnvironmentID: env.ID,
							Outcome: "error", Reason: reason, MatchedFiles: []byte("{}")}); err != nil {
							return err
						}
						continue
					}
				}
				m, err := watch.NewMatcher(svc)
				if err != nil {
					// Validation catches bad patterns first, so this is a safety net: record the failure.
					reason := "invalid watch pattern: " + err.Error()
					rows = append(rows, row{service: name, env: env.Name, outcome: "error", reason: reason})
					if _, err := q.UpsertDecision(ctx, db.UpsertDecisionParams{
						OrgID: pc.project.OrgID, PushID: pc.push.ID, ServiceID: s.ID, EnvironmentID: env.ID,
						Outcome: "error", Reason: reason, MatchedFiles: []byte("{}")}); err != nil {
						return err
					}
					continue
				}
				key, _ := m.ContentKey(entries)
				pl := planned{env: env, name: name, svc: svc, matcher: m, key: key, serviceE: se, service: s}
				if b, err := q.GetCachedBuild(ctx, db.GetCachedBuildParams{ServiceID: s.ID, ContentKey: key}); err == nil {
					pl.cached = &b
				} else if !errors.Is(store.NotFound(err), store.ErrNotFound) {
					return err
				}
				plans = append(plans, pl)
			}
		}
		if isDefault {
			// Services that left the spec are kept (with their history and running
			// deployment) but flagged, so the dashboard can offer to delete them.
			if err := q.OrphanServicesNotIn(ctx, db.OrphanServicesNotInParams{ProjectID: pc.project.ID, Column2: names}); err != nil {
				return err
			}
		}

		for i := range plans {
			pl := &plans[i]
			in := watch.Input{Service: pl.svc, ContentKey: pl.key, EnvVersion: pl.serviceE.EnvVersion, Force: pc.push.Force}
			if pl.serviceE.DeployedReleaseKey != nil && pl.serviceE.DeployedContentKey != nil {
				in.Deployed = &watch.Deployed{ReleaseKey: *pl.serviceE.DeployedReleaseKey, ContentKey: *pl.serviceE.DeployedContentKey,
					Instances: int(pl.serviceE.DeployedInstances)}
			}
			if pl.cached != nil {
				in.Cached = &watch.Cached{Artifact: artifactOf(*pl.cached)}
			}
			pl.decision = watch.Decide(in)

			if pl.serviceE.LastDeployedSha != nil && *pl.serviceE.LastDeployedSha != pc.push.AfterSha {
				pl.baseSHA = *pl.serviceE.LastDeployedSha
				expl, err := bases.explain(ctx, pl.matcher, pl.baseSHA, pl.name, pc.push.AfterSha)
				if err != nil {
					return err
				}
				pl.expl = expl
			}

			var buildID uuid.NullUUID
			if pl.decision.Outcome == watch.Build {
				id, refusal, err := r.ensureBuild(ctx, tx, q, pc, pl.service, pl.key, pl.svc)
				if err != nil {
					return err
				}
				if refusal != "" {
					// The quota says no: the push records why instead of failing, and the next push tries again.
					pl.decision = watch.Decision{Outcome: "error", Reason: refusal}
				} else {
					buildID = uuid.NullUUID{UUID: id, Valid: true}
				}
			} else if pl.cached != nil {
				buildID = uuid.NullUUID{UUID: pl.cached.ID, Valid: true}
			}

			mf, _ := json.Marshal(toMatched(pl.expl))
			p := db.UpsertDecisionParams{
				OrgID: pc.project.OrgID, PushID: pc.push.ID, ServiceID: pl.service.ID, EnvironmentID: pl.env.ID,
				Outcome: string(pl.decision.Outcome), Reason: pl.decision.Reason, ContentKey: &pl.key, MatchedFiles: mf,
				BuildID: buildID, BuildSpec: pl.svc.BuildSpecJSON(), RuntimeSpec: pl.svc.RuntimeSpecJSON(),
			}
			if pl.baseSHA != "" {
				p.BaseSha = &pl.baseSHA
			}
			if pl.decision.ReleaseKey != "" {
				p.ReleaseKey, p.Artifact = &pl.decision.ReleaseKey, &pl.decision.Artifact
			}
			decisionID, err := q.UpsertDecision(ctx, p)
			if err != nil {
				return err
			}
			if r.Deploys != nil {
				if _, err := q.LockServiceEnv(ctx, pl.serviceE.ID); err != nil {
					return err
				}
				// Whatever this push decided, deployments that older pushes still have waiting are obsolete.
				if err := q.SupersedePendingPushDeployments(ctx, db.SupersedePendingPushDeploymentsParams{ServiceEnvID: pl.serviceE.ID, PushSeq: &pc.push.Seq}); err != nil {
					return err
				}
				if pl.decision.Outcome == watch.Redeploy && pl.cached != nil {
					if err := r.Deploys.PlanDecision(ctx, tx, q, pc.project.OrgID, decisionID, pc.push.ID, pc.push.Seq, pc.push.AfterSha,
						pl.serviceE, *pl.cached, pl.svc.RuntimeSpecJSON(), pl.svc.Type, pc.push.Force); err != nil {
						return err
					}
				}
			}

			// A newer push retires queued builds that only older pushes wanted, whatever
			// it decides for itself (even "nothing to do": it may have reverted to what
			// is deployed). Running builds finish and feed the cache.
			if _, err := q.CancelSupersededBuilds(ctx, db.CancelSupersededBuildsParams{
				ServiceID: pl.service.ID, ContentKey: pl.key, EnvironmentID: pl.env.ID, Seq: pc.push.Seq}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	for _, pl := range plans {
		rw := row{service: pl.name, env: pl.env.Name, outcome: string(pl.decision.Outcome), reason: pl.decision.Reason}
		for i, f := range pl.expl.Files {
			if i == 3 {
				break
			}
			rw.files = append(rw.files, f.Path)
		}
		if pl.expl.Total > len(rw.files) {
			rw.more = pl.expl.Total - len(rw.files)
		}
		rows = append(rows, rw)
	}
	return rows, nil
}

// wantsService and wantsEnvironment say whether the push covers a service or an environment: a push
// made for one service (a manual deploy of it, or the re-resolve a settings edit asks for) leaves
// every other alone.
func (pc *pushCtx) wantsService(name string) bool {
	return len(pc.push.OnlyServices) == 0 || slices.Contains(pc.push.OnlyServices, name)
}

func (pc *pushCtx) wantsEnvironment(name string) bool {
	return pc.push.OnlyEnvironment == nil || *pc.push.OnlyEnvironment == name
}

// effectiveService is the service as it runs in one service environment: the file's, with that
// environment's overrides applied. invalid is a problem with the overrides themselves; err is a
// failure to look them up.
func effectiveService(ctx context.Context, q *db.Queries, org, serviceEnv uuid.UUID, name string, file *spec.Service) (svc *spec.Service, invalid, err error) {
	row, err := q.GetServiceEnvSettings(ctx, db.GetServiceEnvSettingsParams{OrgID: org, ServiceEnvID: serviceEnv})
	if err != nil {
		if errors.Is(store.NotFound(err), store.ErrNotFound) {
			return file, nil, nil
		}
		return nil, nil, err
	}
	var ov map[string]string
	if err := json.Unmarshal(row.Overrides, &ov); err != nil {
		return nil, fmt.Errorf("the stored settings are not readable: %w", err), nil
	}
	svc, invalid = spec.ApplyOverrides(name, file, ov)
	return svc, invalid, nil
}

func artifactOf(b db.Build) string {
	if b.ImageDigest != nil {
		return *b.ImageDigest
	}
	if b.ArtifactSha256 != nil {
		return *b.ArtifactSha256
	}
	return ""
}

func toMatched(e watch.Explanation) matched {
	m := matched{Files: []matchedFile{}, Total: e.Total, Truncated: e.Truncated, SpecChanged: e.SpecChanged, BaseMissing: e.BaseMissing}
	for _, f := range e.Files {
		m.Files = append(m.Files, matchedFile{Path: f.Path, Status: string(f.Status), Pattern: f.Reason.Pattern, Implicit: f.Reason.Implicit})
	}
	return m
}

// ensureBuild returns the queued or running build for (service, key), creating
// and enqueueing one if none exists. Concurrent pushes wanting the same inputs
// share it.
//
// A build that would be new counts against the plan's builds per day; joining one that is
// already queued or running costs nothing. When the quota is spent the build is not made and
// refusal says why (a decision of outcome "error").
func (r *Resolver) ensureBuild(ctx context.Context, tx pgx.Tx, q *db.Queries, pc *pushCtx, svc db.Service, key string, s *spec.Service) (id uuid.UUID, refusal string, err error) {
	if r.Plans != nil {
		if _, err := q.GetInflightBuild(ctx, db.GetInflightBuildParams{ServiceID: svc.ID, ContentKey: key}); err != nil {
			if !errors.Is(store.NotFound(err), store.ErrNotFound) {
				return uuid.Nil, "", err
			}
			n, err := q.CountBuildsInLastDay(ctx, pc.project.OrgID)
			if err != nil {
				return uuid.Nil, "", err
			}
			if err := r.Plans.Limit(ctx, pc.project.OrgID, entitlements.LimitBuildsPerDay, int(n)+1); err != nil {
				re, ok := entitlements.IsRequired(err)
				if !ok {
					return uuid.Nil, "", err
				}
				plan, err := r.Plans.PlanOf(ctx, pc.project.OrgID)
				if err != nil {
					return uuid.Nil, "", err
				}
				reason := fmt.Sprintf("not built: the %s plan allows %d builds in 24 hours and %d have started", plan.Name, plan.Limits.BuildsPerDay, n)
				if re.Required != "" {
					reason += "; the " + re.Required + " plan allows more"
				}
				return uuid.Nil, reason, nil
			}
		}
	}
	b, err := q.InsertBuild(ctx, db.InsertBuildParams{
		OrgID: pc.project.OrgID, ServiceID: svc.ID, ContentKey: key, Sha: pc.push.AfterSha, BuildSpec: s.BuildSpecJSON()})
	if err == nil {
		if err := r.Jobs.EnqueueBuild(ctx, tx, b.ID); err != nil {
			return uuid.Nil, "", fmt.Errorf("enqueue build: %w", err)
		}
		return b.ID, "", nil
	}
	if !errors.Is(store.NotFound(err), store.ErrNotFound) {
		return uuid.Nil, "", err
	}
	existing, err := q.GetInflightBuild(ctx, db.GetInflightBuildParams{ServiceID: svc.ID, ContentKey: key})
	if err != nil {
		return uuid.Nil, "", err
	}
	return existing.ID, "", nil
}

// baseCache fetches base commits and their specs once per resolve.
type baseCache struct {
	r       *Resolver
	pc      *pushCtx
	key     string
	head    *gitmirror.Repo
	repos   map[string]*gitmirror.Repo // nil value: the commit is gone
	specs   map[string]*spec.File
	changes map[string][]gitmirror.Change
}

func newBaseCache(r *Resolver, pc *pushCtx, key string, head *gitmirror.Repo) *baseCache {
	return &baseCache{r: r, pc: pc, key: key, head: head, repos: map[string]*gitmirror.Repo{},
		specs: map[string]*spec.File{}, changes: map[string][]gitmirror.Change{}}
}

// explain says which inputs of the service changed since base. It only affects
// what is shown: the content key already decided.
func (c *baseCache) explain(ctx context.Context, m *watch.Matcher, base, name, head string) (watch.Explanation, error) {
	repo, seen := c.repos[base]
	if !seen {
		var err error
		repo, err = c.r.Mirror.Open(ctx, c.key, c.pc.repoInfo.CloneURL, gitmirror.Auth{Token: c.pc.token}, base)
		if err != nil {
			if !errors.Is(err, gitmirror.ErrNotFound) {
				return watch.Explanation{}, fmt.Errorf("fetch base %s: %w", base[:12], err)
			}
			repo = nil
		}
		c.repos[base] = repo
	}
	if repo == nil {
		return watch.Explanation{BaseMissing: true}, nil
	}
	if _, ok := c.specs[base]; !ok {
		var f *spec.File
		if res, perm, err := loadSpec(ctx, repo, base, c.pc.project.ConfigPath); err == nil && perm == nil {
			f = res.File
		}
		c.specs[base] = f
	}
	var baseSvc *spec.Service
	if f := c.specs[base]; f != nil {
		baseSvc = f.Services[name]
	}
	ch, ok := c.changes[base]
	if !ok {
		var err error
		if ch, err = repo.DiffNames(ctx, base, head); err != nil {
			if errors.Is(err, gitmirror.ErrNotFound) {
				return watch.Explanation{BaseMissing: true}, nil
			}
			return watch.Explanation{}, err
		}
		c.changes[base] = ch
	}
	return m.Explain(ch, baseSvc), nil
}
