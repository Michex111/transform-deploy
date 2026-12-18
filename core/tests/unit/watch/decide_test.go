package watch_test

import (
	"strings"
	"testing"

	"transform-deploy/core/spec"
	"transform-deploy/core/tests/support"
	"transform-deploy/core/watch"
)

func monorepoService(t testing.TB, name string, mutate ...func(string) string) *spec.Service {
	t.Helper()
	src := support.MonorepoSpec
	for _, m := range mutate {
		src = m(src)
	}
	res := spec.Parse([]byte(src))
	if res.HasErrors() {
		t.Fatalf("spec: %v", res.Errors())
	}
	return res.File.Services[name]
}

func TestDecide(t *testing.T) {
	api := monorepoService(t, "api")
	const (
		c1 = "content-1"
		c2 = "content-2"
		a1 = "sha256:aaaa" // artifact built from c1
		a2 = "sha256:bbbb" // artifact built from c2
	)
	r1 := watch.ReleaseKey(a1, api, 1)
	r2 := watch.ReleaseKey(a2, api, 1)

	cases := []struct {
		name    string
		in      watch.Input
		want    watch.Outcome
		reasonc string // substring of the reason
	}{
		{
			name: "never deployed, never built",
			in:   watch.Input{Service: api, ContentKey: c1, EnvVersion: 1},
			want: watch.Build, reasonc: "first deploy",
		},
		{
			name: "deployed, inputs changed, nothing cached",
			in:   watch.Input{Service: api, ContentKey: c2, EnvVersion: 1, Deployed: &watch.Deployed{ReleaseKey: r1, ContentKey: c1}},
			want: watch.Build, reasonc: "watched files changed",
		},
		{
			name: "deployed build fell out of the cache",
			in:   watch.Input{Service: api, ContentKey: c1, EnvVersion: 1, Deployed: &watch.Deployed{ReleaseKey: r1, ContentKey: c1}},
			want: watch.Build, reasonc: "no longer cached",
		},
		{
			name: "nothing changed",
			in: watch.Input{Service: api, ContentKey: c1, EnvVersion: 1, Cached: &watch.Cached{Artifact: a1},
				Deployed: &watch.Deployed{ReleaseKey: r1, ContentKey: c1}},
			want: watch.Skip, reasonc: "nothing changed",
		},
		{
			name: "revert: an earlier build matches the new inputs",
			in: watch.Input{Service: api, ContentKey: c1, EnvVersion: 1, Cached: &watch.Cached{Artifact: a1},
				Deployed: &watch.Deployed{ReleaseKey: r2, ContentKey: c2}},
			want: watch.Redeploy, reasonc: "revert",
		},
		{
			name: "env or secret edited",
			in: watch.Input{Service: api, ContentKey: c1, EnvVersion: 2, Cached: &watch.Cached{Artifact: a1},
				Deployed: &watch.Deployed{ReleaseKey: r1, ContentKey: c1}},
			want: watch.Redeploy, reasonc: "environment changed",
		},
		{
			name: "runtime config edited (port)",
			in: watch.Input{Service: monorepoService(t, "api", func(s string) string { return strings.Replace(s, "port: 8000", "port: 8001", 1) }),
				ContentKey: c1, EnvVersion: 1, Cached: &watch.Cached{Artifact: a1},
				Deployed: &watch.Deployed{ReleaseKey: r1, ContentKey: c1}},
			want: watch.Redeploy, reasonc: "runtime configuration",
		},
		{
			name: "first deploy of a build that already exists",
			in:   watch.Input{Service: api, ContentKey: c1, EnvVersion: 1, Cached: &watch.Cached{Artifact: a1}},
			want: watch.Redeploy, reasonc: "first deploy",
		},
		{
			name: "forced redeploy overrides skip",
			in: watch.Input{Service: api, ContentKey: c1, EnvVersion: 1, Force: true, Cached: &watch.Cached{Artifact: a1},
				Deployed: &watch.Deployed{ReleaseKey: r1, ContentKey: c1}},
			want: watch.Redeploy, reasonc: "requested",
		},
		{
			name: "forced with nothing cached still has to build",
			in:   watch.Input{Service: api, ContentKey: c1, EnvVersion: 1, Force: true},
			want: watch.Build,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			d := watch.Decide(c.in)
			if d.Outcome != c.want {
				t.Fatalf("outcome = %s (%s), want %s", d.Outcome, d.Reason, c.want)
			}
			if !strings.Contains(d.Reason, c.reasonc) {
				t.Errorf("reason %q does not mention %q", d.Reason, c.reasonc)
			}
			if c.in.Cached != nil && (d.ReleaseKey == "" || d.Artifact != c.in.Cached.Artifact) {
				t.Errorf("a decision with a cached build must carry its release key and artifact: %+v", d)
			}
			if c.in.Cached == nil && d.ReleaseKey != "" {
				t.Errorf("no build exists, so there is no release key yet: %+v", d)
			}
		})
	}
}

