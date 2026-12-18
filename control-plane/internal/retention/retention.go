package retention

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"

	"transform-deploy/control-plane/internal/blob"
	"transform-deploy/control-plane/internal/entitlements"
	"transform-deploy/control-plane/internal/store/db"
)

// Platform is the scope of rows that belong to no organization.
const Platform = "platform"

// DefaultBatch is how many rows are archived and deleted at a time.
const DefaultBatch = 5000

// table is one table the job expires. scope is the SQL that picks the rows of one scope ($1 is the scope's
// argument), and orgScoped says whether the scopes are organizations (otherwise there is only the platform).
// The strings are fixed here, never built from input.
type table struct {
	name      string
	orgScoped bool
	// nullOrg is true when rows with no organization exist and belong to the platform scope too.
	nullOrg bool
}

var (
	serviceEvents    = table{name: "service_events", orgScoped: true}
	deploymentEvents = table{name: "deployment_events", orgScoped: true}
	auditLog         = table{name: "audit_log", orgScoped: true, nullOrg: true}
	hostEvents       = table{name: "host_events"}
)

// Tables are the tables a scope can be read back from.
var Tables = []string{serviceEvents.name, deploymentEvents.name, auditLog.name, hostEvents.name}

// Runner expires old rows.
type Runner struct {
	Pool    *pgxpool.Pool
	Queries *db.Queries
	// Archive keeps what is deleted. Nil means no object storage is configured.
	Archive blob.Store
	Plans   entitlements.Source
	Log     *slog.Logger
	Metrics *Metrics
	// AuditRetention and HostEventRetention are the platform-wide ages; 0 keeps those tables for ever.
	AuditRetention, HostEventRetention time.Duration
	// WithoutArchive allows deleting when Archive is nil.
	WithoutArchive bool
	// Batch is the rows per batch; DefaultBatch when zero.
	Batch int
	Now   func() time.Time
}

// Report is what one run did.
type Report struct {
	Archived, Deleted int
	// Skipped is true when the run did nothing because there was nowhere to keep a copy.
	Skipped bool
	// Busy is true when another replica holds the lock.
	Busy bool
}

func (r *Runner) now() time.Time {
	if r.Now != nil {
		return r.Now()
	}
	return time.Now()
}

func (r *Runner) batch() int {
	if r.Batch > 0 {
		return r.Batch
	}
	return DefaultBatch
}

// Run does one pass over every table. Replicas may all call it; one works at a time.
func (r *Runner) Run(ctx context.Context) (Report, error) {
	var rep Report
	conn, err := r.Pool.Acquire(ctx)
	if err != nil {
		return rep, err
	}
	defer conn.Release()
	var got bool
	if err := conn.QueryRow(ctx, `select pg_try_advisory_lock(hashtext('retention'))`).Scan(&got); err != nil {
		return rep, err
	}
	if !got {
		rep.Busy = true
		return rep, nil
	}
	defer func() {
		_, _ = conn.Exec(context.WithoutCancel(ctx), `select pg_advisory_unlock(hashtext('retention'))`)
	}()

	if r.Archive == nil && !r.WithoutArchive {
		rep.Skipped = true
		r.Metrics.run("skipped")
		r.Log.WarnContext(ctx, "retention: nothing is deleted because there is no object storage to keep a copy in; configure it, or set CP_RETENTION_WITHOUT_ARCHIVE=true to delete without one")
		return rep, nil
	}

	var errs []error
	note := func(t string, a, d int, err error) {
		rep.Archived += a
		rep.Deleted += d
		r.Metrics.rows(t, a, d)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", t, err))
		}
	}
	now := r.now()
	// The rows that belong to no organization first: its selection must not be able to reach an organization's.
	if r.AuditRetention > 0 {
		a, d, err := r.expire(ctx, auditLog, Platform, uuid.Nil, now.Add(-r.AuditRetention))
		note(auditLog.name, a, d, err)
	}
	orgs, err := r.Queries.ListOrgIDs(ctx)
	if err != nil {
		return rep, err
	}
	for _, org := range orgs {
		p, err := r.Plans.OrgPlan(ctx, org)
		if err != nil {
			errs = append(errs, fmt.Errorf("plan of %s: %w", org, err))
			continue
		}
		if days := p.Limits.EventRetentionDays; days > 0 {
			cutoff := now.Add(-time.Duration(days) * 24 * time.Hour)
			for _, t := range []table{serviceEvents, deploymentEvents} {
				a, d, err := r.expire(ctx, t, org.String(), org, cutoff)
				note(t.name, a, d, err)
			}
		}
		if r.AuditRetention > 0 {
			a, d, err := r.expire(ctx, auditLog, org.String(), org, now.Add(-r.AuditRetention))
			note(auditLog.name, a, d, err)
		}
	}
	if r.HostEventRetention > 0 {
		a, d, err := r.expire(ctx, hostEvents, Platform, uuid.Nil, now.Add(-r.HostEventRetention))
		note(hostEvents.name, a, d, err)
	}
	if err := errors.Join(errs...); err != nil {
		r.Metrics.run("error")
		return rep, err
	}
	r.Metrics.run("ok")
	return rep, nil
}

