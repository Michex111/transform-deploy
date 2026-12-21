package spec_test

import (
	"strings"
	"testing"

	"transform-deploy/core/spec"
	"transform-deploy/core/tests/support"
	"transform-deploy/core/watch"
)

func withSleep(sleep string) string {
	return strings.Replace(support.MonorepoSpec, "port: 8000", "port: 8000\n      sleep: "+sleep, 1)
}

// transform.yaml may say when an idle service sleeps; a service that says nothing sleeps after 15 minutes.
func TestTheFileMaySayWhenAServiceSleeps(t *testing.T) {
	svc := service(t, withSleep("{ enabled: false, after: 30 }"), "api")
	if on, after := svc.SleepConfig(); on || after != 30 {
		t.Fatalf("%v %d", on, after)
	}
	if on, after := service(t, support.MonorepoSpec, "api").SleepConfig(); !on || after != spec.DefaultSleepAfterMin {
		t.Fatalf("default: %v %d", on, after)
	}
	for name, src := range map[string]string{
		"an unknown wait": withSleep("{ after: 20 }"),
		"an unknown key":  withSleep("{ when: idle }"),
		"a static site":   strings.Replace(support.MonorepoSpec, "type: static", "type: static\n    run: { sleep: { enabled: false } }", 1),
	} {
		if r := spec.Parse([]byte(src)); !r.HasErrors() {
			t.Errorf("%s was accepted", name)
		}
	}
}

// Sleep applies without a deployment, so it is in neither the runtime spec nor the release key: changing it must not
// restart anything.
func TestSleepIsNotPartOfTheRelease(t *testing.T) {
	base := service(t, support.MonorepoSpec, "api")
	slept := service(t, withSleep("{ enabled: false, after: 60 }"), "api")
	if string(base.RuntimeSpecJSON()) != string(slept.RuntimeSpecJSON()) {
		t.Fatalf("runtime spec changed:\n%s\n%s", base.RuntimeSpecJSON(), slept.RuntimeSpecJSON())
	}
	if watch.ReleaseKey("sha256:abc", base, 1) != watch.ReleaseKey("sha256:abc", slept, 1) {
		t.Fatal("the release key changed")
	}
	over, err := spec.ApplyOverrides("api", base, map[string]string{"run.sleep.enabled": "false", "run.sleep.after": "5"})
	if err != nil {
		t.Fatal(err)
	}
	if watch.ReleaseKey("sha256:abc", base, 1) != watch.ReleaseKey("sha256:abc", over, 1) {
		t.Fatal("an override changed the release key")
	}
	if base.Run.Sleep != nil {
		t.Fatal("applying overrides changed the base")
	}
}

func TestSleepSettingsAreLiveAndHaveDefaults(t *testing.T) {
	base := service(t, support.MonorepoSpec, "api")
	got := map[string]spec.SettingValue{}
	for _, v := range spec.Describe(base, map[string]string{"run.sleep.after": "30"}) {
		got[v.Key] = v
	}
	if v := got["run.sleep.enabled"]; v.Kind != "bool" || v.Value != "true" || v.From != spec.FromDefault {
		t.Errorf("enabled: %+v", v)
	}
	if v := got["run.sleep.after"]; v.Kind != "int" || v.Value != "30" || v.From != spec.FromOverride {
		t.Errorf("after: %+v", v)
	}
	// The other settings keep saying nothing when nothing sets them.
	if v := got["run.command"]; v.Value != "" || v.From != spec.FromDefault {
		t.Errorf("command: %+v", v)
	}
	for _, bad := range []map[string]string{{"run.sleep.enabled": "yes"}, {"run.sleep.enabled": "1"}, {"run.sleep.after": "20"}, {"run.sleep.after": "soon"}} {
		if _, err := spec.ApplyOverrides("api", base, bad); err == nil {
			t.Errorf("%v was accepted", bad)
		}
	}
	web := service(t, support.MonorepoSpec, "web")
	if _, err := spec.ApplyOverrides("web", web, map[string]string{"run.sleep.enabled": "false"}); err == nil {
		t.Error("a static site took a sleep setting")
	}
	if spec.NeedsDeploy([]string{"run.sleep.enabled", "run.sleep.after"}) {
		t.Error("sleep settings asked for a deployment")
	}
	if !spec.NeedsDeploy([]string{"run.sleep.after", "run.port"}) {
		t.Error("a port change did not ask for a deployment")
	}
}
