package spec_test

import (
	"testing"

	"transform-deploy/control-plane/internal/spec"
	"transform-deploy/control-plane/tests/support"
)

func service(t *testing.T, src, name string) *spec.Service {
	t.Helper()
	svc, ok := clean(t, src).Services[name]
	if !ok {
		t.Fatalf("no service %q", name)
	}
	return svc
}

// These strings are inputs to every cache key. If this test fails because the
// canonical form changed on purpose, bump canonVersion so old keys stop matching.
func TestCanonicalFormsAreStable(t *testing.T) {
	f := clean(t, support.MonorepoSpec)
	golden := map[string][2]string{
		"api": {
			`{"v":1,"type":"container","context":".","dockerfile":"services/api/Dockerfile","target":"","args":{"NODE_ENV":"production"},"image":"","command":"","output":""}`,
			`{"v":1,"port":8000,"health":{"kind":"http","path":"/healthz","expect_status":0,"timeout_secs":60,"interval_secs":2},"nano_cpus":500000000,"memory_bytes":536870912,"secrets":["DATABASE_URL"]}`,
		},
		"worker": {
			`{"v":1,"type":"container","context":".","dockerfile":"services/worker/Dockerfile","target":"","args":{},"image":"","command":"","output":""}`,
			`{"v":1,"port":9000,"health":{"kind":"tcp","path":"","expect_status":0,"timeout_secs":60,"interval_secs":2},"nano_cpus":0,"memory_bytes":0,"secrets":[]}`,
		},
		"web": {
			`{"v":1,"type":"static","context":"","dockerfile":"","target":"","args":{},"image":"node:22","command":"pnpm i --frozen-lockfile && pnpm --filter web build","output":"apps/web/dist"}`,
			`{"v":1,"port":0,"health":null,"nano_cpus":0,"memory_bytes":0,"secrets":[]}`,
		},
	}
	for name, want := range golden {
		svc := f.Services[name]
		if got := string(svc.BuildSpecJSON()); got != want[0] {
			t.Errorf("%s build spec changed:\n got %s\nwant %s", name, got, want[0])
		}
		if got := string(svc.RuntimeSpecJSON()); got != want[1] {
			t.Errorf("%s runtime spec changed:\n got %s\nwant %s", name, got, want[1])
		}
	}
}

const base = `version: 1
services:
  api:
    type: container
    watch: [svc/**]
    build:
      context: svc
      args: { A: "1", B: "2" }
    run:
      port: 80
      health: { http: /h }
      resources: { cpu: 1, memory: 512Mi }
      secrets: [X, Y]
`

func TestBuildSpecIgnoresFormattingAndSpelling(t *testing.T) {
	want := string(service(t, base, "api").BuildSpecJSON())
	variants := map[string]string{
		"comments, order, quoting": `# top comment
version: 1
services:
  api:
    run:   # runtime first
      port: 80
      health: { http: /h }
      resources: { cpu: 1, memory: 512Mi }
      secrets: [X, Y]
    build:
      args: { B: '2', A: "1" }   # args reordered
      context: svc
    watch: [svc/**]
    type: container
`,
		"explicit default dockerfile": `version: 1
services:
  api:
    type: container
    watch: [svc/**]
    build: { context: svc, dockerfile: svc/Dockerfile, args: { A: "1", B: "2" } }
    run: { port: 80 }
`,
		"path spelling": `version: 1
services:
  api:
    type: container
    build: { context: ./svc/, args: { A: 1, B: 2 } }
    run: { port: 80 }
`,
		"different watch list": `version: 1
services:
  api:
    type: container
    watch: [svc/**, other/**]
    build: { context: svc, args: { A: "1", B: "2" } }
    run: { port: 80 }
`,
	}
	for name, src := range variants {
		if got := string(service(t, src, "api").BuildSpecJSON()); got != want {
			t.Errorf("%s changed the build spec:\n got %s\nwant %s", name, got, want)
		}
	}
}

