// Package opsmetrics exports the state of the platform's queues as Prometheus gauges: what is
// waiting, how long it has waited, and which hosts are up. Counters in the request path say
// how much work was done; these say whether the work is getting done, which is what an
// operator is paged for (a build queue that stopped moving looks perfectly healthy to every
// request counter).
//
// The numbers come from the database with a handful of small aggregate queries, run at most
// once every CacheFor however often Prometheus scrapes. Every replica reports the same
// numbers, so dashboards and alerts should use max() across instances, not sum().
package opsmetrics

import (
	"context"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"
)

// Collector implements prometheus.Collector over a database pool.
type Collector struct {
	Pool *pgxpool.Pool
	// CacheFor is how long one set of numbers is served (default 10 s).
	CacheFor time.Duration
	// Timeout bounds one refresh (default 3 s).
	Timeout time.Duration

	mu   sync.Mutex
	at   time.Time
	last snapshot
}

type snapshot struct {
	ok          bool
	builds      map[string]float64 // by status
	oldestBuild float64
	deploys     map[string]float64
	oldestDepl  float64
	hosts       map[string]float64
	cmdsOpen    float64
	oldestCmd   float64
	jobs        map[[2]string]float64 // (queue, state)
	discarded   map[string]float64    // by queue, last hour
}

var (
	descBuilds      = prometheus.NewDesc("cp_builds", "Builds waiting or running, by status.", []string{"status"}, nil)
	descOldestBuild = prometheus.NewDesc("cp_oldest_queued_build_age_seconds", "Age of the oldest build still queued (0 when none).", nil, nil)
	descDeploys     = prometheus.NewDesc("cp_deployments", "Deployments not finished, by status.", []string{"status"}, nil)
	descOldestDepl  = prometheus.NewDesc("cp_oldest_pending_deployment_age_seconds", "Age of the oldest deployment still pending (0 when none).", nil, nil)
	descHosts       = prometheus.NewDesc("cp_hosts", "Hosts by status.", []string{"status"}, nil)
	descCmds        = prometheus.NewDesc("cp_agent_commands_open", "Commands to agents that have not reached a final state.", nil, nil)
	descOldestCmd   = prometheus.NewDesc("cp_oldest_open_agent_command_age_seconds", "Age of the oldest open agent command (0 when none).", nil, nil)
	descJobs        = prometheus.NewDesc("cp_jobs", "Background jobs by queue and state (available, running, retryable).", []string{"queue", "state"}, nil)
	descDiscarded   = prometheus.NewDesc("cp_jobs_discarded_last_hour", "Jobs that gave up in the last hour, by queue.", []string{"queue"}, nil)
	descOK          = prometheus.NewDesc("cp_ops_metrics_up", "1 when the last refresh of the queue gauges worked.", nil, nil)
	descPool        = prometheus.NewDesc("cp_db_pool_connections", "Database connections of this process, by state (acquired, idle, max).", []string{"state"}, nil)
	descPoolWait    = prometheus.NewDesc("cp_db_pool_empty_acquires_total", "Times a query had to wait because every connection was in use.", nil, nil)
)

// Describe implements prometheus.Collector.
func (c *Collector) Describe(ch chan<- *prometheus.Desc) {
	for _, d := range []*prometheus.Desc{descBuilds, descOldestBuild, descDeploys, descOldestDepl, descHosts, descCmds,
		descOldestCmd, descJobs, descDiscarded, descOK, descPool, descPoolWait} {
		ch <- d
	}
}

// Collect implements prometheus.Collector.
func (c *Collector) Collect(ch chan<- prometheus.Metric) {
	s := c.refresh()
	g := func(d *prometheus.Desc, v float64, labels ...string) {
		ch <- prometheus.MustNewConstMetric(d, prometheus.GaugeValue, v, labels...)
	}
	if st := c.Pool.Stat(); st != nil {
		g(descPool, float64(st.AcquiredConns()), "acquired")
		g(descPool, float64(st.IdleConns()), "idle")
		g(descPool, float64(st.MaxConns()), "max")
		ch <- prometheus.MustNewConstMetric(descPoolWait, prometheus.CounterValue, float64(st.EmptyAcquireCount()))
	}
	if !s.ok {
		g(descOK, 0)
		return
	}
	g(descOK, 1)
	for k, v := range s.builds {
		g(descBuilds, v, k)
	}
	g(descOldestBuild, s.oldestBuild)
	for k, v := range s.deploys {
		g(descDeploys, v, k)
	}
	g(descOldestDepl, s.oldestDepl)
	for k, v := range s.hosts {
		g(descHosts, v, k)
	}
	g(descCmds, s.cmdsOpen)
	g(descOldestCmd, s.oldestCmd)
	for k, v := range s.jobs {
		g(descJobs, v, k[0], k[1])
	}
	for k, v := range s.discarded {
		g(descDiscarded, v, k)
	}
}

