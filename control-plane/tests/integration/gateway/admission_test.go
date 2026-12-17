package gateway_test

import (
	"context"
	"net"
	"strings"
	"testing"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	pb "transform-deploy/control-plane/gen/deployer/v1"
	"transform-deploy/control-plane/internal/hostadmin"
	"transform-deploy/control-plane/internal/pki"
	"transform-deploy/control-plane/tests/support"
	"transform-deploy/control-plane/tests/support/fakeagent"
)

func code(err error) codes.Code { return status.Code(err) }

func TestAnEnrolledHostConnectsAndGoesOnline(t *testing.T) {
	r := newRig(t)
	h := r.enroll("web-1")
	if r.status(h) != "pending" {
		t.Fatalf("a new host is %s, want pending", r.status(h))
	}
	r.connect(h, &pb.ManagedApp{App: "s-aaaaaaaaaaaa", ContainerId: "c1", Image: "nginx", State: "running"})

	got, _ := r.app.Store.GetHost(context.Background(), h.Host.ID)
	if got.Status != "online" || got.AgentVersion != "fake-1" || got.Hostname != "fakehost" || strings.Join(got.Capabilities, ",") != strings.Join(fakeagent.Capabilities(), ",") || got.LastSeenAt == nil {
		t.Fatalf("%+v", got)
	}
	sess, err := r.app.Store.GetAgentSession(context.Background(), h.Host.ID)
	if err != nil || sess.ReplicaAddr == "" {
		t.Fatalf("no session row: %v", err)
	}
	apps, _ := r.app.Store.ListHostApps(context.Background(), h.Host.ID)
	if len(apps) != 1 || apps[0].App != "s-aaaaaaaaaaaa" || apps[0].State != "running" {
		t.Fatalf("%+v", apps)
	}
	if r.obs.event(h.Host.ID, "connected") == nil {
		t.Fatal("no connected event")
	}
}

func TestRefusals(t *testing.T) {
	r := newRig(t)
	h := r.enroll("web-1")

	t.Run("a certificate for a host that was never enrolled", func(t *testing.T) {
		ghost, err := r.ca.IssueAgent("ghost-1")
		if err != nil {
			t.Fatal(err)
		}
		a := fakeagent.Dial(t, r.app.AgentAddr(), fakeagent.Creds{CertPEM: ghost.CertPEM, KeyPEM: ghost.KeyPEM, CAPEM: r.ca.CertPEM}, fakeagent.Hello("ghost-1"))
		if err := a.WaitAck(); code(err) != codes.PermissionDenied {
			t.Fatalf("%v", err)
		}
	})
	t.Run("a Hello that claims to be someone else", func(t *testing.T) {
		other := r.enroll("web-2")
		a := fakeagent.Dial(t, r.app.AgentAddr(), h.Creds, fakeagent.Hello(other.Host.AgentID))
		if err := a.WaitAck(); code(err) != codes.PermissionDenied {
			t.Fatalf("%v", err)
		}
		if r.status(other) != "pending" {
			t.Fatal("the impersonated host changed state")
		}
	})
	t.Run("a certificate from another CA never gets past the handshake", func(t *testing.T) {
		otherDir, otherCA := support.NewAgentCA(t)
		_ = otherDir
		forged, _ := otherCA.IssueAgent(h.Host.AgentID) // same CN, wrong CA
		a := fakeagent.Dial(t, r.app.AgentAddr(), fakeagent.Creds{CertPEM: forged.CertPEM, KeyPEM: forged.KeyPEM, CAPEM: r.ca.CertPEM}, fakeagent.Hello(h.Host.AgentID))
		if err, ok := a.Closed(10 * time.Second); !ok || err == nil {
			t.Fatalf("forged certificate was accepted (closed=%v err=%v)", ok, err)
		}
		if r.status(h) != "pending" {
			t.Fatal("host state changed")
		}
	})
	t.Run("the gateway's own certificate is not a client certificate", func(t *testing.T) {
		pemCert, _ := readFile(t, r.caDr+"/"+pki.ServerCertFile)
		pemKey, _ := readFile(t, r.caDr+"/"+pki.ServerKeyFile)
		a := fakeagent.Dial(t, r.app.AgentAddr(), fakeagent.Creds{CertPEM: pemCert, KeyPEM: pemKey, CAPEM: r.ca.CertPEM}, fakeagent.Hello(h.Host.AgentID))
		if err, ok := a.Closed(10 * time.Second); !ok || err == nil {
			t.Fatal("a serverAuth-only certificate worked as a client certificate")
		}
	})
	t.Run("no Hello, or something else first", func(t *testing.T) {
		a := fakeagent.Dial(t, r.app.AgentAddr(), h.Creds, nil)
		a.Reply("", &pb.Heartbeat{UnixMs: 1})
		if _, err := a.Next(5 * time.Second); code(err) != codes.InvalidArgument {
			t.Fatalf("%v", err)
		}
	})
	if r.status(h) != "pending" {
		t.Fatal("a refused connection changed the host")
	}
}

