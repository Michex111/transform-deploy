package pipeline_test

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"
	"transform-deploy/control-plane/internal/gitprovider"

	"transform-deploy/control-plane/internal/pipeline"
)

func TestInvalidSpecBlocksTheDeployWithLineNumbers(t *testing.T) {
	h := newHarness(t)
	c0 := h.src.Head()
	h.deployAll(h.resolve(h.push("", c0)))

	bad := strings.Replace(h.src.Git("show", "HEAD:transform.yaml"), "port: 8000", "port: 99999", 1)
	bad = strings.Replace(bad, "type: static", "type: statik", 1)
	c1 := h.commit("break the spec", map[string]string{"transform.yaml": bad})
	p := h.resolve(h.push(c0, c1))

	if p.Status != "failed" || p.Error == nil || !strings.Contains(*p.Error, "transform.yaml has") {
		t.Fatalf("status %s err %v", p.Status, p.Error)
	}
	if len(h.decisions(p)) != 0 {
		t.Fatal("a failed push must not record decisions")
	}
	if h.buildCount("queued") != 0 {
		t.Fatal("a failed push must not queue builds")
	}
	run := h.lastCheck()
	if run.Conclusion != "failure" || !strings.HasPrefix(run.Title, "Deploy blocked") {
		t.Fatalf("%+v", run)
	}
	if len(run.Annotations) < 2 {
		t.Fatalf("%d annotations, want one per problem", len(run.Annotations))
	}
	for _, a := range run.Annotations {
		if a["path"] != "transform.yaml" || a["start_line"].(float64) < 1 {
			t.Fatalf("annotation %v", a)
		}
	}
	// What was deployed is untouched, and the next good push picks up from there.
	c2 := h.commit("fix", map[string]string{"transform.yaml": h.src.Git("show", c0+":transform.yaml"), "services/api/main.go": "package main // fixed\n"})
	p2 := h.resolve(h.push(c1, c2))
	eq(t, h.outcomes(p2), map[string]string{"api/production": "build", "worker/production": "skip", "web/production": "skip"})
}

func TestMissingSpecAndMissingDockerfile(t *testing.T) {
	t.Run("no transform.yaml", func(t *testing.T) {
		h := newHarness(t)
		h.src.Git("rm", "-q", "transform.yaml")
		c := h.src.CommitStaged("remove the spec")
		p := h.resolve(h.push("", c))
		if p.Status != "failed" || !strings.Contains(*p.Error, "was not found at the pushed commit") {
			t.Fatalf("%s %v", p.Status, p.Error)
		}
		if run := h.lastCheck(); run.Conclusion != "failure" {
			t.Fatalf("%+v", run)
		}
	})
	t.Run("a service whose Dockerfile does not exist", func(t *testing.T) {
		h := newHarness(t)
		h.src.Remove("services/worker/Dockerfile")
		c := h.src.Commit("lose the dockerfile")
		p := h.resolve(h.push("", c))
		if p.Status != "failed" {
			t.Fatalf("%s", p.Status)
		}
		run := h.lastCheck()
		if !strings.Contains(run.Summary, "services/worker/Dockerfile") || len(run.Annotations) == 0 {
			t.Fatalf("the problem should name the missing file:\n%s", run.Summary)
		}
	})
	t.Run("a spec that is a symlink", func(t *testing.T) {
		h := newHarness(t)
		h.src.Remove("transform.yaml")
		h.src.Symlink("README.md", "transform.yaml")
		c := h.src.Commit("symlinked spec")
		p := h.resolve(h.push("", c))
		if p.Status != "failed" {
			t.Fatalf("%s", p.Status)
		}
	})
	t.Run("a spec over the size limit", func(t *testing.T) {
		h := newHarness(t)
		c := h.commit("huge", map[string]string{"transform.yaml": "version: 1\n# " + strings.Repeat("x", 300<<10) + "\nservices: {}\n"})
		p := h.resolve(h.push("", c))
		if p.Status != "failed" || !strings.Contains(*p.Error, "larger than") {
			t.Fatalf("%s %v", p.Status, p.Error)
		}
	})
}

