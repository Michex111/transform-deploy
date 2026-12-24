package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"transform-deploy/core/spec"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"transform-deploy/control-plane/internal/api/apigen"
	"transform-deploy/control-plane/internal/auth"
	"transform-deploy/control-plane/internal/gitprovider"
	"transform-deploy/control-plane/internal/store"
	"transform-deploy/control-plane/internal/store/db"
)

// Resolver schedules push resolution inside a transaction.
type Resolver interface {
	EnqueueResolve(ctx context.Context, tx pgx.Tx, pushID uuid.UUID) error
}

const zeroSHA = "0000000000000000000000000000000000000000"

func (s *Server) needGitHub() error {
	if s.GitHub == nil || s.Jobs == nil {
		return newErr(http.StatusNotImplemented, "github_not_configured", "GitHub is not configured", "this control plane has no GitHub integration")
	}
	return nil
}

// providerError maps what the Git host said to what the caller can act on.
func providerError(err error) error {
	var rl *gitprovider.RateLimitError
	switch {
	case errors.Is(err, gitprovider.ErrNotFound):
		return errNotFound("repo_not_found", "the installation cannot access that repository")
	case errors.Is(err, gitprovider.ErrInstallationGone):
		return errConflict("installation_unavailable", "the GitHub installation was removed or suspended; reconnect it")
	case errors.As(err, &rl):
		return errUnavailable("GitHub is rate limiting this installation; try again shortly")
	}
	return newErr(http.StatusBadGateway, "github_error", "GitHub error", "GitHub could not be reached or refused the request")
}

func installationState(i db.GitInstallation) apigen.GitHubInstallationState {
	if i.SuspendedAt != nil {
		return apigen.GitHubInstallationStateSuspended
	}
	return apigen.GitHubInstallationStateActive
}

func (s *Server) ListGitHubInstallations(ctx context.Context, req apigen.ListGitHubInstallationsRequestObject) (apigen.ListGitHubInstallationsResponseObject, error) {
	a, err := s.requireOrg(ctx, req.Org, auth.RoleAdmin)
	if err != nil {
		return nil, err
	}
	if err := s.needGitHub(); err != nil {
		return nil, err
	}
	rows, err := s.Store.ListInstallations(ctx, a.Org.ID)
	if err != nil {
		return nil, err
	}
	out := apigen.GitHubInstallationList{
		Items:       make([]apigen.GitHubInstallation, 0, len(rows)),
		ConnectPath: "/auth/github/install?org=" + url.QueryEscape(a.Org.Slug),
	}
	for _, i := range rows {
		out.Items = append(out.Items, apigen.GitHubInstallation{
			Id: i.ID, AccountLogin: i.AccountLogin, AccountType: apigen.GitHubInstallationAccountType(i.AccountType),
			State: installationState(i), CreatedAt: i.CreatedAt,
		})
	}
	return apigen.ListGitHubInstallations200JSONResponse(out), nil
}

// usableInstallation loads an installation of the organization that can still be used.
func (s *Server) usableInstallation(ctx context.Context, orgID, id uuid.UUID) (db.GitInstallation, error) {
	inst, err := s.Store.GetInstallation(ctx, db.GetInstallationParams{OrgID: orgID, ID: id})
	if err != nil {
		if errors.Is(store.NotFound(err), store.ErrNotFound) {
			return inst, errNotFound("installation_not_found", "no such GitHub installation")
		}
		return inst, err
	}
	if inst.DeletedAt != nil || inst.SuspendedAt != nil {
		return inst, errConflict("installation_unavailable", "the GitHub installation was removed or suspended; reconnect it")
	}
	return inst, nil
}

