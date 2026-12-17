package pipeline_test

import (
	"encoding/json"
	"strings"
	"testing"

	"transform-deploy/control-plane/internal/store/db"
)

// matchedFiles decodes a decision's explanation.
func matchedFiles(t *testing.T, d db.ListDecisionsForPushesRow) (paths []string, patterns map[string]string, raw map[string]any) {
	t.Helper()
	patterns = map[string]string{}
	var m struct {
		Files []struct {
			Path, Pattern string
		}
	}
	if err := json.Unmarshal(d.MatchedFiles, &m); err != nil {
		t.Fatal(err)
	}
	for _, f := range m.Files {
		paths = append(paths, f.Path)
		patterns[f.Path] = f.Pattern
	}
	_ = json.Unmarshal(d.MatchedFiles, &raw)
	return
}

func TestFirstPushBuildsEverything(t *testing.T) {
	h := newHarness(t)
	head := h.src.Head()
	p := h.resolve(h.push("", head))

	if p.Status != "resolved" {
		t.Fatalf("status %s (%v)", p.Status, p.Error)
	}
	eq(t, h.outcomes(p), map[string]string{"api/production": "build", "worker/production": "build", "web/production": "build"})
	if h.buildCount("queued") != 3 || h.jobs.count() != 3 {
		t.Fatalf("builds queued=%d jobs=%d, want 3 and 3", h.buildCount("queued"), h.jobs.count())
	}
	for k, d := range h.decisions(p) {
		if !d.BuildID.Valid || d.ContentKey == nil || len(*d.ContentKey) != 64 {
			t.Errorf("%s: build=%v key=%v", k, d.BuildID, d.ContentKey)
		}
		if d.Reason != "first deploy of this service" {
			t.Errorf("%s: reason %q", k, d.Reason)
		}
		// The resolved specs travel with the decision so later steps never re-read the repository.
		if len(d.BuildSpec) == 0 || len(d.RuntimeSpec) == 0 {
			t.Errorf("%s: specs not stored", k)
		}
	}
	// What each build needs is on the build row too.
	var bs string
	must(t, h.st.Pool.QueryRow(h.ctx, `select build_spec::text from builds b join services s on s.id=b.service_id where s.name='api'`).Scan(&bs))
	if !strings.Contains(bs, "services/api/Dockerfile") {
		t.Fatalf("build spec: %s", bs)
	}

	run := h.lastCheck()
	if run.Name != "transform" || run.Status != "completed" || run.Conclusion != "success" || run.HeadSHA != head {
		t.Fatalf("%+v", run)
	}
	if run.Title != "3 to build" || run.Updates != 1 {
		t.Fatalf("title %q updates %d (the in-progress run is updated, not duplicated)", run.Title, run.Updates)
	}
	if n := len(h.gh.CheckRuns("acme/shop")); n != 1 {
		t.Fatalf("%d check runs, want 1", n)
	}
	for _, want := range []string{"`api`", "`worker`", "`web`", "**Build**"} {
		if !strings.Contains(run.Summary, want) {
			t.Errorf("summary lacks %s:\n%s", want, run.Summary)
		}
	}
}