func TestBuildSpecReactsToRealChanges(t *testing.T) {
	want := string(service(t, base, "api").BuildSpecJSON())
	changes := map[string]string{
		"arg value":  `    build: { context: svc, args: { A: "1", B: "3" } }`,
		"arg added":  `    build: { context: svc, args: { A: "1", B: "2", C: "3" } }`,
		"target":     `    build: { context: svc, target: prod, args: { A: "1", B: "2" } }`,
		"context":    `    build: { context: other, args: { A: "1", B: "2" } }`,
		"dockerfile": `    build: { context: svc, dockerfile: svc/Dockerfile.prod, args: { A: "1", B: "2" } }`,
	}
	for name, line := range changes {
		src := "version: 1\nservices:\n  api:\n    type: container\n    watch: [svc/**]\n" + line + "\n    run: { port: 80 }\n"
		if got := string(service(t, src, "api").BuildSpecJSON()); got == want {
			t.Errorf("changing the %s did not change the build spec", name)
		}
	}
}

func TestRuntimeChangesDoNotTouchTheBuildSpec(t *testing.T) {
	want := string(service(t, base, "api").BuildSpecJSON())
	for name, run := range map[string]string{
		"port":      "{ port: 81 }",
		"health":    "{ port: 80, health: { tcp: true } }",
		"resources": "{ port: 80, resources: { cpu: 2 } }",
		"secrets":   "{ port: 80, secrets: [Z] }",
	} {
		src := "version: 1\nservices:\n  api:\n    type: container\n    watch: [svc/**]\n    build: { context: svc, args: { A: \"1\", B: \"2\" } }\n    run: " + run + "\n"
		if got := string(service(t, src, "api").BuildSpecJSON()); got != want {
			t.Errorf("changing run.%s changed the build spec", name)
		}
	}
}

func TestRuntimeSpecIgnoresSpellingButReactsToChanges(t *testing.T) {
	want := string(service(t, base, "api").RuntimeSpecJSON())
	same := `version: 1
services:
  api:
    type: container
    watch: [svc/**]
    build: { context: svc }
    run:
      secrets: [Y, X]
      resources: { memory: 536870912, cpu: 1.0 }
      health: { http: /h, timeout: 60s, interval: 2s }
      port: 80
`
	if got := string(service(t, same, "api").RuntimeSpecJSON()); got != want {
		t.Errorf("equivalent runtime specs differ:\n got %s\nwant %s", got, want)
	}
	for name, run := range map[string]string{
		"port":        "{ port: 81, health: { http: /h }, resources: { cpu: 1, memory: 512Mi }, secrets: [X, Y] }",
		"health path": "{ port: 80, health: { http: /ready }, resources: { cpu: 1, memory: 512Mi }, secrets: [X, Y] }",
		"timeout":     "{ port: 80, health: { http: /h, timeout: 90s }, resources: { cpu: 1, memory: 512Mi }, secrets: [X, Y] }",
		"cpu":         "{ port: 80, health: { http: /h }, resources: { cpu: 2, memory: 512Mi }, secrets: [X, Y] }",
		"memory":      "{ port: 80, health: { http: /h }, resources: { cpu: 1, memory: 1Gi }, secrets: [X, Y] }",
		"secrets":     "{ port: 80, health: { http: /h }, resources: { cpu: 1, memory: 512Mi }, secrets: [X] }",
	} {
		src := "version: 1\nservices:\n  api:\n    type: container\n    watch: [svc/**]\n    build: { context: svc }\n    run: " + run + "\n"
		if got := string(service(t, src, "api").RuntimeSpecJSON()); got == want {
			t.Errorf("changing %s did not change the runtime spec", name)
		}
	}
}

func TestStaticBuildSpec(t *testing.T) {
	mk := func(cmd string) string {
		return "version: 1\nservices:\n  w:\n    type: static\n    watch: [w/**]\n    build: { image: node:22, command: \"" + cmd + "\", output: w/dist }\n"
	}
	a, b := service(t, mk("make"), "w"), service(t, mk("make all"), "w")
	if string(a.BuildSpecJSON()) == string(b.BuildSpecJSON()) {
		t.Error("changing the build command did not change the build spec")
	}
	if len(a.ImplicitInputs()) != 0 {
		t.Errorf("static implicit inputs = %v", a.ImplicitInputs())
	}
}
