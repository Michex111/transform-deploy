// Package hostinfo checks what a host agent says about its machine.
//
// An agent is trusted to be the host it was enrolled as, not to be well behaved:
// everything it reports is bounded and validated before it reaches the database.
package hostinfo

import (
	"encoding/json"
	"net/netip"
	"regexp"

	"github.com/jackc/pgx/v5/pgtype"

	pb "transform-deploy/control-plane/gen/deployer/v1"
)

// Fields an administrator can override by hand.
const (
	FieldCPUs      = "cpus"
	FieldMemTotal  = "mem_total"
	FieldPrivateIP = "private_ip"
	FieldLabels    = "labels"
)

// MaxLabels bounds the labels of one host.
const MaxLabels = 16

var reLabel = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/-]{0,62}$`)

// ValidLabels reports whether m is a set of host labels: at most MaxLabels, each key and value a
// short word of letters, digits and . _ / -. An empty value is allowed when allowEmpty is set
// (a selector uses it to mean "has this label, any value").
func ValidLabels(m map[string]string, allowEmpty bool) bool {
	if len(m) > MaxLabels {
		return false
	}
	for k, v := range m {
		if !reLabel.MatchString(k) || (v == "" && !allowEmpty) || (v != "" && !reLabel.MatchString(v)) {
			return false
		}
	}
	return true
}

// Report is the checked content of a Hello's host description. An invalid or nil field is unknown.
type Report struct {
	CPUs      pgtype.Int4
	MemTotal  *int64
	PrivateIP *netip.Addr
	Labels    []byte // JSON object
}

// Clean validates what an agent reported. Anything out of range or malformed is dropped (the field
// stays unknown), never repaired, and the first return value says whether anything was dropped.
func Clean(h *pb.HostInfo) (r Report, dropped bool) {
	if h == nil {
		return r, false
	}
	if c := h.GetCpus(); c > 0 && c <= 4096 {
		r.CPUs = pgtype.Int4{Int32: int32(c), Valid: true} //nolint:gosec // bounded
	} else if c != 0 {
		dropped = true
	}
	if m := h.GetMemTotal(); m > 0 && m < 1<<62 {
		v := int64(m) //nolint:gosec // bounded
		r.MemTotal = &v
	} else if m != 0 {
		dropped = true
	}
	if s := h.GetPrivateIp(); s != "" {
		if ip, err := netip.ParseAddr(s); err == nil && routable(ip) {
			ip = ip.Unmap()
			r.PrivateIP = &ip
		} else {
			dropped = true
		}
	}
	if len(h.GetLabels()) > 0 {
		if ValidLabels(h.GetLabels(), false) {
			r.Labels, _ = json.Marshal(h.GetLabels())
		} else {
			dropped = true
		}
	}
	return r, dropped
}

// routable is an address another machine could reach: not loopback, link-local (cloud metadata
// lives there), multicast or unspecified.
func routable(ip netip.Addr) bool {
	ip = ip.Unmap()
	return ip.IsValid() && !ip.IsLoopback() && !ip.IsLinkLocalUnicast() && !ip.IsLinkLocalMulticast() && !ip.IsMulticast() && !ip.IsUnspecified() && ip.Zone() == ""
}
