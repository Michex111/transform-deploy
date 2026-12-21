package support

import (
	"context"
	"testing"

	"github.com/google/uuid"
)

// Seeders insert the rows a test needs without GitHub, a push or a deployment. They write SQL directly, so they are for
// setting a scene, not for testing how the platform makes those rows.

// SeedProject adds a GitHub installation, a project for fullName, its production environment (branch main) and a
// container service named api, in the organization with that slug.
func SeedProject(t testing.TB, app *App, orgSlug, fullName string, repoID int64) (orgID, projectID uuid.UUID) {
	t.Helper()
	ctx := context.Background()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(app.Store.Pool.QueryRow(ctx, `select id from orgs where slug = $1`, orgSlug).Scan(&orgID))
	var inst uuid.UUID
	must(app.Store.Pool.QueryRow(ctx,
		`insert into git_installations (org_id, provider, installation_id, account_login) values ($1,'github',$2,'acct') returning id`,
		orgID, repoID+1_000_000).Scan(&inst))
	must(app.Store.Pool.QueryRow(ctx,
		`insert into projects (org_id, installation_id, repo_id, full_name) values ($1,$2,$3,$4) returning id`,
		orgID, inst, repoID, fullName).Scan(&projectID))
	_, err := app.Store.Pool.Exec(ctx, `insert into environments (org_id, project_id, name, branch) values ($1,$2,'production','main')`, orgID, projectID)
	must(err)
	_, err = app.Store.Pool.Exec(ctx, `insert into services (org_id, project_id, name, type) values ($1,$2,'api','container')`, orgID, projectID)
	must(err)
	return orgID, projectID
}

// SeedServiceEnv returns the service environment of service in env within the project, creating the service (a
// container), the environment (on a branch of the same name) and the pairing as needed.
func SeedServiceEnv(t testing.TB, app *App, projectID uuid.UUID, service, env string) uuid.UUID {
	t.Helper()
	ctx := context.Background()
	var id uuid.UUID
	err := app.Store.Pool.QueryRow(ctx, `
		with p as (select org_id, id from projects where id = $1),
		e as (
			insert into environments (org_id, project_id, name, branch) select org_id, id, $3, $3 from p
			on conflict (project_id, name) do update set name = excluded.name returning id, org_id
		),
		s as (
			insert into services (org_id, project_id, name, type) select org_id, id, $2, 'container' from p
			on conflict (project_id, name) do update set name = excluded.name returning id, org_id
		)
		insert into service_envs (org_id, project_id, service_id, environment_id)
		select s.org_id, $1, s.id, e.id from s, e
		on conflict (service_id, environment_id) do update set env_version = service_envs.env_version
		returning id`, projectID, service, env).Scan(&id)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// SetPlan puts the organization with that slug on a plan (hobby, team or scale).
func SetPlan(t testing.TB, app *App, orgSlug, plan string) {
	t.Helper()
	tag, err := app.Store.Pool.Exec(context.Background(), `update orgs set plan_id = $2 where slug = $1`, orgSlug, plan)
	if err != nil {
		t.Fatal(err)
	}
	if tag.RowsAffected() != 1 {
		t.Fatalf("no organization %q", orgSlug)
	}
}
