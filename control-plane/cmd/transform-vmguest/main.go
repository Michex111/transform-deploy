// Command transform-vmguest is PID 1 inside a build's microVM. It mounts what a Linux system needs, brings the
// network up from the settings on the kernel command line, mounts the scratch disk where BuildKit keeps its
// state, starts BuildKit, and carries connections from the host (over vsock) to BuildKit's socket. When
// BuildKit ends, it powers the VM off. It has no shell, no login and no way in other than that one port.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"transform-deploy/control-plane/internal/microvm"
)

const (
	bkSock  = "/run/buildkit/buildkitd.sock"
	bkState = "/var/lib/buildkit"
)

func main() {
	if os.Getpid() != 1 {
		fmt.Fprintln(os.Stderr, "transform-vmguest must run as PID 1 of a VM")
		os.Exit(2)
	}
	// The kernel starts init with almost no environment.
	_ = os.Setenv("PATH", "/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin")
	err := boot()
	if err != nil {
		fmt.Fprintln(os.Stderr, "transform-vmguest: fatal:", err)
	}
	unix.Sync()
	// Firecracker has no power button: a guest ends its VM by asking for a restart, which the kernel does through
	// the keyboard controller (reboot=k) and Firecracker takes as the end of the VM.
	_ = unix.Reboot(unix.LINUX_REBOOT_CMD_RESTART)
	select {} // the restart did not happen; do not exit, the kernel would panic
}

func mount(src, dst, fs string, flags uintptr, data string) error {
	if err := os.MkdirAll(dst, 0o755); err != nil { //nolint:gosec // mount points in the guest; its modes are the guest's own
		return err
	}
	if err := unix.Mount(src, dst, fs, flags, data); err != nil {
		return fmt.Errorf("mount %s on %s: %w", fs, dst, err)
	}
	return nil
}

func boot() error {
	const nosuid = unix.MS_NOSUID | unix.MS_NODEV | unix.MS_NOEXEC
	for _, m := range []struct {
		src, dst, fs string
		flags        uintptr
		data         string
	}{
		{"proc", "/proc", "proc", nosuid, ""},
		{"sysfs", "/sys", "sysfs", nosuid, ""},
		{"devtmpfs", "/dev", "devtmpfs", unix.MS_NOSUID, "mode=0755"},
		{"devpts", "/dev/pts", "devpts", unix.MS_NOSUID | unix.MS_NOEXEC, "gid=5,mode=0620,ptmxmode=0666"},
		{"tmpfs", "/dev/shm", "tmpfs", nosuid, "mode=1777"},
		{"tmpfs", "/run", "tmpfs", unix.MS_NOSUID | unix.MS_NODEV, "mode=0755"},
		{"tmpfs", "/tmp", "tmpfs", unix.MS_NOSUID | unix.MS_NODEV, "mode=1777"},
		{"cgroup2", "/sys/fs/cgroup", "cgroup2", nosuid, ""},
	} {
		if err := mount(m.src, m.dst, m.fs, m.flags, m.data); err != nil && !errors.Is(err, unix.EBUSY) {
			return err
		}
	}
	raw, err := os.ReadFile("/proc/cmdline")
	if err != nil {
		return err
	}
	g, err := microvm.ParseCmdline(string(raw))
	if err != nil {
		return err
	}
	for _, c := range g.NetCommands("eth0") {
		if out, err := exec.CommandContext(context.Background(), c[0], c[1:]...).CombinedOutput(); err != nil { //nolint:gosec // built from validated addresses
			return fmt.Errorf("%s: %w: %s", strings.Join(c, " "), err, out)
		}
	}
	if err := os.WriteFile("/run/resolv.conf", []byte(g.ResolvConf()), 0o644); err != nil { //nolint:gosec // world-readable by design
		return err
	}
	// The scratch disk is BuildKit's whole state: layers, caches and the unpacked sources.
	if err := mount("/dev/vdb", bkState, "ext4", unix.MS_NOATIME|unix.MS_NODEV, ""); err != nil {
		return err
	}
	if err := os.MkdirAll("/run/buildkit", 0o700); err != nil {
		return err
	}
	// BuildKit and everything it runs live in one cgroup with a process limit: a fork bomb stops at the
	// limit, and what the build can still do inside the guest is no more than it could in a container.
	cg, err := limitPIDs(g.PIDs)
	if err != nil {
		return err
	}
	defer func() { _ = cg.Close() }()
	// The build steps' cgroups are made under "build" too (BuildKit's cgroup parent), so the process limit is theirs.
	conf := "[worker.oci]\n  defaultCgroupParent = \"build\"\n"
	if err := os.WriteFile("/run/buildkitd.toml", []byte(conf), 0o644); err != nil { //nolint:gosec // world-readable by design
		return err
	}
	bk := exec.CommandContext(context.Background(), "buildkitd", "--config", "/run/buildkitd.toml", "--addr", "unix://"+bkSock, "--root", bkState, "--oci-worker-snapshotter=overlayfs", //nolint:gosec // fixed arguments
		"--oci-worker-net=host", "--containerd-worker=false", "--log-format=text")
	bk.Stdout, bk.Stderr = os.Stdout, os.Stderr
	bk.SysProcAttr = &syscall.SysProcAttr{UseCgroupFD: true, CgroupFD: int(cg.Fd())}
	bk.Env = []string{"PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin", "HOME=/root"}
	if err := bk.Start(); err != nil {
		return err
	}
	// PID 1 is every orphan's parent, so it reaps them all, buildkitd included (exec.Cmd.Wait would lose the race).
	done := make(chan syscall.WaitStatus, 1)
	go reap(bk.Process.Pid, done)
	if err := serveVsock(); err != nil {
		return err
	}
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGTERM, syscall.SIGINT)
	select {
	case ws := <-done:
		return fmt.Errorf("buildkitd ended (exit status %d)", ws.ExitStatus())
	case <-sig:
		return nil
	}
}

