package spec_test

import (
	"strings"
	"testing"

	"transform-deploy/core/spec"
	"transform-deploy/core/tests/support"
)

const diskHead = "version: 1\nservices:\n  api:\n    type: container\n    watch: [a/**]\n    run:\n      port: 1\n"

func TestADiskIsDeclaredInTheFileAndIsPartOfTheRuntimeSpec(t *testing.T) {
	src := diskHead + "      disk: { mount_path: /data, size: 10Gi }\n"
	f := clean(t, src)
	rs, err := spec.ParseRuntimeSpec(f.Services["api"].RuntimeSpecJSON())
	if err != nil || rs.DiskPath != "/data" || rs.DiskBytes != 10<<30 {
		t.Fatalf("%+v %v", rs, err)
	}
	if string(rs.CanonicalJSON()) != string(f.Services["api"].RuntimeSpecJSON()) {
		t.Fatal("the canonical form is not stable through a stored copy")
	}
	if err := validateAgainstSchema(t, compileSchema(t), src); err != nil {
		t.Fatalf("the schema rejects a valid disk: %v", err)
	}
	// Without a disk the runtime spec is what it was before the field existed.
	if s := string(clean(t, diskHead).Services["api"].RuntimeSpecJSON()); strings.Contains(s, "disk") {
		t.Fatalf("an absent disk changed the canonical form: %s", s)
	}
	// Moving the mount point or growing the disk is a different release.
	other := clean(t, diskHead+"      disk: { mount_path: /data, size: 20Gi }\n").Services["api"].RuntimeSpecJSON()
	if string(other) == string(f.Services["api"].RuntimeSpecJSON()) {
		t.Fatal("a bigger disk looks like the same release")
	}
}

func TestADiskThatCannotWorkIsRefusedWithTheReason(t *testing.T) {
	for in, want := range map[string]string{
		"{ size: 10Gi }":                         "`mount_path` is required",
		"{ mount_path: /data }":                  "`size` is required",
		"{ mount_path: data, size: 10Gi }":       "not a usable mount path",
		"{ mount_path: /data/, size: 10Gi }":     "simplest form",
		"{ mount_path: /a/../b, size: 10Gi }":    "simplest form",
		"{ mount_path: /da:ta, size: 10Gi }":     "not a usable mount path",
		"{ mount_path: '/my data', size: 10Gi }": "not a usable mount path",
		"{ mount_path: /, size: 10Gi }":          "belongs to the container itself",
		"{ mount_path: /proc, size: 10Gi }":      "belongs to the container itself",
		"{ mount_path: /sys/fs, size: 10Gi }":    "belongs to the container itself",
		"{ mount_path: /dev/shm, size: 10Gi }":   "belongs to the container itself",
		"{ mount_path: /data, size: 500Mi }":     "at least 1Gi",
		"{ mount_path: /data, size: 17Ti }":      "at most 16Ti",
		"{ mount_path: /data, size: lots }":      "not a size",
	} {
		wantError(t, diskHead+"      disk: "+in+"\n", 0, want)
	}
	for _, ok := range []string{"{ mount_path: /data, size: 1Gi }", "{ mount_path: /var/lib/app-1/x_y.z, size: 1073741824 }", "{ mount_path: /procs, size: 2Gi }", "{ mount_path: /devices/x, size: 2Gi }"} {
		clean(t, diskHead+"      disk: "+ok+"\n")
	}
	wantError(t, diskHead+"      instances: 2\n      disk: { mount_path: /data, size: 1Gi }\n", 0, "runs one instance")
	clean(t, diskHead+"      instances: 1\n      disk: { mount_path: /data, size: 1Gi }\n")
	if err := validateAgainstSchema(t, compileSchema(t), diskHead+"      disk: { mount_path: data, size: 1Gi }\n"); err == nil {
		t.Error("the schema accepts a relative mount path")
	}
	if err := validateAgainstSchema(t, compileSchema(t), diskHead+"      disk: { mount_path: /data }\n"); err == nil {
		t.Error("the schema accepts a disk without a size")
	}
}

func TestADiskIsASettingThatNeedsBothValuesAndIsOnlyForContainers(t *testing.T) {
	base := service(t, support.MonorepoSpec, "api")
	attached, err := spec.ApplyOverrides("api", base, map[string]string{"run.disk.mount_path": "/data", "run.disk.size": "5Gi"})
	if err != nil {
		t.Fatal(err)
	}
	rs, _ := spec.ParseRuntimeSpec(attached.RuntimeSpecJSON())
	if rs.DiskPath != "/data" || rs.DiskBytes != 5<<30 {
		t.Fatalf("%+v", rs)
	}
	for _, half := range []map[string]string{{"run.disk.mount_path": "/data"}, {"run.disk.size": "5Gi"}} {
		if _, err := spec.ApplyOverrides("api", base, half); err == nil || !strings.Contains(err.Error(), "required") {
			t.Errorf("%v: %v", half, err)
		}
	}
	if _, err := spec.ApplyOverrides("api", base, map[string]string{"run.disk.mount_path": "/data", "run.disk.size": "5Gi", "run.instances": "2"}); err == nil || !strings.Contains(err.Error(), "one instance") {
		t.Errorf("a disk with two instances: %v", err)
	}
	// What the file already declares can be changed one value at a time.
	withDisk := service(t, diskHead+"      disk: { mount_path: /data, size: 5Gi }\n", "api")
	bigger, err := spec.ApplyOverrides("api", withDisk, map[string]string{"run.disk.size": "9Gi"})
	if err != nil {
		t.Fatal(err)
	}
	rs, _ = spec.ParseRuntimeSpec(bigger.RuntimeSpecJSON())
	if rs.DiskPath != "/data" || rs.DiskBytes != 9<<30 {
		t.Fatalf("%+v", rs)
	}
	// And Describe says where each value comes from.
	for _, d := range spec.Describe(withDisk, map[string]string{"run.disk.size": "9Gi"}) {
		if d.Key == "run.disk.size" && (d.From != "override" || d.Value != "9Gi" || d.File != "5Gi") {
			t.Fatalf("%+v", d)
		}
		if d.Key == "run.disk.mount_path" && (d.From != "transform.yaml" || d.Value != "/data") {
			t.Fatalf("%+v", d)
		}
	}
	// A static site has no process to give a disk to.
	site := service(t, support.MonorepoSpec, "web")
	if _, err := spec.ApplyOverrides("web", site, map[string]string{"run.disk.size": "5Gi"}); err == nil {
		t.Error("a static site accepted a disk")
	}
}
