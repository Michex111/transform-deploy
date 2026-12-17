package support

import (
	"context"
	"fmt"
	"net"
	"testing"
	"time"

	"transform-deploy/control-plane/internal/pki"
)

// NewAgentCA creates a CA directory whose gateway certificate is valid for localhost.
func NewAgentCA(t testing.TB) (dir string, ca *pki.CA) {
	t.Helper()
	dir = t.TempDir() + "/ca"
	ca, err := pki.Init(dir, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	srv, err := ca.IssueServer([]string{"localhost"}, []net.IP{net.ParseIP("127.0.0.1")})
	if err != nil {
		t.Fatal(err)
	}
	if err := pki.WriteNew(dir+"/"+pki.ServerKeyFile, srv.KeyPEM, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := pki.WriteNew(dir+"/"+pki.ServerCertFile, srv.CertPEM, 0o644); err != nil {
		t.Fatal(err)
	}
	return dir, ca
}

// WithGateway turns the agent gateway on (on a free port) with the given CA directory.
func WithGateway(caDir string) AppOption {
	return func(env map[string]string) {
		env["CP_AGENT_ADDR"] = "127.0.0.1:0"
		env["CP_AGENT_CA_DIR"] = caDir
	}
}

// WithPeer turns the peer API on, reachable by other replicas at the returned URL.
func WithPeer(t testing.TB, token string) (AppOption, string) {
	t.Helper()
	ln, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()
	url := fmt.Sprintf("http://%s", addr)
	return func(env map[string]string) {
		env["CP_PEER_ADDR"] = addr
		env["CP_PEER_ADVERTISE"] = url
		env["CP_PEER_TOKEN"] = token
	}, url
}