// limitPIDs makes the cgroup BuildKit runs in and returns it, open (for clone3's CLONE_INTO_CGROUP).
func limitPIDs(n int) (*os.File, error) {
	const root = "/sys/fs/cgroup"
	if err := os.WriteFile(root+"/cgroup.subtree_control", []byte("+pids +memory +cpu +cpuset +io"), 0o644); err != nil { //nolint:gosec // a kernel control file
		return nil, fmt.Errorf("cgroup controllers: %w", err)
	}
	dir := root + "/build"
	if err := os.Mkdir(dir, 0o755); err != nil { //nolint:gosec // a cgroup directory
		return nil, err
	}
	if err := os.WriteFile(dir+"/pids.max", []byte(strconv.Itoa(n)), 0o644); err != nil { //nolint:gosec // a kernel control file
		return nil, fmt.Errorf("pids.max: %w", err)
	}
	return os.Open(dir)
}

// reap collects the orphans that build steps leave behind and reports when buildkitd itself ends.
func reap(buildkitd int, ended chan<- syscall.WaitStatus) {
	for {
		var ws syscall.WaitStatus
		pid, err := syscall.Wait4(-1, &ws, 0, nil)
		if err != nil {
			time.Sleep(100 * time.Millisecond)
			continue
		}
		if pid == buildkitd {
			ended <- ws
		}
	}
}

// serveVsock accepts connections from the host on microvm.VsockPort and joins each to BuildKit's socket.
func serveVsock() error {
	fd, err := unix.Socket(unix.AF_VSOCK, unix.SOCK_STREAM, 0)
	if err != nil {
		return fmt.Errorf("vsock: %w", err)
	}
	if err := unix.Bind(fd, &unix.SockaddrVM{CID: unix.VMADDR_CID_ANY, Port: microvm.VsockPort}); err != nil {
		return fmt.Errorf("vsock bind: %w", err)
	}
	if err := unix.Listen(fd, 16); err != nil {
		return err
	}
	go func() {
		for {
			cfd, _, err := unix.Accept(fd)
			if err != nil {
				if errors.Is(err, unix.EINTR) {
					continue
				}
				fmt.Fprintln(os.Stderr, "transform-vmguest: vsock accept:", err)
				return
			}
			go serve(cfd)
		}
	}()
	return nil
}

func serve(cfd int) {
	host := os.NewFile(uintptr(cfd), "vsock")
	defer func() { _ = host.Close() }()
	var bk net.Conn
	var err error
	for range 100 { // BuildKit may still be starting
		if bk, err = (&net.Dialer{}).DialContext(context.Background(), "unix", bkSock); err == nil {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if err != nil {
		return
	}
	defer func() { _ = bk.Close() }()
	done := make(chan struct{}, 2)
	go func() { _, _ = io.Copy(bk, host); done <- struct{}{} }()
	go func() { _, _ = io.Copy(host, bk); done <- struct{}{} }()
	<-done
}