func TestPushesThatAreNotDeployed(t *testing.T) {
	h := newHarness(t)
	c0 := h.src.Head()
	cases := []struct {
		name, ref, before, after, msg string
		note                          string
		check                         bool
	}{
		{"tag", "refs/tags/v1", zero, c0, "", "not a branch push", false},
		{"unmapped branch", "refs/heads/feature/x", zero, c0, "", "is not deployed by any environment", false},
		{"deleted branch", "refs/heads/main", c0, zero, "", "was deleted", false},
		{"skip marker", "refs/heads/main", zero, c0, "wip [Skip Deploy] later", "[skip deploy]", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			before := len(h.gh.CheckRuns("acme/shop"))
			p := h.resolve(h.pushTo(tc.ref, tc.before, tc.after, tc.msg))
			if p.Status != "ignored" || p.Note == nil || !strings.Contains(*p.Note, tc.note) {
				t.Fatalf("status %s note %v", p.Status, p.Note)
			}
			if len(h.decisions(p)) != 0 || h.buildCount("") != 0 {
				t.Fatal("an ignored push must not decide or build")
			}
			after := len(h.gh.CheckRuns("acme/shop"))
			if tc.check && after != before+1 {
				t.Fatalf("expected a neutral check run, have %d -> %d", before, after)
			}
			if !tc.check && after != before {
				t.Fatalf("an ignored push to an undeployed ref wrote a check run (it would spam every feature branch)")
			}
			if tc.check && h.lastCheck().Conclusion != "neutral" {
				t.Fatalf("conclusion %q", h.lastCheck().Conclusion)
			}
		})
	}
	t.Run("archived project", func(t *testing.T) {
		_, err := h.st.ArchiveProject(h.ctx, dbArchive(h))
		must(t, err)
		p := h.resolve(h.push("", c0))
		if p.Status != "ignored" || !strings.Contains(*p.Note, "archived") {
			t.Fatalf("%s %v", p.Status, p.Note)
		}
	})
}

func TestStalePushesYieldToNewerOnes(t *testing.T) {
	h := newHarness(t)
	c0 := h.src.Head()
	h.deployAll(h.resolve(h.push("", c0)))

	c1 := h.commit("one", map[string]string{"services/api/main.go": "package main // 1\n"})
	c2 := h.commit("two", map[string]string{"services/api/main.go": "package main // 2\n"})
	p1 := h.push(c0, c1)
	p2 := h.push(c1, c2)

	// Resolved in the unlucky order: the newer first.
	r2 := h.resolve(p2)
	r1 := h.resolve(p1)
	if r2.Status != "resolved" || r1.Status != "ignored" || !strings.Contains(*r1.Note, "superseded") {
		t.Fatalf("newer=%s older=%s %v", r2.Status, r1.Status, r1.Note)
	}
	if h.buildCount("queued") != 1 {
		t.Fatalf("%d queued builds, want only the newest push's", h.buildCount("queued"))
	}
	if h.lastCheck().Conclusion != "neutral" || h.lastCheck().Title != "Superseded" {
		t.Fatalf("%+v", h.lastCheck())
	}
}

func TestRapidPushesCancelTheOlderQueuedBuild(t *testing.T) {
	h := newHarness(t)
	c0 := h.src.Head()
	h.deployAll(h.resolve(h.push("", c0)))

	c1 := h.commit("one", map[string]string{"services/api/main.go": "package main // 1\n"})
	p1 := h.resolve(h.push(c0, c1))
	b1 := h.decisions(p1)["api/production"].BuildID
	c2 := h.commit("two", map[string]string{"services/api/main.go": "package main // 2\n"})
	p2 := h.resolve(h.push(c1, c2))
	b2 := h.decisions(p2)["api/production"].BuildID

	if b1 == b2 {
		t.Fatal("different inputs must not share a build")
	}
	status := func(id any) string {
		var s string
		must(t, h.st.Pool.QueryRow(h.ctx, `select status from builds where id=$1`, id).Scan(&s))
		return s
	}
	if status(b1.UUID) != "canceled" || status(b2.UUID) != "queued" {
		t.Fatalf("older %s, newer %s", status(b1.UUID), status(b2.UUID))
	}
	// A build that has already started is left alone: it finishes and feeds the cache.
	c3 := h.commit("three", map[string]string{"services/api/main.go": "package main // 3\n"})
	_, err := h.st.Pool.Exec(h.ctx, `update builds set status='running', started_at=now() where id=$1`, b2.UUID)
	must(t, err)
	h.resolve(h.push(c2, c3))
	if status(b2.UUID) != "running" {
		t.Fatalf("a running build must not be canceled, is %s", status(b2.UUID))
	}
}

