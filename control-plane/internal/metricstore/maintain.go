package metricstore

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// Retention says how many days of metrics an organization keeps. found=false means the organization no
// longer exists. A negative number keeps everything.
type Retention func(ctx context.Context, org uuid.UUID) (days int, found bool, err error)

// Report is what one run of Maintain did.
type Report struct {
	Rolled  int64 // rollup points written
	Expired int64 // points removed
}

// rollWindow is how far back each run looks for points to roll up, so that a run that was missed or a
// late point is still counted. Rolling up is idempotent: a point is rewritten from the same inputs.
const rollWindow = 3 * time.Hour

// Maintain makes the minute and hour rollups from what has arrived and removes what is past its keep. Replicas
// may all call it; only one works at a time.
func (s *Store) Maintain(ctx context.Context, retention Retention) (Report, error) {
	var rep Report
	conn, err := s.Pool.Acquire(ctx)
	if err != nil {
		return rep, err
	}
	defer conn.Release()
	var got bool
	if err := conn.QueryRow(ctx, `select pg_try_advisory_lock(hashtext('metrics_maintenance'))`).Scan(&got); err != nil {
		return rep, err
	}
	if !got {
		return rep, nil
	}
	defer func() {
		_, _ = conn.Exec(context.WithoutCancel(ctx), `select pg_advisory_unlock(hashtext('metrics_maintenance'))`)
	}()
	now := s.now()
	minute, hour := now.Truncate(time.Minute), now.Truncate(time.Hour)

	var errs []error
	exec := func(what, sql string, args ...any) int64 {
		tag, err := conn.Exec(ctx, sql, args...)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", what, err))
			return 0
		}
		return tag.RowsAffected()
	}
	// Only whole minutes and hours are rolled: a point is written when its span is over.
	rep.Rolled += exec("minute rollup of resources", rollResources(ResRaw, ResMinute), minute.Add(-rollWindow), minute)
	rep.Rolled += exec("hour rollup of resources", rollResources(ResMinute, ResHour), hour.Add(-rollWindow), hour)
	rep.Rolled += exec("minute rollup of requests", rollRequests(ResRaw, ResMinute), minute.Add(-rollWindow), minute)
	rep.Rolled += exec("hour rollup of requests", rollRequests(ResMinute, ResHour), hour.Add(-rollWindow), hour)

	for _, table := range []string{"service_metrics", "request_metrics"} {
		rep.Expired += exec("expire raw "+table, `delete from `+table+` where res = 0 and ts < $1`, now.Add(-KeepRaw))
		rep.Expired += exec("expire minutes of "+table, `delete from `+table+` where res = 60 and ts < $1`, now.Add(-KeepMinute))
		orgs, err := conn.Query(ctx, `select distinct org_id from `+table+` where res = 3600`)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		list, err := pgx.CollectRows(orgs, pgx.RowTo[uuid.UUID])
		if err != nil {
			errs = append(errs, err)
			continue
		}
		for _, org := range list {
			days, found, err := retention(ctx, org)
			if err != nil {
				errs = append(errs, fmt.Errorf("retention of %s: %w", org, err))
				continue
			}
			if found && days < 0 {
				continue
			}
			cutoff := now.Add(-time.Duration(max(days, 1)) * 24 * time.Hour)
			if !found {
				cutoff = now.Add(time.Hour) // the organization is gone: everything of it goes
			}
			rep.Expired += exec("expire hours of "+table, `delete from `+table+` where res = 3600 and org_id = $1 and ts < $2`, org, cutoff)
		}
	}
	return rep, errors.Join(errs...)
}

// rollResources makes the points of one resolution from the points of the finer one. Gauges are averaged
// (weighted by how many samples each point stands for), peaks are kept, counters take their last value.
func rollResources(from, to int) string {
	return fmt.Sprintf(`insert into service_metrics (service_env_id, org_id, instance, res, ts, cpu_avg, cpu_max, mem_avg, mem_max, mem_limit, net_rx, net_tx, restarts, samples)
		select service_env_id, org_id, instance, %d, date_bin('%d seconds', ts, '2000-01-01'),
			sum(cpu_avg * samples) / sum(samples), max(cpu_max), (sum(mem_avg::numeric * samples) / sum(samples))::bigint, max(mem_max),
			(array_agg(mem_limit order by ts desc))[1], (array_agg(net_rx order by ts desc))[1], (array_agg(net_tx order by ts desc))[1],
			(array_agg(restarts order by ts desc))[1], sum(samples)
		from service_metrics where res = %d and ts >= $1 and ts < $2
		group by service_env_id, org_id, instance, date_bin('%d seconds', ts, '2000-01-01')
		on conflict (service_env_id, instance, res, ts) do update set cpu_avg = excluded.cpu_avg, cpu_max = excluded.cpu_max,
			mem_avg = excluded.mem_avg, mem_max = excluded.mem_max, mem_limit = excluded.mem_limit, net_rx = excluded.net_rx,
			net_tx = excluded.net_tx, restarts = excluded.restarts, samples = excluded.samples`, to, to, from, to)
}

func rollRequests(from, to int) string {
	return fmt.Sprintf(`insert into request_metrics (service_env_id, org_id, res, ts, c2xx, c3xx, c4xx, c5xx, lat, bytes_in, bytes_out)
		select service_env_id, org_id, %d, date_bin('%d seconds', ts, '2000-01-01'),
			sum(c2xx), sum(c3xx), sum(c4xx), sum(c5xx), sum_bigint_array(lat), sum(bytes_in), sum(bytes_out)
		from request_metrics where res = %d and ts >= $1 and ts < $2
		group by service_env_id, org_id, date_bin('%d seconds', ts, '2000-01-01')
		on conflict (service_env_id, res, ts) do update set c2xx = excluded.c2xx, c3xx = excluded.c3xx, c4xx = excluded.c4xx,
			c5xx = excluded.c5xx, lat = excluded.lat, bytes_in = excluded.bytes_in, bytes_out = excluded.bytes_out`, to, to, from, to)
}
