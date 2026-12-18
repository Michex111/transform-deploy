package build

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/netip"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/client"
)

// Labels on everything the builder creates, so the janitor finds leftovers.
const (
	LabelBuild   = "cp-build"
	LabelBuildID = "cp-build-id"
	LabelStarted = "cp-build-started"
	LabelNet     = "cp-build-net" // which builder network a container belongs to; the janitor only touches its own
)

// DockerConfig configures the builder.
type DockerConfig struct {
	// Image is the rootless BuildKit image, for example moby/buildkit:v0.35.2-rootless.
	Image string
	// Network is the Docker network builders live on; it is created if missing.
	Network string
	// DNS are the resolvers builders use. They must be public: private ranges are unroutable inside a builder.
	DNS    []netip.Addr
	Limits Limits
	// NamePrefix starts every container name; the default is "cp-build".
	NamePrefix string
	// ExtraLabels are added to every container and to the network.
	ExtraLabels map[string]string
}

// DockerBuilder builds in a throwaway rootless BuildKit container per build.
//
// What isolates a build from the machine and from other tenants:
//   - its own container, destroyed afterwards, with CPU, memory (swap included)
//     and process limits, a read-only root, all capabilities dropped but the two
//     rootless user namespaces need, no host mounts and no Docker socket;
//   - its scratch space is a size-limited tmpfs, so a build cannot fill the disk;
//   - no inbound path: BuildKit is reached by `docker exec`, not by a network port;
//   - outbound traffic only to the public internet. A short-lived helper with
//     NET_ADMIN, which the build never has, adds routes that refuse every
//     private, loopback, link-local (cloud metadata) and reserved range and the
//     network gateway (the host) before any build step runs;
//   - builders cannot reach each other (inter-container traffic is off on the network).
type DockerBuilder struct {
	*engine
}

// engine is what a Docker-hosted builder needs whatever the sandbox inside the container: the Docker
// connection, the builder network and the routes that close it, labels, the janitor, and the build itself
// (solve.go). A sandbox differs only in how it starts and in how it tells why it failed, which it supplies as
// the hooks below.
type engine struct {
	cfg DockerConfig
	cli *client.Client
	log *slog.Logger

	netMu   sync.Mutex
	gateway netip.Addr

	// bootWait is how long connect waits for BuildKit to answer; 90 s when zero.
	bootWait time.Duration

	// launch starts the builder container for one build and returns its name.
	launch func(ctx context.Context, id string) (string, error)
	// describe is the line that opens the build log.
	describe func() string
	// oomed says whether the build was killed for memory; scratchFull whether its scratch space is full.
	oomed       func(ctx context.Context, name string) bool
	scratchFull func(ctx context.Context, name string) bool
}

// NewDockerBuilder connects to the Docker daemon named by the environment.
// normalize fills in the defaults and refuses a configuration that cannot work.
func normalize(cfg DockerConfig) (DockerConfig, error) {
	d := DefaultLimits()
	l := &cfg.Limits
	if l.CPUs <= 0 {
		l.CPUs = d.CPUs
	}
	if l.MemoryBytes <= 0 {
		l.MemoryBytes = d.MemoryBytes
	}
	if l.DiskBytes <= 0 {
		l.DiskBytes = d.DiskBytes
	}
	if l.DiskBytes > l.MemoryBytes {
		l.DiskBytes = l.MemoryBytes
	}
	if l.PIDs <= 0 {
		l.PIDs = d.PIDs
	}
	if l.Timeout <= 0 {
		l.Timeout = d.Timeout
	}
	if l.MaxSourceBytes <= 0 {
		l.MaxSourceBytes = d.MaxSourceBytes
	}
	if l.MaxImageBytes <= 0 {
		l.MaxImageBytes = d.MaxImageBytes
	}
	if l.MaxArtifactBytes <= 0 {
		l.MaxArtifactBytes = d.MaxArtifactBytes
	}
	if cfg.Image == "" {
		return cfg, errors.New("builder image is not set")
	}
	if cfg.Network == "" {
		cfg.Network = "cp-build"
	}
	if cfg.NamePrefix == "" {
		cfg.NamePrefix = "cp-build"
	}
	if len(cfg.DNS) == 0 {
		cfg.DNS = []netip.Addr{netip.MustParseAddr("1.1.1.1"), netip.MustParseAddr("8.8.8.8")}
	}
	for _, a := range cfg.DNS {
		if !a.IsGlobalUnicast() || a.IsPrivate() {
			return cfg, fmt.Errorf("builder DNS server %s must be a public address", a)
		}
	}
	return cfg, nil
}

