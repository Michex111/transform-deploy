package edge

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"transform-deploy/control-plane/internal/store"
)

// Route is where one hostname goes.
type Route struct {
	Host         string
	Custom       bool // a user's own domain, not <service>-<org>.<platform domain>
	OrgID        uuid.UUID
	ServiceEnvID uuid.UUID
	Org, Service string
	Static       bool
	Suspended    bool   // stopped by a person (or its organization was): answered with 503
	OrgSuspended bool   // the whole organization is suspended
	SpendPaused  bool   // the organization reached its spend limit and asked to be paused
	Sleeping     bool   // idle and paused: the next request wakes it (the Sleep stage holds it meanwhile)
	RedirectTo   string // another hostname of the same service this one only redirects to
	// Sandbox is a port of a running sandbox (<id>-<port>.<sandbox domain>): it has no service environment, so
	// no platform area's configuration applies and nothing is recorded in the request log.
	Sandbox    bool
	OrgRate    int    // requests a second the routers serve for the organization together (0: no limit)
	Upstream   string // host:port of a container service (the first of Upstreams)
	SitePrefix string // object key prefix of a static site
	// Upstreams is every instance of a container service that takes requests, in instance order. A
	// service with one instance has one. Instances being replaced are not in it.
	Upstreams []string
	// ProjectID, Environment and IsDefault say which deployment this is: the environment's name, and whether it is the
	// one on the project's default branch (production).
	ProjectID   uuid.UUID
	Environment string
	IsDefault   bool
	// Env is what the platform areas configured for the service environment (firewall, redirects, protection, ...),
	// shared by all its hostnames. Nil means nothing is configured.
	Env *EnvConfig
	// rr is the round-robin position; it is a pointer so a Route can be copied.
	rr *atomic.Uint64
}

// EnvConfig is what the platform areas configured for one service environment, loaded with the routes so that a
// change takes effect without a deployment. Each area (a ConfigSource) owns one part, by name.
type EnvConfig struct {
	ServiceEnvID uuid.UUID
	parts        map[string]any
}

// NewEnvConfig makes a configuration with the given parts (tests build routes with it).
func NewEnvConfig(serviceEnv uuid.UUID, parts map[string]any) *EnvConfig {
	if parts == nil {
		parts = map[string]any{}
	}
	return &EnvConfig{ServiceEnvID: serviceEnv, parts: parts}
}

// Part returns an area's configuration, or nil.
func (c *EnvConfig) Part(name string) any {
	if c == nil {
		return nil
	}
	return c.parts[name]
}

// ConfigSource loads one area's configuration for every service environment that has one. A source keeps compiled
// state (regular expressions, address sets) across reloads itself, keyed by a version it stores, because a reload
// happens whenever any tenant changes anything.
type ConfigSource interface {
	Name() string
	Load(ctx context.Context, st *store.Store) (map[uuid.UUID]any, error)
}

// candidates is the upstreams in the order a request should try them: round-robin, so that
// consecutive requests start at different instances, and the rest follow in case the first is down.
func (r *Route) candidates() []string {
	n := len(r.Upstreams)
	if n <= 1 || r.rr == nil {
		return r.Upstreams
	}
	start := int((r.rr.Add(1) - 1) % uint64(n)) //nolint:gosec // less than n, a slice length
	out := make([]string, 0, n)
	out = append(out, r.Upstreams[start:]...)
	return append(out, r.Upstreams[:start]...)
}

// Table is an immutable snapshot of all routes.
type Table struct {
	routes map[string]*Route
	At     time.Time
}

// NewTable makes a table from routes (for tests and tools).
func NewTable(routes ...Route) *Table {
	t := &Table{routes: make(map[string]*Route, len(routes)), At: time.Now()}
	for i := range routes {
		r := routes[i]
		if len(r.Upstreams) == 0 && r.Upstream != "" {
			r.Upstreams = []string{r.Upstream}
		}
		r.rr = new(atomic.Uint64)
		t.routes[r.Host] = &r
	}
	return t
}

// Lookup finds the route of a normalized hostname.
func (t *Table) Lookup(host string) (*Route, bool) {
	if t == nil {
		return nil, false
	}
	r, ok := t.routes[host]
	return r, ok
}

// Len is the number of hostnames.
func (t *Table) Len() int {
	if t == nil {
		return 0
	}
	return len(t.routes)
}