// where is the condition that picks a scope's expired rows: $1 is the organization (when org is not Nil),
// $2 the cutoff.
func (t table) where(org uuid.UUID) string {
	switch {
	case t.orgScoped && org != uuid.Nil:
		return `org_id = $1 and created_at < $2`
	case t.nullOrg:
		return `org_id is null and $1::uuid is null and created_at < $2`
	default:
		return `$1::uuid is null and created_at < $2`
	}
}

type row struct {
	id      int64
	created time.Time
	raw     []byte
}

// expire archives and deletes the rows of one scope older than cutoff, a batch at a time, and says how many.
func (r *Runner) expire(ctx context.Context, t table, scope string, org uuid.UUID, cutoff time.Time) (archived, deleted int, err error) {
	var arg any
	if org != uuid.Nil {
		arg = org
	}
	for ctx.Err() == nil {
		rows, err := r.Pool.Query(ctx, `select id, created_at, to_jsonb(t) from `+t.name+` t where `+t.where(org)+` order by id limit `+fmt.Sprint(r.batch()), arg, cutoff)
		if err != nil {
			return archived, deleted, err
		}
		var batch []row
		for rows.Next() {
			var x row
			if err := rows.Scan(&x.id, &x.created, &x.raw); err != nil {
				rows.Close()
				return archived, deleted, err
			}
			batch = append(batch, x)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return archived, deleted, err
		}
		if len(batch) == 0 {
			return archived, deleted, nil
		}
		if r.Archive != nil {
			if err := r.archive(ctx, t, scope, batch); err != nil {
				return archived, deleted, fmt.Errorf("archive: %w", err) // nothing is deleted that was not saved
			}
			archived += len(batch)
		}
		ids := make([]int64, len(batch))
		for i, x := range batch {
			ids[i] = x.id
		}
		// By the ids that were written, not by range or by age: rows that arrived meanwhile are not touched.
		if _, err := r.Pool.Exec(ctx, `delete from `+t.name+` where id = any($1)`, ids); err != nil {
			return archived, deleted, err
		}
		deleted += len(batch)
	}
	return archived, deleted, ctx.Err()
}

// archive writes a batch as gzipped NDJSON and records where it went.
func (r *Runner) archive(ctx context.Context, t table, scope string, batch []row) error {
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	oldest, newest := batch[0].created, batch[0].created
	for _, x := range batch {
		if _, err := zw.Write(append(append([]byte(nil), x.raw...), '\n')); err != nil {
			return err
		}
		if x.created.Before(oldest) {
			oldest = x.created
		}
		if x.created.After(newest) {
			newest = x.created
		}
	}
	if err := zw.Close(); err != nil {
		return err
	}
	first, last := batch[0].id, batch[len(batch)-1].id
	// The key depends on what is in the batch and nothing else, so a repeated batch replaces itself.
	key := fmt.Sprintf("archive/%s/%s/%04d/%02d/%d-%d.ndjson.gz", scope, t.name, oldest.UTC().Year(), int(oldest.UTC().Month()), first, last)
	if err := r.Archive.Put(ctx, key, bytes.NewReader(buf.Bytes()), 0); err != nil {
		return err
	}
	return r.Queries.UpsertArchiveBatch(ctx, db.UpsertArchiveBatchParams{
		Scope: scope, TableName: t.name, FirstID: first, LastID: last, RowCount: int32(len(batch)), //nolint:gosec // at most a batch
		OldestAt: oldest, NewestAt: newest, ObjectKey: key,
	})
}

