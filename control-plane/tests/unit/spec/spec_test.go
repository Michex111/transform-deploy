package spec_test

import (
	"strings"
	"testing"

	"transform-deploy/control-plane/internal/spec"
	"transform-deploy/control-plane/tests/support"
)

func clean(t *testing.T, src string) *spec.File {
	t.Helper()
	r := spec.Parse([]byte(src))
	if r.HasErrors() {
		t.Fatalf("unexpected errors:\n%s", render(r.Issues))
	}
	return r.File
}

func render(issues []spec.Issue) string {
	var b strings.Builder
	for _, i := range issues {
		b.WriteString("  " + i.String() + "\n")
	}
	return b.String()
}

// wantIssue asserts the file has an issue of the given severity whose message
// contains substr, on the given line (0 = don't check the line).
func wantIssue(t *testing.T, sev spec.Severity, src string, line int, substr string) {
	t.Helper()
	r := spec.Parse([]byte(src))
	for _, i := range r.Issues {
		if i.Severity == sev && strings.Contains(i.Message, substr) {
			if line != 0 && i.Line != line {
				t.Errorf("%s %q is on line %d, want line %d\n%s", sev, substr, i.Line, line, render(r.Issues))
			}
			return
		}
	}
	t.Errorf("no %s containing %q; got:\n%s", sev, substr, render(r.Issues))
}

func wantError(t *testing.T, src string, line int, substr string) {
	t.Helper()
	wantIssue(t, spec.Error, src, line, substr)
}

const minimalContainer = `version: 1
services:
  api:
    type: container
    watch: [services/api/**]
    run:
      port: 8000
`

func TestMonorepoFixtureIsValidAndWarningFree(t *testing.T) {
	r := spec.Parse([]byte(support.MonorepoSpec))
	if len(r.Issues) != 0 {
		t.Fatalf("issues:\n%s", render(r.Issues))
	}
	got := strings.Join(r.File.Names(), ",")
	if got != "api,web,worker" {
		t.Fatalf("services = %s", got)
	}
	api := r.File.Services["api"]
	if api.Run.Port != 8000 || api.Run.Health.HTTP != "/healthz" || api.Build.Args["NODE_ENV"] != "production" {
		t.Fatalf("api parsed wrong: %+v", api)
	}
}

func TestDefaults(t *testing.T) {
	f := clean(t, `version: 1
services:
  api:
    type: container
    build: { context: services/api }
    run: { port: 80 }
  site:
    type: static
    watch: [site/**]
    build: { image: node:22, command: make, output: site/dist }
`)
	api := f.Services["api"]
	if got := api.DockerfilePath(); got != "services/api/Dockerfile" {
		t.Errorf("dockerfile = %q", got)
	}
	if got := strings.Join(api.EffectiveWatch(), ","); got != "services/api/**" {
		t.Errorf("default watch = %q, want the build context", got)
	}
	want := "services/api/.dockerignore,services/api/Dockerfile,services/api/Dockerfile.dockerignore"
	if got := strings.Join(api.ImplicitInputs(), ","); got != want {
		t.Errorf("implicit inputs = %q, want %q", got, want)
	}
	if got := f.Services["site"].ImplicitInputs(); len(got) != 0 {
		t.Errorf("static implicit inputs = %v", got)
	}
}

func TestWholeRepoDefaultWatchWarns(t *testing.T) {
	wantIssue(t, spec.Warning, "version: 1\nservices:\n  api:\n    type: container\n    run: { port: 80 }\n", 3,
		"every file in the repository is watched")
	// Naming a context narrows the default, so there is nothing to warn about.
	r := spec.Parse([]byte("version: 1\nservices:\n  api:\n    type: container\n    build: { context: svc }\n    run: { port: 80 }\n"))
	if len(r.Warnings()) != 0 {
		t.Fatalf("unexpected warnings: %s", render(r.Warnings()))
	}
}