// Hosts lists every hostname (for tests and diagnostics).
func (t *Table) Hosts() []string {
	if t == nil {
		return nil
	}
	out := make([]string, 0, len(t.routes))
	for h := range t.routes {
		out = append(out, h)
	}
	return out
}

// SiteKeyPrefix is where a static service environment's files are, under the sites prefix.
func SiteKeyPrefix(sitesPrefix string, org, serviceEnv uuid.UUID) string {
	p := org.String() + "/" + serviceEnv.String()
	if sitesPrefix != "" {
		p = sitesPrefix + "/" + p
	}
	return p
}

// Loader keeps the current Table up to date: it listens for changes and reloads, and reloads on a
// timer whatever happens, because a notification can be lost.
type Loader struct {
	Pool        *pgxpool.Pool
	Store       *store.Store
	Log         *slog.Logger
	SitesPrefix string
	Every       time.Duration
	// Debounce merges a burst of notifications into one reload.
	Debounce time.Duration
	// Sources are the platform areas whose configuration is loaded with the routes.
	Sources []ConfigSource
	// SandboxDomain is where sandboxes' ports are served; empty serves none.
	SandboxDomain string

	table  atomic.Pointer[Table]
	loaded atomic.Int64 // unix nanos of the last good load
	onLoad func(*Table)
}

// Table is the current snapshot (nil before the first load).
func (l *Loader) Table() *Table { return l.table.Load() }

// LastLoad is when routes were last loaded successfully.
func (l *Loader) LastLoad() time.Time {
	n := l.loaded.Load()
	if n == 0 {
		return time.Time{}
	}
	return time.Unix(0, n)
}

// OnLoad registers a function called after each successful load.
func (l *Loader) OnLoad(f func(*Table)) { l.onLoad = f }

// Reload reads every route and swaps the table in. On failure the old table stays.
func (l *Loader) Reload(ctx context.Context) error {
	// The table is as old as the moment its read began: a wake the sleep stage was told of after that is newer.
	at := time.Now()
	rows, err := l.Store.ListRoutes(ctx)
	if err != nil {
		return fmt.Errorf("load routes: %w", err)
	}
	t := &Table{routes: make(map[string]*Route, len(rows)), At: at}
	for _, r := range rows {
		// A service with several instances has a row for each; they follow one another.
		if prev, ok := t.routes[r.Hostname]; ok && !prev.Static && !prev.Suspended {
			if r.UpstreamIp != nil && r.UpstreamPort.Valid {
				prev.Upstreams = append(prev.Upstreams, net.JoinHostPort(r.UpstreamIp.String(), strconv.Itoa(int(r.UpstreamPort.Int32))))
			}
			continue
		}
		rt := &Route{
			Host: r.Hostname, Custom: r.Kind == "custom", OrgID: r.OrgID, ServiceEnvID: r.ServiceEnvID,
			Org: r.OrgSlug, Service: r.ServiceName, Static: r.ServiceType == "static", rr: new(atomic.Uint64),
			OrgRate: int(max(r.OrgRate, 0)), ProjectID: r.ProjectID, Environment: r.EnvironmentName, IsDefault: r.IsDefault,
			Sleeping: r.Sleeping,
		}
		if r.RedirectTo != nil {
			rt.RedirectTo = *r.RedirectTo
		}
		switch {
		case r.Suspended:
			rt.Suspended, rt.OrgSuspended, rt.SpendPaused = true, r.OrgSuspended, r.SpendPaused
		case rt.Static:
			rt.SitePrefix = SiteKeyPrefix(l.SitesPrefix, r.OrgID, r.ServiceEnvID)
		default:
			if r.UpstreamIp == nil || !r.UpstreamPort.Valid {
				continue
			}
			rt.Upstream = net.JoinHostPort(r.UpstreamIp.String(), strconv.Itoa(int(r.UpstreamPort.Int32)))
			rt.Upstreams = []string{rt.Upstream}
		}
		t.routes[r.Hostname] = rt
	}
	if l.SandboxDomain != "" {
		if err := l.sandboxRoutes(ctx, t); err != nil {
			return err
		}
	}
	// Every area's configuration is loaded with the routes; if one cannot be read, the old table stays whole rather
	// than serving routes without, say, their firewall.
	envs := map[uuid.UUID]*EnvConfig{}
	for _, rt := range t.routes {
		if rt.Sandbox {
			continue
		}
		if envs[rt.ServiceEnvID] == nil {
			envs[rt.ServiceEnvID] = NewEnvConfig(rt.ServiceEnvID, nil)
		}
		rt.Env = envs[rt.ServiceEnvID]
	}
	for _, src := range l.Sources {
		parts, err := src.Load(ctx, l.Store)
		if err != nil {
			return fmt.Errorf("load %s: %w", src.Name(), err)
		}
		for id, part := range parts {
			if e := envs[id]; e != nil {
				e.parts[src.Name()] = part
			}
		}
	}
	l.table.Store(t)
	l.loaded.Store(time.Now().UnixNano())
	if l.onLoad != nil {
		l.onLoad(t)
	}
	return nil
}

