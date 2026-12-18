package deploy_test

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"

	pb "transform-deploy/control-plane/gen/deployer/v1"
	"transform-deploy/control-plane/internal/agentgw"
	"transform-deploy/control-plane/internal/deploy"
	"transform-deploy/control-plane/internal/registry"
	"transform-deploy/core/spec"
	"transform-deploy/core/watch"
)

func parseSpec(t *testing.T, yaml string) *spec.Service {
	t.Helper()
	res := spec.Parse([]byte(yaml))
	if res.HasErrors() {
		t.Fatal(res.Errors())
	}
	return res.File.Services["api"]
}

const apiYAML = `version: 1
services:
  api:
    type: container
    build: { dockerfile: Dockerfile }
    run:
      port: 8000
      health: { http: /healthz, timeout: 30s, interval: 3s, expect_status: 204 }
      secrets: [DATABASE_URL, API_TOKEN]
`

func input(t *testing.T, yaml string, vars ...deploy.Var) deploy.Input {
	t.Helper()
	svc := parseSpec(t, yaml)
	rs, err := spec.ParseRuntimeSpec(svc.RuntimeSpecJSON())
	if err != nil {
		t.Fatal(err)
	}
	return deploy.Input{
		OrgID: uuid.New(), ServiceID: uuid.New(), ServiceEnvID: uuid.New(), ServiceName: "api", EnvName: "production",
		Sha: strings.Repeat("a", 40), Type: spec.TypeContainer, Artifact: "sha256:" + strings.Repeat("b", 64), Spec: rs,
		HostPort: 20007, Vars: vars, RegistryAddr: "registry.example.com:5000", Ticket: "ct1.ticket.mac",
	}
}

func TestAContainerCommandCarriesEverythingTheHostNeeds(t *testing.T) {
	in := input(t, apiYAML,
		deploy.Var{Key: "DATABASE_URL", Value: "postgres://u:hunter2@db/app", Secret: true},
		deploy.Var{Key: "API_TOKEN", Value: "tok-123456", Secret: false}, // declared secret, stored without the flag
		deploy.Var{Key: "LOG_LEVEL", Value: "debug"},
		deploy.Var{Key: "FEATURE_X", Value: "on-and-secret", Secret: true},
	)
	cmd, err := deploy.Assemble(in)
	if err != nil {
		t.Fatal(err)
	}
	dc := cmd.Msg.GetDeployContainer()
	if dc == nil {
		t.Fatalf("%v", cmd.Msg)
	}
	if dc.App != deploy.App(in.ServiceEnvID) || dc.App != agentgw.AppName(in.ServiceEnvID) {
		t.Fatalf("app %q must be the name the gateway reconciles on: %q", dc.App, agentgw.AppName(in.ServiceEnvID))
	}
	if want := "registry.example.com:5000/" + registry.RepoName(in.OrgID, in.ServiceID) + "@" + in.Artifact; dc.Image != want {
		t.Fatalf("image %q, want %q", dc.Image, want)
	}
	if dc.Env["DATABASE_URL"] != "postgres://u:hunter2@db/app" || dc.Env["LOG_LEVEL"] != "debug" {
		t.Fatalf("%v", dc.Env)
	}
	if dc.Env["PORT"] != "8000" || dc.Env["TRANSFORM_SERVICE"] != "api" || dc.Env["TRANSFORM_ENVIRONMENT"] != "production" || dc.Env["TRANSFORM_COMMIT"] != in.Sha {
		t.Fatalf("platform variables: %v", dc.Env)
	}
	// Redaction: declared secrets, and anything flagged secret, and nothing else.
	if got := strings.Join(dc.SecretKeys, ","); got != "API_TOKEN,DATABASE_URL,FEATURE_X" {
		t.Fatalf("secret keys %q", got)
	}
	if len(dc.Ports) != 1 || dc.Ports[0].HostPort != 20007 || dc.Ports[0].ContainerPort != 8000 {
		t.Fatalf("%v", dc.Ports)
	}
	h := dc.Health
	if h.GetHttp().GetPort() != 20007 || h.GetHttp().GetPath() != "/healthz" || h.GetHttp().GetExpectStatus() != 204 ||
		h.TimeoutSecs != 30 || h.IntervalSecs != 3 {
		t.Fatalf("health: %v", h)
	}
	// The secrets the control plane must also keep out of what comes back.
	if strings.Join(sorted(cmd.Secrets), "|") != "on-and-secret|postgres://u:hunter2@db/app|tok-123456" {
		t.Fatalf("%q", cmd.Secrets)
	}

	// The credentials in registry_auth pull this one repository and nothing else.
	raw, err := base64.StdEncoding.DecodeString(dc.RegistryAuth)
	if err != nil {
		t.Fatal(err)
	}
	var auth struct{ Username, Password, Serveraddress string }
	if err := json.Unmarshal(raw, &auth); err != nil || auth.Password != "ct1.ticket.mac" || auth.Serveraddress != "registry.example.com:5000" {
		t.Fatalf("%s %v", raw, err)
	}
}