func (s *Server) ListGitHubRepos(ctx context.Context, req apigen.ListGitHubReposRequestObject) (apigen.ListGitHubReposResponseObject, error) {
	a, err := s.requireOrg(ctx, req.Org, auth.RoleAdmin)
	if err != nil {
		return nil, err
	}
	if err := s.needGitHub(); err != nil {
		return nil, err
	}
	inst, err := s.usableInstallation(ctx, a.Org.ID, req.InstallationId)
	if err != nil {
		return nil, err
	}
	repos, err := s.GitHub.Repos(ctx, inst.InstallationID)
	if err != nil {
		return nil, providerError(err)
	}
	imported, err := s.Store.ListProjectRepoIDs(ctx, a.Org.ID)
	if err != nil {
		return nil, err
	}
	byRepo := make(map[int64]uuid.UUID, len(imported))
	for _, p := range imported {
		byRepo[p.RepoID] = p.ID
	}
	out := apigen.GitHubRepoList{Items: make([]apigen.GitHubRepo, 0, len(repos))}
	for _, r := range repos {
		item := apigen.GitHubRepo{
			RepoId: r.ID, FullName: r.FullName, DefaultBranch: r.DefaultBranch, Private: r.Private, Archived: r.Archived,
		}
		if id, ok := byRepo[r.ID]; ok {
			item.ProjectId = &id
		}
		out.Items = append(out.Items, item)
	}
	return apigen.ListGitHubRepos200JSONResponse(out), nil
}

// InspectGitHubRepo reads a repository's configuration file so that an import can show what it will create.
func (s *Server) InspectGitHubRepo(ctx context.Context, req apigen.InspectGitHubRepoRequestObject) (apigen.InspectGitHubRepoResponseObject, error) {
	a, err := s.requireOrg(ctx, req.Org, auth.RoleAdmin)
	if err != nil {
		return nil, err
	}
	if err := s.needGitHub(); err != nil {
		return nil, err
	}
	configPath := "transform.yaml"
	if req.Params.Path != nil && *req.Params.Path != "" {
		configPath = *req.Params.Path
	}
	if !validConfigPath(configPath) {
		return nil, errBadRequest("invalid_config_path", "path must be a clean path inside the repository")
	}
	inst, err := s.usableInstallation(ctx, a.Org.ID, req.InstallationId)
	if err != nil {
		return nil, err
	}
	repo, err := s.GitHub.Repo(ctx, inst.InstallationID, req.RepoId)
	if err != nil {
		return nil, providerError(err)
	}
	out := apigen.GitHubRepoConfig{Path: configPath, Errors: []string{}, Services: []struct {
		Name string `json:"name"`
		Type string `json:"type"`
	}{}}
	data, err := s.GitHub.File(ctx, inst.InstallationID, repo.FullName, repo.DefaultBranch, configPath)
	if errors.Is(err, gitprovider.ErrNotFound) {
		return apigen.InspectGitHubRepo200JSONResponse(out), nil
	}
	if err != nil {
		return nil, providerError(err)
	}
	out.Found = true
	if len(data) > spec.MaxFileBytes {
		out.Errors = append(out.Errors, "the file is too large")
		return apigen.InspectGitHubRepo200JSONResponse(out), nil
	}
	res := spec.Parse(data)
	if res.HasErrors() {
		for _, i := range res.Errors() {
			msg := i.Message
			if i.Path != "" {
				msg = i.Path + ": " + msg
			}
			if i.Line > 0 {
				msg = "line " + strconv.Itoa(i.Line) + ": " + msg
			}
			out.Errors = append(out.Errors, msg)
		}
		return apigen.InspectGitHubRepo200JSONResponse(out), nil
	}
	for _, name := range res.File.Names() {
		out.Services = append(out.Services, struct {
			Name string `json:"name"`
			Type string `json:"type"`
		}{Name: name, Type: res.File.Services[name].Type})
	}
	return apigen.InspectGitHubRepo200JSONResponse(out), nil
}

