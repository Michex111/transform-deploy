package build

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/netip"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/client"

	"transform-deploy/control-plane/internal/microvm"
)

// FirecrackerConfig configures the microVM builder. Its DockerConfig is the same as the Docker builder's, except
// that Image is the runner image (`make microvm-image`), not BuildKit's.
type FirecrackerConfig struct {
	DockerConfig
	// KVMGroup is the group that owns /dev/kvm; it is read from the device when zero.
	KVMGroup int
	// BootTimeout is how long a VM may take to answer BuildKit's first call; 90 s when zero.
	BootTimeout time.Duration
}

// vmOverhead is what the VMM itself needs on top of the guest's memory and its scratch disk: its own
// heap, device queues and the page tables the host keeps for the guest.
const vmOverhead = 256 << 20

// FirecrackerBuilder builds in a Firecracker microVM, one per build: BuildKit runs as root inside a guest with
// its own kernel, so a flaw in BuildKit, runc or the Linux kernel's container isolation is a flaw in a guest
// that holds one build's source and nothing else, not a way into the worker's machine.
//
// What encloses a build, outermost first:
//   - the VM: its own kernel, a read-only root filesystem, one scratch disk, one network card and one vsock port,
//     and no other device. BuildKit's client reaches BuildKit only through that port;
//   - Firecracker's own seccomp filter, and the container Firecracker runs in: no capabilities and no way to
//     get any (no-new-privileges), a read-only root, an unprivileged user, CPU, memory and process limits,
//     no host mounts and no Docker socket. Only /dev/kvm and /dev/net/tun are passed in. A flaw in
//     Firecracker itself therefore lands in a container that can do what a Docker builder's build steps can do, and no more;
//   - the same network rules as the Docker builder, applied by the same kind of helper from outside: every
//     private, loopback, link-local (cloud metadata) and reserved range and the host refused before the
//     VM starts; the VM's address is translated, so it reaches the public internet and nothing else.
type FirecrackerBuilder struct {
	*engine
	fc FirecrackerConfig
}

// Compile-time checks.
var (
	_ Sandbox = (*DockerBuilder)(nil)
	_ Sandbox = (*FirecrackerBuilder)(nil)
)

// NewFirecrackerBuilder connects to the Docker daemon named by the environment.
func NewFirecrackerBuilder(cfg FirecrackerConfig, log *slog.Logger) (*FirecrackerBuilder, error) {
	if cfg.Image == "" {
		return nil, errors.New("the microVM runner image is not set")
	}
	if cfg.NamePrefix == "" {
		cfg.NamePrefix = "cp-vm"
	}
	dc, err := normalize(cfg.DockerConfig)
	if err != nil {
		return nil, err
	}
	// What the guest gets: the memory limit includes the scratch disk (it lives in memory), like the Docker builder.
	if guest := dc.Limits.MemoryBytes - dc.Limits.DiskBytes; guest < 512<<20 {
		dc.Limits.MemoryBytes = dc.Limits.DiskBytes + 512<<20
	}
	cfg.DockerConfig = dc
	e, err := newEngine(dc, log)
	if err != nil {
		return nil, err
	}
	e.bootWait = cfg.BootTimeout
	b := &FirecrackerBuilder{engine: e, fc: cfg}
	e.launch, e.describe, e.oomed = b.start, b.describeVM, b.oomedVM
	e.scratchFull = b.vmScratchFull
	return b, nil
}

func (b *FirecrackerBuilder) machine() (vcpus, guestMiB, diskMiB int) {
	l := b.cfg.Limits
	return max(1, int(math.Ceil(l.CPUs))), int((l.MemoryBytes - l.DiskBytes) >> 20), int(l.DiskBytes >> 20)
}

func (b *FirecrackerBuilder) describeVM() string {
	v, g, d := b.machine()
	return fmt.Sprintf("builder started (microVM: %d vCPU, memory %d MiB, scratch %d MiB, time %s)", v, g, d, b.cfg.Limits.Timeout.Round(time.Second))
}

