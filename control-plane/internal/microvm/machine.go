package microvm

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"strconv"
	"strings"
)

// Fixed layout of a build's VM. Every build gets its own VM in its own container, so these never collide.
const (
	// VsockPort is the guest port the guest agent listens on and the worker's BuildKit client reaches.
	VsockPort = 1024
	// GuestCID is the guest's vsock address (0 to 2 are reserved).
	GuestCID = 3
	// Tap is the host-side network device the VM's eth0 is wired to.
	Tap = "tap0"
	// GuestMAC is the guest's network address; it is private to the container's network namespace.
	GuestMAC = "AA:FC:00:00:00:01"
	// BootTimeoutDefault is how long a VM may take to answer on its vsock port.
	BootTimeoutDefault = 90
)

// Addresses of the point-to-point network between the container (the VM's gateway) and the VM.
var (
	HostAddr  = netip.MustParseAddr("10.255.255.1")
	GuestAddr = netip.MustParsePrefix("10.255.255.2/30")
	Subnet    = netip.MustParsePrefix("10.255.255.0/30")
)

// Machine is everything Firecracker needs to boot a build's VM.
type Machine struct {
	VCPUs    int
	MemMiB   int
	PIDs     int    // the most processes BuildKit and its build steps may have together, enforced by a cgroup in the guest
	Kernel   string // the guest kernel image
	Rootfs   string // read-only root filesystem image
	Scratch  string // read-write scratch disk image: BuildKit's state directory
	VsockUDS string // where Firecracker creates the unix socket that fronts the guest's vsock
	DNS      []netip.Addr
	// ExtraBootArgs are appended to the kernel command line (tests).
	ExtraBootArgs string
}

// BootArgs is the guest's kernel command line. The guest's address, gateway and resolvers travel on it, so
// the guest needs no DHCP and no secret ever crosses it.
func (m Machine) BootArgs() string {
	dns := make([]string, len(m.DNS))
	for i, a := range m.DNS {
		dns[i] = a.String()
	}
	args := []string{
		"console=ttyS0", "loglevel=4", "init=/sbin/transform-vmguest", "reboot=k", "panic=1", "pci=off", "nomodules", "8250.nr_uarts=1",
		"i8042.noaux", "i8042.nomux", "i8042.nopnp", "i8042.dumbkbd", "random.trust_cpu=on", "cgroup_no_v1=all",
		"tf.ip=" + GuestAddr.String(), "tf.gw=" + HostAddr.String(), "tf.dns=" + strings.Join(dns, ","), "tf.pids=" + strconv.Itoa(m.PIDs),
	}
	if m.ExtraBootArgs != "" {
		args = append(args, m.ExtraBootArgs)
	}
	return strings.Join(args, " ")
}

// Validate refuses a machine that cannot boot.
func (m Machine) Validate() error {
	switch {
	case m.VCPUs < 1 || m.VCPUs > 32:
		return fmt.Errorf("a VM needs between 1 and 32 vCPUs, not %d", m.VCPUs)
	case m.PIDs < 16:
		return fmt.Errorf("a VM needs a process limit of at least 16, not %d", m.PIDs)
	case m.MemMiB < 256:
		return fmt.Errorf("a VM needs at least 256 MiB of memory, not %d", m.MemMiB)
	case m.Kernel == "" || m.Rootfs == "" || m.Scratch == "" || m.VsockUDS == "":
		return errors.New("a VM needs a kernel, a root image, a scratch image and a vsock path")
	case len(m.DNS) == 0:
		return errors.New("a VM needs at least one resolver")
	}
	for _, a := range m.DNS {
		if !a.IsGlobalUnicast() || a.IsPrivate() {
			return fmt.Errorf("resolver %s must be a public address", a)
		}
	}
	return nil
}

type fcDrive struct {
	ID       string `json:"drive_id"`
	Path     string `json:"path_on_host"`
	Root     bool   `json:"is_root_device"`
	ReadOnly bool   `json:"is_read_only"`
}

// Config renders the Firecracker configuration file. The root image is read-only, the scratch disk is the one
// thing the guest may write to, and there is no other device: no second network card, no balloon, no
// serial input.
func (m Machine) Config() ([]byte, error) {
	if err := m.Validate(); err != nil {
		return nil, err
	}
	cfg := map[string]any{
		"boot-source": map[string]any{"kernel_image_path": m.Kernel, "boot_args": m.BootArgs()},
		"drives": []fcDrive{
			{ID: "rootfs", Path: m.Rootfs, Root: true, ReadOnly: true},
			{ID: "scratch", Path: m.Scratch},
		},
		"machine-config":     map[string]any{"vcpu_count": m.VCPUs, "mem_size_mib": m.MemMiB, "smt": false},
		"network-interfaces": []map[string]any{{"iface_id": "eth0", "guest_mac": GuestMAC, "host_dev_name": Tap}},
		"vsock":              map[string]any{"guest_cid": GuestCID, "uds_path": m.VsockUDS},
	}
	return json.MarshalIndent(cfg, "", "  ")
}