func sorted(s []string) []string {
	out := append([]string(nil), s...)
	for i := range out {
		for j := i + 1; j < len(out); j++ {
			if out[j] < out[i] {
				out[i], out[j] = out[j], out[i]
			}
		}
	}
	return out
}

func TestUsersCannotOverridePlatformVariables(t *testing.T) {
	in := input(t, apiYAML,
		deploy.Var{Key: "DATABASE_URL", Value: "x", Secret: true}, deploy.Var{Key: "API_TOKEN", Value: "y", Secret: true},
		deploy.Var{Key: "PORT", Value: "1"}, deploy.Var{Key: "TRANSFORM_COMMIT", Value: "evil"}, deploy.Var{Key: "transform_service", Value: "evil"})
	cmd, err := deploy.Assemble(in)
	if err != nil {
		t.Fatal(err)
	}
	env := cmd.Msg.GetDeployContainer().Env
	if env["PORT"] != "8000" || env["TRANSFORM_COMMIT"] != in.Sha || env["TRANSFORM_SERVICE"] != "api" {
		t.Fatalf("%v", env)
	}
	if _, ok := env["transform_service"]; ok {
		t.Fatal("a reserved name in another case got through")
	}
	for _, n := range []string{"PORT", "TRANSFORM_X", "transform_x", "Transform_Y"} {
		if !deploy.ReservedName(n) {
			t.Errorf("%s should be reserved", n)
		}
	}
	for _, n := range []string{"PORTAL", "MY_TRANSFORM", "PORT_2"} {
		if deploy.ReservedName(n) {
			t.Errorf("%s should not be reserved", n)
		}
	}
}

func TestADeclaredSecretWithoutAValueStopsTheDeploymentBeforeAnythingIsSent(t *testing.T) {
	in := input(t, apiYAML, deploy.Var{Key: "DATABASE_URL", Value: "x", Secret: true})
	_, err := deploy.Assemble(in)
	var ms *deploy.MissingSecretsError
	if !errors.As(err, &ms) || len(ms.Names) != 1 || ms.Names[0] != "API_TOKEN" {
		t.Fatalf("%v", err)
	}
	if !strings.Contains(err.Error(), "API_TOKEN") || strings.Contains(err.Error(), "DATABASE_URL") {
		t.Fatalf("names exactly what is missing: %v", err)
	}
}

func TestHealthChecksFollowTheSpec(t *testing.T) {
	tcp := input(t, "version: 1\nservices:\n  api:\n    type: container\n    build: { dockerfile: Dockerfile }\n    run: { port: 9000, health: { tcp: true } }\n")
	cmd, _ := deploy.Assemble(tcp)
	if h := cmd.Msg.GetDeployContainer().Health; h.GetTcp().GetPort() != 20007 || h.TimeoutSecs != 60 {
		t.Fatalf("tcp: %v", h)
	}

	docker := input(t, "version: 1\nservices:\n  api:\n    type: container\n    build: { dockerfile: Dockerfile }\n    run: { port: 9000, health: { docker: true } }\n")
	cmd, _ = deploy.Assemble(docker)
	if cmd.Msg.GetDeployContainer().Health.GetDocker() == nil {
		t.Fatal("docker health check missing")
	}

	// A port with no declared check is checked by connecting to it: a service that
	// never listens must not count as deployed.
	implicit := input(t, "version: 1\nservices:\n  api:\n    type: container\n    build: { dockerfile: Dockerfile }\n    run: { port: 9000 }\n")
	cmd, _ = deploy.Assemble(implicit)
	if cmd.Msg.GetDeployContainer().Health.GetTcp().GetPort() != 20007 {
		t.Fatalf("%v", cmd.Msg.GetDeployContainer().Health)
	}

	// No port (the spec requires one, but a stored runtime configuration is not trusted to): nothing to probe or map.
	worker := input(t, apiYAML, deploy.Var{Key: "DATABASE_URL", Value: "x"}, deploy.Var{Key: "API_TOKEN", Value: "y"})
	worker.Spec = spec.RuntimeSpec{}
	cmd, _ = deploy.Assemble(worker)
	dc := cmd.Msg.GetDeployContainer()
	if dc.Health != nil || len(dc.Ports) != 0 {
		t.Fatalf("%v %v", dc.Health, dc.Ports)
	}
	if _, ok := dc.Env["PORT"]; ok {
		t.Fatal("PORT set for a service without a port")
	}
}

