package microvm_test

import (
	"encoding/json"
	"net/netip"
	"strings"
	"testing"

	"transform-deploy/control-plane/internal/microvm"
)

func machine() microvm.Machine {
	return microvm.Machine{
		VCPUs: 2, MemMiB: 2048, PIDs: 512, Kernel: "/opt/vm/vmlinux", Rootfs: "/opt/vm/rootfs.ext4", Scratch: "/scratch/disk.img",
		VsockUDS: "/run/vm/v.sock", DNS: []netip.Addr{netip.MustParseAddr("1.1.1.1"), netip.MustParseAddr("8.8.8.8")},
	}
}

type drive struct {
	ID       string `json:"drive_id"`
	Path     string `json:"path_on_host"`
	Root     bool   `json:"is_root_device"`
	ReadOnly bool   `json:"is_read_only"`
}

func TestTheFirecrackerConfigGivesTheGuestOnlyWhatABuildNeeds(t *testing.T) {
	raw, err := machine().Config()
	if err != nil {
		t.Fatal(err)
	}
	var cfg struct {
		Boot    map[string]any `json:"boot-source"`
		Drives  []drive        `json:"drives"`
		Machine map[string]any `json:"machine-config"`
		Nets    []map[string]any
		Vsock   map[string]any `json:"vsock"`
		Rest    map[string]any `json:"-"`
	}
	if err := json.Unmarshal(raw, &cfg); err != nil {
		t.Fatal(err)
	}
	var all map[string]any
	_ = json.Unmarshal(raw, &all)
	// Nothing but these sections: no balloon, no second network card, no extra device.
	for k := range all {
		switch k {
		case "boot-source", "drives", "machine-config", "network-interfaces", "vsock":
		default:
			t.Errorf("unexpected section %q", k)
		}
	}
	if len(cfg.Drives) != 2 {
		t.Fatalf("drives: %+v", cfg.Drives)
	}
	root, scratch := cfg.Drives[0], cfg.Drives[1]
	if !root.Root || !root.ReadOnly || root.Path != "/opt/vm/rootfs.ext4" {
		t.Errorf("the root drive must be the read-only image: %+v", root)
	}
	if scratch.Root || scratch.ReadOnly || scratch.Path != "/scratch/disk.img" {
		t.Errorf("the scratch drive must be the one writable disk: %+v", scratch)
	}
	if cfg.Machine["vcpu_count"] != float64(2) || cfg.Machine["mem_size_mib"] != float64(2048) || cfg.Machine["smt"] != false {
		t.Errorf("machine: %v", cfg.Machine)
	}
	if cfg.Vsock["guest_cid"] != float64(microvm.GuestCID) || cfg.Vsock["uds_path"] != "/run/vm/v.sock" {
		t.Errorf("vsock: %v", cfg.Vsock)
	}
	nets := all["network-interfaces"].([]any)
	if len(nets) != 1 || nets[0].(map[string]any)["host_dev_name"] != microvm.Tap {
		t.Errorf("network: %v", nets)
	}
}

func TestAMachineThatCannotBootIsRefused(t *testing.T) {
	for name, mut := range map[string]func(*microvm.Machine){
		"no vcpus":          func(m *microvm.Machine) { m.VCPUs = 0 },
		"too many vcpus":    func(m *microvm.Machine) { m.VCPUs = 64 },
		"too little memory": func(m *microvm.Machine) { m.MemMiB = 128 },
		"no process limit":  func(m *microvm.Machine) { m.PIDs = 0 },
		"no kernel":         func(m *microvm.Machine) { m.Kernel = "" },
		"no scratch":        func(m *microvm.Machine) { m.Scratch = "" },
		"no resolver":       func(m *microvm.Machine) { m.DNS = nil },
		"private resolver":  func(m *microvm.Machine) { m.DNS = []netip.Addr{netip.MustParseAddr("10.0.0.2")} },
	} {
		m := machine()
		mut(&m)
		if _, err := m.Config(); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestTheGuestIsToldItsNetworkOnTheKernelCommandLine(t *testing.T) {
	args := machine().BootArgs()
	for _, want := range []string{"console=ttyS0", "init=/sbin/transform-vmguest", "tf.ip=10.255.255.2/30", "tf.gw=10.255.255.1", "tf.dns=1.1.1.1,8.8.8.8", "tf.pids=512"} {
		if !strings.Contains(args, want) {
			t.Errorf("want %q in %q", want, args)
		}
	}
	g, err := microvm.ParseCmdline("ro quiet " + args)
	if err != nil {
		t.Fatal(err)
	}
	cmds := g.NetCommands("eth0")
	var joined []string
	for _, c := range cmds {
		joined = append(joined, strings.Join(c, " "))
	}
	got := strings.Join(joined, "; ")
	for _, want := range []string{"ip addr add 10.255.255.2/30 dev eth0", "ip route add default via 10.255.255.1 dev eth0"} {
		if !strings.Contains(got, want) {
			t.Errorf("want %q in %q", want, got)
		}
	}
	if g.ResolvConf() != "nameserver 1.1.1.1\nnameserver 8.8.8.8\n" || g.PIDs != 512 {
		t.Errorf("%q %d", g.ResolvConf(), g.PIDs)
	}
}

func TestAGuestWithoutOrWithBadSettingsDoesNotStartTheNetwork(t *testing.T) {
	for name, line := range map[string]string{
		"nothing":            "console=ttyS0",
		"no gateway":         "tf.ip=10.255.255.2/30 tf.dns=1.1.1.1 tf.pids=100",
		"gateway elsewhere":  "tf.ip=10.255.255.2/30 tf.gw=10.0.0.1 tf.dns=1.1.1.1 tf.pids=100",
		"ipv6":               "tf.ip=fd00::2/64 tf.gw=fd00::1 tf.dns=1.1.1.1 tf.pids=100",
		"no resolver":        "tf.ip=10.255.255.2/30 tf.gw=10.255.255.1 tf.pids=100",
		"resolver not an ip": "tf.ip=10.255.255.2/30 tf.gw=10.255.255.1 tf.dns=dns.google tf.pids=100",
		"no process limit":   "tf.ip=10.255.255.2/30 tf.gw=10.255.255.1 tf.dns=1.1.1.1",
		"tiny process limit": "tf.ip=10.255.255.2/30 tf.gw=10.255.255.1 tf.dns=1.1.1.1 tf.pids=2",
	} {
		if _, err := microvm.ParseCmdline(line); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}
