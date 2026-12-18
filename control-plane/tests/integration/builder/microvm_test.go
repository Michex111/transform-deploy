package builder_test

import (
	"context"
	"log/slog"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"transform-deploy/control-plane/internal/build"
)

func needVM(t *testing.T) *env {
	t.Helper()
	e := newEnv(t, nil)
	if !e.vm {
		t.Skip("microVM builder only (BUILD_SANDBOX=firecracker)")
	}
	return e
}

// A flaw in Firecracker must land somewhere that can do very little: these are the properties of the container
// that holds it, read from the running container and not from the configuration the code meant to write.
func TestTheVMMRunsWithoutCapabilitiesAsNobodyInAConfinedContainer(t *testing.T) {
	e := needVM(t)
	name, stop := runningBuilder(t, e)
	defer stop()

	inspect := func(format string) string { return dockerCLI(t, "inspect", "-f", format, name) }
	if got := inspect("{{.HostConfig.CapDrop}} {{.HostConfig.CapAdd}} {{.HostConfig.Privileged}} {{.HostConfig.ReadonlyRootfs}}"); got != "[ALL] [] false true" {
		t.Errorf("capabilities and root: %q", got)
	}
	if got := inspect("{{.HostConfig.SecurityOpt}}"); got != "[no-new-privileges]" {
		t.Errorf("security options: %q", got)
	}
	if got := inspect("{{len .Mounts}}"); got != "0" {
		t.Errorf("mounts: %q (no host directory and no Docker socket may be mounted)", got)
	}
	devs := strings.Fields(dockerCLI(t, "inspect", "-f", "{{range .HostConfig.Devices}}{{.PathOnHost}} {{end}}", name))
	if strings.Join(devs, ",") != "/dev/kvm,/dev/net/tun" {
		t.Errorf("devices: %v", devs)
	}
	// Every process in the container holds no capability at all, and none is root.
	status := dockerCLI(t, "exec", name, "sh", "-c", "for p in /proc/[0-9]*; do grep -E '^(Name|Uid|CapEff|CapBnd|NoNewPrivs):' $p/status | tr '\\n' ' '; echo; done")
	if !strings.Contains(status, "firecracker") {
		t.Fatalf("no Firecracker process in:\n%s", status)
	}
	for _, line := range strings.Split(status, "\n") {
		if line == "" {
			continue
		}
		if !strings.Contains(line, "CapEff:\t0000000000000000") || !strings.Contains(line, "CapBnd:\t0000000000000000") || strings.Contains(line, "Uid:\t0\t") || !strings.Contains(line, "NoNewPrivs:\t1") {
			t.Errorf("a process is not confined: %s", line)
		}
	}
}

// The VM's network is closed before it exists: routes first, then the tap device that the runner waits for.
func TestTheVMsTrafficPassesThroughTheClosedRoutes(t *testing.T) {
	e := needVM(t)
	name, stop := runningBuilder(t, e)
	defer stop()
	routes := dockerCLI(t, "exec", name, "ip", "route", "show")
	for _, want := range []string{"prohibit 169.254.0.0/16", "prohibit 10.0.0.0/8", "prohibit 192.168.0.0/16", "prohibit 172.16.0.0/12", "10.255.255.0/30 dev tap0"} {
		if !strings.Contains(routes, want) {
			t.Errorf("want %q in:\n%s", want, routes)
		}
	}
	if nat := dockerCLI(t, "exec", name, "cat", "/proc/sys/net/ipv4/ip_forward"); nat != "1" {
		t.Errorf("ip_forward = %q", nat)
	}
}