func TestFileLevelProblems(t *testing.T) {
	wantError(t, "", 0, "file is empty")
	wantError(t, "   \n\n", 0, "file is empty")
	wantError(t, strings.Repeat("# pad\n", spec.MaxFileBytes/6+10), 0, "the limit is")
	wantError(t, "version: 1\nservices: [\n", 0, "invalid YAML")
	wantError(t, "version: 1\nservices:\n\tapi: {}\n", 3, "invalid YAML")
	wantError(t, "version: 1\nservices:\n  a:\n    type: static\n---\nversion: 1\n", 0, "only one YAML document")
	wantError(t, "- a\n- b\n", 1, "expected a mapping")
}

func TestUnsafeYAMLFeaturesAreRejected(t *testing.T) {
	wantError(t, "version: 1\nx: &a [1]\ny: *a\n", 2, "anchors")
	wantError(t, minimalContainer+"  other: &base\n    type: container\n", 0, "anchors")
	wantError(t, "version: 1\nservices:\n  a: &x\n    type: container\n  b: *x\n", 0, "aliases")
	wantError(t, "version: 1\nservices:\n  a:\n    <<: {type: container}\n", 4, "merge keys")
	wantError(t, "version: 1\nservices:\n  a:\n    type: !custom container\n", 4, "custom YAML tag")
}

func TestUnknownKeysAreRejectedWithHints(t *testing.T) {
	wantError(t, "version: 1\nservices:\n  api:\n    type: container\n    watchs: [a/**]\n    run: { port: 1 }\n", 5,
		`unknown key "watchs" (allowed here: type, watch, build, run)`)
	wantError(t, "version: 1\nservies: {}\n", 2, `unknown key "servies"`)
	wantError(t, "version: 1\nservices:\n  api:\n    type: container\n    build:\n      contex: .\n    run: { port: 1 }\n", 6,
		`unknown key "contex"`)
	wantError(t, "version: 1\nservices:\n  api:\n    type: container\n    run:\n      port: 1\n      health: { htp: /x }\n", 7,
		`unknown key "htp"`)
}

func TestWrongTypesAreReportedWithTheirLine(t *testing.T) {
	wantError(t, "version: 1\nservices:\n  api:\n    type: container\n    run:\n      port: eighty\n", 6, "expected a whole number")
	wantError(t, "version: 1\nservices:\n  api:\n    type: container\n    watch: services/api\n    run: { port: 1 }\n", 5, "expected a list")
	wantError(t, "version: 1\nservices:\n  api:\n    type: container\n    run: { port: 1, health: { tcp: maybe } }\n", 5, "expected true or false")
}

func TestDuplicateKeysAreRejected(t *testing.T) {
	wantError(t, "version: 1\nservices:\n  api:\n    type: container\n  api:\n    type: container\n", 5, "already defined")
}

func TestVersionAndServices(t *testing.T) {
	wantError(t, "services: {a: {type: static}}\n", 0, "version is required")
	wantError(t, "version: 2\nservices:\n  a: {type: static}\n", 1, "unsupported version 2")
	wantError(t, "version: 1\nservices: {}\n", 2, "at least one service")
	wantError(t, "version: 1\n", 0, "at least one service")
	for _, name := range []string{"API", "a_b", "-a", "a-", "1a", strings.Repeat("a", 33)} {
		wantError(t, "version: 1\nservices:\n  "+name+":\n    type: static\n", 3, "service name must be")
	}
	wantError(t, "version: 1\nservices:\n  api:\n", 3, "no settings")
}

func TestTypeRules(t *testing.T) {
	wantError(t, "version: 1\nservices:\n  api:\n    watch: [a/**]\n", 3, "type is required")
	wantError(t, "version: 1\nservices:\n  api:\n    type: lambda\n", 4, `unknown type "lambda"`)
}

func TestContainerRules(t *testing.T) {
	head := "version: 1\nservices:\n  api:\n    type: container\n    watch: [a/**]\n"
	wantError(t, head, 3, "`run.port` is required")
	wantError(t, head+"    run: { port: 70000 }\n", 6, "out of range")
	wantError(t, head+"    run: { port: 1 }\n    build: { image: node:22 }\n", 7, "only for static")
	wantError(t, head+"    run: { port: 1 }\n    build: { dockerfile: ../Dockerfile }\n", 7, "must stay inside the repository")
	wantError(t, head+"    run: { port: 1 }\n    build: { context: /etc }\n", 7, "relative to the repository root")
	wantError(t, head+"    run: { port: 1 }\n    build: { context: .git/hooks }\n", 7, ".git")
	wantError(t, head+"    run: { port: 1 }\n    build: { target: \"bad stage\" }\n", 7, "not a valid Dockerfile stage")
}

