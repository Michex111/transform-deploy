package spec_test

import (
	"reflect"
	"strings"
	"testing"

	"transform-deploy/core/spec"
	"transform-deploy/core/tests/support"
)

func TestSplitCommandSplitsLikeAShellWithoutExpandingAnything(t *testing.T) {
	ok := map[string][]string{
		`node server.js`:                    {"node", "server.js"},
		`  node   server.js  `:              {"node", "server.js"},
		`node -e "console.log('hi there')"`: {"node", "-e", "console.log('hi there')"},
		`sh -c 'echo $HOME && ls'`:          {"sh", "-c", "echo $HOME && ls"},
		`echo "a \"quoted\" word" b\ c`:     {"echo", `a "quoted" word`, "b c"},
		`echo "keep \n and \$x"`:            {"echo", `keep \n and \$x`},
		`echo "" ''`:                        {"echo", "", ""},
		`run --flag=$VAR *.txt | cat`:       {"run", "--flag=$VAR", "*.txt", "|", "cat"},
		"line one\nline two":                {"line", "one", "line", "two"},
		``:                                  nil,
		`a"b c"d`:                           {"ab cd"},
	}
	for in, want := range ok {
		got, err := spec.SplitCommand(in)
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("%q: got %q, %v; want %q", in, got, err, want)
		}
	}
	for in, msg := range map[string]string{
		`echo "unclosed`:                     "unclosed quote",
		`echo 'unclosed`:                     "unclosed quote",
		`echo \`:                             "ends with a backslash",
		"a\x00b":                             "NUL",
		strings.Repeat("x ", spec.MaxArgs+1): "arguments",
		strings.Repeat("x", spec.MaxValueBytes+1): "longer than",
	} {
		if _, err := spec.SplitCommand(in); err == nil || !strings.Contains(err.Error(), msg) {
			t.Errorf("%q: %v, want an error about %q", in[:min(len(in), 20)], err, msg)
		}
	}
}

func TestARunCommandIsValidatedAndPartOfHowTheServiceRuns(t *testing.T) {
	src := strings.Replace(support.MonorepoSpec, "port: 8000", "port: 8000\n      command: node dist/server.js --port 8000", 1)
	svc := service(t, src, "api")
	if svc.Run.Command != "node dist/server.js --port 8000" {
		t.Fatalf("%q", svc.Run.Command)
	}
	rs, err := spec.ParseRuntimeSpec(svc.RuntimeSpecJSON())
	if err != nil || !reflect.DeepEqual(rs.Command, []string{"node", "dist/server.js", "--port", "8000"}) {
		t.Fatalf("%v %v", rs.Command, err)
	}
	// It survives being stored as jsonb and brought back, and a different command is a different release.
	if got := string(rs.CanonicalJSON()); got != string(svc.RuntimeSpecJSON()) {
		t.Fatalf("canonical form differs:\n%s\n%s", got, svc.RuntimeSpecJSON())
	}
	other := *svc
	other.Run.Command = "node dist/other.js"
	if string(other.RuntimeSpecJSON()) == string(svc.RuntimeSpecJSON()) {
		t.Fatal("a different command left the runtime spec unchanged")
	}
	// ...but it does not touch what is built.
	if string(other.BuildSpecJSON()) != string(svc.BuildSpecJSON()) {
		t.Fatal("the start command changed the build spec, so it would rebuild")
	}

	bad := strings.Replace(support.MonorepoSpec, "port: 8000", "port: 8000\n      command: node \"unclosed", 1)
	res := spec.Parse([]byte(bad))
	if !res.HasErrors() || !strings.Contains(res.Errors()[0].Message, "unclosed quote") {
		t.Fatalf("%v", res.Issues)
	}
	// Static sites are not run.
	static := strings.Replace(support.MonorepoSpec, "output: apps/web/dist", "output: apps/web/dist\n    run:\n      command: node x.js", 1)
	if res := spec.Parse([]byte(static)); !res.HasErrors() {
		t.Fatal("a static site accepted run.command")
	}
}

func TestOverridesAreLayeredOverTheFileAndDoNotChangeIt(t *testing.T) {
	f := clean(t, support.MonorepoSpec)
	api := f.Services["api"]
	before := string(api.RuntimeSpecJSON())

	eff, err := spec.ApplyOverrides("api", api, map[string]string{
		"run.command": "node other.js", "run.port": "9001", "run.health.http": "/up", "run.resources.cpu": "1.5", "run.resources.memory": "1Gi",
	})
	if err != nil {
		t.Fatal(err)
	}
	if eff.Run.Command != "node other.js" || eff.Run.Port != 9001 || eff.Run.Health.HTTP != "/up" || eff.Run.Resources.CPU != 1.5 || eff.Run.Resources.Memory != "1Gi" {
		t.Fatalf("%+v", eff.Run)
	}
	if string(api.RuntimeSpecJSON()) != before || api.Run.Command != "" {
		t.Fatal("applying overrides changed the base service")
	}
	// Nothing overridden is the very same service, so nothing is recomputed or copied.
	if same, err := spec.ApplyOverrides("api", api, nil); err != nil || same != api {
		t.Fatalf("%v %v", same, err)
	}

	// A health check of another kind is replaced, and its other settings survive.
	worker := f.Services["worker"] // a tcp check
	eff, err = spec.ApplyOverrides("worker", worker, map[string]string{"run.health.http": "/ready"})
	if err != nil || eff.Run.Health.HTTP != "/ready" || eff.Run.Health.TCP {
		t.Fatalf("%+v %v", eff.Run.Health, err)
	}
	if !worker.Run.Health.TCP || worker.Run.Health.HTTP != "" {
		t.Fatal("the base health check was modified")
	}

	// A static site's build command changes what is built; a container's start command does not.
	web := f.Services["web"]
	eff, err = spec.ApplyOverrides("web", web, map[string]string{"build.command": "pnpm build --prod"})
	if err != nil || eff.Build.Command != "pnpm build --prod" || string(eff.BuildSpecJSON()) == string(web.BuildSpecJSON()) {
		t.Fatalf("%v", err)
	}
}

func TestOverridesThatWouldBreakTheServiceAreRefusedWithAReason(t *testing.T) {
	f := clean(t, support.MonorepoSpec)
	api, web := f.Services["api"], f.Services["web"]
	for _, tc := range []struct {
		name string
		svc  *spec.Service
		ov   map[string]string
		msg  string
	}{
		{"api", api, map[string]string{"run.nope": "1"}, "is not a setting that can be changed"},
		{"api", api, map[string]string{"build.command": "make"}, "does not apply to a container service"},
		{"web", web, map[string]string{"run.port": "80"}, "does not apply to a static service"},
		{"api", api, map[string]string{"run.port": "eighty"}, "not a whole number"},
		{"api", api, map[string]string{"run.port": "70000"}, "out of range"},
		{"api", api, map[string]string{"run.command": `node "x`}, "unclosed quote"},
		{"api", api, map[string]string{"run.health.http": "healthz"}, "starting with"},
		{"api", api, map[string]string{"run.resources.cpu": "lots"}, "not a number"},
		{"api", api, map[string]string{"run.resources.memory": "1 banana"}, "memory"},
		{"api", api, map[string]string{"run.command": "  "}, "needs a value"},
		{"api", api, map[string]string{"run.command": strings.Repeat("x", spec.MaxOverrideBytes+1)}, "too long"},
		{"web", web, map[string]string{"build.command": "   "}, "needs a value"},
	} {
		_, err := spec.ApplyOverrides(tc.name, tc.svc, tc.ov)
		if err == nil || !strings.Contains(err.Error(), tc.msg) {
			t.Errorf("%v: %v, want %q", tc.ov, err, tc.msg)
		}
	}
	if err := spec.CheckOverride("api", api, "run.port", "9000"); err != nil {
		t.Fatal(err)
	}
}