func TestStaticSitesAreAssembledFromAPresignedURL(t *testing.T) {
	in := input(t, apiYAML)
	in.Type = spec.TypeStatic
	in.Artifact = strings.Repeat("c", 64)
	in.ArtifactURL = "https://s3.example.com/artifact?sig=abc"
	in.Site = deploy.SiteTarget{Bucket: "sites", Region: "eu-west-1", Endpoint: "https://s3.example.com", Prefix: "/sites/"}
	cmd, err := deploy.Assemble(in)
	if err != nil {
		t.Fatal(err)
	}
	d := cmd.Msg.GetDeployStaticSite()
	if d == nil || d.Site != deploy.App(in.ServiceEnvID) || d.ArtifactUrl != in.ArtifactURL || d.Sha256 != in.Artifact {
		t.Fatalf("%v", cmd.Msg)
	}
	// One prefix per service environment, so two environments of a service never overwrite each other.
	if want := "sites/" + in.OrgID.String() + "/" + in.ServiceEnvID.String(); d.Target.Prefix != want || d.Target.Bucket != "sites" || d.Target.Region != "eu-west-1" {
		t.Fatalf("%v", d.Target)
	}
	in.ArtifactURL = ""
	if _, err := deploy.Assemble(in); err == nil {
		t.Fatal("a static site without an artifact URL was assembled")
	}
}

func TestReleaseKeyFromStoredSpecEqualsTheLiveOne(t *testing.T) {
	svc := parseSpec(t, apiYAML)
	for _, ver := range []int64{1, 2, 9} {
		a := watch.ReleaseKey("sha256:abc", svc, ver)
		b := watch.ReleaseKeyJSON("sha256:abc", svc.RuntimeSpecJSON(), ver)
		if a != b {
			t.Fatalf("version %d: %s != %s", ver, a, b)
		}
	}
	if watch.ReleaseKeyJSON("sha256:abc", svc.RuntimeSpecJSON(), 1) == watch.ReleaseKeyJSON("sha256:abc", svc.RuntimeSpecJSON(), 2) {
		t.Fatal("changing the environment must change the release")
	}
}

func TestRuntimeSpecRoundTrips(t *testing.T) {
	svc := parseSpec(t, "version: 1\nservices:\n  api:\n    type: container\n    build: { dockerfile: Dockerfile }\n    run:\n      port: 80\n      resources: { cpu: 0.5, memory: 512Mi }\n      secrets: [B, A]\n")
	rs, err := spec.ParseRuntimeSpec(svc.RuntimeSpecJSON())
	if err != nil {
		t.Fatal(err)
	}
	if rs.Port != 80 || rs.NanoCPUs != 500_000_000 || rs.MemoryBytes != 512<<20 || strings.Join(rs.Secrets, ",") != "A,B" {
		t.Fatalf("%+v", rs)
	}
	if _, err := spec.ParseRuntimeSpec([]byte(`{"v":99}`)); err == nil {
		t.Fatal("an unknown version was accepted")
	}
	if _, err := spec.ParseRuntimeSpec([]byte(`not json`)); err == nil {
		t.Fatal("garbage was accepted")
	}
}