func (c *Collector) refresh() snapshot {
	c.mu.Lock()
	defer c.mu.Unlock()
	every := c.CacheFor
	if every <= 0 {
		every = 10 * time.Second
	}
	if !c.at.IsZero() && time.Since(c.at) < every {
		return c.last
	}
	timeout := c.Timeout
	if timeout <= 0 {
		timeout = 3 * time.Second
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	c.last, c.at = c.read(ctx), time.Now()
	return c.last
}

// zeroStatuses are reported even when nothing is in them, so a gauge that goes to zero is
// seen going to zero rather than vanishing.
var (
	buildStatuses  = []string{"queued", "running"}
	deployStatuses = []string{"pending", "in_progress"}
	hostStatuses   = []string{"pending", "online", "offline", "disabled"}
)

func (c *Collector) read(ctx context.Context) snapshot {
	s := snapshot{builds: map[string]float64{}, deploys: map[string]float64{}, hosts: map[string]float64{},
		jobs: map[[2]string]float64{}, discarded: map[string]float64{}}
	for _, k := range buildStatuses {
		s.builds[k] = 0
	}
	for _, k := range deployStatuses {
		s.deploys[k] = 0
	}
	for _, k := range hostStatuses {
		s.hosts[k] = 0
	}

	count := func(sql string, each func(key string, n float64)) bool {
		rows, err := c.Pool.Query(ctx, sql)
		if err != nil {
			return false
		}
		defer rows.Close()
		for rows.Next() {
			var k string
			var n int64
			if rows.Scan(&k, &n) != nil {
				return false
			}
			each(k, float64(n))
		}
		return rows.Err() == nil
	}
	one := func(sql string, into *float64) bool {
		var v float64
		if err := c.Pool.QueryRow(ctx, sql).Scan(&v); err != nil {
			return false
		}
		*into = v
		return true
	}

	ok := count(`select status, count(*) from builds where status in ('queued','running') group by 1`, func(k string, n float64) { s.builds[k] = n }) &&
		one(`select coalesce(extract(epoch from now() - min(created_at)), 0)::float8 from builds where status = 'queued'`, &s.oldestBuild) &&
		count(`select status, count(*) from deployments where status in ('pending','in_progress') group by 1`, func(k string, n float64) { s.deploys[k] = n }) &&
		one(`select coalesce(extract(epoch from now() - min(created_at)), 0)::float8 from deployments where status = 'pending'`, &s.oldestDepl) &&
		count(`select status, count(*) from hosts group by 1`, func(k string, n float64) { s.hosts[k] = n }) &&
		one(`select count(*)::float8 from agent_commands where status in ('pending','sent','accepted')`, &s.cmdsOpen) &&
		one(`select coalesce(extract(epoch from now() - min(created_at)), 0)::float8 from agent_commands where status in ('pending','sent','accepted')`, &s.oldestCmd) &&
		c.jobs(ctx, &s)
	s.ok = ok
	return s
}

// jobs reads River's table. It tolerates the table not existing (the worker role has not
// migrated yet) by reporting nothing for it, not by failing the other gauges.
func (c *Collector) jobs(ctx context.Context, s *snapshot) bool {
	rows, err := c.Pool.Query(ctx, `select queue, state::text, count(*) from river_job where state in ('available','running','retryable') group by 1,2`)
	if err != nil {
		return true
	}
	for rows.Next() {
		var q, st string
		var n int64
		if rows.Scan(&q, &st, &n) == nil {
			s.jobs[[2]string{q, st}] = float64(n)
		}
	}
	rows.Close()
	rows, err = c.Pool.Query(ctx, `select queue, count(*) from river_job where state = 'discarded' and finalized_at > now() - interval '1 hour' group by 1`)
	if err != nil {
		return true
	}
	for rows.Next() {
		var q string
		var n int64
		if rows.Scan(&q, &n) == nil {
			s.discarded[q] = float64(n)
		}
	}
	rows.Close()
	return true
}
