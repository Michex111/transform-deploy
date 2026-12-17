package deploy_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	pb "transform-deploy/control-plane/gen/deployer/v1"
	"transform-deploy/control-plane/internal/registry"
	"transform-deploy/control-plane/internal/store/db"
)

// deployBoth takes the fixture monorepo through its first push to a deployed api and worker.
func (w *world) deployFirstPush(h *host) (sha string, push db.Push) {
	w.t.Helper()
	sha, push = w.pushHead(zero)
	got := w.outcomes(push)
	if got["api"] != "build" || got["worker"] != "build" || got["web"] != "build" {
		w.t.Fatalf("first push decisions: %v", got)
	}
	w.giveAPISecrets()
	w.finishBuild(w.lastBuild("api").ID)
	w.finishBuild(w.lastBuild("worker").ID)
	return sha, push
}

func TestAFirstPushDeploysWhatWasBuiltAndNothingElse(t *testing.T) {
	w := newWorld(t)
	h := w.addHost("host-1", capacity(8, 16384))
	sha, push := w.deployFirstPush(h)

	// Two commands, one per built service; the static site has no build yet, so no deployment.
	seen := map[string]*pb.ControlMessage{}
	for range 2 {
		cmd := h.next()
		dc := cmd.GetDeployContainer()
		if dc == nil {
			t.Fatalf("%v", cmd)
		}
		seen[dc.Env["TRANSFORM_SERVICE"]] = cmd
		h.succeed(cmd)
	}
	h.nothing(300 * time.Millisecond)
	api, worker := seen["api"].GetDeployContainer(), seen["worker"].GetDeployContainer()
	if api == nil || worker == nil {
		t.Fatalf("%v", seen)
	}

	// What the host was told.
	apiBuild, workerBuild := w.lastBuild("api"), w.lastBuild("worker")
	if want := "registry.test:5000/" + registry.RepoName(w.org.ID, apiBuild.ServiceID) + "@" + *apiBuild.ImageDigest; api.Image != want {
		t.Fatalf("image %q, want %q", api.Image, want)
	}
	if api.Env["DATABASE_URL"] != "postgres://app:s3cr3t-pw@db.internal/app" || api.Env["PORT"] != "8000" || api.Env["TRANSFORM_COMMIT"] != sha {
		t.Fatalf("%v", api.Env)
	}
	if strings.Join(api.SecretKeys, ",") != "DATABASE_URL" {
		t.Fatalf("secret keys %v", api.SecretKeys)
	}
	if api.Health.GetHttp().GetPath() != "/healthz" || api.Health.GetHttp().GetPort() != api.Ports[0].HostPort {
		t.Fatalf("%v", api.Health)
	}
	if worker.Health.GetTcp().GetPort() != worker.Ports[0].HostPort {
		t.Fatalf("%v", worker.Health)
	}
	if api.Ports[0].HostPort < 20000 || api.Ports[0].HostPort > 29999 || api.Ports[0].HostPort == worker.Ports[0].HostPort {
		t.Fatalf("ports %v %v", api.Ports, worker.Ports)
	}
	if workerBuild.ID == apiBuild.ID {
		t.Fatal("unreachable")
	}

	// The credentials sent along can pull this service's image, and nothing else.
	raw, _ := base64.StdEncoding.DecodeString(api.RegistryAuth)
	var auth struct{ Password string }
	_ = json.Unmarshal(raw, &auth)
	secret, _ := registry.TicketSecret(w.app.Cfg.SessionSecret)
	tk, err := registry.Tickets{Secret: secret}.Parse(auth.Password, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	repo := registry.RepoName(w.org.ID, apiBuild.ServiceID)
	if len(tk.Grants) != 1 || tk.Grants[0].Repo != repo || strings.Join(tk.Grants[0].Actions, ",") != "pull" {
		t.Fatalf("%+v", tk.Grants)
	}

	// The records.
	for _, name := range []string{"api", "worker"} {
		d := w.waitStatus(w.lastDeployment(name).ID, "succeeded")
		if d.Trigger != "push" || d.Sha != sha || !d.PushID.Valid || d.PushID.UUID != push.ID || d.FinishedAt == nil {
			t.Fatalf("%s: %+v", name, d)
		}
		se := w.serviceEnv(name)
		if se.DeployedReleaseKey == nil || *se.DeployedReleaseKey != d.ReleaseKey || se.LastDeployedSha == nil || *se.LastDeployedSha != sha ||
			!se.CurrentDeploymentID.Valid || se.CurrentDeploymentID.UUID != d.ID {
			t.Fatalf("%s: the deployed pointer did not move: %+v", name, se)
		}
		if got := strings.Join(w.events(d.ID), " | "); !strings.Contains(got, "assigned to host host-1") || !strings.Contains(got, "sent to the host") || !strings.Contains(got, "succeeded") {
			t.Fatalf("events: %s", got)
		}
	}
	if n := w.count(`select count(*) from deployments`); n != 2 {
		t.Fatalf("%d deployments", n)
	}

	// GitHub was told, per service environment, that the commit is deployed.
	eventually(t, 10*time.Second, "GitHub deployments", func() bool { return len(w.gh.Deployments("acme/shop")) == 2 })
	for _, gd := range w.gh.Deployments("acme/shop") {
		if gd.Ref != sha || !gd.Production || strings.Join(gd.Statuses, ",") != "in_progress,success" {
			t.Fatalf("%+v", gd)
		}
	}

	// Detail API: where it ran.
	d := w.lastDeployment("api")
	r := w.viewer.Do("GET", "/api/v1/orgs/acme/deployments/"+d.ID.String(), nil)
	if r.Status != 200 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	var detail struct {
		Deployment struct{ Status string }
		Targets    []struct {
			HostName string `json:"host_name"`
			Port     int
			Status   string
		}
		Events []struct{ Kind string }
	}
	r.JSON(&detail)
	if detail.Deployment.Status != "succeeded" || len(detail.Targets) != 1 || detail.Targets[0].HostName != "host-1" ||
		detail.Targets[0].Port != int(api.Ports[0].HostPort) || detail.Targets[0].Status != "succeeded" || len(detail.Events) < 3 {
		t.Fatalf("%s", r.Body)
	}
}

func TestADeclaredSecretThatNobodySetStopsTheDeploymentBeforeAnythingIsSent(t *testing.T) {
	w := newWorld(t)
	h := w.addHost("host-1", capacity(8, 16384))
	_, _ = w.pushHead(zero)
	w.finishBuild(w.lastBuild("api").ID)

	d := w.waitStatus(w.lastDeployment("api").ID, "failed")
	if d.Error == nil || !strings.Contains(*d.Error, "DATABASE_URL") {
		t.Fatalf("%v", d.Error)
	}
	h.nothing(300 * time.Millisecond)
	if se := w.serviceEnv("api"); se.DeployedReleaseKey != nil {
		t.Fatal("a deployment that never started moved the pointer")
	}
	if n := w.count(`select count(*) from port_allocations`); n != 0 {
		t.Fatalf("a port is held by a deployment that never ran (%d)", n)
	}

	// Setting it makes the next attempt work.
	w.giveAPISecrets()
	r := w.owner.Do("POST", "/api/v1/orgs/acme/service-envs/"+w.serviceEnv("api").ID.String()+"/deployments", map[string]any{"build_id": w.lastBuild("api").ID})
	if r.Status != 202 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	cmd := h.next()
	if cmd.GetDeployContainer().Env["DATABASE_URL"] == "" {
		t.Fatal("the secret did not arrive")
	}
	h.succeed(cmd)
	w.waitStatus(w.lastDeployment("api").ID, "succeeded")
}

func TestAFailedDeploymentLeavesWhatRunsAloneAndKeepsTheHostsExplanation(t *testing.T) {
	w := newWorld(t)
	h := w.addHost("host-1", capacity(8, 16384))
	_, _ = w.deployFirstPush(h)
	for range 2 {
		h.succeed(h.next())
	}
	first := w.lastDeployment("api")
	w.settled()
	before := w.serviceEnv("api")

	// A new version whose health check fails. The host quotes the secret back in its log tail.
	w.src.Write("services/api/main.go", "package main // v2\n")
	sha2 := w.src.Commit("api v2")
	_, p2 := w.pushHead(w.parentOf(sha2))
	if got := w.outcomes(p2); got["api"] != "build" || got["worker"] != "skip" {
		t.Fatalf("%v\n%s", got, w.dump(`select string_agg(s.name || ': ' || d.outcome || ' (' || d.reason || ')', E'\n') from decisions d join services s on s.id = d.service_id where d.push_id = '`+p2.ID.String()+`'`))
	}
	w.finishBuild(w.lastBuild("api").ID)
	cmd := h.next()
	h.fail(cmd, pb.ErrorCode_HEALTH_CHECK_FAILED, "health check failed after 60s",
		"starting\nconnecting to postgres://app:s3cr3t-pw@db.internal/app\nconnection refused")

	d := w.waitStatus(w.lastDeployment("api").ID, "failed")
	if d.ID == first.ID || d.Error == nil || *d.Error != "health check failed after 60s" {
		t.Fatalf("%+v", d)
	}
	r := w.viewer.Do("GET", "/api/v1/orgs/acme/deployments/"+d.ID.String(), nil)
	if !strings.Contains(r.Body, "connection refused") || !strings.Contains(r.Body, "HEALTH_CHECK_FAILED") {
		t.Fatalf("the host's explanation is lost: %s", r.Body)
	}
	if strings.Contains(r.Body, "s3cr3t-pw") {
		t.Fatalf("a secret reached the API through a log tail: %s", r.Body)
	}
	if !strings.Contains(r.Body, "postgres://app:***@") && !strings.Contains(r.Body, "***") {
		t.Fatalf("%s", r.Body)
	}

	after := w.serviceEnv("api")
	if *after.DeployedReleaseKey != *before.DeployedReleaseKey || after.CurrentDeploymentID.UUID != first.ID || *after.LastDeployedSha != *before.LastDeployedSha {
		t.Fatalf("a failed deployment moved what is deployed: %+v -> %+v", before, after)
	}
	// The same host and port are still held by the version that runs.
	if n := w.count(`select count(*) from port_allocations pa join service_envs se on se.id = pa.service_env_id join services s on s.id = se.service_id where s.name = 'api'`); n != 1 {
		t.Fatalf("%d allocations", n)
	}
	if got := w.gh.Deployments("acme/shop"); len(got) < 3 {
		t.Fatalf("%v", got)
	}
	last := w.gh.Deployments("acme/shop")[len(w.gh.Deployments("acme/shop"))-1]
	eventually(t, 5*time.Second, "failure status", func() bool {
		ds := w.gh.Deployments("acme/shop")
		l := ds[len(ds)-1]
		return strings.HasSuffix(strings.Join(l.Statuses, ","), "failure")
	})
	_ = last
}

func (w *world) parentOf(sha string) string {
	w.t.Helper()
	return strings.TrimSpace(w.src.Git("rev-parse", sha+"^"))
}

func TestAFirstDeploymentThatFailsGivesItsPortBack(t *testing.T) {
	w := newWorld(t)
	h := w.addHost("host-1", capacity(8, 16384))
	_, _ = w.deployFirstPush(h)
	cmd1, cmd2 := h.next(), h.next()
	h.fail(cmd1, pb.ErrorCode_INTERNAL, "docker is unhappy", "")
	h.succeed(cmd2)
	w.waitStatus(w.lastDeployment("api").ID, "failed", "succeeded")
	eventually(t, 10*time.Second, "both deployments to end", func() bool {
		return w.count(`select count(*) from deployments where status in ('pending','in_progress')`) == 0
	})
	// One service failed on its first try and one succeeded: only the survivor keeps a port.
	if n := w.count(`select count(*) from port_allocations`); n != 1 {
		t.Fatalf("%d ports held; the failed first deployment must release its port", n)
	}
	failed := w.count(`select count(*) from deployments where status = 'failed'`)
	if failed != 1 {
		t.Fatalf("%d failed", failed)
	}
}

func TestSecretsAreSealedEverywhereTheyRest(t *testing.T) {
	w := newWorld(t)
	h := w.addHost("host-1", capacity(8, 16384))
	_, _ = w.deployFirstPush(h)
	cmd := h.next()
	if cmd.GetDeployContainer() == nil {
		t.Fatal("no command")
	}
	const secret = "s3cr3t-pw"

	// At rest: the variable, the command in the outbox while it waits, and the finished command.
	var enc []byte
	w.q(`select value_enc from env_vars where key = 'DATABASE_URL'`).scan(&enc)
	if strings.Contains(string(enc), secret) || len(enc) < 30 {
		t.Fatal("the stored value is not encrypted")
	}
	var payload []byte
	w.q(`select payload from agent_commands where request_id = $1`, cmd.RequestId).scan(&payload)
	if strings.Contains(string(payload), secret) {
		t.Fatal("the command in the outbox holds the secret in the clear")
	}
	h.succeed(cmd)
	h.succeed(h.next())
	eventually(t, 10*time.Second, "commands to finish", func() bool {
		return w.count(`select count(*) from agent_commands where status in ('pending','sent','accepted')`) == 0
	})
	if n := w.count(`select count(*) from agent_commands where length(payload) > 0`); n != 0 {
		t.Fatalf("%d finished commands still hold their payload", n)
	}

	// Through the API: never returned, for anyone.
	se := w.serviceEnv("api")
	for _, who := range []*actor{w.owner, w.dev, w.viewer} {
		r := who.Do("GET", "/api/v1/orgs/acme/service-envs/"+se.ID.String()+"/env", nil)
		if r.Status != 200 || strings.Contains(r.Body, secret) || !strings.Contains(r.Body, `"DATABASE_URL"`) || !strings.Contains(r.Body, `"secret":true`) {
			t.Fatalf("%s: %d %s", who.Name, r.Status, r.Body)
		}
	}
	// Not in the audit trail, the deployments' records, or the logs.
	r := w.owner.Do("GET", "/api/v1/orgs/acme/audit", nil)
	if !strings.Contains(r.Body, "env.update") || strings.Contains(r.Body, secret) {
		t.Fatalf("%s", r.Body)
	}
	dump := w.dump(`select coalesce(string_agg(message, ' '), '') from deployment_events`) +
		w.dump(`select coalesce(string_agg(error, ' '), '') from deployments`) +
		w.dump(`select coalesce(string_agg(coalesce(detail,'') || coalesce(log_tail,''), ' '), '') from deployment_targets`) +
		w.dump(`select coalesce(string_agg(metadata::text, ' '), '') from audit_log`)
	if strings.Contains(dump, secret) || strings.Contains(w.app.Logs.String(), secret) {
		t.Fatal("a secret value leaked into records or logs")
	}
}

func (w *world) dump(query string) string {
	w.t.Helper()
	var s string
	w.q(query).scan(&s)
	return s
}

func TestChangingVariablesRedeploysWithoutBuilding(t *testing.T) {
	w := newWorld(t)
	h := w.addHost("host-1", capacity(8, 16384))
	_, _ = w.deployFirstPush(h)
	h.succeed(h.next())
	h.succeed(h.next())
	prev := w.waitStatus(w.lastDeployment("api").ID, "succeeded")
	builds := w.count(`select count(*) from builds`)
	se0 := w.serviceEnv("api")

	// Several changes in one request are one new version and one redeployment.
	r := w.setEnv("api", w.dev, [3]string{"LOG_LEVEL", "debug", ""}, [3]string{"API_KEY", "key-abcdef", "secret"})
	if r.Status != 200 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	if se := w.serviceEnv("api"); se.EnvVersion != se0.EnvVersion+1 {
		t.Fatalf("version %d -> %d", se0.EnvVersion, se.EnvVersion)
	}
	cmd := h.next()
	dc := cmd.GetDeployContainer()
	if dc.Env["LOG_LEVEL"] != "debug" || dc.Env["API_KEY"] != "key-abcdef" || dc.Env["DATABASE_URL"] == "" {
		t.Fatalf("%v", dc.Env)
	}
	if strings.Join(dc.SecretKeys, ",") != "API_KEY,DATABASE_URL" {
		t.Fatalf("%v", dc.SecretKeys)
	}
	if dc.Image != "registry.test:5000/"+registry.RepoName(w.org.ID, w.lastBuild("api").ServiceID)+"@"+*w.lastBuild("api").ImageDigest {
		t.Fatalf("the same image must be redeployed: %s", dc.Image)
	}
	if dc.Ports[0].HostPort != portOf(t, w, prev) {
		t.Fatalf("a redeployment keeps its port")
	}
	h.succeed(cmd)
	d := w.waitStatus(w.lastDeployment("api").ID, "succeeded")
	if d.ID == prev.ID || d.Trigger != "env_change" || d.BuildID != prev.BuildID || d.Sha != prev.Sha {
		t.Fatalf("%+v", d)
	}
	if w.count(`select count(*) from builds`) != builds {
		t.Fatal("changing variables built something")
	}
	if se := w.serviceEnv("api"); *se.DeployedReleaseKey != d.ReleaseKey || *se.DeployedReleaseKey == *se0.DeployedReleaseKey {
		t.Fatal("the release did not change")
	}

	// A push that changes nothing for the service still decides "skip": the environment is part of the release it compares.
	// Removing a variable is also a change.
	r = w.owner.Do("PATCH", "/api/v1/orgs/acme/service-envs/"+se0.ID.String()+"/env", map[string]any{"unset": []string{"LOG_LEVEL", "NOT_THERE"}})
	if r.Status != 200 || strings.Contains(r.Body, "LOG_LEVEL") {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	cmd = h.next()
	if _, ok := cmd.GetDeployContainer().Env["LOG_LEVEL"]; ok {
		t.Fatal("a removed variable was sent again")
	}
	h.succeed(cmd)

	// Unsetting something that was never there changes nothing.
	v := w.serviceEnv("api").EnvVersion
	if r := w.owner.Do("PATCH", "/api/v1/orgs/acme/service-envs/"+se0.ID.String()+"/env", map[string]any{"unset": []string{"NOT_THERE"}}); r.Status != 200 {
		t.Fatalf("%d", r.Status)
	}
	if w.serviceEnv("api").EnvVersion != v {
		t.Fatal("a no-op bumped the version")
	}
	h.nothing(300 * time.Millisecond)
}

func portOf(t *testing.T, w *world, d db.Deployment) uint32 {
	t.Helper()
	var p int
	w.q(`select port from deployment_targets where deployment_id = $1`, d.ID).scan(&p)
	return uint32(p) //nolint:gosec // a port
}

func TestVariablesOfAServiceNeverDeployedWaitForItsFirstDeployment(t *testing.T) {
	w := newWorld(t)
	h := w.addHost("host-1", capacity(8, 16384))
	_, _ = w.pushHead(zero)
	if r := w.setEnv("api", w.owner, [3]string{"A", "1", ""}); r.Status != 200 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	if n := w.count(`select count(*) from deployments`); n != 0 {
		t.Fatalf("%d deployments for a service that was never built", n)
	}
	h.nothing(200 * time.Millisecond)
}

func TestARemovedPlaceholderForAReservedNameIsRefused(t *testing.T) {
	w := newWorld(t)
	_, _ = w.pushHead(zero)
	se := w.serviceEnv("api")
	path := "/api/v1/orgs/acme/service-envs/" + se.ID.String() + "/env"
	bad := []map[string]any{
		{"set": []map[string]any{{"key": "PORT", "value": "1"}}},
		{"set": []map[string]any{{"key": "transform_commit", "value": "x"}}},
		{"set": []map[string]any{{"key": "A", "value": "1"}, {"key": "A", "value": "2"}}},
		{"set": []map[string]any{{"key": "A", "value": "1"}}, "unset": []string{"A"}},
		{"set": []map[string]any{{"key": "has space", "value": "1"}}},
		{"set": []map[string]any{{"key": "A", "value": strings.Repeat("x", 4097)}}},
		{},
	}
	for i, body := range bad {
		if r := w.owner.Do("PATCH", path, body); r.Status != 400 && r.Status != 422 {
			t.Errorf("case %d: %d %s", i, r.Status, r.Body)
		}
	}
	if w.serviceEnv("api").EnvVersion != se.EnvVersion {
		t.Fatal("a refused update changed the environment")
	}
}

func TestTooManyVariablesAreRefused(t *testing.T) {
	w := newWorld(t)
	_, _ = w.pushHead(zero)
	se := w.serviceEnv("api")
	path := "/api/v1/orgs/acme/service-envs/" + se.ID.String() + "/env"
	for batch := range 2 {
		var set []map[string]any
		for i := range 100 {
			set = append(set, map[string]any{"key": "K_" + string(rune('A'+batch)) + "_" + uuid.NewString()[:8] + string(rune('a'+i%26)) + string(rune('a'+i/26)), "value": "v"})
		}
		if r := w.owner.Do("PATCH", path, map[string]any{"set": set}); r.Status != 200 {
			t.Fatalf("batch %d: %d %s", batch, r.Status, r.Body)
		}
	}
	r := w.owner.Do("PATCH", path, map[string]any{"set": []map[string]any{{"key": "ONE_TOO_MANY", "value": "v"}}})
	if r.Status != 422 || !strings.Contains(r.Body, "too_many_variables") {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	_ = context.Background
}
