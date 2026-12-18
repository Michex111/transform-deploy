package build_test

import (
	"net/netip"
	"strings"
	"testing"
	"time"

	"transform-deploy/control-plane/internal/build"
)

var dns = []netip.Addr{netip.MustParseAddr("1.1.1.1")}

func limits() build.Limits {
	return build.Limits{CPUs: 2, MemoryBytes: 6 << 30, DiskBytes: 4 << 30, PIDs: 2048, Timeout: time.Minute}
}

// The runner container is the second wall: a flaw in the VMM must land somewhere that can do very little.
func TestTheRunnerContainerHoldsNothingAVMMEscapeCouldUse(t *testing.T) {
	hc := build.RunnerHostConfig(limits(), 2048, 4096, "cp-build", 108, dns)
	if len(hc.CapDrop) != 1 || hc.CapDrop[0] != "ALL" || len(hc.CapAdd) != 0 {
		t.Errorf("capabilities: drop %v add %v", hc.CapDrop, hc.CapAdd)
	}
	if !hc.ReadonlyRootfs || hc.Privileged || len(hc.Binds) != 0 || len(hc.Mounts) != 0 {
		t.Errorf("read-only %v privileged %v binds %v mounts %v", hc.ReadonlyRootfs, hc.Privileged, hc.Binds, hc.Mounts)
	}
	if len(hc.SecurityOpt) != 1 || hc.SecurityOpt[0] != "no-new-privileges" {
		t.Errorf("security options: %v", hc.SecurityOpt)
	}
	var devs []string
	for _, d := range hc.Devices {
		devs = append(devs, d.PathOnHost)
	}
	if strings.Join(devs, ",") != "/dev/kvm,/dev/net/tun" {
		t.Errorf("devices: %v", devs)
	}
	if hc.NetworkMode != "cp-build" || hc.PidsLimit == nil || *hc.PidsLimit != 256 || hc.NanoCPUs != 2e9 {
		t.Errorf("network %q pids %v cpus %d", hc.NetworkMode, hc.PidsLimit, hc.NanoCPUs)
	}
	// Memory is the guest's, plus the scratch disk (a file in memory), plus the VMM's own overhead; no swap.
	if want := int64(2048+4096)<<20 + 256<<20; hc.Memory != want || hc.MemorySwap != want {
		t.Errorf("memory %d swap %d, want %d", hc.Memory, hc.MemorySwap, want)
	}
	if hc.Tmpfs["/scratch"] == "" || !strings.Contains(hc.Tmpfs["/scratch"], "size=4112m") || !strings.Contains(hc.Tmpfs["/scratch"], "noexec") {
		t.Errorf("scratch tmpfs: %q", hc.Tmpfs["/scratch"])
	}
	if len(hc.GroupAdd) != 1 || hc.GroupAdd[0] != "108" || hc.Sysctls["net.ipv4.ip_forward"] != "1" {
		t.Errorf("group %v sysctls %v", hc.GroupAdd, hc.Sysctls)
	}
}

func TestTheRunnerIsToldTheShapeOfItsVM(t *testing.T) {
	got := strings.Join(build.RunnerEnv(2, 2048, 4096, 2048, []netip.Addr{netip.MustParseAddr("1.1.1.1"), netip.MustParseAddr("8.8.8.8")}), " ")
	for _, want := range []string{"VM_VCPUS=2", "VM_MEM_MIB=2048", "VM_DISK_MIB=4096", "VM_PIDS=2048", "VM_DNS=1.1.1.1,8.8.8.8"} {
		if !strings.Contains(got, want) {
			t.Errorf("want %q in %q", want, got)
		}
	}
}

func TestAGuestsOutOfMemoryMessagesAreRecognized(t *testing.T) {
	for _, msg := range []string{
		"[ 3.1] Out of memory: Killed process 712 (cc1)", "oom-kill:constraint=CONSTRAINT_NONE", "Memory cgroup out of memory: Killed process 9",
	} {
		if !build.ConsoleShowsOOM("boot ok\n" + msg + "\n") {
			t.Errorf("%q not recognized", msg)
		}
	}
	if build.ConsoleShowsOOM("INFO running server on /run/buildkit/buildkitd.sock\nmemory: 1G\n") {
		t.Error("an ordinary log read as out of memory")
	}
}

func TestAFullScratchDiskIsRecognizedFromItsAllocation(t *testing.T) {
	for stat, want := range map[string]bool{
		"479864 512 268435456": true,  // 91.5%: how full a full ext4 image looks, its inode tables never written
		"262144 512 268435456": false, // half
		"2048 512 268435456":   false, // just made
		"garbage":              false,
		"1 512 0":              false,
	} {
		if got := build.DiskFull(stat); got != want {
			t.Errorf("%q: %v, want %v", stat, got, want)
		}
	}
}