// Preflight checks that a VM can be made: KVM is there, the runner image is, and one boots and answers.
func (b *FirecrackerBuilder) Preflight(ctx context.Context) error {
	if _, err := b.kvmGroup(); err != nil {
		return err
	}
	if _, err := b.cli.Ping(ctx, client.PingOptions{}); err != nil {
		return fmt.Errorf("docker daemon: %w", err)
	}
	if _, err := b.cli.ImageInspect(ctx, b.cfg.Image); err != nil {
		return fmt.Errorf("the microVM runner image %s is not on this machine (build it with `make microvm-image` in control-plane, or pull it): %w", b.cfg.Image, err)
	}
	if _, err := b.ensureNetwork(ctx); err != nil {
		return err
	}
	// Boot one for real: this is what finds a machine without nested virtualization, a kernel the image cannot
	// boot, or a network that cannot be closed, at start-up and not on the first customer's build.
	bctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	name, err := b.start(bctx, "preflight")
	if err != nil {
		return fmt.Errorf("a test VM could not be started: %w", err)
	}
	defer b.remove(name)
	c, err := b.connect(bctx, name)
	if err != nil {
		return fmt.Errorf("a test VM did not come up: %w", err)
	}
	return c.Close()
}

func (b *FirecrackerBuilder) kvmGroup() (int, error) {
	if b.fc.KVMGroup > 0 {
		return b.fc.KVMGroup, nil
	}
	var st syscall.Stat_t
	if err := syscall.Stat("/dev/kvm", &st); err != nil {
		return 0, fmt.Errorf("microVM builders need /dev/kvm on this machine (hardware virtualization, or nested virtualization in a cloud VM): %w", err)
	}
	return int(st.Gid), nil
}

// start creates the runner container, wires and closes its network from outside, and returns its name.
func (b *FirecrackerBuilder) start(ctx context.Context, id string) (string, error) {
	gw, err := b.ensureNetwork(ctx)
	if err != nil {
		return "", err
	}
	kvm, err := b.kvmGroup()
	if err != nil {
		return "", err
	}
	name := b.containerName(id)
	vcpus, guestMiB, diskMiB := b.machine()
	env := RunnerEnv(vcpus, guestMiB, diskMiB, b.cfg.Limits.PIDs, b.cfg.DNS)
	hc := RunnerHostConfig(b.cfg.Limits, guestMiB, diskMiB, b.cfg.Network, kvm, b.cfg.DNS)
	created, err := b.cli.ContainerCreate(ctx, client.ContainerCreateOptions{
		Name: name,
		Config: &container.Config{
			Image: b.cfg.Image,
			Env:   env,
			Labels: b.labels(map[string]string{
				LabelBuild: "true", LabelBuildID: id, LabelStarted: strconv.FormatInt(time.Now().Unix(), 10),
			}),
		},
		HostConfig: hc,
	})
	if err != nil {
		return "", fmt.Errorf("create the VM's container: %w", err)
	}
	if _, err := b.cli.ContainerStart(ctx, created.ID, client.ContainerStartOptions{}); err != nil {
		b.remove(name)
		return "", fmt.Errorf("start the VM's container: %w", err)
	}
	// The tap device is created last: the runner waits for it, so the VM cannot start before the routes are closed.
	wire := []string{
		"iptables -t nat -A POSTROUTING -s " + microvm.Subnet.String() + " -j MASQUERADE",
		"ip tuntap add dev " + microvm.Tap + " mode tap user 65534",
		"ip addr add " + microvm.HostAddr.String() + "/" + strconv.Itoa(microvm.Subnet.Bits()) + " dev " + microvm.Tap,
		"ip link set " + microvm.Tap + " up",
	}
	if err := b.closeNetworkWith(ctx, name, gw, wire, []container.DeviceMapping{{PathOnHost: "/dev/net/tun", PathInContainer: "/dev/net/tun", CgroupPermissions: "rwm"}}); err != nil {
		b.remove(name)
		return "", err
	}
	return name, nil
}

// RunnerEnv is the environment of the runner container: the VM's shape, which the runner turns into
// Firecracker's configuration.
func RunnerEnv(vcpus, guestMiB, diskMiB int, pids int64, dns []netip.Addr) []string {
	names := make([]string, len(dns))
	for i, a := range dns {
		names[i] = a.String()
	}
	return []string{
		"VM_VCPUS=" + strconv.Itoa(vcpus), "VM_PIDS=" + strconv.FormatInt(pids, 10), "VM_MEM_MIB=" + strconv.Itoa(guestMiB),
		"VM_DISK_MIB=" + strconv.Itoa(diskMiB), "VM_DNS=" + strings.Join(names, ","),
	}
}

