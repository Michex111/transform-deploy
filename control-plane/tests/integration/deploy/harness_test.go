package deploy_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/netip"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	pb "transform-deploy/control-plane/gen/deployer/v1"
	"transform-deploy/control-plane/internal/hostadmin"
	"transform-deploy/control-plane/internal/pki"
	"transform-deploy/control-plane/internal/store/db"
	"transform-deploy/control-plane/tests/support"
	"transform-deploy/control-plane/tests/support/fakeagent"
	"transform-deploy/control-plane/tests/support/fakegithub"
	"transform-deploy/control-plane/tests/support/fakeoidc"
)

const zero = "0000000000000000000000000000000000000000"

// actor is a person with a bearer token.
type actor struct {
	Name string
	ID   uuid.UUID
	*support.Bearer
	Email string
}

func newActor(t *testing.T, app *support.App, name string) *actor {
	t.Helper()
	sub, email := "sub-"+name, name+"@example.test"
	app.IDP.AddUser(fakeoidc.User{Sub: sub, Username: name, Email: email})
	a := &actor{Name: name, Email: email, Bearer: app.Bearer(app.IDP.Access(sub, fakeoidc.Claims{"username": name, "email": email}))}
	r := a.Do("GET", "/api/v1/me", nil)
	if r.Status != 200 {
		t.Fatalf("provision %s: %d %s", name, r.Status, r.Body)
	}
	var me struct{ User struct{ ID uuid.UUID } }
	r.JSON(&me)
	a.ID = me.User.ID
	return a
}

// world is a control plane with a gateway, wired to a fake GitHub that hosts
// the fixture monorepo, connected to the organization "acme".
type world struct {
	t     *testing.T
	app   *support.App
	gh    *fakegithub.Server
	inst  *fakegithub.Installation
	repo  *fakegithub.Repo
	src   *support.Repo
	org   db.Org
	proj  db.Project
	ca    *pki.CA
	caDir string

	owner, dev, viewer, outsider *actor
}

func newWorld(t *testing.T, opts ...support.AppOption) *world {
	t.Helper()
	caDir, ca := support.NewAgentCA(t)
	gh := fakegithub.New(t)
	all := append([]support.AppOption{
		gh.AppOption(), support.WithGateway(caDir),
		support.WithEnv("CP_REGISTRY_ADDR", "registry.test:5000"),
		support.WithEnv("CP_DEPLOY_POLL", "40ms"),
		support.WithEnv("CP_DEPLOY_DRAIN_DELAY", "50ms"),
		support.WithEnv("CP_DEPLOY_QUEUE_TIMEOUT", "30s"),
		support.WithEnv("CP_DEPLOY_TIMEOUT", "30s"),
		support.WithEnv("CP_BLOB_DIR", t.TempDir()),
	}, opts...)
	app := support.StartApp(t, all...)
	currentApp = app
	inst := gh.AddInstallation("acme", "Organization")
	src := support.NewMonorepo(t)
	repo := gh.AddRepo(inst, "acme/shop", src)
	w := &world{t: t, app: app, gh: gh, inst: inst, repo: repo, src: src, ca: ca, caDir: caDir}

	w.owner, w.dev = newActor(t, app, "alice"), newActor(t, app, "dana")
	w.viewer, w.outsider = newActor(t, app, "victor"), newActor(t, app, "olive")
	if r := w.owner.Do("POST", "/api/v1/orgs", map[string]string{"slug": "acme", "name": "Acme"}); r.Status != 201 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	for who, role := range map[*actor]string{w.dev: "developer", w.viewer: "viewer"} {
		if r := w.owner.Do("POST", "/api/v1/orgs/acme/members", map[string]string{"email": who.Email, "role": role}); r.Status != 201 {
			t.Fatalf("%d %s", r.Status, r.Body)
		}
	}
	ctx := context.Background()
	org, err := app.Store.GetOrgBySlug(ctx, "acme")
	must(t, err)
	dbInst, err := app.Store.CreateInstallation(ctx, db.CreateInstallationParams{
		OrgID: org.ID, Provider: "github", InstallationID: inst.ID, AccountLogin: "acme", AccountType: "Organization"})
	must(t, err)
	proj, err := app.Store.CreateProject(ctx, db.CreateProjectParams{
		OrgID: org.ID, InstallationID: dbInst.ID, Provider: "github", RepoID: repo.ID, FullName: "acme/shop", DefaultBranch: "main", ConfigPath: "transform.yaml"})
	must(t, err)
	_, err = app.Store.CreateEnvironment(ctx, db.CreateEnvironmentParams{OrgID: org.ID, ProjectID: proj.ID, Name: "production", Branch: "main"})
	must(t, err)
	w.org, w.proj = org, proj
	return w
}