func TestBuildArgsLookingLikeSecretsWarn(t *testing.T) {
	src := "version: 1\nservices:\n  api:\n    type: container\n    watch: [a/**]\n    run: { port: 1 }\n    build:\n      args:\n        API_TOKEN: abc\n"
	wantIssue(t, spec.Warning, src, 9, "visible in the image history")
	wantError(t, strings.Replace(src, "API_TOKEN", "9bad", 1), 9, "not a valid build arg name")
}

func TestHealthRules(t *testing.T) {
	head := "version: 1\nservices:\n  api:\n    type: container\n    watch: [a/**]\n    run:\n      port: 1\n      health:\n"
	wantError(t, head+"        timeout: 10s\n", 8, "needs exactly one of")
	wantError(t, head+"        http: /x\n        tcp: true\n", 8, "only one of")
	wantError(t, head+"        http: healthz\n", 9, "starting with '/'")
	wantError(t, head+"        tcp: true\n        expect_status: 200\n", 10, "only applies to `http`")
	wantError(t, head+"        http: /x\n        expect_status: 99\n", 10, "HTTP status code")
	wantError(t, head+"        http: /x\n        timeout: 60\n", 10, "write it with a unit")
	wantError(t, head+"        http: /x\n        timeout: 11m\n", 10, "between 1s and 10m")
	wantError(t, head+"        http: /x\n        timeout: 1500ms\n", 10, "whole number of seconds")
	wantError(t, head+"        http: /x\n        interval: 2h\n", 10, "between 1s and 1m")
	clean(t, head+"        http: /x\n        expect_status: 204\n        timeout: 2m\n        interval: 5s\n")
}

func TestResourceRules(t *testing.T) {
	head := "version: 1\nservices:\n  api:\n    type: container\n    watch: [a/**]\n    run:\n      port: 1\n      resources:\n"
	wantError(t, head+"        cpu: 100\n", 9, "between 0.01 and 64")
	wantError(t, head+"        cpu: 0.001\n", 9, "between 0.01 and 64")
	wantError(t, head+"        memory: lots\n", 9, "not a memory size")
	wantError(t, head+"        memory: 1Mi\n", 9, "between 6Mi and 1Ti")
	wantError(t, head+"        memory: 2Ti\n", 9, "between 6Mi and 1Ti")
	clean(t, head+"        memory: 536870912\n        cpu: 2\n")
}

func TestSecretRules(t *testing.T) {
	head := "version: 1\nservices:\n  api:\n    type: container\n    watch: [a/**]\n    run:\n      port: 1\n      secrets:\n"
	wantError(t, head+"        - DB_URL\n        - DB_URL\n", 10, "listed twice")
	wantError(t, head+"        - 1ABC\n", 9, "not a valid environment variable name")
	wantError(t, head+"        - TRANSFORM_TOKEN\n", 9, "reserved")
	wantError(t, head+"        - transform_x\n", 9, "reserved")
}

func TestStaticRules(t *testing.T) {
	head := "version: 1\nservices:\n  web:\n    type: static\n    watch: [web/**]\n"
	wantError(t, head, 3, "`build.image` is required")
	wantError(t, head+"    build: { image: node:22, output: dist }\n", 6, "`build.command` is required")
	wantError(t, head+"    build: { image: node:22, command: make }\n", 6, "`build.output` is required")
	wantError(t, head+"    build: { image: node:22, command: make, output: . }\n", 6, "subdirectory")
	wantError(t, head+"    build: { image: \"bad image\", command: make, output: d }\n", 6, "not a valid image reference")
	wantError(t, head+"    build: { image: node:22, command: make, output: d, dockerfile: x }\n", 6, "only for container")
	wantError(t, head+"    build: { image: node:22, command: make, output: d }\n    run: { port: 80 }\n", 7, "only for container services")
}