// The scripted history from the plan's verification section, at decision level.
func TestWatchedFolderScenarios(t *testing.T) {
	h := newHarness(t)
	c0 := h.src.Head()
	p0 := h.resolve(h.push("", c0))
	h.deployAll(p0)
	prev := c0
	builds := h.buildCount("")

	step := func(name, msg string, files map[string]string, want map[string]string) db.Push {
		t.Helper()
		c := h.commit(msg, files)
		p := h.resolve(h.push(prev, c))
		got := h.outcomes(p)
		if len(got) == 0 || p.Status != "resolved" {
			t.Fatalf("%s: status %s err %v", name, p.Status, p.Error)
		}
		eq(t, got, want)
		prev = c
		return p
	}
	skipAll := map[string]string{"api/production": "skip", "worker/production": "skip", "web/production": "skip"}
	with := func(over map[string]string) map[string]string {
		m := map[string]string{}
		for k, v := range skipAll {
			m[k] = v
		}
		for k, v := range over {
			m[k] = v
		}
		return m
	}

	t.Run("a README edit builds nothing", func(t *testing.T) {
		step("readme", "docs", map[string]string{"README.md": "# changed\n"}, skipAll)
		if h.buildCount("") != builds {
			t.Fatal("a build was created")
		}
		run := h.lastCheck()
		if run.Title != "3 unchanged" || run.Conclusion != "success" {
			t.Fatalf("%q %q", run.Title, run.Conclusion)
		}
	})

	t.Run("services/api builds only api, and says why", func(t *testing.T) {
		p := step("api", "api change", map[string]string{"services/api/main.go": "package main // v2\n"},
			with(map[string]string{"api/production": "build"}))
		d := h.decisions(p)["api/production"]
		paths, patterns, raw := matchedFiles(t, d)
		if len(paths) != 1 || paths[0] != "services/api/main.go" || patterns["services/api/main.go"] != "services/api/**" {
			t.Fatalf("explanation: %v %v", paths, patterns)
		}
		if raw["total"].(float64) != 1 || raw["base_missing"].(bool) {
			t.Fatalf("%v", raw)
		}
		if d.Reason != "watched files changed" {
			t.Fatalf("reason %q", d.Reason)
		}
		if d.BaseSha == nil || *d.BaseSha != c0 {
			t.Fatalf("explained against %v, want the deployed commit %s", d.BaseSha, c0)
		}
		if got := h.lastCheck().Summary; !strings.Contains(got, "services/api/main.go") {
			t.Fatalf("check run does not name the file:\n%s", got)
		}
		builds++
		h.deployAll(p) // api now runs the new code
	})

	t.Run("packages/shared builds api and worker but not web", func(t *testing.T) {
		p := step("shared", "shared change", map[string]string{"packages/shared/lib.ts": "export const v = 2\n"},
			with(map[string]string{"api/production": "build", "worker/production": "build"}))
		builds += 2
		h.deployAll(p)
	})

	t.Run("a markdown file under a watched path is excluded where the spec says so", func(t *testing.T) {
		// api excludes **/*.md; docs/ and api's own README are not inputs of anything.
		step("md", "api docs", map[string]string{"services/api/README.md": "more docs\n", "docs/guide.md": "guide v2\n"}, skipAll)
		// worker watches packages/shared/** with no exclusion, so a README there does build it.
		p := step("shared-md", "shared docs", map[string]string{"packages/shared/README.md": "more\n"}, with(map[string]string{"worker/production": "build"}))
		builds++
		h.deployAll(p)
	})

	t.Run("a file nobody watches builds nothing", func(t *testing.T) {
		step("ci", "ci", map[string]string{".github/workflows/ci.yml": "name: ci2\n"}, skipAll)
	})

	t.Run("the static site builds on its own folder", func(t *testing.T) {
		p := step("web", "web", map[string]string{"apps/web/src/index.html": "<h1>v2</h1>\n"}, with(map[string]string{"web/production": "build"}))
		builds++
		h.deployAll(p)
	})

	t.Run("a genuine revert redeploys cached builds without building", func(t *testing.T) {
		before := h.buildCount("")
		// Put every watched input back to a state that was built: api to the state
		// after its own change, shared back to the original (worker's first build).
		p := step("revert", "revert shared", map[string]string{
			"services/api/main.go":      "package main // v2\n",
			"packages/shared/lib.ts":    "export {}\n",
			"packages/shared/README.md": "shared\n",
		}, with(map[string]string{"api/production": "redeploy", "worker/production": "redeploy"}))
		if h.buildCount("") != before {
			t.Fatalf("a revert built again: %d -> %d", before, h.buildCount(""))
		}
		for _, svc := range []string{"api", "worker"} {
			d := h.decisions(p)[svc+"/production"]
			if !d.BuildID.Valid || !strings.Contains(d.Reason, "built before") {
				t.Fatalf("%s: reason %q build %v", svc, d.Reason, d.BuildID)
			}
		}
		h.deployAll(p)
	})

	t.Run("a runtime-only edit redeploys without rebuilding", func(t *testing.T) {
		before := h.buildCount("")
		yaml := strings.Replace(h.src.Git("show", "HEAD:transform.yaml"), "health: { http: /healthz, timeout: 60s }", "health: { http: /ready, timeout: 60s }", 1)
		p := step("runtime", "health path", map[string]string{"transform.yaml": yaml}, with(map[string]string{"api/production": "redeploy"}))
		if h.buildCount("") != before {
			t.Fatal("a runtime-only change must not build")
		}
		d := h.decisions(p)["api/production"]
		if !strings.Contains(d.Reason, "runtime configuration or environment changed") || d.ReleaseKey == nil {
			t.Fatalf("reason %q release %v", d.Reason, d.ReleaseKey)
		}
		h.deployAll(p)
	})

	t.Run("a build-affecting edit rebuilds only that service", func(t *testing.T) {
		yaml := strings.Replace(h.src.Git("show", "HEAD:transform.yaml"), "NODE_ENV: production", "NODE_ENV: staging", 1)
		p := step("buildspec", "build arg", map[string]string{"transform.yaml": yaml}, with(map[string]string{"api/production": "build"}))
		_, _, raw := matchedFiles(t, h.decisions(p)["api/production"])
		if raw["spec_changed"] != true {
			t.Fatalf("the explanation should say the spec changed: %v", raw)
		}
	})

	t.Run("reverting an undeployed change leaves nothing to do and retires its build", func(t *testing.T) {
		// The previous step queued a build that was never deployed. Rolling the file
		// back returns api to exactly what is running, so there is nothing to do and
		// that queued build is obsolete.
		if h.buildCount("queued") == 0 {
			t.Fatal("expected the build-arg change to have left a queued build")
		}
		yaml := strings.Replace(h.src.Git("show", "HEAD:transform.yaml"), "NODE_ENV: staging", "NODE_ENV: production", 1)
		step("revert-arg", "revert build arg", map[string]string{"transform.yaml": yaml}, skipAll)
		if got := h.buildCount("canceled"); got != 1 {
			t.Fatalf("%d canceled builds, want the obsolete one", got)
		}
		if got := h.buildCount("queued"); got != 0 {
			t.Fatalf("%d builds still queued", got)
		}
	})
}