func must(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func eventually(t *testing.T, d time.Duration, what string, f func() bool) {
	t.Helper()
	deadline := time.Now().Add(d)
	for !f() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s\n%s", what, tailLogs(t))
		}
		time.Sleep(25 * time.Millisecond)
	}
}

var currentApp *support.App

func tailLogs(t *testing.T) string {
	if currentApp == nil {
		return ""
	}
	s := currentApp.Logs.String()
	if len(s) > 6000 {
		s = s[len(s)-6000:]
	}
	return s
}

func (w *world) q(query string, args ...any) *rowScanner {
	return &rowScanner{w: w, query: query, args: args}
}

type rowScanner struct {
	w     *world
	query string
	args  []any
}

func (r *rowScanner) scan(dest ...any) {
	r.w.t.Helper()
	must(r.w.t, r.w.app.Store.Pool.QueryRow(context.Background(), r.query, r.args...).Scan(dest...))
}

func (w *world) count(query string, args ...any) int {
	w.t.Helper()
	var n int
	w.q(query, args...).scan(&n)
	return n
}

// ---------------------------------------------------------------- git

// pushHead sends the push webhook for the source repository moving from before to its head.
func (w *world) pushHead(before string) (sha string, p db.Push) {
	w.t.Helper()
	sha = w.src.Head()
	w.gh.SendPush(w.app.URL, fakegithub.PushEvent{Installation: w.inst, Repo: w.repo, Ref: "refs/heads/main", Before: before, After: sha, Message: "a commit", Pusher: "dev"})
	return sha, w.waitPush(sha)
}

func (w *world) waitPush(sha string) db.Push {
	w.t.Helper()
	var out db.Push
	eventually(w.t, 60*time.Second, "the push to be resolved", func() bool {
		rows, err := w.app.Store.ListPushes(context.Background(), db.ListPushesParams{OrgID: w.org.ID, ProjectID: w.proj.ID, Limit: 100})
		must(w.t, err)
		for _, p := range rows {
			if p.AfterSha == sha && p.Status != "received" && p.Status != "resolving" {
				out = p
				return true
			}
		}
		return false
	})
	if out.Status != "resolved" {
		w.t.Fatalf("push %s ended %s: %v", sha[:8], out.Status, out.Error)
	}
	return out
}

func (w *world) outcomes(p db.Push) map[string]string {
	w.t.Helper()
	rows, err := w.app.Store.ListDecisionsForPushes(context.Background(), db.ListDecisionsForPushesParams{OrgID: w.org.ID, Column2: []uuid.UUID{p.ID}})
	must(w.t, err)
	out := map[string]string{}
	for _, r := range rows {
		out[r.ServiceName] = r.Outcome
	}
	return out
}

// ---------------------------------------------------------------- builds

func fakeDigest(id uuid.UUID) string {
	h := sha256.Sum256([]byte(id.String()))
	return "sha256:" + hex.EncodeToString(h[:])
}

// finishBuild plays the worker for one build: it succeeds, and the deployments that wait for it are planned.
func (w *world) finishBuild(id uuid.UUID) { w.finishBuildAs(id, fakeDigest(id)) }

// finishBuildAs is finishBuild with the artifact the build produced.
func (w *world) finishBuildAs(id uuid.UUID, digest string) {
	w.t.Helper()
	b, err := w.app.Store.GetBuild(context.Background(), id)
	must(w.t, err)
	var typ string
	w.q(`select type from services where id = $1`, b.ServiceID).scan(&typ)
	col, val := "image_digest", digest
	if typ == "static" {
		col, val = "artifact_sha256", strings.TrimPrefix(digest, "sha256:")
	}
	_, err = w.app.Store.Pool.Exec(context.Background(),
		`update builds set status='succeeded', `+col+`=$2, finished_at=now() where id=$1 and status in ('queued','running')`, id, val)
	must(w.t, err)
	must(w.t, w.app.App.Jobs.BuildFinished(context.Background(), id))
}

// buildsOf lists the builds of a service, oldest first.
func (w *world) buildsOf(service string) []db.Build {
	w.t.Helper()
	rows, err := w.app.Store.Pool.Query(context.Background(),
		`select b.id from builds b join services s on s.id = b.service_id where s.name = $1 order by b.created_at, b.id`, service)
	must(w.t, err)
	defer rows.Close()
	var out []db.Build
	for rows.Next() {
		var id uuid.UUID
		must(w.t, rows.Scan(&id))
		b, err := w.app.Store.GetBuild(context.Background(), id)
		must(w.t, err)
		out = append(out, b)
	}
	return out
}

func (w *world) lastBuild(service string) db.Build {
	w.t.Helper()
	bs := w.buildsOf(service)
	if len(bs) == 0 {
		w.t.Fatalf("no builds of %s", service)
	}
	return bs[len(bs)-1]
}

// ---------------------------------------------------------------- service environments and deployments