func NewDockerBuilder(cfg DockerConfig, log *slog.Logger) (*DockerBuilder, error) {
	cfg, err := normalize(cfg)
	if err != nil {
		return nil, err
	}
	e, err := newEngine(cfg, log)
	if err != nil {
		return nil, err
	}
	b := &DockerBuilder{engine: e}
	e.launch, e.scratchFull = b.start, b.dockerScratchFull
	e.describe = func() string {
		return fmt.Sprintf("builder started (cpu %.1f, memory %d MiB, scratch %d MiB, time %s)",
			cfg.Limits.CPUs, cfg.Limits.MemoryBytes>>20, cfg.Limits.DiskBytes>>20, cfg.Limits.Timeout.Round(time.Second))
	}
	e.oomed = func(_ context.Context, name string) bool { _, oom, _ := e.state(name); return oom }
	return b, nil
}

func newEngine(cfg DockerConfig, log *slog.Logger) (*engine, error) {
	cli, err := client.New(client.FromEnv)
	if err != nil {
		return nil, fmt.Errorf("docker: %w", err)
	}
	return &engine{cfg: cfg, cli: cli, log: log}, nil
}

// Limits returns the effective limits.
func (b *engine) Limits() Limits { return b.cfg.Limits }

// Close releases the Docker connection.
func (b *engine) Close() error { return b.cli.Close() }

// Preflight checks that everything a build needs is there, pulling the BuildKit image if it is missing.
func (b *DockerBuilder) Preflight(ctx context.Context) error {
	if _, err := exec.LookPath("docker"); err != nil {
		return errors.New("the docker command is required on the worker (BuildKit is reached through `docker exec`)")
	}
	if _, err := b.cli.Ping(ctx, client.PingOptions{}); err != nil {
		return fmt.Errorf("docker daemon: %w", err)
	}
	if _, err := b.cli.ImageInspect(ctx, b.cfg.Image); err != nil {
		b.log.InfoContext(ctx, "pulling the builder image", "image", b.cfg.Image)
		rc, perr := b.cli.ImagePull(ctx, b.cfg.Image, client.ImagePullOptions{})
		if perr != nil {
			return fmt.Errorf("pull %s: %w", b.cfg.Image, perr)
		}
		defer func() { _ = rc.Close() }()
		if werr := rc.Wait(ctx); werr != nil {
			return fmt.Errorf("pull %s: %w", b.cfg.Image, werr)
		}
	}
	_, err := b.ensureNetwork(ctx)
	return err
}

func (b *engine) ensureNetwork(ctx context.Context) (netip.Addr, error) {
	b.netMu.Lock()
	defer b.netMu.Unlock()
	if b.gateway.IsValid() {
		return b.gateway, nil
	}
	no := false
	_, err := b.cli.NetworkCreate(ctx, b.cfg.Network, client.NetworkCreateOptions{
		Driver:     "bridge",
		EnableIPv6: &no,
		Options:    map[string]string{"com.docker.network.bridge.enable_icc": "false"},
		Labels:     b.labels(map[string]string{LabelBuild: "true"}),
	})
	if err != nil && !strings.Contains(err.Error(), "already exists") {
		return netip.Addr{}, fmt.Errorf("create network %s: %w", b.cfg.Network, err)
	}
	res, err := b.cli.NetworkInspect(ctx, b.cfg.Network, client.NetworkInspectOptions{})
	if err != nil {
		return netip.Addr{}, fmt.Errorf("inspect network %s: %w", b.cfg.Network, err)
	}
	if res.Network.Labels[LabelBuild] != "true" {
		return netip.Addr{}, fmt.Errorf("network %s exists but was not made by the control plane; choose another name", b.cfg.Network)
	}
	if res.Network.Internal {
		return netip.Addr{}, fmt.Errorf("network %s is internal", b.cfg.Network)
	}
	if res.Network.Options["com.docker.network.bridge.enable_icc"] != "false" {
		return netip.Addr{}, fmt.Errorf("network %s allows traffic between builders", b.cfg.Network)
	}
	for _, c := range res.Network.IPAM.Config {
		if c.Gateway.IsValid() && c.Gateway.Is4() {
			b.gateway = c.Gateway
			return b.gateway, nil
		}
	}
	return netip.Addr{}, fmt.Errorf("network %s has no IPv4 gateway", b.cfg.Network)
}

// blockedRanges are refused inside a builder: everything that is not the public internet.
var blockedRanges = []string{
	"0.0.0.0/8", "10.0.0.0/8", "100.64.0.0/10", "169.254.0.0/16", "172.16.0.0/12",
	"192.0.0.0/24", "192.0.2.0/24", "192.168.0.0/16", "198.18.0.0/15", "198.51.100.0/24",
	"203.0.113.0/24", "224.0.0.0/4", "240.0.0.0/4",
}

