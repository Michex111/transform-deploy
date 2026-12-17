package logstore

import (
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"time"

	"github.com/google/uuid"
)

// Retention says how many days of logs an organization keeps. found=false means the organization
// no longer exists. A negative number of days keeps everything.
type Retention func(ctx context.Context, org uuid.UUID) (days int, found bool, err error)

// Report is what one run of Maintain did.
type Report struct {
	Made     int // partitions created
	Archived int // organization-days written to object storage
	Deleted  int // organization-days removed
	Dropped  int // partitions dropped
}

var rePartition = regexp.MustCompile(`^runtime_logs_(\d{8})$`)

// MinRetention is the shortest any plan keeps logs for, and so how old a day must be before
// Maintain looks at it.
const MinRetention = 24 * time.Hour

// Maintain makes the partitions for today and the days ahead, and expires the days that are over for
// every organization that has lines in them: archives them (when an Archive is set), deletes them, and
// drops the partition once it is empty. Replicas may all call it; only one works at a time.
func (s *Store) Maintain(ctx context.Context, retention Retention) (Report, error) {
	var rep Report
	conn, err := s.Pool.Acquire(ctx)
	if err != nil {
		return rep, err
	}
	defer conn.Release()
	var got bool
	if err := conn.QueryRow(ctx, `select pg_try_advisory_lock(hashtext('runtime_logs_maintenance'))`).Scan(&got); err != nil {
		return rep, err
	}
	if !got {
		return rep, nil // another replica is on it
	}
	defer func() {
		_, _ = conn.Exec(context.WithoutCancel(ctx), `select pg_advisory_unlock(hashtext('runtime_logs_maintenance'))`)
	}()

	now := s.now()
	for i := range 3 {
		d := day(now).AddDate(0, 0, i)
		s.mu.Lock()
		known := s.made[partitionName(d)]
		s.mu.Unlock()
		if err := s.ensure(ctx, d); err != nil {
			return rep, err
		}
		if !known {
			rep.Made++
		}
	}

	rows, err := conn.Query(ctx, `select c.relname from pg_class c join pg_inherits i on i.inhrelid = c.oid
		join pg_class p on p.oid = i.inhparent where p.relname = 'runtime_logs' order by c.relname`)
	if err != nil {
		return rep, err
	}
	var names []string
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			rows.Close()
			return rep, err
		}
		names = append(names, n)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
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
		if end.After(now.Add(-MinRetention)) {
			continue // not over for even the shortest plan
		}
		r, err := s.expireDay(ctx, name, d, end, now, retention)
		rep.Archived += r.Archived
		rep.Deleted += r.Deleted
		rep.Dropped += r.Dropped
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", name, err))
		}
	}
	return rep, errors.Join(errs...)
}

func (s *Store) expireDay(ctx context.Context, name string, d, end, now time.Time, retention Retention) (Report, error) {
	var rep Report
	// The partition name matched rePartition, so it is safe to put in a statement.
	orgRows, err := s.Pool.Query(ctx, `select distinct org_id from `+name)
	if err != nil {
		return rep, err
	}
	var orgs []uuid.UUID
	for orgRows.Next() {
		var o uuid.UUID
		if err := orgRows.Scan(&o); err != nil {
			orgRows.Close()
			return rep, err
		}
		orgs = append(orgs, o)
	}
	orgRows.Close()
	if err := orgRows.Err(); err != nil {
		return rep, err
	}
	var errs []error
	for _, org := range orgs {
		days, found, err := retention(ctx, org)
		if err != nil {
			errs = append(errs, fmt.Errorf("retention of %s: %w", org, err))
			continue
		}
		if found && days < 0 {
			continue // keeps everything
		}
		if found && end.After(now.Add(-time.Duration(days)*24*time.Hour)) {
			continue // this day is still inside its window
		}
		if found && s.Archive != nil {
			if err := s.archive(ctx, name, org, d); err != nil {
				errs = append(errs, fmt.Errorf("archive %s: %w", org, err))
				continue // nothing is deleted that was not saved
			}
			rep.Archived++
		}
		if _, err := s.Pool.Exec(ctx, `delete from `+name+` where org_id = $1`, org); err != nil {
			errs = append(errs, err)
			continue
		}
		rep.Deleted++
	}
	if len(errs) > 0 {
		return rep, errors.Join(errs...)
	}
	var left bool
	if err := s.Pool.QueryRow(ctx, `select exists (select 1 from `+name+`)`).Scan(&left); err != nil {
		return rep, err
	}
	if !left {
		if _, err := s.Pool.Exec(ctx, `drop table `+name); err != nil {
			return rep, err
		}
		s.forget()
		rep.Dropped++
	}
	return rep, nil
}

// archive writes each service environment's lines of a day to object storage as gzipped
// newline-delimited JSON: logs/<org>/runtime/<service env>/<date>.ndjson.gz.
func (s *Store) archive(ctx context.Context, partition string, org uuid.UUID, d time.Time) error {
	rows, err := s.Pool.Query(ctx, `select distinct service_env_id from `+partition+` where org_id = $1`, org)
	if err != nil {
		return err
	}
	var envs []uuid.UUID
	for rows.Next() {
		var e uuid.UUID
		if err := rows.Scan(&e); err != nil {
			rows.Close()
			return err
		}
		envs = append(envs, e)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, env := range envs {
		key := fmt.Sprintf("logs/%s/runtime/%s/%s.ndjson.gz", org, env, d.Format("2006-01-02"))
		pr, pw := io.Pipe()
		go func() { pw.CloseWithError(s.writeArchive(ctx, pw, partition, org, env)) }()
		err := s.Archive.Put(ctx, key, pr, 0)
		_ = pr.CloseWithError(err) // lets the writer stop if Put gave up early
		if err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) writeArchive(ctx context.Context, w io.Writer, partition string, org, env uuid.UUID) error {
	rows, err := s.Pool.Query(ctx, `select instance, stream, ts, line from `+partition+
		` where org_id = $1 and service_env_id = $2 order by ts, id`, org, env)
	if err != nil {
		return err
	}
	defer rows.Close()
	zw := gzip.NewWriter(w)
	enc := json.NewEncoder(zw)
	for rows.Next() {
		var instance int32
		var stream int16
		var ts time.Time
		var line string
		if err := rows.Scan(&instance, &stream, &ts, &line); err != nil {
			return err
		}
		if err := enc.Encode(map[string]any{"ts": ts.UTC().Format(time.RFC3339Nano), "stream": Stream(stream).String(), "instance": instance, "line": line}); err != nil {
			return err
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	return zw.Close()
}