func TestReleaseKeysSurviveAJSONBRoundTrip(t *testing.T) {
	svc := parseSpec(t, apiYAML)
	canonical := svc.RuntimeSpecJSON()
	// What Postgres hands back for a jsonb column: keys reordered, spaces added.
	var generic map[string]any
	if err := json.Unmarshal(canonical, &generic); err != nil {
		t.Fatal(err)
	}
	reordered := []byte(`{"secrets": ["API_TOKEN", "DATABASE_URL"], "port": 8000, "memory_bytes": 0, "nano_cpus": 0, "v": ` +
		string(mustJSON(t, generic["v"])) + `, "health": {"kind": "http", "path": "/healthz", "timeout_secs": 30, "expect_status": 204, "interval_secs": 3}}`)
	if want, got := watch.ReleaseKey("sha256:x", svc, 3), watch.ReleaseKeyJSON("sha256:x", reordered, 3); want != got {
		t.Fatalf("a reordered copy of the same spec is a different release:\n%s\n%s", want, got)
	}
	rs, _ := spec.ParseRuntimeSpec(reordered)
	if string(rs.CanonicalJSON()) != string(canonical) {
		t.Fatalf("\n%s\n%s", rs.CanonicalJSON(), canonical)
	}
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// ---------------------------------------------------------------- isolation (Phase 7)

func containerOf(t *testing.T, in deploy.Input) *pb.DeployContainer {
	t.Helper()
	cmd, err := deploy.Assemble(in)
	if err != nil {
		t.Fatal(err)
	}
	return cmd.Msg.GetDeployContainer()
}

func TestPortsArePublishedOnTheHostsPrivateAddressOnly(t *testing.T) {
	in := input(t, apiYAML, deploy.Var{Key: "DATABASE_URL", Value: "x", Secret: true}, deploy.Var{Key: "API_TOKEN", Value: "y", Secret: true})
	in.HostIP = "10.1.2.3"
	if got := containerOf(t, in).Ports[0].HostIp; got != "10.1.2.3" {
		t.Fatalf("%q", got)
	}
	// A host with no known private address publishes on this machine only, never on every interface.
	in.HostIP = ""
	if got := containerOf(t, in).Ports[0].HostIp; got != "127.0.0.1" {
		t.Fatalf("%q", got)
	}
}

func TestEveryContainerIsLimitedAndJoinsItsOrganizationsNetwork(t *testing.T) {
	in := input(t, apiYAML, deploy.Var{Key: "DATABASE_URL", Value: "x"}, deploy.Var{Key: "API_TOKEN", Value: "y"})
	in.Pids = 777
	dc := containerOf(t, in)
	// No resources declared: the defaults placement reserved are also the limits.
	if dc.Resources.NanoCpus != uint64(deploy.DefaultCPU*1e9) || dc.Resources.MemoryBytes != deploy.DefaultMemory || dc.Resources.PidsLimit != 777 {
		t.Fatalf("%+v", dc.Resources)
	}
	if dc.Network != in.OrgID.String() {
		t.Fatalf("%q", dc.Network)
	}
	// Two organizations never share a network.
	other := in
	other.OrgID = uuid.New()
	if containerOf(t, other).Network == dc.Network {
		t.Fatal("organizations share a network")
	}
	// Declared resources are the limits.
	in.Spec.NanoCPUs, in.Spec.MemoryBytes = 1_500_000_000, 1<<30
	dc = containerOf(t, in)
	if dc.Resources.NanoCpus != 1_500_000_000 || dc.Resources.MemoryBytes != 1<<30 {
		t.Fatalf("%+v", dc.Resources)
	}
	// Users cannot choose their network, labels or bind address through variables or the spec.
	if len(dc.Labels) != 0 {
		t.Fatalf("%v", dc.Labels)
	}
}

func TestAServiceWithADiskGetsItsVolumeAndNothingElseDoes(t *testing.T) {
	in := input(t, apiYAML, deploy.Var{Key: "DATABASE_URL", Value: "x", Secret: true}, deploy.Var{Key: "API_TOKEN", Value: "y", Secret: true})
	cmd, err := deploy.Assemble(in)
	if err != nil {
		t.Fatal(err)
	}
	if v := cmd.Msg.GetDeployContainer().Volumes; len(v) != 0 {
		t.Fatalf("a service without a disk was given %v", v)
	}
	in = input(t, strings.Replace(apiYAML, "      secrets:", "      disk: { mount_path: /var/data, size: 3Gi }\n      secrets:", 1),
		deploy.Var{Key: "DATABASE_URL", Value: "x", Secret: true}, deploy.Var{Key: "API_TOKEN", Value: "y", Secret: true})
	cmd, err = deploy.Assemble(in)
	if err != nil {
		t.Fatal(err)
	}
	v := cmd.Msg.GetDeployContainer().Volumes
	if len(v) != 1 || v[0].Name != agentgw.VolumeName(in.ServiceEnvID) || v[0].MountPath != "/var/data" || v[0].SizeBytes != 3<<30 {
		t.Fatalf("%v", v)
	}
}