func TestResolvingIsIdempotent(t *testing.T) {
	h := newHarness(t)
	p := h.push("", h.src.Head())
	h.resolve(p)
	builds, jobs := h.buildCount(""), h.jobs.count()

	// A duplicate job after success does nothing.
	h.resolve(p)
	// A retry after a crash mid-way (state rewound) rebuilds nothing new.
	_, err := h.st.Pool.Exec(h.ctx, `update pushes set status='resolving' where id=$1`, p.ID)
	must(t, err)
	again := h.resolve(p)
	if again.Status != "resolved" {
		t.Fatal(again.Status)
	}
	if h.buildCount("") != builds || h.jobs.count() != jobs {
		t.Fatalf("builds %d->%d jobs %d->%d", builds, h.buildCount(""), jobs, h.jobs.count())
	}
	var decisions int
	must(t, h.st.Pool.QueryRow(h.ctx, `select count(*) from decisions`).Scan(&decisions))
	if decisions != 3 {
		t.Fatalf("%d decisions after a retry, want 3", decisions)
	}
	if n := len(h.gh.CheckRuns("acme/shop")); n != 1 {
		t.Fatalf("%d check runs; a retry must update the same one", n)
	}
}

func TestTransientFailuresRetryAndEventuallyGiveUp(t *testing.T) {
	h := newHarness(t)
	p := h.push("", h.src.Head())

	// GitHub is down: the job fails and is retried; the push is not marked failed yet.
	h.gh.FailNext("/app/installations/", http.StatusBadGateway, 1, nil)
	h.gh.ExpireTokens()
	err := h.res.ResolvePush(h.ctx, p.ID, false)
	if err == nil {
		t.Fatal("expected an error to trigger a retry")
	}
	if got, _ := h.st.GetPush(h.ctx, p.ID); got.Status != "resolving" {
		t.Fatalf("status %s after a transient failure", got.Status)
	}
	// The retry succeeds from scratch.
	if err := h.res.ResolvePush(h.ctx, p.ID, false); err != nil {
		t.Fatalf("retry: %v", err)
	}
	if got, _ := h.st.GetPush(h.ctx, p.ID); got.Status != "resolved" {
		t.Fatalf("status %s after the retry", got.Status)
	}

	// On the last attempt a transient failure becomes final, with a clear message.
	p2 := h.push(h.src.Head(), h.commit("x", map[string]string{"README.md": "x\n"}))
	h.gh.FailNext("/repositories/", http.StatusBadGateway, 5, nil)
	if err := h.res.ResolvePush(h.ctx, p2.ID, true); err != nil {
		t.Fatalf("the last attempt must settle, got %v", err)
	}
	got, _ := h.st.GetPush(h.ctx, p2.ID)
	if got.Status != "failed" || !strings.Contains(*got.Error, "after several attempts") {
		t.Fatalf("%s %v", got.Status, got.Error)
	}
}

func TestRateLimitsSnoozeInsteadOfFailing(t *testing.T) {
	h := newHarness(t)
	p := h.push("", h.src.Head())
	h.gh.FailNext("/repositories/", http.StatusTooManyRequests, 1, http.Header{"Retry-After": {"42"}})
	err := h.res.ResolvePush(h.ctx, p.ID, true) // even on the last attempt: a snooze is not an attempt
	var sn *pipeline.SnoozeError
	if !errors.As(err, &sn) || sn.After != 42*time.Second {
		t.Fatalf("want a 42s snooze, got %v", err)
	}
	if got, _ := h.st.GetPush(h.ctx, p.ID); got.Status == "failed" {
		t.Fatal("a rate limit must not fail the push")
	}
}

func TestRemovedInstallationFailsThePushPermanently(t *testing.T) {
	h := newHarness(t)
	p := h.push("", h.src.Head())
	h.gh.Delete(h.inst)
	h.gh.ExpireTokens()
	out := h.resolve(p) // returns nil: nothing a retry could fix
	if out.Status != "failed" || !strings.Contains(*out.Error, "installation") {
		t.Fatalf("%s %v", out.Status, out.Error)
	}
	if h.buildCount("") != 0 {
		t.Fatal("built without an installation")
	}
}

