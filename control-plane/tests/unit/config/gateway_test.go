package config_test

import (
	"strings"
	"testing"
	"time"
)

func gw() map[string]string {
	m := base()
	m["CP_AGENT_ADDR"] = "0.0.0.0:7443"
	m["CP_AGENT_CA_DIR"] = "/etc/cp/ca"
	return m
}

func TestGatewayIsOffByDefault(t *testing.T) {
	c, err := load(base())
	if err != nil || c.Gateway.Enabled() {
		t.Fatalf("%v %+v", err, c.Gateway)
	}
}

func TestGatewayDefaultsAndValidation(t *testing.T) {
	c, err := load(gw())
	if err != nil || !c.Gateway.Enabled() || c.Gateway.HeartbeatTimeout != 45*time.Second || c.Gateway.HelloTimeout != 10*time.Second {
		t.Fatalf("%v %+v", err, c.Gateway)
	}
	for name, tc := range map[string]struct {
		mut  func(map[string]string)
		want string
	}{
		"no CA dir":           {func(m map[string]string) { delete(m, "CP_AGENT_CA_DIR") }, "CP_AGENT_CA_DIR is required"},
		"CA dir without addr": {func(m map[string]string) { delete(m, "CP_AGENT_ADDR") }, "CP_AGENT_ADDR is required"},
		"tiny heartbeat":      {func(m map[string]string) { m["CP_AGENT_HEARTBEAT_TIMEOUT"] = "1s" }, "at least 5s"},
		"tiny hello":          {func(m map[string]string) { m["CP_AGENT_HELLO_TIMEOUT"] = "10ms" }, "at least 1s"},
		"peer without advertise": {func(m map[string]string) {
			m["CP_PEER_ADDR"] = "10.0.0.1:9000"
			m["CP_PEER_TOKEN"] = strings.Repeat("t", 32)
		}, "go together"},
		"peer with a short token": {func(m map[string]string) {
			m["CP_PEER_ADDR"] = "10.0.0.1:9000"
			m["CP_PEER_ADVERTISE"] = "http://10.0.0.1:9000"
			m["CP_PEER_TOKEN"] = "short"
		}, "at least 32"},
		"peer advertise not a url": {func(m map[string]string) {
			m["CP_PEER_ADDR"] = "10.0.0.1:9000"
			m["CP_PEER_ADVERTISE"] = "ftp://x"
			m["CP_PEER_TOKEN"] = strings.Repeat("t", 32)
		}, "http(s) URL"},
	} {
		m := gw()
		tc.mut(m)
		if _, err := load(m); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v, want %q", name, err, tc.want)
		}
	}
	m := gw()
	m["CP_PEER_ADDR"] = "10.0.0.1:9000"
	m["CP_PEER_ADVERTISE"] = "https://cp-1.internal:9000/"
	m["CP_PEER_TOKEN"] = strings.Repeat("t", 32)
	c, err = load(m)
	if err != nil || c.Gateway.PeerAdvertise != "https://cp-1.internal:9000" {
		t.Fatalf("%v %+v", err, c.Gateway)
	}
}

func TestPeerTokenNeverAppearsInTheLoggedConfig(t *testing.T) {
	m := gw()
	m["CP_PEER_ADDR"] = "10.0.0.1:9000"
	m["CP_PEER_ADVERTISE"] = "http://10.0.0.1:9000"
	m["CP_PEER_TOKEN"] = strings.Repeat("TOPSECRET", 5)
	c, err := load(m)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(c.LogValue().String(), "TOPSECRET") {
		t.Fatal("the peer token is in the log value")
	}
}
