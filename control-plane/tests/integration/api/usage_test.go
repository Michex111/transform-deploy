package api_test

import (
	"context"
	"testing"

	"github.com/google/uuid"
)

type orgUsage struct {
	Services         int    `json:"services"`
	Instances        int    `json:"instances"`
	Domains          int    `json:"domains"`
	BuildsToday      int    `json:"builds_today"`
	ConcurrentBuilds int    `json:"concurrent_builds"`
	LargestDiskBytes int64  `json:"largest_disk_bytes"`
	AsOf             string `json:"as_of"`
}

func readUsage(t *testing.T, w *world, by *actor, org string) orgUsage {
	t.Helper()
	r := by.Do("GET", "/api/v1/orgs/"+org+"/usage", nil)
	if r.Status != 200 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	var u orgUsage
	r.JSON(&u)
	if u.AsOf == "" {
		t.Fatalf("no as_of: %s", r.Body)
	}
	return u
}

// The Usage page's meters count what each plan limit caps, for the organization asking and no other.
func TestUsageCountsWhatThePlanLimitsCap(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := w.app.Store.Pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}

	// alpha has one service and the build newWorld made; nothing is deployed, attached or running.
	u := readUsage(t, w, w.viewer, "alpha")
	if u.Services != 1 || u.Instances != 0 || u.Domains != 0 || u.BuildsToday != 1 || u.ConcurrentBuilds != 0 || u.LargestDiskBytes != 0 {
		t.Fatalf("alpha before: %+v", u)
	}
	// An organization with nothing reads zero everywhere.
	createOrg(t, w.otherOwner, "charlie")
	if u := readUsage(t, w, w.otherOwner, "charlie"); u != (orgUsage{AsOf: u.AsOf}) {
		t.Fatalf("an empty organization: %+v", u)
	}

	var orgID, envID, seID, hostID uuid.UUID
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(w.app.Store.Pool.QueryRow(ctx, `select id from orgs where slug = 'alpha'`).Scan(&orgID))
	must(w.app.Store.Pool.QueryRow(ctx, `select id from environments where project_id = $1`, w.alphaProject).Scan(&envID))
	must(w.app.Store.Pool.QueryRow(ctx, `insert into service_envs (org_id, project_id, service_id, environment_id, deployed_instances)
		values ($1, $2, $3, $4, 3) returning id`, orgID, w.alphaProject, w.alphaService, envID).Scan(&seID))
	exec(`insert into domains (org_id, service_env_id, hostname, kind, verification_token) values ($1, $2, 'www.example.org', 'custom', 't')`, orgID, seID)
	exec(`update builds set status = 'running', heartbeat_at = now() where id = $1`, w.alphaBuild)
	must(w.app.Store.Pool.QueryRow(ctx, `insert into hosts (agent_id, name) values ('h1', 'h1') returning id`).Scan(&hostID))
	exec(`insert into volumes (org_id, service_env_id, host_id, name, mount_path, size_bytes) values ($1, $2, $3, 'v1', '/data', 5368709120)`, orgID, seID, hostID)
	// A removed disk no longer holds anything and is not counted.
	exec(`insert into volumes (org_id, service_env_id, host_id, name, mount_path, size_bytes, status) values ($1, $2, $3, 'v0', '/data', 9663676416, 'removed')`, orgID, seID, hostID)

	u = readUsage(t, w, w.viewer, "alpha")
	if u.Services != 1 || u.Instances != 3 || u.Domains != 1 || u.BuildsToday != 1 || u.ConcurrentBuilds != 1 || u.LargestDiskBytes != 5368709120 {
		t.Fatalf("alpha after: %+v", u)
	}
	// bravo sees only its own, and cannot read alpha's.
	if u := readUsage(t, w, w.otherOwner, "bravo"); u.Domains != 0 || u.Instances != 0 || u.BuildsToday != 0 || u.ConcurrentBuilds != 0 || u.LargestDiskBytes != 0 {
		t.Fatalf("bravo: %+v", u)
	}
	// A suspended service wants no instances; a running build whose worker stopped is not running.
	exec(`update service_envs set suspended_at = now() where id = $1`, seID)
	exec(`update builds set heartbeat_at = now() - interval '10 minutes' where id = $1`, w.alphaBuild)
	if u := readUsage(t, w, w.viewer, "alpha"); u.Instances != 0 || u.ConcurrentBuilds != 0 {
		t.Fatalf("alpha suspended: %+v", u)
	}

	if r := w.otherOwner.Do("GET", "/api/v1/orgs/alpha/usage", nil); r.Status != 404 {
		t.Fatalf("another organization's usage: %d %s", r.Status, r.Body)
	}
	if r := w.outsider.Do("GET", "/api/v1/orgs/alpha/usage", nil); r.Status != 404 {
		t.Fatalf("an outsider: %d %s", r.Status, r.Body)
	}
}

// The platform areas read their limits from the plan, and so do the dashboard's upgrade badges.
func TestPlatformLimitsFollowThePlan(t *testing.T) {
	w := newWorld(t)
	type limits struct {
		Plan   string `json:"plan"`
		Limits struct {
			Firewall struct {
				Rules, RateLimits, IPBlocks, Bypasses int
			} `json:"firewall"`
			Redirects            int  `json:"redirects"`
			Notebooks            int  `json:"notebooks"`
			BlobStores           int  `json:"blob_stores"`
			Sandboxes            int  `json:"sandboxes"`
			SandboxMaxMin        int  `json:"sandbox_max_min"`
			Analytics            bool `json:"analytics"`
			AlwaysOn             bool `json:"always_on"`
			SleepAfterMaxMin     int  `json:"sleep_after_max_min"`
			DeploymentProtection bool `json:"deployment_protection"`
		} `json:"limits"`
	}
	read := func() limits {
		t.Helper()
		r := w.viewer.Do("GET", "/api/v1/orgs/alpha/platform-limits", nil)
		if r.Status != 200 {
			t.Fatalf("%d %s", r.Status, r.Body)
		}
		var l limits
		r.JSON(&l)
		return l
	}
	l := read()
	if l.Plan != "hobby" || l.Limits.Redirects != 0 || l.Limits.Notebooks != 0 || l.Limits.BlobStores != 1 || l.Limits.Sandboxes != 1 ||
		l.Limits.SandboxMaxMin != 60 || l.Limits.Analytics || l.Limits.AlwaysOn || l.Limits.SleepAfterMaxMin != 15 || l.Limits.DeploymentProtection {
		t.Fatalf("hobby: %+v", l)
	}
	if _, err := w.app.Store.Pool.Exec(context.Background(), `update orgs set plan_id = 'scale' where slug = 'alpha'`); err != nil {
		t.Fatal(err)
	}
	l = read()
	if l.Plan != "scale" || l.Limits.Redirects != 10000 || l.Limits.BlobStores != 25 || l.Limits.Sandboxes != 50 ||
		l.Limits.SandboxMaxMin != 300 || !l.Limits.Analytics || !l.Limits.AlwaysOn || l.Limits.SleepAfterMaxMin != 60 || !l.Limits.DeploymentProtection {
		t.Fatalf("scale: %+v", l)
	}
	if r := w.otherOwner.Do("GET", "/api/v1/orgs/alpha/platform-limits", nil); r.Status != 404 {
		t.Fatalf("another organization: %d", r.Status)
	}
}