func TestSilentConnectionsAreDropped(t *testing.T) {
	r := newRig(t, support.WithEnv("CP_AGENT_HELLO_TIMEOUT", "1s"))
	h := r.enroll("web-1")
	a := fakeagent.Dial(t, r.app.AgentAddr(), h.Creds, nil)
	if _, err := a.Next(10 * time.Second); code(err) != codes.DeadlineExceeded {
		t.Fatalf("%v", err)
	}
}

func TestRotatingTheCertificateRevokesTheOldOne(t *testing.T) {
	r := newRig(t)
	h := r.enroll("web-1")
	first := r.connect(h)
	first.Close()
	eventually(t, 10*time.Second, "offline", func() bool { return r.status(h) == "offline" })

	e, err := hostadmin.Rotate(context.Background(), r.app.Store, r.ca, "web-1")
	if err != nil {
		t.Fatal(err)
	}
	old := fakeagent.Dial(t, r.app.AgentAddr(), h.Creds, fakeagent.Hello(h.Host.AgentID))
	if err := old.WaitAck(); code(err) != codes.PermissionDenied {
		t.Fatalf("the old certificate still works: %v", err)
	}
	fresh := fakeagent.Creds{CertPEM: e.Cert.CertPEM, KeyPEM: e.Cert.KeyPEM, CAPEM: r.ca.CertPEM}
	a := fakeagent.Dial(t, r.app.AgentAddr(), fresh, fakeagent.Hello(h.Host.AgentID))
	if err := a.WaitAck(); err != nil {
		t.Fatalf("the new certificate: %v", err)
	}
}

func TestDisablingAHostDropsItAndKeepsItOut(t *testing.T) {
	r := newRig(t)
	h := r.enroll("web-1")
	a := r.connect(h)
	id := r.submit(h, statusCmd("s-x"))
	cmd := a.Command(5 * time.Second)
	a.Reply(cmd.RequestId, &pb.CommandAccepted{})
	r.waitStatus(id, "accepted")

	if _, err := r.app.Store.SetHostDisabled(context.Background(), setDisabled(h, true)); err != nil {
		t.Fatal(err)
	}
	if err, ok := a.Closed(15 * time.Second); !ok || err == nil {
		t.Fatalf("a disabled host stayed connected")
	}
	if r.status(h) != "disabled" {
		t.Fatalf("status %s", r.status(h))
	}
	if c := r.waitStatus(id, "interrupted"); c.Error == nil {
		t.Fatal("no error recorded")
	}
	b := fakeagent.Dial(t, r.app.AgentAddr(), h.Creds, fakeagent.Hello(h.Host.AgentID))
	if err := b.WaitAck(); code(err) != codes.PermissionDenied {
		t.Fatalf("%v", err)
	}
	if _, err := r.gw.Submit(context.Background(), h.Host.ID, statusCmd("x"), time.Time{}); err == nil {
		t.Fatal("a command was accepted for a disabled host")
	}
}

func TestOversizedMessagesAreRefused(t *testing.T) {
	r := newRig(t)
	h := r.enroll("web-1")
	a := r.connect(h)
	big := make([]byte, 5<<20)
	_ = a.TrySend(&pb.AgentMessage{Payload: &pb.AgentMessage_LogChunk{LogChunk: &pb.LogChunk{Data: big}}})
	if err, ok := a.Closed(10 * time.Second); !ok || code(err) != codes.ResourceExhausted {
		t.Fatalf("closed=%v err=%v", ok, err)
	}
	eventually(t, 10*time.Second, "offline", func() bool { return r.status(h) == "offline" })
}

func TestNonAddressableNamesAreRejectedAtEnrollment(t *testing.T) {
	r := newRig(t)
	for _, bad := range []string{"", "../x", "a b", "a/b", "-x", string(make([]byte, 70)), "x\x00y"} {
		if _, err := hostadmin.Enroll(context.Background(), r.app.Store, r.ca, bad, "", nil); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	if _, err := hostadmin.Enroll(context.Background(), r.app.Store, r.ca, "ok-name", "../evil", nil); err == nil {
		t.Error("a bad agent id was accepted")
	}
	_ = net.IPv4zero
}
