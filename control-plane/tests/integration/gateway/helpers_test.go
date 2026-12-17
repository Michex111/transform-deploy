package gateway_test

import (
	"context"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"transform-deploy/control-plane/internal/agentgw"
	"transform-deploy/control-plane/internal/hostadmin"
	"transform-deploy/control-plane/internal/pki"
	"transform-deploy/control-plane/internal/store/db"
	"transform-deploy/control-plane/tests/support"
	"transform-deploy/control-plane/tests/support/fakeagent"

	pb "transform-deploy/control-plane/gen/deployer/v1"
)

// rig is a control plane with the gateway on, and the CA behind it.
type rig struct {
	t    *testing.T
	app  *support.App
	gw   *agentgw.Gateway
	ca   *pki.CA
	obs  *observer
	caDr string
}

func newRig(t *testing.T, opts ...support.AppOption) *rig {
	t.Helper()
	dir, ca := support.NewAgentCA(t)
	app := support.StartApp(t, append([]support.AppOption{support.WithGateway(dir)}, opts...)...)
	r := &rig{t: t, app: app, gw: app.App.Gateway, ca: ca, obs: &observer{}, caDr: dir}
	r.gw.Observe(r.obs)
	return r
}

// replica starts another control plane on the same database and CA.
func (r *rig) replica(opts ...support.AppOption) *rig {
	r.t.Helper()
	app := support.StartApp(r.t, append([]support.AppOption{support.WithGateway(r.caDr), support.WithDatabase(r.app.DSN)}, opts...)...)
	o := &rig{t: r.t, app: app, gw: app.App.Gateway, ca: r.ca, obs: &observer{}, caDr: r.caDr}
	o.gw.Observe(o.obs)
	return o
}

// host is an enrolled host with credentials.
type host struct {
	Host  db.Host
	Creds fakeagent.Creds
}

func (r *rig) enroll(name string) *host {
	r.t.Helper()
	e, err := hostadmin.Enroll(context.Background(), r.app.Store, r.ca, name, "", nil)
	if err != nil {
		r.t.Fatal(err)
	}
	return &host{Host: e.Host, Creds: fakeagent.Creds{CertPEM: e.Cert.CertPEM, KeyPEM: e.Cert.KeyPEM, CAPEM: r.ca.CertPEM}}
}

// connect dials as the host and waits for the Ack.
func (r *rig) connect(h *host, apps ...*pb.ManagedApp) *fakeagent.Agent {
	r.t.Helper()
	a := fakeagent.Dial(r.t, r.app.AgentAddr(), h.Creds, fakeagent.Hello(h.Host.AgentID, apps...))
	if err := a.WaitAck(); err != nil {
		r.t.Fatalf("connect %s: %v\n%s", h.Host.Name, err, r.app.Logs.String())
	}
	return a
}

func (r *rig) status(h *host) string {
	r.t.Helper()
	got, err := r.app.Store.GetHost(context.Background(), h.Host.ID)
	if err != nil {
		r.t.Fatal(err)
	}
	return got.Status
}

func (r *rig) command(id string) db.AgentCommand {
	r.t.Helper()
	c, err := r.app.Store.GetCommand(context.Background(), id)
	if err != nil {
		r.t.Fatal(err)
	}
	return c
}

// eventually polls until cond holds.
func eventually(t *testing.T, d time.Duration, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(d)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(25 * time.Millisecond)
	}
}

func (r *rig) waitStatus(id, want string) db.AgentCommand {
	r.t.Helper()
	eventually(r.t, 10*time.Second, "command "+want, func() bool { return r.command(id).Status == want })
	return r.command(id)
}

func statusCmd(app string) *pb.ControlMessage {
	return &pb.ControlMessage{Payload: &pb.ControlMessage_ContainerStatus{ContainerStatus: &pb.ContainerStatus{App: app}}}
}

func (r *rig) submit(h *host, cmd *pb.ControlMessage) string {
	r.t.Helper()
	id, err := r.gw.Submit(context.Background(), h.Host.ID, cmd, time.Time{})
	if err != nil {
		r.t.Fatal(err)
	}
	return id
}

// observer records what the gateway reports.
type observer struct {
	mu       sync.Mutex
	commands []db.AgentCommand
	events   []hostEvent
}

type hostEvent struct {
	Host   uuid.UUID
	Kind   string
	Detail map[string]any
}

func (o *observer) CommandChanged(_ context.Context, c db.AgentCommand) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.commands = append(o.commands, c)
}

func (o *observer) HostEvent(_ context.Context, h uuid.UUID, kind string, d map[string]any) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.events = append(o.events, hostEvent{h, kind, d})
}

func (o *observer) statuses(requestID string) []string {
	o.mu.Lock()
	defer o.mu.Unlock()
	var out []string
	for _, c := range o.commands {
		if c.RequestID == requestID {
			out = append(out, c.Status)
		}
	}
	return out
}

func (o *observer) event(h uuid.UUID, kind string) *hostEvent {
	o.mu.Lock()
	defer o.mu.Unlock()
	for i := len(o.events) - 1; i >= 0; i-- {
		if o.events[i].Host == h && o.events[i].Kind == kind {
			e := o.events[i]
			return &e
		}
	}
	return nil
}

func readFile(t *testing.T, path string) ([]byte, error) {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b, nil
}

func setDisabled(h *host, disable bool) db.SetHostDisabledParams {
	return db.SetHostDisabledParams{ID: h.Host.ID, Column2: disable}
}

// dial connects without waiting for the Ack.
func dial(t *testing.T, r *rig, h *host, hello *pb.Hello) *fakeagent.Agent {
	t.Helper()
	return fakeagent.Dial(t, r.app.AgentAddr(), h.Creds, hello)
}