func TestForcePushedBaseOnlyAffectsTheExplanation(t *testing.T) {
	h := newHarness(t)
	c0 := h.src.Head()
	p0 := h.resolve(h.push("", c0))
	h.deployAll(p0)
	// The deployed commit disappears from GitHub's side (force push).
	if _, err := h.st.Pool.Exec(h.ctx, `update service_envs set last_deployed_sha = $1`, strings.Repeat("e", 40)); err != nil {
		t.Fatal(err)
	}
	c1 := h.commit("api", map[string]string{"services/api/main.go": "package main // v2\n"})
	p := h.resolve(h.push(c0, c1))
	eq(t, h.outcomes(p), map[string]string{"api/production": "build", "worker/production": "skip", "web/production": "skip"})
	_, _, raw := matchedFiles(t, h.decisions(p)["api/production"])
	if raw["base_missing"] != true {
		t.Fatalf("the explanation should admit the base is gone: %v", raw)
	}
}

func TestPushesToUnchangedTreesShareOneBuild(t *testing.T) {
	// A failed deploy leaves the old release running; the next push (which does not
	// touch api) must find api still needing the same build, not make another.
	h := newHarness(t)
	c0 := h.src.Head()
	p0 := h.resolve(h.push("", c0))
	h.deployAll(p0)

	c1 := h.commit("api", map[string]string{"services/api/main.go": "package main // v2\n"})
	p1 := h.resolve(h.push(c0, c1))
	b1 := h.decisions(p1)["api/production"].BuildID
	// ...the build or deploy fails, nothing is deployed. Then a docs-only push arrives:
	c2 := h.commit("docs", map[string]string{"README.md": "# x\n"})
	p2 := h.resolve(h.push(c1, c2))
	d2 := h.decisions(p2)["api/production"]
	if d2.Outcome != "build" || d2.BuildID != b1 {
		t.Fatalf("second push: %s build %v, want the same build %v", d2.Outcome, d2.BuildID, b1)
	}
	if h.buildCount("queued") != 1 || h.jobs.count() != 4 {
		t.Fatalf("queued builds %d, jobs enqueued %d; want 1 and 4 (3 initial + 1)", h.buildCount("queued"), h.jobs.count())
	}
}