// After a build finishes, deciding again with the new artifact stops a
// redeploy when the image did not actually change.
func TestAnIdenticalArtifactAfterABuildSkipsTheDeploy(t *testing.T) {
	api := monorepoService(t, "api")
	deployed := &watch.Deployed{ReleaseKey: watch.ReleaseKey("sha256:same", api, 1), ContentKey: "old"}

	before := watch.Decide(watch.Input{Service: api, ContentKey: "new", EnvVersion: 1, Deployed: deployed})
	if before.Outcome != watch.Build {
		t.Fatalf("before the build: %+v", before)
	}
	after := watch.Decide(watch.Input{Service: api, ContentKey: "new", EnvVersion: 1, Deployed: deployed, Cached: &watch.Cached{Artifact: "sha256:same"}})
	if after.Outcome != watch.Skip {
		t.Errorf("a rebuild that produced the same artifact should not redeploy: %+v", after)
	}
}

func TestReleaseKeySensitivity(t *testing.T) {
	api := monorepoService(t, "api")
	base := watch.ReleaseKey("sha256:a", api, 1)

	if watch.ReleaseKey("sha256:a", api, 1) != base {
		t.Error("release key is not deterministic")
	}
	if watch.ReleaseKey("sha256:b", api, 1) == base {
		t.Error("a different artifact must change the release key")
	}
	if watch.ReleaseKey("sha256:a", api, 2) == base {
		t.Error("a different env version must change the release key")
	}
	changedRuntime := monorepoService(t, "api", func(s string) string { return strings.Replace(s, "memory: 512Mi", "memory: 1Gi", 1) })
	if watch.ReleaseKey("sha256:a", changedRuntime, 1) == base {
		t.Error("changed runtime config must change the release key")
	}
	changedBuild := monorepoService(t, "api", func(s string) string { return strings.Replace(s, "NODE_ENV: production", "NODE_ENV: staging", 1) })
	if watch.ReleaseKey("sha256:a", changedBuild, 1) != base {
		t.Error("the build section must not affect the release key; the artifact already reflects it")
	}
	if len(base) != 64 {
		t.Errorf("release key = %q", base)
	}
}

func TestAChangeOfInstanceCountIsNotANewReleaseButIsStillDeployed(t *testing.T) {
	const c1, a1 = "content-1", "sha256:aaaa"
	api := monorepoService(t, "api")
	three := monorepoService(t, "api", func(s string) string { return strings.Replace(s, "port: 8000", "port: 8000\n      instances: 3", 1) })
	if watch.ReleaseKey(a1, api, 1) != watch.ReleaseKey(a1, three, 1) {
		t.Fatal("the number of instances is part of the release key, so scaling would restart everything")
	}
	r := watch.ReleaseKey(a1, api, 1)
	in := func(svc *spec.Service, have int) watch.Input {
		return watch.Input{Service: svc, ContentKey: c1, EnvVersion: 1, Cached: &watch.Cached{Artifact: a1},
			Deployed: &watch.Deployed{ReleaseKey: r, ContentKey: c1, Instances: have}}
	}
	if d := watch.Decide(in(three, 1)); d.Outcome != watch.Redeploy || !strings.Contains(d.Reason, "from 1 to 3") {
		t.Fatalf("%+v", d)
	}
	if d := watch.Decide(in(api, 3)); d.Outcome != watch.Redeploy || !strings.Contains(d.Reason, "from 3 to 1") {
		t.Fatalf("%+v", d)
	}
	if d := watch.Decide(in(three, 3)); d.Outcome != watch.Skip {
		t.Fatalf("the same count is nothing to do: %+v", d)
	}
	if d := watch.Decide(in(three, 0)); d.Outcome != watch.Skip {
		t.Fatalf("an unknown count is never a difference: %+v", d)
	}
	web := monorepoService(t, "web")
	if d := watch.Decide(watch.Input{Service: web, ContentKey: c1, EnvVersion: 1, Cached: &watch.Cached{Artifact: a1},
		Deployed: &watch.Deployed{ReleaseKey: watch.ReleaseKey(a1, web, 1), ContentKey: c1, Instances: 1}}); d.Outcome != watch.Skip {
		t.Fatalf("a static site has one copy: %+v", d)
	}
}
