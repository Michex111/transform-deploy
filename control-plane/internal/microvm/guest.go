package microvm

import (
	"errors"
	"fmt"
	"net/netip"
	"strconv"
	"strings"
)

// GuestNet is the network settings the guest reads from its kernel command line.
type GuestNet struct {
	Addr    netip.Prefix
	Gateway netip.Addr
	DNS     []netip.Addr
	PIDs    int
}

// ParseCmdline reads the tf.* settings out of /proc/cmdline. A missing or malformed one is an error: a
// guest with a network of its own choosing would defeat the routes the host closed.
func ParseCmdline(cmdline string) (GuestNet, error) {
	var g GuestNet
	var haveIP, haveGW bool
	for _, f := range strings.Fields(cmdline) {
		k, v, ok := strings.Cut(f, "=")
		if !ok {
			continue
		}
		switch k {
		case "tf.ip":
			p, err := netip.ParsePrefix(v)
			if err != nil || !p.Addr().Is4() {
				return g, fmt.Errorf("tf.ip=%q is not an IPv4 address with a prefix length", v)
			}
			g.Addr, haveIP = p, true
		case "tf.gw":
			a, err := netip.ParseAddr(v)
			if err != nil || !a.Is4() {
				return g, fmt.Errorf("tf.gw=%q is not an IPv4 address", v)
			}
			g.Gateway, haveGW = a, true
		case "tf.pids":
			n, err := strconv.Atoi(v)
			if err != nil || n < 16 {
				return g, fmt.Errorf("tf.pids=%q is not a process limit of at least 16", v)
			}
			g.PIDs = n
		case "tf.dns":
			for _, s := range strings.Split(v, ",") {
				a, err := netip.ParseAddr(s)
				if err != nil {
					return g, fmt.Errorf("tf.dns: %q is not an address", s)
				}
				g.DNS = append(g.DNS, a)
			}
		}
	}
	switch {
	case !haveIP || !haveGW:
		return g, errors.New("the kernel command line has no tf.ip and tf.gw")
	case !g.Addr.Masked().Contains(g.Gateway):
		return g, fmt.Errorf("the gateway %s is not on the guest's network %s", g.Gateway, g.Addr.Masked())
	case len(g.DNS) == 0:
		return g, errors.New("the kernel command line has no tf.dns")
	case g.PIDs == 0:
		return g, errors.New("the kernel command line has no tf.pids")
	}
	return g, nil
}

// NetCommands are the commands (as argument lists, for busybox) that bring the guest's network up.
func (g GuestNet) NetCommands(iface string) [][]string {
	return [][]string{
		{"ip", "link", "set", "lo", "up"},
		{"ip", "addr", "add", g.Addr.String(), "dev", iface},
		{"ip", "link", "set", iface, "up"},
		{"ip", "route", "add", "default", "via", g.Gateway.String(), "dev", iface},
	}
}

// ResolvConf is the content of the guest's /etc/resolv.conf.
func (g GuestNet) ResolvConf() string {
	var b strings.Builder
	for _, a := range g.DNS {
		b.WriteString("nameserver " + a.String() + "\n")
	}
	return b.String()
}