func TestPreflightBootsAVMAndSaysWhatIsMissing(t *testing.T) {
	e := needVM(t)
	if err := e.b.Preflight(context.Background()); err != nil {
		t.Fatal(err)
	}
	if left := leftovers(t, e.net); len(left) != 0 {
		t.Fatalf("the preflight VM was left behind: %v", left)
	}
	bad, err := build.NewFirecrackerBuilder(build.FirecrackerConfig{DockerConfig: build.DockerConfig{
		Image: "cp-it-no-such-runner:none", Network: e.net, NamePrefix: "cp-it-build", ExtraLabels: map[string]string{"cp-it": "true"},
	}}, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	err = bad.Preflight(context.Background())
	if err == nil || !strings.Contains(err.Error(), "make microvm-image") {
		t.Fatalf("a missing runner image must say how to get it, got %v", err)
	}
}

// A VM that cannot boot (here its root filesystem is a stub) is our failure, not the user's: the build must say
// so, show what the VM printed, and leave nothing behind.
func TestAVMThatCannotBootIsOurFailureNotTheUsers(t *testing.T) {
	e := needVM(t)
	img := "cp-it-broken-runner:" + uuid.NewString()[:8]
	cmd := exec.CommandContext(context.Background(), "docker", "build", "-q", "-t", img, "-") //nolint:gosec // fixed arguments
	cmd.Stdin = strings.NewReader("FROM " + vmImage() + "\nUSER 0\nRUN truncate -s 1M /opt/vm/rootfs.ext4\nUSER 65534:65534\n")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	t.Cleanup(func() { _ = exec.CommandContext(context.Background(), "docker", "rmi", "-f", img).Run() }) //nolint:gosec // fixed arguments
	b, err := build.NewFirecrackerBuilder(build.FirecrackerConfig{
		DockerConfig: build.DockerConfig{Image: img, Network: e.net, NamePrefix: "cp-it-build", ExtraLabels: map[string]string{"cp-it": "true"},
			Limits: build.Limits{CPUs: 1, MemoryBytes: 1 << 30, DiskBytes: 256 << 20, PIDs: 256, Timeout: time.Minute, MaxArtifactBytes: 64 << 20}},
	}, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	src := t.TempDir()
	write(t, src, map[string]string{"Dockerfile": "FROM scratch\n"})
	log := &logSink{}
	err = b.Build(context.Background(), build.Request{ID: uuid.NewString(), SrcDir: src, Spec: container(".", "Dockerfile"), OutPath: t.TempDir() + "/o.tar", Log: log})
	if err == nil {
		t.Fatal("a build in a VM that cannot boot succeeded")
	}
	if _, isUser := build.AsUserError(err); isUser {
		t.Fatalf("the user was blamed for our VM: %v", err)
	}
	if !strings.Contains(err.Error(), "exited before it was ready") {
		t.Fatalf("the error should say what happened: %v", err)
	}
	if left := leftovers(t, e.net); len(left) != 0 {
		t.Fatalf("containers left behind: %v", left)
	}
}

// The VM has the CPUs and memory the limits name (not the machine's), which a step can see from inside.
func TestTheVMHasTheCPUsAndMemoryItWasGiven(t *testing.T) {
	needVM(t)
	e := newEnv(t, func(l *build.Limits) { l.CPUs = 1.5; l.MemoryBytes = 1280 << 20; l.DiskBytes = 256 << 20 })
	out, log, err := e.build(context.Background(), container(".", "Dockerfile"), map[string]string{"Dockerfile": `FROM busybox AS probe
RUN ( echo cpus=$(nproc); awk '/MemTotal/ {print "memkb=" $2}' /proc/meminfo; echo pids=$(cat /sys/fs/cgroup/pids.max 2>/dev/null) ) > /result
FROM scratch
COPY --from=probe /result /result
`})
	if err != nil {
		t.Fatalf("%v\n%s", err, log.text())
	}
	got := imageFiles(t, out)["result"]
	if !strings.Contains(got, "cpus=2\n") { // 1.5 rounds up: a VM has whole vCPUs
		t.Errorf("vCPUs: %s", got)
	}
	// 1280 MiB of memory limit less the 256 MiB scratch disk is 1024 MiB for the guest, of which the kernel keeps some.
	var kb int
	for _, l := range strings.Split(got, "\n") {
		if v, ok := strings.CutPrefix(l, "memkb="); ok {
			kb, _ = strconv.Atoi(v)
		}
	}
	if kb < 900*1024 || kb > 1024*1024 {
		t.Errorf("the guest has %d KiB of memory, want just under 1 GiB: %s", kb, got)
	}
}