// RunnerHostConfig is what encloses the VMM. It is the second wall after the VM itself, so it is written to be
// read: no capabilities and no way to gain any, an unprivileged user (the image's), a read-only root, only /dev/kvm
// and /dev/net/tun passed in, memory and process limits, and writable space only in size-limited tmpfs mounts.
func RunnerHostConfig(l Limits, guestMiB, diskMiB int, network string, kvmGroup int, dns []netip.Addr) *container.HostConfig {
	mem := int64(guestMiB+diskMiB)<<20 + vmOverhead
	pids := int64(256) // Firecracker's threads: the guest's processes are the guest's own
	tmp := func(sizeMiB int, mode string) string {
		return "rw,nosuid,nodev,noexec,size=" + strconv.Itoa(sizeMiB) + "m,uid=65534,gid=65534,mode=" + mode
	}
	return &container.HostConfig{
		NetworkMode: container.NetworkMode(network),
		Resources: container.Resources{
			Memory: mem, MemorySwap: mem, NanoCPUs: int64(l.CPUs * 1e9), PidsLimit: &pids,
			Devices: kvmDevices(),
		},
		GroupAdd:    []string{strconv.Itoa(kvmGroup)},
		SecurityOpt: []string{"no-new-privileges"},
		CapDrop:     []string{"ALL"},
		DNS:         dns,
		// The VM's traffic is routed through this container, so it forwards. The setting is this network
		// namespace's own.
		Sysctls:        map[string]string{"net.ipv4.ip_forward": "1", "net.ipv6.conf.all.disable_ipv6": "1"},
		ReadonlyRootfs: true,
		Tmpfs: map[string]string{
			"/scratch": tmp(diskMiB+16, "700"), // the scratch disk's file; counts against the memory limit
			"/run/vm":  tmp(1, "700"),
			"/tmp":     tmp(16, "1777"),
		},
		LogConfig: container.LogConfig{Type: "json-file", Config: map[string]string{"max-size": "5m", "max-file": "1"}},
	}
}

func kvmDevices() []container.DeviceMapping {
	return []container.DeviceMapping{
		{PathOnHost: "/dev/kvm", PathInContainer: "/dev/kvm", CgroupPermissions: "rwm"},
		{PathOnHost: "/dev/net/tun", PathInContainer: "/dev/net/tun", CgroupPermissions: "rwm"},
	}
}

// oomedVM says whether the guest ran out of memory: its kernel says so on the console, which is the container's log.
func (b *FirecrackerBuilder) oomedVM(ctx context.Context, name string) bool {
	if _, oom, _ := b.state(name); oom {
		return true // the VMM itself was killed
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	return ConsoleShowsOOM(b.tail(ctx, name, 400))
}

// ConsoleShowsOOM recognizes the Linux kernel's out-of-memory messages.
func ConsoleShowsOOM(console string) bool {
	return strings.Contains(console, "Out of memory:") || strings.Contains(console, "oom-kill:") || strings.Contains(console, "Memory cgroup out of memory")
}

// vmScratchFull says whether the VM's scratch disk is (nearly) full. The disk is a sparse file that the guest
// fills as it writes, so the host sees how much of it the guest has used without asking the guest.
func (b *FirecrackerBuilder) vmScratchFull(ctx context.Context, name string) bool {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "docker", "exec", name, "stat", "-c", "%b %B %s", "/scratch/disk.img").Output() //nolint:gosec // fixed arguments; name is ours
	if err != nil {
		return false
	}
	return DiskFull(string(out))
}

// DiskFull reads `stat -c "%b %B %s"` of a sparse disk image: blocks allocated, their size, and the image's size.
// A full ext4 filesystem has still left its unwritten inode tables and reserved areas as holes, about 8% of a
// small disk, so "full" is 90% allocated.
func DiskFull(stat string) bool {
	f := strings.Fields(stat)
	if len(f) != 3 {
		return false
	}
	blocks, e1 := strconv.ParseInt(f[0], 10, 64)
	size, e2 := strconv.ParseInt(f[1], 10, 64)
	total, e3 := strconv.ParseInt(f[2], 10, 64)
	if e1 != nil || e2 != nil || e3 != nil || total <= 0 {
		return false
	}
	return blocks*size*100 >= total*90
}
