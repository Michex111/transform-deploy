package requestlog

import (
	"context"
	"time"
)

// Share is one router's or host's part of the requests.
type Share struct {
	Name     string
	Requests int64
	Share    float64
}

// StaticFile is one of the most served static files.
type StaticFile struct {
	Path            string
	Requests, Bytes int64
}

// CdnSummary is the CDN overview of a range, in 12 buckets.
type CdnSummary struct {
	Routers, Hosts                      []Share
	Total, Errors                       int64
	TTFBP90                             float64
	Series, ErrorSeries                 [12]int64
	TTFB                                [12]float64
	Hits, Misses, Bypasses              int64
	HitSeries, MissSeries, BypassSeries [12]int64
	StaticRequests, StaticBytes         int64
	StaticSeries                        [12]int64
	Top                                 []StaticFile
}

// staticPath is what counts as a static file: a path ending in an extension (the dashboard's test).
const staticPath = `path ~* '\.[a-z0-9]{2,5}$'`

// CdnSummary reads the overview of one service environment's traffic.
func (s *Store) CdnSummary(ctx context.Context, sc Scope, from, to time.Time) (CdnSummary, error) {
	out := CdnSummary{Routers: []Share{}, Hosts: []Share{}, Top: []StaticFile{}}
	if sc.ServiceEnvIDs != nil && len(sc.ServiceEnvIDs) == 0 {
		return out, nil
	}
	twelfth := to.Sub(from).Seconds() / 12
	args := []any{sc.OrgID, sc.envs(), from, to, twelfth}
	rows, err := s.Pool.Query(ctx, `select least(floor(extract(epoch from ts - $3) / $5)::int, 11), sum(w),
		sum(w) filter (where status >= 500), sum(w) filter (where cache = 'HIT'), sum(w) filter (where cache = 'MISS'),
		sum(w) filter (where cache = 'BYPASS'), sum(w) filter (where `+staticPath+`),
		coalesce(percentile_disc(0.9) within group (order by ttfb_ms), 0)
		from edge_requests where `+where+` group by 1`, args...)
	if err != nil {
		return out, err
	}
	for rows.Next() {
		var b int
		var v [6]*int64
		var p90 int32
		if err := rows.Scan(&b, &v[0], &v[1], &v[2], &v[3], &v[4], &v[5], &p90); err != nil {
			rows.Close()
			return out, err
		}
		if b < 0 || b > 11 {
			continue
		}
		out.Series[b], out.ErrorSeries[b] = z(v[0]), z(v[1])
		out.HitSeries[b], out.MissSeries[b], out.BypassSeries[b], out.StaticSeries[b] = z(v[2]), z(v[3]), z(v[4]), z(v[5])
		out.TTFB[b] = float64(p90)
		out.Total += z(v[0])
		out.Errors += z(v[1])
		out.Hits += z(v[2])
		out.Misses += z(v[3])
		out.Bypasses += z(v[4])
		out.StaticRequests += z(v[5])
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return out, err
	}
	var p90 int32
	if err := s.Pool.QueryRow(ctx, `select coalesce(percentile_disc(0.9) within group (order by ttfb_ms), 0),
		coalesce(sum(bytes_out::numeric * w) filter (where `+staticPath+`), 0)::bigint
		from edge_requests where `+where, args[:4]...).Scan(&p90, &out.StaticBytes); err != nil {
		return out, err
	}
	out.TTFBP90 = float64(p90)
	shares := func(col string) ([]Share, error) {
		rows, err := s.Pool.Query(ctx, `select `+col+`, sum(w) from edge_requests where `+where+` group by 1 order by 2 desc, 1 limit 20`, args[:4]...)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		list := []Share{}
		for rows.Next() {
			var sh Share
			var n *int64
			if err := rows.Scan(&sh.Name, &n); err != nil {
				return nil, err
			}
			sh.Requests = z(n)
			if out.Total > 0 {
				sh.Share = float64(sh.Requests) / float64(out.Total)
			}
			list = append(list, sh)
		}
		return list, rows.Err()
	}
	if out.Routers, err = shares("router"); err != nil {
		return out, err
	}
	if out.Hosts, err = shares("host"); err != nil {
		return out, err
	}
	rows, err = s.Pool.Query(ctx, `select path, sum(w), sum(bytes_out::numeric * w)::bigint from edge_requests where `+where+` and `+staticPath+`
		group by 1 order by 3 desc, 1 limit 5`, args[:4]...)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var f StaticFile
		var n, b *int64
		if err := rows.Scan(&f.Path, &n, &b); err != nil {
			return out, err
		}
		f.Requests, f.Bytes = z(n), z(b)
		out.Top = append(out.Top, f)
	}
	return out, rows.Err()
}
