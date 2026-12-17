package hostinfo_test

import (
	"strings"
	"testing"

	pb "transform-deploy/control-plane/gen/deployer/v1"
	"transform-deploy/control-plane/internal/hostinfo"
)

func TestAGoodReportIsKept(t *testing.T) {
	r, dropped := hostinfo.Clean(&pb.HostInfo{Cpus: 8, MemTotal: 16 << 30, PrivateIp: "10.1.2.3", Labels: map[string]string{"pool": "prod", "zone": "eu-1"}})
	if dropped {
		t.Fatal("nothing should be dropped")
	}
	if !r.CPUs.Valid || r.CPUs.Int32 != 8 || r.MemTotal == nil || *r.MemTotal != 16<<30 || r.PrivateIP == nil || r.PrivateIP.String() != "10.1.2.3" {
		t.Fatalf("%+v", r)
	}
	if string(r.Labels) != `{"pool":"prod","zone":"eu-1"}` {
		t.Fatalf("%s", r.Labels)
	}
}

func TestWhatTheAgentDoesNotKnowStaysUnknown(t *testing.T) {
	for _, h := range []*pb.HostInfo{nil, {}} {
		r, dropped := hostinfo.Clean(h)
		if dropped || r.CPUs.Valid || r.MemTotal != nil || r.PrivateIP != nil || r.Labels != nil {
			t.Fatalf("%+v %v", r, dropped)
		}
	}
}

func TestNonsenseIsDroppedNotRepaired(t *testing.T) {
	for name, h := range map[string]*pb.HostInfo{
		"too many cpus":   {Cpus: 100000},
		"huge memory":     {MemTotal: 1 << 63},
		"not an ip":       {PrivateIp: "ten dot one"},
		"loopback":        {PrivateIp: "127.0.0.1"},
		"cloud metadata":  {PrivateIp: "169.254.169.254"},
		"multicast":       {PrivateIp: "224.0.0.1"},
		"unspecified":     {PrivateIp: "0.0.0.0"},
		"zone":            {PrivateIp: "fe80::1%eth0"},
		"a bad label":     {Labels: map[string]string{"a b": "c"}},
		"an empty value":  {Labels: map[string]string{"a": ""}},
		"too many labels": {Labels: manyLabels(17)},
		"a long label":    {Labels: map[string]string{strings.Repeat("k", 64): "v"}},
	} {
		r, dropped := hostinfo.Clean(h)
		if !dropped {
			t.Errorf("%s: not reported as dropped", name)
		}
		if r.CPUs.Valid || r.MemTotal != nil || r.PrivateIP != nil || r.Labels != nil {
			t.Errorf("%s: kept %+v", name, r)
		}
	}
}

func TestOneBadFieldDoesNotCostTheOthers(t *testing.T) {
	r, dropped := hostinfo.Clean(&pb.HostInfo{Cpus: 4, PrivateIp: "127.0.0.1", MemTotal: 1 << 30})
	if !dropped || !r.CPUs.Valid || r.MemTotal == nil || r.PrivateIP != nil {
		t.Fatalf("%+v %v", r, dropped)
	}
}

func TestAMappedAddressIsStoredAsIPv4(t *testing.T) {
	r, _ := hostinfo.Clean(&pb.HostInfo{PrivateIp: "::ffff:10.0.0.9"})
	if r.PrivateIP == nil || r.PrivateIP.String() != "10.0.0.9" {
		t.Fatalf("%v", r.PrivateIP)
	}
}

func TestSelectorsMayHaveEmptyValuesButHostLabelsMayNot(t *testing.T) {
	if !hostinfo.ValidLabels(map[string]string{"gpu": ""}, true) || hostinfo.ValidLabels(map[string]string{"gpu": ""}, false) {
		t.Fatal("empty values")
	}
	if !hostinfo.ValidLabels(nil, false) || !hostinfo.ValidLabels(manyLabels(16), false) || hostinfo.ValidLabels(manyLabels(17), false) {
		t.Fatal("count")
	}
}

func manyLabels(n int) map[string]string {
	m := map[string]string{}
	for i := range n {
		m["k"+strings.Repeat("x", i)] = "v"
	}
	return m
}
