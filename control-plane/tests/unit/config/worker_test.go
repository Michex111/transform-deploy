package config_test

import (
	"strings"
	"testing"
	"time"

	"transform-deploy/control-plane/internal/config"
)

func workerEnv() map[string]string {
	return map[string]string{
		"CP_DATABASE_URL":       "postgres://cp@localhost/cp",
		"CP_SESSION_SECRET":     strings.Repeat("s", 32),
		"CP_GITHUB_APP_ID":      "1234",
		"CP_GITHUB_PRIVATE_KEY": "-----BEGIN RSA PRIVATE KEY-----\nx\n-----END RSA PRIVATE KEY-----",
		"CP_REGISTRY_ADDR":      "registry.internal:5000",
	}
}

func loadWorker(m map[string]string) (*config.Worker, error) {
	return config.LoadWorker(func(k string) string { return m[k] })
}

func TestWorkerDefaults(t *testing.T) {
	w, err := loadWorker(workerEnv())
	if err != nil {
		t.Fatal(err)
	}
	b := w.Build
	if b.Concurrency != 2 || b.OrgConcurrency != 2 || b.Timeout != 30*time.Minute || b.CPUs != 2 || b.MemoryMB != 6144 || b.DiskMB != 4096 ||
		b.PIDs != 2048 || b.Network != "cp-build" || !strings.Contains(b.Image, "rootless") || len(b.DNS) != 2 {
		t.Fatalf("%+v", b)
	}
	if w.Registry.Service != "transform-registry" || w.Registry.Issuer != "transform-cp" || w.Blob.Enabled() {
		t.Fatalf("%+v %+v", w.Registry, w.Blob)
	}
}