func (b *engine) containerName(id string) string {
	id = strings.ReplaceAll(id, "-", "")
	if len(id) > 12 {
		id = id[:12]
	}
	return b.cfg.NamePrefix + "-" + id + "-" + strconv.FormatInt(time.Now().UnixNano()%1_000_000, 36)
}

// labels merges the configured extra labels and the network into l.
func (b *engine) labels(l map[string]string) map[string]string {
	for k, v := range b.cfg.ExtraLabels {
		l[k] = v
	}
	l[LabelNet] = b.cfg.Network
	return l
}

const (
	sock     = "/run/user/1000/buildkit/buildkitd.sock"
	stateDir = "/home/user/.local/share/buildkit"
)

// start creates and starts the builder container and closes its network.
func (b *DockerBuilder) start(ctx context.Context, id string) (string, error) {
	gw, err := b.ensureNetwork(ctx)
	if err != nil {
		return "", err
	}
	l := b.cfg.Limits
	pids := l.PIDs
	name := b.containerName(id)
	tmp := func(size int64, mode string) string {
		return fmt.Sprintf("rw,nosuid,nodev,size=%d,uid=1000,gid=1000,mode=%s", size, mode)
	}
	created, err := b.cli.ContainerCreate(ctx, client.ContainerCreateOptions{
		Name: name,
		Config: &container.Config{
			Image: b.cfg.Image,
			Cmd:   []string{"--addr", "unix://" + sock, "--oci-worker-no-process-sandbox"},
			Labels: b.labels(map[string]string{
				LabelBuild: "true", LabelBuildID: id, LabelStarted: strconv.FormatInt(time.Now().Unix(), 10),
			}),
		},
		HostConfig: &container.HostConfig{
			NetworkMode: container.NetworkMode(b.cfg.Network),
			Resources: container.Resources{
				Memory: l.MemoryBytes, MemorySwap: l.MemoryBytes, NanoCPUs: int64(l.CPUs * 1e9), PidsLimit: &pids,
			},
			// Rootless BuildKit needs user namespaces, which the default seccomp and
			// AppArmor profiles forbid. Everything else stays restricted.
			SecurityOpt: []string{"seccomp=unconfined", "apparmor=unconfined"},
			CapDrop:     []string{"ALL"},
			CapAdd:      []string{"SETUID", "SETGID"}, // newuidmap and newgidmap
			DNS:         b.cfg.DNS,
			Sysctls:     map[string]string{"net.ipv6.conf.all.disable_ipv6": "1"},
			// A read-only root; these tmpfs mounts are the only places BuildKit writes.
			ReadonlyRootfs: true,
			Tmpfs: map[string]string{
				stateDir:                      tmp(l.DiskBytes, "700"),
				"/home/user/.local/tmp":       tmp(256<<20, "700"),
				"/tmp":                        tmp(64<<20, "1777"),
				"/run/user/1000":              tmp(16<<20, "700"),
				"/home/user/.cache":           tmp(64<<20, "700"),
				"/home/user/.config/buildkit": tmp(1<<20, "700"),
			},
			LogConfig: container.LogConfig{Type: "json-file", Config: map[string]string{"max-size": "5m", "max-file": "1"}},
		},
	})
	if err != nil {
		return "", fmt.Errorf("create builder: %w", err)
	}
	if _, err := b.cli.ContainerStart(ctx, created.ID, client.ContainerStartOptions{}); err != nil {
		b.remove(name)
		return "", fmt.Errorf("start builder: %w", err)
	}
	if err := b.closeNetwork(ctx, name, gw); err != nil {
		b.remove(name)
		return "", err
	}
	return name, nil
}

// closeNetwork adds the refusing routes, from a helper that shares the builder's
// network namespace. The builder itself never holds NET_ADMIN, and build steps
// run as an unprivileged user inside a user namespace, so they cannot undo it.
func (b *engine) closeNetwork(ctx context.Context, builder string, gw netip.Addr) error {
	return b.closeNetworkWith(ctx, builder, gw, nil, nil)
}