func (s *Server) ImportProject(ctx context.Context, req apigen.ImportProjectRequestObject) (apigen.ImportProjectResponseObject, error) {
	a, err := s.requireOrg(ctx, req.Org, auth.RoleAdmin)
	if err != nil {
		return nil, err
	}
	if err := s.needGitHub(); err != nil {
		return nil, err
	}
	body := req.Body
	configPath := "transform.yaml"
	if body.ConfigPath != nil && *body.ConfigPath != "" {
		configPath = *body.ConfigPath
	}
	if !validConfigPath(configPath) {
		e := errBadRequest("invalid_config_path", "config_path must be a clean path inside the repository")
		e.Fields = []FieldError{{Field: "config_path", Message: "use a relative path such as deploy/transform.yaml"}}
		return nil, e
	}
	inst, err := s.usableInstallation(ctx, a.Org.ID, body.InstallationId)
	if err != nil {
		return nil, err
	}
	// A project is someone's GitHub repository: the person connecting it has to have said which GitHub account is theirs.
	u, err := s.Store.GetUser(ctx, a.P.UserID)
	if err != nil {
		return nil, err
	}
	if u.GithubUserID == nil {
		return nil, errForbidden("github_required", "link your GitHub account before importing a repository")
	}
	// Ask GitHub through this installation: a repository the installation cannot
	// see cannot be imported, whatever id the caller sends.
	repo, err := s.GitHub.Repo(ctx, inst.InstallationID, body.RepoId)
	if err != nil {
		return nil, providerError(err)
	}
	if repo.Archived {
		return nil, newErr(http.StatusUnprocessableEntity, "repo_archived", "Repository is archived", "archived repositories cannot be deployed")
	}
	if !validBranch(repo.DefaultBranch) {
		return nil, newErr(http.StatusUnprocessableEntity, "unsupported_branch", "Unsupported branch name", "the default branch name is not supported")
	}
	head, err := s.GitHub.BranchHead(ctx, inst.InstallationID, repo.FullName, repo.DefaultBranch)
	if err != nil && !errors.Is(err, gitprovider.ErrNotFound) {
		return nil, providerError(err)
	}
	// ErrNotFound here means an empty repository: the project is still created, and
	// its first push resolves normally.

	var out apigen.ImportedProject
	err = s.Store.WithPgxTx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		project, err := s.upsertProject(ctx, q, a.Org.ID, inst, repo, configPath)
		if err != nil {
			return err
		}
		envs, err := q.ListEnvironments(ctx, db.ListEnvironmentsParams{OrgID: a.Org.ID, ProjectID: project.ID})
		if err != nil {
			return err
		}
		hasBranch, hasName := false, false
		for _, e := range envs {
			hasBranch = hasBranch || e.Branch == repo.DefaultBranch
			hasName = hasName || e.Name == "production"
		}
		if !hasBranch && !hasName {
			e, err := q.CreateEnvironment(ctx, db.CreateEnvironmentParams{OrgID: a.Org.ID, ProjectID: project.ID, Name: "production", Branch: repo.DefaultBranch})
			if err != nil {
				return err
			}
			envs = append(envs, e)
		}
		out = apigen.ImportedProject{Project: toProject(project), Environments: make([]apigen.Environment, 0, len(envs))}
		for _, e := range envs {
			out.Environments = append(out.Environments, apigen.Environment{Id: e.ID, Name: e.Name, Branch: e.Branch})
		}
		if head != "" && hasBranchOrNew(envs, repo.DefaultBranch) {
			push, err := q.InsertPush(ctx, db.InsertPushParams{
				OrgID: a.Org.ID, ProjectID: project.ID, DeliveryID: "import-" + uuid.NewString(),
				Ref: "refs/heads/" + repo.DefaultBranch, BeforeSha: zeroSHA, AfterSha: head,
				Pusher: "import", HeadMessage: "Imported " + repo.FullName, Source: "import",
			})
			if err != nil {
				return err
			}
			if err := s.Jobs.EnqueueResolve(ctx, tx, push.ID); err != nil {
				return err
			}
			out.PushId = &push.ID
		}
		return s.audit(ctx, q, a.Org.ID, a.P, "project.import", "project", project.ID.String(), map[string]any{"repo": repo.FullName})
	})
	if err != nil {
		if isUniqueViolation(err, "") {
			return nil, errConflict("repo_already_imported", "this repository is already connected")
		}
		var ae *Error
		if errors.As(err, &ae) {
			return nil, ae
		}
		return nil, err
	}
	return apigen.ImportProject201JSONResponse(out), nil
}