func TestWorkerConfigurationIsValidated(t *testing.T) {
	for name, tc := range map[string]struct {
		mut  func(map[string]string)
		want string
	}{
		"no database":              {func(m map[string]string) { delete(m, "CP_DATABASE_URL") }, "CP_DATABASE_URL is required"},
		"short platform secret":    {func(m map[string]string) { m["CP_SESSION_SECRET"] = "short" }, "CP_SESSION_SECRET"},
		"no GitHub app":            {func(m map[string]string) { delete(m, "CP_GITHUB_APP_ID") }, "CP_GITHUB_APP_ID"},
		"no registry":              {func(m map[string]string) { delete(m, "CP_REGISTRY_ADDR") }, "CP_REGISTRY_ADDR is required"},
		"registry with a scheme":   {func(m map[string]string) { m["CP_REGISTRY_ADDR"] = "https://registry:5000" }, "without a scheme"},
		"insecure registry":        {func(m map[string]string) { m["CP_REGISTRY_INSECURE"] = "true" }, "CP_ALLOW_INSECURE_HTTP"},
		"http GitHub":              {func(m map[string]string) { m["CP_GITHUB_API_URL"] = "http://github.test" }, "must be https"},
		"disk larger than memory":  {func(m map[string]string) { m["CP_BUILD_DISK_MB"] = "8000" }, "must not exceed CP_BUILD_MEMORY_MB"},
		"tiny memory":              {func(m map[string]string) { m["CP_BUILD_MEMORY_MB"] = "100" }, "below the minimum"},
		"private DNS":              {func(m map[string]string) { m["CP_BUILD_DNS"] = "10.0.0.2" }, "must be a public address"},
		"DNS that is not an IP":    {func(m map[string]string) { m["CP_BUILD_DNS"] = "dns.google" }, "not an address"},
		"zero concurrency":         {func(m map[string]string) { m["CP_BUILD_CONCURRENCY"] = "0" }, "CP_BUILD_CONCURRENCY"},
		"short timeout":            {func(m map[string]string) { m["CP_BUILD_TIMEOUT"] = "5s" }, "at least 1m"},
		"S3 and a directory":       {func(m map[string]string) { m["CP_BLOB_DIR"] = "/x"; m["CP_S3_ENDPOINT"] = "s3:9000" }, "not both"},
		"S3 without credentials":   {func(m map[string]string) { m["CP_S3_ENDPOINT"] = "s3:9000" }, "CP_S3_BUCKET"},
		"S3 endpoint with scheme":  {func(m map[string]string) { m["CP_S3_ENDPOINT"] = "https://s3:9000" }, "without a scheme"},
		"production with insecure": {func(m map[string]string) { m["CP_ENV"] = "production"; m["CP_ALLOW_INSECURE_HTTP"] = "true" }, "not allowed in production"},
		"unknown sandbox":          {func(m map[string]string) { m["CP_BUILD_SANDBOX"] = "gvisor" }, "CP_BUILD_SANDBOX must be docker or firecracker"},
		"VM with no memory left":   {func(m map[string]string) { m["CP_BUILD_SANDBOX"] = "firecracker"; m["CP_BUILD_MEMORY_MB"] = "4200" }, "by at least 512"},
		"VM image with spaces":     {func(m map[string]string) { m["CP_BUILD_SANDBOX"] = "firecracker"; m["CP_BUILD_VM_IMAGE"] = "a b" }, "CP_BUILD_VM_IMAGE"},
		"VM boot timeout too low":  {func(m map[string]string) { m["CP_BUILD_SANDBOX"] = "firecracker"; m["CP_BUILD_VM_BOOT_TIMEOUT"] = "2s" }, "CP_BUILD_VM_BOOT_TIMEOUT"},
		"image with spaces":        {func(m map[string]string) { m["CP_BUILD_IMAGE"] = "moby/buildkit rootless" }, "CP_BUILD_IMAGE"},
	} {
		m := workerEnv()
		tc.mut(m)
		_, err := loadWorker(m)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: got %v, want %q", name, err, tc.want)
		}
	}
	m := workerEnv()
	m["CP_S3_ENDPOINT"], m["CP_S3_BUCKET"], m["CP_S3_ACCESS_KEY"], m["CP_S3_SECRET_KEY"] = "s3.internal:9000", "cp", "ak", "sk"
	w, err := loadWorker(m)
	if err != nil || !w.Blob.Enabled() || !w.Blob.S3Secure {
		t.Fatalf("%v %+v", err, w)
	}
}

func TestRegistryAndBlobSettingsOnTheAPIRole(t *testing.T) {
	m := base()
	m["CP_REGISTRY_ADDR"] = "registry.internal:5000"
	m["CP_REGISTRY_KEY_DIR"] = "/etc/cp/registry"
	m["CP_BLOB_DIR"] = "/var/lib/cp/blobs"
	c, err := load(m)
	if err != nil || !c.Registry.Enabled() || c.Registry.KeyDir == "" || c.Blob.Dir == "" || c.Registry.TokenTTL != 5*time.Minute {
		t.Fatalf("%v %+v %+v", err, c.Registry, c.Blob)
	}
	m = base()
	m["CP_REGISTRY_KEY_DIR"] = "/etc/cp/registry"
	if _, err := load(m); err == nil || !strings.Contains(err.Error(), "CP_REGISTRY_ADDR is required") {
		t.Fatalf("a key directory without a registry address: %v", err)
	}
}

func TestTheBuildSandboxIsDockerUnlessChosen(t *testing.T) {
	w, err := loadWorker(workerEnv())
	if err != nil || w.Build.Sandbox != "docker" {
		t.Fatalf("%v %q", err, w.Build.Sandbox)
	}
	m := workerEnv()
	m["CP_BUILD_SANDBOX"] = "firecracker"
	w, err = loadWorker(m)
	if err != nil || w.Build.Sandbox != "firecracker" || w.Build.VMImage != "transform-vmrunner:dev" || w.Build.VMBootTimeout != 90*time.Second {
		t.Fatalf("%v %+v", err, w.Build)
	}
}