// closeNetworkWith is closeNetwork plus more commands for the same helper to run after the routes are closed
// (the Firecracker builder wires its VM's network there, last, so that the VM never has a moment of open access),
// and devices the helper needs.
func (b *engine) closeNetworkWith(ctx context.Context, builder string, gw netip.Addr, after []string, devices []container.DeviceMapping) error {
	routes := append(append([]string{}, blockedRanges...), gw.String()+"/32")
	script := "set -e\nfor r in " + strings.Join(routes, " ") + "; do ip route add prohibit $r; done\n" +
		"test \"$(ip route show | grep -c '^prohibit')\" -eq " + strconv.Itoa(len(routes)) + "\n" + strings.Join(after, "\n") + "\n"
	res, err := b.cli.ContainerCreate(ctx, client.ContainerCreateOptions{
		Config: &container.Config{
			Image: b.cfg.Image, User: "0", Entrypoint: []string{"/bin/sh", "-c"}, Cmd: []string{script},
			Labels: b.labels(map[string]string{LabelBuild: "true"}),
		},
		HostConfig: &container.HostConfig{
			NetworkMode: container.NetworkMode("container:" + builder),
			CapDrop:     []string{"ALL"}, CapAdd: []string{"NET_ADMIN"},
			Resources:      container.Resources{Memory: 64 << 20, MemorySwap: 64 << 20, Devices: devices},
			ReadonlyRootfs: true,
		},
	})
	if err != nil {
		return fmt.Errorf("create network helper: %w", err)
	}
	defer b.remove(res.ID)
	if _, err := b.cli.ContainerStart(ctx, res.ID, client.ContainerStartOptions{}); err != nil {
		return fmt.Errorf("start network helper: %w", err)
	}
	w := b.cli.ContainerWait(ctx, res.ID, client.ContainerWaitOptions{Condition: container.WaitConditionNotRunning})
	select {
	case r := <-w.Result:
		if r.StatusCode != 0 {
			return fmt.Errorf("closing the builder's network failed (exit %d): %s", r.StatusCode, b.tail(ctx, res.ID, 5))
		}
	case err := <-w.Error:
		return fmt.Errorf("network helper: %w", err)
	case <-ctx.Done():
		return ctx.Err()
	}
	return nil
}

func (b *engine) tail(ctx context.Context, id string, n int) string {
	r, err := b.cli.ContainerLogs(ctx, id, client.ContainerLogsOptions{ShowStdout: true, ShowStderr: true, Tail: strconv.Itoa(n)})
	if err != nil {
		return ""
	}
	defer func() { _ = r.Close() }()
	data, _ := io.ReadAll(io.LimitReader(r, 4096))
	return strings.TrimSpace(string(data))
}

// remove force-removes a container with its volumes, whatever the state of the caller's context.
func (b *engine) remove(id string) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if _, err := b.cli.ContainerRemove(ctx, id, client.ContainerRemoveOptions{Force: true, RemoveVolumes: true}); err != nil &&
		!strings.Contains(err.Error(), "No such container") {
		b.log.Warn("remove builder container", "container", id, "err", err)
	}
}

// died reports how the builder container ended, for classifying a failure.
func (b *engine) state(name string) (running, oom bool, exit int) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	res, err := b.cli.ContainerInspect(ctx, name, client.ContainerInspectOptions{})
	if err != nil || res.Container.State == nil {
		return false, false, -1
	}
	st := res.Container.State
	return st.Running, st.OOMKilled, st.ExitCode
}

// Sweep removes builder containers left by a crashed worker. live says which of
// the given build ids some worker is still running; containers younger than
// grace are left alone so a build that is just starting is never removed.
func (b *engine) Sweep(ctx context.Context, grace time.Duration, live func(ctx context.Context, ids []string) (map[string]bool, error)) (int, error) {
	list, err := b.cli.ContainerList(ctx, client.ContainerListOptions{All: true, Filters: make(client.Filters).Add("label", LabelBuild+"=true").Add("label", LabelNet+"="+b.cfg.Network)})
	if err != nil {
		return 0, err
	}
	type cand struct{ id, build string }
	var cands []cand
	var ids []string
	for _, c := range list.Items {
		started, _ := strconv.ParseInt(c.Labels[LabelStarted], 10, 64)
		if started == 0 || time.Since(time.Unix(started, 0)) < grace {
			continue
		}
		cands = append(cands, cand{c.ID, c.Labels[LabelBuildID]})
		ids = append(ids, c.Labels[LabelBuildID])
	}
	if len(cands) == 0 {
		return 0, nil
	}
	alive, err := live(ctx, ids)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, c := range cands {
		if !alive[c.build] {
			b.remove(c.id)
			n++
		}
	}
	return n, nil
}

// scratchFull reports whether the builder's scratch space is (nearly) full, which
// is how a step that wrote too much shows up: its own error is only "exit code 1".
func (b *DockerBuilder) dockerScratchFull(ctx context.Context, name string) bool {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "docker", "exec", name, "df", "-P", "-k", stateDir).Output() //nolint:gosec // fixed arguments; name is ours
	if err != nil {
		return false
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	f := strings.Fields(lines[len(lines)-1])
	if len(f) < 5 {
		return false
	}
	pct, err := strconv.Atoi(strings.TrimSuffix(f[4], "%"))
	return err == nil && pct >= 97
}