func hasBranchOrNew(envs []db.Environment, branch string) bool {
	for _, e := range envs {
		if e.Branch == branch {
			return true
		}
	}
	return false
}

// upsertProject creates the project, or revives an archived one of this
// organization. A repository can belong to only one project, ever.
func (s *Server) upsertProject(ctx context.Context, q *db.Queries, orgID uuid.UUID, inst db.GitInstallation, repo gitprovider.Repo, configPath string) (db.Project, error) {
	existing, err := q.GetProjectByRepoAny(ctx, db.GetProjectByRepoAnyParams{Provider: "github", RepoID: repo.ID})
	switch {
	case err == nil:
		if existing.OrgID != orgID || existing.ArchivedAt == nil {
			return db.Project{}, errConflict("repo_already_imported", "this repository is already connected")
		}
		return q.ReviveProject(ctx, db.ReviveProjectParams{
			OrgID: orgID, ID: existing.ID, InstallationID: inst.ID, FullName: repo.FullName, DefaultBranch: repo.DefaultBranch, ConfigPath: configPath})
	case errors.Is(store.NotFound(err), store.ErrNotFound):
		return q.CreateProject(ctx, db.CreateProjectParams{
			OrgID: orgID, InstallationID: inst.ID, Provider: "github", RepoID: repo.ID,
			FullName: repo.FullName, DefaultBranch: repo.DefaultBranch, ConfigPath: configPath})
	}
	return db.Project{}, err
}

// activeProject loads a project of the organization; archived ones are gone as far as the API goes.
func (s *Server) activeProject(ctx context.Context, orgID, id uuid.UUID) (db.Project, error) {
	p, err := s.Store.GetProject(ctx, db.GetProjectParams{OrgID: orgID, ID: id})
	if err != nil {
		if errors.Is(store.NotFound(err), store.ErrNotFound) {
			return p, errNotFound("project_not_found", "no such project")
		}
		return p, err
	}
	if p.ArchivedAt != nil {
		return p, errNotFound("project_not_found", "no such project")
	}
	return p, nil
}

func (s *Server) ArchiveProject(ctx context.Context, req apigen.ArchiveProjectRequestObject) (apigen.ArchiveProjectResponseObject, error) {
	a, err := s.requireOrg(ctx, req.Org, auth.RoleAdmin)
	if err != nil {
		return nil, err
	}
	err = s.Store.WithTx(ctx, func(q *db.Queries) error {
		n, err := q.ArchiveProject(ctx, db.ArchiveProjectParams{OrgID: a.Org.ID, ID: req.ProjectId})
		if err != nil {
			return err
		}
		if n == 0 {
			return errNotFound("project_not_found", "no such project")
		}
		return s.audit(ctx, q, a.Org.ID, a.P, "project.archive", "project", req.ProjectId.String(), nil)
	})
	if err != nil {
		return nil, err
	}
	return apigen.ArchiveProject204Response{}, nil
}