func TestAMissingCommitIsPermanent(t *testing.T) {
	h := newHarness(t)
	p := h.push("", h.src.Head())
	// GitHub no longer has the pushed commit (force-pushed away before we looked).
	_, err := h.st.Pool.Exec(h.ctx, `update pushes set after_sha=$2 where id=$1`, p.ID, strings.Repeat("d", 40))
	must(t, err)
	out := h.resolve(p)
	if out.Status != "failed" || !strings.Contains(*out.Error, "force-pushed away") {
		t.Fatalf("%s %v", out.Status, out.Error)
	}
}

func TestGitAccessUsesTheInstallationTokenAndNeverLeaksIt(t *testing.T) {
	h := newHarness(t)
	h.resolve(h.push("", h.src.Head()))

	basic := 0
	for _, r := range h.gh.Requests() {
		if r.Auth == "basic" {
			basic++
		}
	}
	if basic == 0 {
		t.Fatal("git never authenticated with the installation token")
	}
	logs := h.logs.String()
	for _, r := range []string{"ghs_", "x-access-token", "BEGIN RSA PRIVATE KEY", "Bearer "} {
		if strings.Contains(logs, r) {
			t.Errorf("logs contain %q", r)
		}
	}
	// The mirror's config on disk must not hold the token either.
	out, err := execGit(t, h, "config", "--list")
	must(t, err)
	if strings.Contains(out, "ghs_") {
		t.Fatalf("the mirror's git config holds a token:\n%s", out)
	}
}

func TestHostileFileNamesCannotBreakTheCheckRun(t *testing.T) {
	h := newHarness(t)
	c0 := h.src.Head()
	h.deployAll(h.resolve(h.push("", c0)))
	files := map[string]string{
		"services/api/evil | name.go":                 "x\n",
		"services/api/`tick`.go":                      "x\n",
		"services/api/<script>alert(1)</script>.go":   "x\n",
		"services/api/[link](http://evil.example).go": "x\n",
	}
	c1 := h.commit("hostile names", files)
	h.resolve(h.push(c0, c1))
	run := h.lastCheck()
	if strings.Contains(run.Summary, "<script>") || strings.Contains(run.Summary, "<script") {
		t.Fatalf("raw HTML in the summary:\n%s", run.Summary)
	}
	for _, line := range strings.Split(run.Summary, "\n") {
		if strings.HasPrefix(line, "| `api`") && strings.Count(line, "|")-strings.Count(line, "&#124;") != 5 {
			t.Fatalf("a file name broke the table: %q", line)
		}
	}
}

// A newer push that starts resolving while an older one is mid-flight (after the
// older one's first staleness check) must still win: the decision transaction
// re-checks under the branch lock.
func TestAPushOvertakenMidFlightWritesNothing(t *testing.T) {
	h := newHarness(t)
	c0 := h.src.Head()
	h.deployAll(h.resolve(h.push("", c0)))
	builds := h.buildCount("")

	c1 := h.commit("one", map[string]string{"services/api/main.go": "package main // 1\n"})
	c2 := h.commit("two", map[string]string{"services/api/main.go": "package main // 2\n"})
	older := h.push(c0, c1)
	newer := h.push(c1, c2)

	once := false
	h.res.Provider = overtake{Provider: h.res.Provider, hook: func() {
		if once {
			return
		}
		once = true
		_, err := h.st.Pool.Exec(h.ctx, `update pushes set status='resolving' where id=$1`, newer.ID)
		must(t, err)
	}}
	out := h.resolve(older)
	if out.Status != "ignored" || out.Note == nil || !strings.Contains(*out.Note, "superseded") {
		t.Fatalf("%s %v", out.Status, out.Note)
	}
	if len(h.decisions(older)) != 0 || h.buildCount("") != builds {
		t.Fatal("an overtaken push wrote decisions or builds")
	}
}

type overtake struct {
	gitprovider.Provider
	hook func()
}

func (o overtake) InstallationToken(ctx context.Context, id int64, scope gitprovider.Scope) (gitprovider.Token, error) {
	o.hook()
	return o.Provider.InstallationToken(ctx, id, scope)
}
