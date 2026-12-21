package requestlog

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"transform-deploy/control-plane/internal/entitlements"
)

// Retention says how many days of the request log an organization keeps. found=false means the organization no
// longer exists. Zero or a negative number keeps everything.
type Retention func(ctx context.Context, org uuid.UUID) (days int, found bool, err error)

// PlanRetention keeps what the organization's plan says observability keeps (metrics_retention_days).
func PlanRetention(src entitlements.Source) Retention {
	return func(ctx context.Context, org uuid.UUID) (int, bool, error) {
		p, err := src.OrgPlan(ctx, org)
		if err != nil {
			if isNoRows(err) {
				return 0, false, nil
			}
			return 0, false, err
		}
		return p.Limits.MetricsRetentionDays, true, nil
	}
}

// Thinning says when and how older days are reduced to a sample.
type Thinning struct {
	// RawDays is how many whole days are kept as reported, every request a row; older days are sampled. 0 means 2.
	RawDays int
	// PerHour is how many rows one service environment keeps for each hour of a sampled day. 0 means 360.
	PerHour int
}

// Report is what one run of Maintain did.
type Report struct {
	Made    int   // partitions created
	Sampled int   // days thinned to a sample
	Thinned int64 // rows removed by sampling (their weight moved to the rows kept)
	Deleted int64 // rows removed because the organization's retention ended
	Dropped int   // partitions dropped
}

var rePartition = regexp.MustCompile(`^edge_requests_(\d{8})$`)

// Maintain makes the partitions for today and the next two days, thins days older than the raw window to a weighted
// sample, deletes each organization's rows when its plan stops keeping them, and drops empty partitions. Replicas may
// all call it; one works at a time.
func (s *Store) Maintain(ctx context.Context, retention Retention, thin Thinning) (Report, error) {
	var rep Report
	if thin.RawDays <= 0 {
		thin.RawDays = 2
	}
	if thin.PerHour <= 0 {
		thin.PerHour = 360
	}
	conn, err := s.Pool.Acquire(ctx)
	if err != nil {
		return rep, err
	}
	defer conn.Release()
	var got bool
	if err := conn.QueryRow(ctx, `select pg_try_advisory_lock(hashtext('edge_requests_maintenance'))`).Scan(&got); err != nil {
		return rep, err
	}
	if !got {
		return rep, nil
	}
	defer func() {
		_, _ = conn.Exec(context.WithoutCancel(ctx), `select pg_advisory_unlock(hashtext('edge_requests_maintenance'))`)
	}()

	now := s.now()
	for i := range 3 {
		d := day(now).AddDate(0, 0, i)
		s.mu.Lock()
		known := s.made != nil && s.made[partitionName(d)]
		s.mu.Unlock()
		if err := s.ensure(ctx, d); err != nil {
			return rep, err
		}
		if !known {
			rep.Made++
		}
	}
	names, err := partitions(ctx, s.Pool)
	if err != nil {
		return rep, err
	}
	var errs []error
	for _, name := range names {
		m := rePartition.FindStringSubmatch(name)
		if m == nil {
			continue
		}
		d, err := time.Parse("20060102", m[1])
		if err != nil {
			continue
		}
		end := d.AddDate(0, 0, 1)
		if !end.Before(now) {
			continue // today or ahead
		}
		if err := s.expireDay(ctx, name, end, now, retention, &rep); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", name, err))
			continue
		}
		if end.Before(day(now).AddDate(0, 0, -thin.RawDays+1)) {
			if err := s.sampleDay(ctx, name, d, thin.PerHour, &rep); err != nil {
				errs = append(errs, fmt.Errorf("%s: %w", name, err))
			}
		}
	}
	return rep, errors.Join(errs...)
}

func partitions(ctx context.Context, pool *pgxpool.Pool) ([]string, error) {
	rows, err := pool.Query(ctx, `select c.relname from pg_class c join pg_inherits i on i.inhrelid = c.oid
		join pg_class p on p.oid = i.inhparent where p.relname = 'edge_requests' order by c.relname`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

// expireDay deletes the rows of every organization whose retention no longer covers the day, and drops the partition
// when nothing is left. The partition name comes from the catalog and matched rePartition, so it is safe in SQL.
func (s *Store) expireDay(ctx context.Context, name string, end, now time.Time, retention Retention, rep *Report) error {
	rows, err := s.Pool.Query(ctx, fmt.Sprintf(`select distinct org_id from %s`, name))
	if err != nil {
		return err
	}
	var orgs []uuid.UUID
	for rows.Next() {
		var o uuid.UUID
		if err := rows.Scan(&o); err != nil {
			rows.Close()
			return err
		}
		orgs = append(orgs, o)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	left := len(orgs)
	for _, org := range orgs {
		days, found, err := retention(ctx, org)
		if err != nil {
			return err
		}
		if found && (days <= 0 || !end.Before(day(now).AddDate(0, 0, -days+1))) {
			continue // still kept
		}
		tag, err := s.Pool.Exec(ctx, fmt.Sprintf(`delete from %s where org_id = $1`, name), org)
		if err != nil {
			return err
		}
		rep.Deleted += tag.RowsAffected()
		left--
	}
	if left == 0 {
		if _, err := s.Pool.Exec(ctx, fmt.Sprintf(`drop table if exists %s`, name)); err != nil {
			return err
		}
		if _, err := s.Pool.Exec(ctx, `delete from edge_request_days where day = $1`, end.AddDate(0, 0, -1)); err != nil {
			return err
		}
		s.forget()
		rep.Dropped++
	}
	return nil
}

// sampleDay keeps at most perHour rows for each service environment and hour of the day, chosen at random, and spreads
// the weight of the rows it removes over the rows it keeps so that every group's sum of weights stays the same.
func (s *Store) sampleDay(ctx context.Context, name string, d time.Time, perHour int, rep *Report) error {
	var done bool
	err := s.Pool.QueryRow(ctx, `select exists (select 1 from edge_request_days where day = $1 and sampled_at is not null)`, d).Scan(&done)
	if err != nil || done {
		return err
	}
	var exists bool
	if err := s.Pool.QueryRow(ctx, `select to_regclass($1) is not null`, name).Scan(&exists); err != nil || !exists {
		return err
	}
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, fmt.Sprintf(`create temp table thin on commit drop as
		select id, row_number() over pick as rn, count(*) over grp as n, sum(w) over grp as total
		from %s window grp as (partition by service_env_id, date_trunc('hour', ts)), pick as (grp order by random())`, name)); err != nil {
		return err
	}
	tag, err := tx.Exec(ctx, fmt.Sprintf(`delete from %s e using thin t where e.id = t.id and t.n > $1 and t.rn > $1`, name), perHour)
	if err != nil {
		return err
	}
	// The kept rows of a thinned group share its total weight: each gets total / kept, and the first (total mod kept)
	// one more, so the sum is exact.
	if _, err := tx.Exec(ctx, fmt.Sprintf(`update %s e set w = (t.total / $1)::int + case when t.rn <= t.total %% $1 then 1 else 0 end
		from thin t where e.id = t.id and t.n > $1 and t.rn <= $1`, name), perHour); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `insert into edge_request_days (day, sampled_at) values ($1, now())
		on conflict (day) do update set sampled_at = excluded.sampled_at`, d); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	rep.Sampled++
	rep.Thinned += tag.RowsAffected()
	return nil
}