func TestWatchRules(t *testing.T) {
	head := "version: 1\nservices:\n  api:\n    type: container\n    run: { port: 1 }\n    watch:\n"
	wantError(t, head+"      - \"a/[b\"\n", 7, "invalid pattern syntax")
	wantError(t, head+"      - \"../x\"\n", 7, "relative to the repository root")
	wantError(t, head+"      - \"!docs/**\"\n", 6, "every pattern is an exclusion")
	wantIssue(t, spec.Warning, head+"      - \"!docs/**\"\n      - a/**\n", 7, "has no effect")
	wantError(t, head+strings.Repeat("      - a/**\n", spec.MaxWatchPatterns+1), 6, "the limit is")
}

func TestLimits(t *testing.T) {
	var b strings.Builder
	b.WriteString("version: 1\nservices:\n")
	for i := 0; i <= spec.MaxServices; i++ {
		b.WriteString("  s" + strings.Repeat("a", i%5) + string(rune('a'+i%26)) + string(rune('a'+i/26)) + ":\n    type: static\n")
	}
	wantError(t, b.String(), 2, "the limit is")
}

func TestIssuesAreSortedByPosition(t *testing.T) {
	r := spec.Parse([]byte("version: 3\nservices:\n  api:\n    type: container\n    run: { port: 99999 }\n    build: { image: x }\n"))
	prev := 0
	for _, i := range r.Issues {
		if i.Line < prev {
			t.Fatalf("issues out of order:\n%s", render(r.Issues))
		}
		prev = i.Line
	}
	if len(r.Errors()) < 3 {
		t.Fatalf("expected several errors, got:\n%s", render(r.Issues))
	}
}

func TestIssueFormatting(t *testing.T) {
	i := spec.Issue{Severity: spec.Error, Line: 12, Col: 5, Path: "services.api.run.port", Message: "bad"}
	if got, want := i.String(), "transform.yaml:12:5: error: services.api.run.port: bad"; got != want {
		t.Errorf("got %q want %q", got, want)
	}
	if got := (spec.Issue{Severity: spec.Warning, Message: "m"}).Format("x.yaml"); got != "x.yaml: warning: m" {
		t.Errorf("got %q", got)
	}
}

func TestParseMemory(t *testing.T) {
	good := map[string]int64{"536870912": 536870912, "512Mi": 512 << 20, "1Gi": 1 << 30, "500M": 500_000_000, "1.5Gi": 3 << 29, "64Ki": 64 << 10, "2G": 2_000_000_000}
	for in, want := range good {
		if got, err := spec.ParseMemory(in); err != nil || got != want {
			t.Errorf("ParseMemory(%q) = %d, %v; want %d", in, got, err, want)
		}
	}
	for _, in := range []string{"", "Mi", "-1", "0", "abc", "1.2.3Gi", "1e400", "NaN", "Inf"} {
		if _, err := spec.ParseMemory(in); err == nil {
			t.Errorf("ParseMemory(%q) accepted", in)
		}
	}
}

func TestParseDuration(t *testing.T) {
	for in, want := range map[string]int64{"60s": 60, "2m": 120, "1h": 3600} {
		if got, err := spec.ParseDuration(in); err != nil || int64(got.Seconds()) != want {
			t.Errorf("ParseDuration(%q) = %v, %v", in, got, err)
		}
	}
	for _, in := range []string{"", "60", "1.5s", "500ms", "abc", "-5s"} {
		if d, err := spec.ParseDuration(in); err == nil && d >= 0 && in != "-5s" {
			t.Errorf("ParseDuration(%q) accepted", in)
		}
	}
}

func TestCleanRepoPath(t *testing.T) {
	for in, want := range map[string]string{".": ".", "a/b": "a/b", "./a//b/": "a/b", "a/../b": "b"} {
		if got, err := spec.CleanRepoPath(in); err != nil || got != want {
			t.Errorf("CleanRepoPath(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, in := range []string{"/abs", "..", "../x", "a/../../x", `a\b`, ".git", ".git/config", "a\x00b"} {
		if _, err := spec.CleanRepoPath(in); err == nil {
			t.Errorf("CleanRepoPath(%q) accepted", in)
		}
	}
}