func TestEnvironmentsAreIndependent(t *testing.T) {
	h := newHarness(t)
	c0 := h.src.Head()
	p0 := h.resolve(h.push("", c0))
	h.deployAll(p0)

	// A staging environment follows the staging branch.
	_, err := h.st.CreateEnvironment(h.ctx, db.CreateEnvironmentParams{OrgID: h.org.ID, ProjectID: h.proj.ID, Name: "staging", Branch: "staging"})
	must(t, err)
	h.src.Git("checkout", "-q", "-b", "staging")
	c1 := h.commit("staging api", map[string]string{"services/api/main.go": "package main // staging\n"})
	p1 := h.resolve(h.pushTo("refs/heads/staging", zero, c1, ""))
	// api changed; worker and web have the same inputs production already built, so
	// staging reuses those builds instead of building them again.
	eq(t, h.outcomes(p1), map[string]string{"api/staging": "build", "worker/staging": "redeploy", "web/staging": "redeploy"})
	if reason := h.decisions(p1)["worker/staging"].Reason; !strings.Contains(reason, "first deploy; reusing an existing build") {
		t.Fatalf("reason %q", reason)
	}

	// Production's state was not touched by the staging push.
	var key *string
	must(t, h.st.Pool.QueryRow(h.ctx, `
		select deployed_content_key from service_envs se join environments e on e.id=se.environment_id
		join services s on s.id=se.service_id where e.name='production' and s.name='api'`).Scan(&key))
	if key == nil {
		t.Fatal("production lost its deployed state")
	}
	// And a push to main afterwards compares against production, not staging.
	h.src.Git("checkout", "-q", "main")
	c2 := h.commit("main docs", map[string]string{"README.md": "# main\n"})
	p2 := h.resolve(h.push(c0, c2))
	eq(t, h.outcomes(p2), map[string]string{"api/production": "skip", "worker/production": "skip", "web/production": "skip"})
}

func TestServicesJoinAndLeaveTheSpec(t *testing.T) {
	h := newHarness(t)
	c0 := h.src.Head()
	p0 := h.resolve(h.push("", c0))
	h.deployAll(p0)

	// Add a service.
	yaml := h.src.Git("show", "HEAD:transform.yaml") + `
  jobs:
    type: container
    watch: [services/jobs/**]
    build:
      dockerfile: services/jobs/Dockerfile
    run:
      port: 7000
      health: { tcp: true }
`
	c1 := h.commit("add jobs", map[string]string{"transform.yaml": yaml, "services/jobs/Dockerfile": "FROM scratch\n", "services/jobs/main.go": "package main\n"})
	p1 := h.resolve(h.push(c0, c1))
	if p1.Status != "resolved" {
		t.Fatalf("status %s: %v; check run:\n%s", p1.Status, *p1.Error, h.lastCheck().Summary)
	}
	eq(t, h.outcomes(p1), map[string]string{"api/production": "skip", "worker/production": "skip", "web/production": "skip", "jobs/production": "build"})

	// Remove it: the service is kept but orphaned, and nothing else is disturbed.
	c2 := h.commit("remove jobs", map[string]string{"transform.yaml": h.src.Git("show", c0+":transform.yaml")})
	p2 := h.resolve(h.push(c1, c2))
	eq(t, h.outcomes(p2), map[string]string{"api/production": "skip", "worker/production": "skip", "web/production": "skip"})
	if got := h.service("jobs").Status; got != "orphaned" {
		t.Fatalf("jobs is %s, want orphaned", got)
	}
	if got := h.service("api").Status; got != "active" {
		t.Fatalf("api is %s", got)
	}

	// Bring it back: it is active again.
	c3 := h.commit("jobs again", map[string]string{"transform.yaml": yaml})
	h.resolve(h.push(c2, c3))
	if got := h.service("jobs").Status; got != "active" {
		t.Fatalf("jobs is %s after returning", got)
	}
}

func TestOrphaningOnlyHappensOnTheDefaultBranch(t *testing.T) {
	h := newHarness(t)
	h.resolve(h.push("", h.src.Head()))
	_, err := h.st.CreateEnvironment(h.ctx, db.CreateEnvironmentParams{OrgID: h.org.ID, ProjectID: h.proj.ID, Name: "staging", Branch: "staging"})
	must(t, err)
	// A staging branch whose spec lacks worker must not retire production's worker.
	h.src.Git("checkout", "-q", "-b", "staging")
	yaml := h.src.Git("show", "HEAD:transform.yaml")
	a, b := strings.Index(yaml, "  worker:"), strings.Index(yaml, "  web:")
	c1 := h.commit("staging without worker", map[string]string{"transform.yaml": yaml[:a] + yaml[b:]})
	p := h.resolve(h.pushTo("refs/heads/staging", zero, c1, ""))
	eq(t, h.outcomes(p), map[string]string{"api/staging": "build", "web/staging": "build"})
	if got := h.service("worker").Status; got != "active" {
		t.Fatalf("worker is %s: a feature branch must not orphan production services", got)
	}
}