func (w *world) serviceEnv(service string) db.ServiceEnv {
	w.t.Helper()
	var id uuid.UUID
	w.q(`select se.id from service_envs se join services s on s.id = se.service_id where s.name = $1`, service).scan(&id)
	se, err := w.app.Store.GetServiceEnvForOrg(context.Background(), db.GetServiceEnvForOrgParams{OrgID: w.org.ID, ID: id})
	must(w.t, err)
	return se
}

func (w *world) deployments(service string) []db.Deployment {
	w.t.Helper()
	se := w.serviceEnv(service)
	rows, err := w.app.Store.ListServiceEnvDeployments(context.Background(), db.ListServiceEnvDeploymentsParams{OrgID: w.org.ID, ServiceEnvID: se.ID, Limit: 100})
	must(w.t, err)
	for i, j := 0, len(rows)-1; i < j; i, j = i+1, j-1 {
		rows[i], rows[j] = rows[j], rows[i]
	}
	return rows // oldest first
}

// lastDeployment is the newest deployment of the service, waiting for the first to exist.
func (w *world) lastDeployment(service string) db.Deployment {
	w.t.Helper()
	var ds []db.Deployment
	eventually(w.t, 15*time.Second, "a deployment of "+service, func() bool {
		ds = w.deployments(service)
		return len(ds) > 0
	})
	return ds[len(ds)-1]
}

// settled waits until no deployment is waiting or running.
func (w *world) settled() {
	w.t.Helper()
	eventually(w.t, 20*time.Second, "deployments to settle", func() bool {
		return w.count(`select count(*) from deployments where status in ('pending','in_progress')`) == 0
	})
}

func (w *world) waitStatus(id uuid.UUID, want ...string) db.Deployment {
	w.t.Helper()
	var d db.Deployment
	eventually(w.t, 30*time.Second, fmt.Sprintf("deployment %s to be %v", id, want), func() bool {
		var err error
		d, err = w.app.Store.GetDeployment(context.Background(), id)
		must(w.t, err)
		for _, s := range want {
			if d.Status == s {
				return true
			}
		}
		return false
	})
	return d
}

func (w *world) events(id uuid.UUID) []string {
	rows, err := w.app.Store.ListDeploymentEvents(context.Background(), db.ListDeploymentEventsParams{OrgID: w.org.ID, DeploymentID: id, Limit: 500})
	must(w.t, err)
	var out []string
	for _, e := range rows {
		out = append(out, e.Kind+": "+e.Message)
	}
	return out
}

// ---------------------------------------------------------------- hosts

type host struct {
	w     *world
	Host  db.Host
	Agent *fakeagent.Agent
	creds fakeagent.Creds
}

type hostOpt func(*db.UpdateHostSettingsParams)

func labels(kv ...string) hostOpt {
	return func(p *db.UpdateHostSettingsParams) {
		m := map[string]string{}
		for i := 0; i+1 < len(kv); i += 2 {
			m[kv[i]] = kv[i+1]
		}
		p.Labels, _ = json.Marshal(m)
		p.Overridden = append(p.Overridden, "labels")
	}
}

func capacity(cpus int32, memMiB int64) hostOpt {
	return func(p *db.UpdateHostSettingsParams) {
		p.Cpus.Int32, p.Cpus.Valid = cpus, true
		m := memMiB << 20
		p.MemTotal = &m
		p.Overridden = append(p.Overridden, "cpus", "mem_total")
	}
}

// privateIP gives the host an address on this machine other than 127.0.0.1, so that two hosts can both publish
// a service on the same port, as two real machines can.
func privateIP(addr string) hostOpt {
	return func(p *db.UpdateHostSettingsParams) {
		ip := netip.MustParseAddr(addr)
		p.PrivateIp = &ip
		p.Overridden = append(p.Overridden, "private_ip")
	}
}

// reporting makes the host's agent describe the machine in its Hello.
func reporting(info *pb.HostInfo) hostOpt {
	return func(p *db.UpdateHostSettingsParams) { reports.Store(p.ID, info) }
}

// capabilities makes the host's agent advertise only these (an older agent, say).
func capabilities(list ...string) hostOpt {
	return func(p *db.UpdateHostSettingsParams) { advertised.Store(p.ID, list) }
}

// advertised is the capabilities of the hosts whose agents say less than a current one.
var advertised sync.Map // uuid.UUID -> []string

// reports is what each enrolled host's fake agent says about itself.
var reports sync.Map // uuid.UUID -> *pb.HostInfo

// addHost enrolls a host and connects it as a scriptable agent.
func (w *world) addHost(name string, opts ...hostOpt) *host {
	w.t.Helper()
	h := w.enroll(name, opts...)
	h.connect()
	return h
}