func (s *Server) CreateEnvironment(ctx context.Context, req apigen.CreateEnvironmentRequestObject) (apigen.CreateEnvironmentResponseObject, error) {
	a, err := s.requireOrg(ctx, req.Org, auth.RoleAdmin)
	if err != nil {
		return nil, err
	}
	p, err := s.activeProject(ctx, a.Org.ID, req.ProjectId)
	if err != nil {
		return nil, err
	}
	if !validBranch(req.Body.Branch) {
		e := errBadRequest("invalid_branch", "that is not a usable branch name")
		e.Fields = []FieldError{{Field: "branch", Message: "use a plain branch name such as main or release/2024"}}
		return nil, e
	}
	var env db.Environment
	err = s.Store.WithTx(ctx, func(q *db.Queries) error {
		var err error
		env, err = q.CreateEnvironment(ctx, db.CreateEnvironmentParams{OrgID: a.Org.ID, ProjectID: p.ID, Name: req.Body.Name, Branch: req.Body.Branch})
		if err != nil {
			return err
		}
		return s.audit(ctx, q, a.Org.ID, a.P, "environment.create", "environment", env.ID.String(), map[string]any{"name": env.Name})
	})
	if err != nil {
		if isUniqueViolation(err, "") {
			return nil, errConflict("environment_exists", "the project already has an environment with that name or branch")
		}
		return nil, err
	}
	return apigen.CreateEnvironment201JSONResponse(apigen.Environment{Id: env.ID, Name: env.Name, Branch: env.Branch}), nil
}

func (s *Server) ListPushes(ctx context.Context, req apigen.ListPushesRequestObject) (apigen.ListPushesResponseObject, error) {
	a, err := s.requireOrg(ctx, req.Org, auth.RoleViewer)
	if err != nil {
		return nil, err
	}
	p, err := s.activeProject(ctx, a.Org.ID, req.ProjectId)
	if err != nil {
		return nil, err
	}
	before, ce := decodeIntCursor(req.Params.Cursor)
	if ce != nil {
		return nil, ce
	}
	limit := pageLimit(req.Params.Limit)
	rows, err := s.Store.ListPushes(ctx, db.ListPushesParams{OrgID: a.Org.ID, ProjectID: p.ID, Column3: before, Limit: limit + 1})
	if err != nil {
		return nil, err
	}
	var next *string
	if len(rows) > int(limit) {
		rows = rows[:limit]
		next = encodeCursor(itoa(rows[limit-1].Seq))
	}
	ids := make([]uuid.UUID, len(rows))
	for i, r := range rows {
		ids[i] = r.ID
	}
	decisions, err := s.Store.ListDecisionsForPushes(ctx, db.ListDecisionsForPushesParams{OrgID: a.Org.ID, Column2: ids})
	if err != nil {
		return nil, err
	}
	byPush := map[uuid.UUID][]apigen.Decision{}
	for _, d := range decisions {
		item := apigen.Decision{
			Service: d.ServiceName, Environment: d.EnvironmentName, Outcome: apigen.DecisionOutcome(d.Outcome),
			Reason: d.Reason, BaseSha: d.BaseSha,
		}
		if d.BuildID.Valid {
			id := d.BuildID.UUID
			item.BuildId = &id
		}
		if len(d.MatchedFiles) > 0 {
			var m map[string]any
			if json.Unmarshal(d.MatchedFiles, &m) == nil {
				item.MatchedFiles = &m
			}
		}
		byPush[d.PushID] = append(byPush[d.PushID], item)
	}
	out := apigen.PushList{Items: make([]apigen.Push, 0, len(rows)), NextCursor: next}
	for _, r := range rows {
		ds := byPush[r.ID]
		if ds == nil {
			ds = []apigen.Decision{}
		}
		out.Items = append(out.Items, apigen.Push{
			Id: r.ID, Seq: r.Seq, Ref: r.Ref, BeforeSha: r.BeforeSha, AfterSha: r.AfterSha, Pusher: r.Pusher,
			Message: r.HeadMessage, Status: apigen.PushStatus(r.Status), Source: apigen.PushSource(r.Source),
			Note: r.Note, Error: r.Error, ReceivedAt: r.ReceivedAt, Decisions: ds,
		})
	}
	return apigen.ListPushes200JSONResponse(out), nil
}