// sandboxRoutes adds a route for every port of every running sandbox: <32 hex digits of its id>-<port>.<domain>.
// An organization that is suspended keeps the names, answered with 503.
func (l *Loader) sandboxRoutes(ctx context.Context, t *Table) error {
	rows, err := l.Store.ListSandboxRoutes(ctx)
	if err != nil {
		return fmt.Errorf("load sandbox routes: %w", err)
	}
	for _, r := range rows {
		host := strings.ReplaceAll(r.ID.String(), "-", "") + "-" + strconv.Itoa(int(r.ContainerPort)) + "." + l.SandboxDomain
		rt := &Route{Host: host, OrgID: r.OrgID, Org: r.OrgSlug, Service: "sandbox", Sandbox: true, rr: new(atomic.Uint64)}
		if r.OrgSuspended {
			rt.Suspended, rt.OrgSuspended = true, true
		} else {
			if r.HostIp == nil {
				continue
			}
			rt.Upstream = net.JoinHostPort(r.HostIp.String(), strconv.Itoa(int(r.HostPort)))
			rt.Upstreams = []string{rt.Upstream}
		}
		t.routes[host] = rt
	}
	return nil
}

// Run loads routes and keeps them current until ctx ends.
func (l *Loader) Run(ctx context.Context) error {
	if l.Every <= 0 {
		l.Every = time.Minute
	}
	if l.Debounce <= 0 {
		l.Debounce = 200 * time.Millisecond
	}
	poke := make(chan struct{}, 1)
	go l.listen(ctx, poke)

	if err := l.Reload(ctx); err != nil {
		l.Log.ErrorContext(ctx, "edge: first route load failed", "err", err)
	}
	tick := time.NewTicker(l.Every)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-tick.C:
		case <-poke:
			// A deploy changes several rows; wait for the burst to end.
			select {
			case <-time.After(l.Debounce):
			case <-ctx.Done():
				return nil
			}
			select {
			case <-poke:
			default:
			}
		}
		if err := l.Reload(ctx); err != nil {
			l.Log.ErrorContext(ctx, "edge: reload routes", "err", err)
		}
	}
}

// listen holds a connection that LISTENs for route changes and pokes the loop. It reconnects with
// backoff, and pokes after each reconnect because changes in the gap were missed.
func (l *Loader) listen(ctx context.Context, poke chan<- struct{}) {
	backoff := time.Second
	for ctx.Err() == nil {
		err := l.listenOnce(ctx, poke)
		if ctx.Err() != nil {
			return
		}
		l.Log.WarnContext(ctx, "edge: route notifications interrupted", "err", err)
		select {
		case <-time.After(backoff):
		case <-ctx.Done():
			return
		}
		backoff = min(backoff*2, 30*time.Second)
	}
}

func (l *Loader) listenOnce(ctx context.Context, poke chan<- struct{}) error {
	conn, err := l.Pool.Acquire(ctx)
	if err != nil {
		return err
	}
	defer conn.Release()
	if _, err := conn.Exec(ctx, "listen transform_routes"); err != nil {
		return err
	}
	signal := func() {
		select {
		case poke <- struct{}{}:
		default:
		}
	}
	signal() // whatever changed before we listened
	for {
		if _, err := conn.Conn().WaitForNotification(ctx); err != nil {
			if ctx.Err() != nil {
				return nil
			}
			// The connection is poisoned for the pool after an error here; drop it.
			_ = conn.Conn().Close(context.Background())
			return errors.Join(errors.New("wait for notification"), err)
		}
		signal()
	}
}