func TestDescribeSaysWhereEachValueComesFrom(t *testing.T) {
	f := clean(t, support.MonorepoSpec)
	got := map[string]spec.SettingValue{}
	for _, v := range spec.Describe(f.Services["api"], map[string]string{"run.port": "9001", "run.command": "node x.js"}) {
		got[v.Key] = v
	}
	if v := got["run.port"]; v.Value != "9001" || v.From != spec.FromOverride || v.File != "8000" {
		t.Errorf("port: %+v", v)
	}
	if v := got["run.command"]; v.Value != "node x.js" || v.From != spec.FromOverride || v.File != "" {
		t.Errorf("command: %+v", v)
	}
	if v := got["run.health.http"]; v.Value != "/healthz" || v.From != spec.FromFile {
		t.Errorf("health: %+v", v)
	}
	if v := got["run.resources.memory"]; v.Value != "512Mi" || v.From != spec.FromFile {
		t.Errorf("memory: %+v", v)
	}
	if _, has := got["build.command"]; has {
		t.Error("a container service was shown a build command")
	}
	webOnly := spec.Describe(f.Services["web"], nil)
	if len(webOnly) != 1 || webOnly[0].Key != "build.command" || webOnly[0].From != spec.FromFile {
		t.Errorf("%+v", webOnly)
	}
	// A setting nobody configured is "default", not an empty string pretending to be a value.
	if v := spec.Describe(clean(t, support.MonorepoSpec).Services["worker"], nil); len(v) == 0 {
		t.Fatal("nothing described")
	} else {
		for _, s := range v {
			if s.Key == "run.command" && (s.From != spec.FromDefault || s.Value != "") {
				t.Errorf("%+v", s)
			}
		}
	}
	// Every setting has a key, text for people and a kind the command line can show.
	for _, s := range spec.Settings() {
		if s.Key == "" || s.Doc == "" || (s.Kind != "string" && s.Kind != "int" && s.Kind != "number" && s.Kind != "bool") || s.For == nil || s.Get == nil || s.Set == nil {
			t.Errorf("incomplete: %+v", s)
		}
	}
}