func (w *world) enroll(name string, opts ...hostOpt) *host {
	w.t.Helper()
	e, err := hostadmin.Enroll(context.Background(), w.app.Store, w.ca, name, "", nil)
	must(w.t, err)
	p := db.UpdateHostSettingsParams{ID: e.Host.ID, Labels: []byte("{}"), Overridden: []string{}}
	for _, o := range opts {
		o(&p)
	}
	h, err := w.app.Store.UpdateHostSettings(context.Background(), p)
	must(w.t, err)
	return &host{w: w, Host: h, creds: fakeagent.Creds{CertPEM: e.Cert.CertPEM, KeyPEM: e.Cert.KeyPEM, CAPEM: w.ca.CertPEM}}
}

func (h *host) connect() {
	h.w.t.Helper()
	hello := fakeagent.Hello(h.Host.AgentID)
	if info, ok := reports.Load(h.Host.ID); ok {
		hello.Host = info.(*pb.HostInfo)
	}
	if caps, ok := advertised.Load(h.Host.ID); ok {
		hello.Capabilities = caps.([]string)
	}
	a := fakeagent.Dial(h.w.t, h.w.app.AgentAddr(), h.creds, hello)
	if err := a.WaitAck(); err != nil {
		h.w.t.Fatalf("connect %s: %v", h.Host.Name, err)
	}
	h.Agent = a
	eventually(h.w.t, 5*time.Second, h.Host.Name+" to be online", func() bool {
		got, _ := h.w.app.Store.GetHost(context.Background(), h.Host.ID)
		return got.Status == "online"
	})
}

func (h *host) disconnect() {
	h.w.t.Helper()
	h.Agent.Close()
	eventually(h.w.t, 10*time.Second, h.Host.Name+" to be offline", func() bool {
		got, _ := h.w.app.Store.GetHost(context.Background(), h.Host.ID)
		return got.Status != "online"
	})
}

// next waits for the next command sent to the host.
func (h *host) next() *pb.ControlMessage {
	h.w.t.Helper()
	return h.Agent.Command(20 * time.Second)
}

// nothing asserts that no command arrives within d.
func (h *host) nothing(d time.Duration) {
	h.w.t.Helper()
	if m, err := h.Agent.Next(d); err == nil {
		h.w.t.Fatalf("%s was sent an unexpected command: %v", h.Host.Name, m)
	}
}

func (h *host) accept(cmd *pb.ControlMessage) {
	h.w.t.Helper()
	h.Agent.Reply(cmd.RequestId, &pb.CommandAccepted{})
}

// succeed answers a deploy command the way a healthy agent does.
func (h *host) succeed(cmd *pb.ControlMessage) {
	h.w.t.Helper()
	h.accept(cmd)
	h.Agent.Reply(cmd.RequestId, &pb.Progress{Phase: "pulling", Detail: "image"})
	h.Agent.Reply(cmd.RequestId, &pb.Progress{Phase: "health_check"})
	if dc := cmd.GetDeployContainer(); dc != nil {
		h.Agent.Reply(cmd.RequestId, &pb.CommandResult{Summary: "deployed", Detail: &pb.CommandResult_Deploy{Deploy: &pb.DeployResult{ContainerId: "c1", Image: dc.Image}}})
		return
	}
	h.Agent.Reply(cmd.RequestId, &pb.CommandResult{Summary: "published", Detail: &pb.CommandResult_StaticSite{StaticSite: &pb.StaticSiteResult{Uploaded: 3}}})
}

func (h *host) fail(cmd *pb.ControlMessage, code pb.ErrorCode, msg, detail string) {
	h.w.t.Helper()
	h.accept(cmd)
	h.Agent.Reply(cmd.RequestId, &pb.CommandError{Code: code, Message: msg, Detail: detail})
}

// ---------------------------------------------------------------- variables

func (w *world) setEnv(service string, who *actor, vars ...[3]string) *support.Reply {
	w.t.Helper()
	se := w.serviceEnv(service)
	var set []map[string]any
	for _, v := range vars {
		set = append(set, map[string]any{"key": v[0], "value": v[1], "secret": v[2] == "secret"})
	}
	return who.Do("PATCH", "/api/v1/orgs/acme/service-envs/"+se.ID.String()+"/env", map[string]any{"set": set})
}

// secrets gives the api service the secret its spec declares.
func (w *world) giveAPISecrets() {
	w.t.Helper()
	if r := w.setEnv("api", w.owner, [3]string{"DATABASE_URL", "postgres://app:s3cr3t-pw@db.internal/app", "secret"}); r.Status != 200 {
		w.t.Fatalf("%d %s", r.Status, r.Body)
	}
}

// build reads a build again.
func (w *world) build(id uuid.UUID) db.Build {
	w.t.Helper()
	b, err := w.app.Store.GetBuild(context.Background(), id)
	must(w.t, err)
	return b
}