// Fetch writes the archived rows of one scope and table whose created_at falls in [from, to) to w as
// newline-delimited JSON, in id order, each row once.
func Fetch(ctx context.Context, q *db.Queries, store blob.Store, scope, tableName string, from, to time.Time, w func(line []byte) error) (int, error) {
	known := false
	for _, n := range Tables {
		known = known || n == tableName
	}
	if !known {
		return 0, fmt.Errorf("no archived table %q (they are %v)", tableName, Tables)
	}
	batches, err := q.ListArchiveBatches(ctx, db.ListArchiveBatchesParams{Scope: scope, TableName: tableName, NewestAt: from, OldestAt: to})
	if err != nil {
		return 0, err
	}
	seen := map[int64]bool{}
	n := 0
	for _, b := range batches {
		rc, err := store.Get(ctx, b.ObjectKey)
		if err != nil {
			return n, fmt.Errorf("%s: %w", b.ObjectKey, err)
		}
		err = func() error {
			defer func() { _ = rc.Close() }()
			zr, err := gzip.NewReader(rc)
			if err != nil {
				return err
			}
			dec := json.NewDecoder(zr)
			for dec.More() {
				var raw json.RawMessage
				if err := dec.Decode(&raw); err != nil {
					return err
				}
				var head struct {
					ID      int64     `json:"id"`
					Created time.Time `json:"created_at"`
				}
				if err := json.Unmarshal(raw, &head); err != nil {
					return err
				}
				if seen[head.ID] || head.Created.Before(from) || !head.Created.Before(to) {
					continue
				}
				seen[head.ID] = true
				n++
				if err := w(append(append([]byte(nil), raw...), '\n')); err != nil {
					return err
				}
			}
			return nil
		}()
		if err != nil {
			return n, fmt.Errorf("%s: %w", b.ObjectKey, err)
		}
	}
	return n, nil
}

// Metrics are what the job reports.
type Metrics struct {
	rowsTotal *prometheus.CounterVec
	runsTotal *prometheus.CounterVec
	lastOK    prometheus.Gauge
}

// NewMetrics registers the job's metrics. lastOK starts at the time of registration, so that a job that
// never succeeds is reported after the alert's window, not never.
func NewMetrics(reg prometheus.Registerer, now time.Time) *Metrics {
	m := &Metrics{
		rowsTotal: prometheus.NewCounterVec(prometheus.CounterOpts{Name: "cp_retention_rows_total", Help: "Rows archived to object storage and deleted by the retention job."}, []string{"table", "result"}),
		runsTotal: prometheus.NewCounterVec(prometheus.CounterOpts{Name: "cp_retention_runs_total", Help: "Retention runs by result (ok, error, skipped when there is nowhere to keep a copy)."}, []string{"result"}),
		lastOK:    prometheus.NewGauge(prometheus.GaugeOpts{Name: "cp_retention_last_success_timestamp_seconds", Help: "When a retention run last finished without error (or, until then, when the process started)."}),
	}
	m.lastOK.Set(float64(now.Unix()))
	reg.MustRegister(m.rowsTotal, m.runsTotal, m.lastOK)
	return m
}

func (m *Metrics) rows(table string, archived, deleted int) {
	if m == nil {
		return
	}
	m.rowsTotal.WithLabelValues(table, "archived").Add(float64(archived))
	m.rowsTotal.WithLabelValues(table, "deleted").Add(float64(deleted))
}

func (m *Metrics) run(result string) {
	if m == nil {
		return
	}
	m.runsTotal.WithLabelValues(result).Inc()
	if result == "ok" {
		m.lastOK.SetToCurrentTime()
	}
}