func TestInstancesAndTheirSizeAreSettingsButOnlyTheSizeIsPartOfTheRelease(t *testing.T) {
	base := service(t, support.MonorepoSpec, "api")
	// Left alone, the runtime spec is what it was before the fields existed.
	if s := string(base.RuntimeSpecJSON()); strings.Contains(s, "instance") {
		t.Fatalf("an unset size or count changed the canonical form: %s", s)
	}
	one, err := spec.ApplyOverrides("api", base, map[string]string{"run.instances": "1"})
	if err != nil || string(one.RuntimeSpecJSON()) != string(base.RuntimeSpecJSON()) {
		t.Fatalf("one instance is the same as none: %v %s", err, one.RuntimeSpecJSON())
	}
	three, err := spec.ApplyOverrides("api", base, map[string]string{"run.instances": "3", "run.instance_type": "starter"})
	if err != nil {
		t.Fatal(err)
	}
	rs, err := spec.ParseRuntimeSpec(three.RuntimeSpecJSON())
	if err != nil || rs.Instances != 3 || rs.InstanceType != "starter" || rs.Count() != 3 {
		t.Fatalf("%+v %v", rs, err)
	}
	if string(rs.CanonicalJSON()) != string(three.RuntimeSpecJSON()) {
		t.Fatal("the canonical form is not stable through a stored copy")
	}
	if (spec.RuntimeSpec{}).Count() != 1 {
		t.Fatal("no instances means one")
	}
	for _, bad := range []map[string]string{
		{"run.instances": "0"}, {"run.instances": "-2"}, {"run.instances": "101"}, {"run.instances": "many"},
		{"run.instance_type": "Big One"}, {"run.instance_type": "9lives"},
	} {
		if _, err := spec.ApplyOverrides("api", base, bad); err == nil {
			t.Errorf("%v was accepted", bad)
		}
	}
	// Static sites are not run, so they have neither.
	static := service(t, support.MonorepoSpec, "web")
	if _, err := spec.ApplyOverrides("web", static, map[string]string{"run.instances": "2"}); err == nil {
		t.Error("a static site accepted instances")
	}
	// The file can say it too.
	src := strings.Replace(support.MonorepoSpec, "port: 8000", "port: 8000\n      instances: 2\n      instance_type: standard", 1)
	if got := service(t, src, "api"); got.Run.Instances != 2 || got.Run.InstanceType != "standard" {
		t.Fatalf("%+v", got.Run)
	}
	if res := spec.Parse([]byte(strings.Replace(support.MonorepoSpec, "port: 8000", "port: 8000\n      instances: 0", 1))); res.HasErrors() {
		t.Errorf("0 is the same as unset: %v", res.Errors())
	}
}
