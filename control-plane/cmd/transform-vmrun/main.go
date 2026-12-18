// Command transform-vmrun is the entry point of a build's runner container. The worker starts the container
// with no capabilities and no way to change its own network; a helper that does have them has already wired
// the VM's tap device and closed the routes by the time this program sees the tap device appear.
//
//	transform-vmrun run          make the scratch disk, write Firecracker's configuration, and become Firecracker
//	buildctl dial-stdio          (this program under that name) relay stdin and stdout to BuildKit in the VM
//
// BuildKit's client reaches the VM with `docker exec -i <container> buildctl dial-stdio`, exactly as it reaches
// a BuildKit container, so the worker's connection code is the same for both sandboxes.
package main

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"transform-deploy/control-plane/internal/microvm"
)

const (
	kernel  = "/opt/vm/vmlinux"
	rootfs  = "/opt/vm/rootfs.ext4"
	fcBin   = "/opt/vm/firecracker"
	runDir  = "/run/vm"
	scratch = "/scratch/disk.img"
)

func main() {
	name := filepath.Base(os.Args[0])
	switch {
	case name == "buildctl" && len(os.Args) == 2 && os.Args[1] == "dial-stdio":
		os.Exit(dialStdio())
	case len(os.Args) == 2 && os.Args[1] == "run":
		fatal(run())
	default:
		fmt.Fprintln(os.Stderr, "usage: transform-vmrun run   (or as buildctl: buildctl dial-stdio)")
		os.Exit(2)
	}
}

func fatal(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, "transform-vmrun:", err)
		os.Exit(1)
	}
}

func env(name string) (int, error) {
	n, err := strconv.Atoi(os.Getenv(name))
	if err != nil || n <= 0 {
		return 0, fmt.Errorf("%s must be a positive number", name)
	}
	return n, nil
}

func run() error {
	vcpus, err := env("VM_VCPUS")
	if err != nil {
		return err
	}
	pids, err := env("VM_PIDS")
	if err != nil {
		return err
	}
	memMiB, err := env("VM_MEM_MIB")
	if err != nil {
		return err
	}
	diskMiB, err := env("VM_DISK_MIB")
	if err != nil {
		return err
	}
	var dns []netip.Addr
	for _, s := range strings.Split(os.Getenv("VM_DNS"), ",") {
		a, perr := netip.ParseAddr(strings.TrimSpace(s))
		if perr != nil {
			return fmt.Errorf("VM_DNS: %q is not an address", s)
		}
		dns = append(dns, a)
	}
	m := microvm.Machine{VCPUs: vcpus, PIDs: pids, MemMiB: memMiB, Kernel: kernel, Rootfs: rootfs, Scratch: scratch, VsockUDS: filepath.Join(runDir, "v.sock"), DNS: dns,
		ExtraBootArgs: os.Getenv("VM_BOOT_ARGS")}
	cfg, err := m.Config()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(runDir, 0o700); err != nil {
		return err
	}
	cfgPath := filepath.Join(runDir, "config.json")
	if err := os.WriteFile(cfgPath, cfg, 0o600); err != nil {
		return err
	}
	// The scratch disk: a sparse file the size of the plan's limit, made into an ext4 filesystem. It lives in a
	// size-limited tmpfs that counts against the container's memory, like the Docker builder's scratch space.
	if err := os.Truncate(createFile(scratch), int64(diskMiB)<<20); err != nil {
		return err
	}
	if out, err := exec.CommandContext(context.Background(), "mkfs.ext4", "-q", "-F", "-m", "0", "-O", "^has_journal", scratch).CombinedOutput(); err != nil { //nolint:gosec // fixed arguments
		return fmt.Errorf("making the scratch disk: %w: %s", err, out)
	}
	// The helper creates the tap device last, after the routes are closed: its appearance means the network is safe.
	if err := waitFor("/sys/class/net/"+microvm.Tap, 30*time.Second); err != nil {
		return errors.New("the builder's network was not set up (the tap device never appeared)")
	}
	return syscall.Exec(fcBin, []string{fcBin, "--no-api", "--config-file", cfgPath}, os.Environ()) //nolint:gosec // fixed path
}

func createFile(p string) string {
	f, err := os.OpenFile(p, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0o600) //nolint:gosec // a fixed path in a tmpfs this container owns
	if err != nil {
		fatal(err)
	}
	_ = f.Close()
	return p
}

func waitFor(path string, d time.Duration) error {
	end := time.Now().Add(d)
	for time.Now().Before(end) {
		if _, err := os.Stat(path); err == nil {
			return nil
		}
		time.Sleep(50 * time.Millisecond)
	}
	return errors.New("timed out")
}

func dialStdio() int {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	conn, err := microvm.Dial(ctx, filepath.Join(runDir, "v.sock"), microvm.VsockPort, 10*time.Second)
	if err != nil {
		fmt.Fprintln(os.Stderr, "buildctl dial-stdio:", err)
		return 1
	}
	if err := microvm.Relay(conn, os.Stdin, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "buildctl dial-stdio:", err)
		return 1
	}
	return 0
}
