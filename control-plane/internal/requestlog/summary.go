package requestlog

import (
	"context"
	"fmt"
	"math"
	"slices"
	"time"

	"github.com/google/uuid"
)

// Dimensions are what records can be grouped and filtered by, with the SQL expression that gives each one's value as
// text (what the dashboard's dimValue compares: a bot is its name or "", a status its code, a missing referrer is
// "Direct", a service its id until the caller names it).
var Dimensions = map[string]string{
	"route":    "route",
	"path":     "path",
	"host":     "host",
	"method":   "method",
	"status":   "status::text",
	"ip":       "coalesce(host(ip), '')",
	"country":  "country",
	"as_name":  "as_name",
	"ua":       "ua",
	"bot":      "bot_name",
	"referrer": "coalesce(nullif(referrer, ''), 'Direct')",
	"router":   "router",
	"cache":    "cache",
	"service":  "service_env_id::text",
}

// Scope is whose requests a read covers. ServiceEnvIDs nil means every service environment of the organization; an
// empty, non-nil list means none.
type Scope struct {
	OrgID         uuid.UUID
	ServiceEnvIDs []uuid.UUID
}

func (sc Scope) envs() any {
	if sc.ServiceEnvIDs == nil {
		return nil
	}
	return sc.ServiceEnvIDs
}

// Step is the width of one of the 48 buckets a range is drawn with: whole minutes, at least one.
func Step(from, to time.Time) time.Duration {
	n := math.Ceil(to.Sub(from).Seconds() / 48 / 60)
	return time.Duration(max(1, n)) * time.Minute
}

// Buckets is how many steps cover the range.
func Buckets(from, to time.Time, step time.Duration) int {
	return int(math.Ceil(float64(to.Sub(from)) / float64(step)))
}

// Bucket is one step of the request series.
type Bucket struct {
	T                                int64 // Unix seconds, the bucket's start
	Requests, S2xx, S3xx, S4xx, S5xx int64
	Hit, Miss, Bypass                int64
	BytesOut, BytesIn                int64
}

// GroupRow is one value of the grouped dimension.
type GroupRow struct {
	Key                                    string
	Requests, Errors, Cached, Miss, Bypass int64
	BytesOut, BytesIn                      int64
	P75MS                                  float64
	Series                                 [12]int64
}

// Summary is the request series over a range and the biggest values of one dimension.
type Summary struct {
	From, To time.Time
	Step     time.Duration
	Total    int64
	Series   []Bucket
	Group    string
	Groups   []GroupRow
}

const where = `org_id = $1 and ($2::uuid[] is null or service_env_id = any($2)) and ts >= $3 and ts < $4`

// Summary reads the series and the top `limit` values of `group` (one of Dimensions).
func (s *Store) Summary(ctx context.Context, sc Scope, from, to time.Time, group string, limit int) (Summary, error) {
	expr, ok := Dimensions[group]
	if !ok {
		return Summary{}, fmt.Errorf("requestlog: unknown dimension %q", group)
	}
	step := Step(from, to)
	n := Buckets(from, to, step)
	out := Summary{From: from, To: to, Step: step, Group: group, Series: make([]Bucket, n), Groups: []GroupRow{}}
	for i := range out.Series {
		out.Series[i].T = from.Add(time.Duration(i) * step).Unix()
	}
	if sc.ServiceEnvIDs != nil && len(sc.ServiceEnvIDs) == 0 {
		return out, nil
	}
	rows, err := s.Pool.Query(ctx, `select least(floor(extract(epoch from ts - $3) / $5)::int, $6 - 1) as b,
		sum(w), sum(w) filter (where status < 300), sum(w) filter (where status >= 300 and status < 400),
		sum(w) filter (where status >= 400 and status < 500), sum(w) filter (where status >= 500),
		sum(w) filter (where cache = 'HIT'), sum(w) filter (where cache = 'MISS'), sum(w) filter (where cache = 'BYPASS'),
		sum(bytes_out::numeric * w)::bigint, sum(bytes_in::numeric * w)::bigint
		from edge_requests where `+where+` group by 1`, sc.OrgID, sc.envs(), from, to, step.Seconds(), n)
	if err != nil {
		return out, err
	}
	for rows.Next() {
		var b int
		var v [10]*int64
		if err := rows.Scan(&b, &v[0], &v[1], &v[2], &v[3], &v[4], &v[5], &v[6], &v[7], &v[8], &v[9]); err != nil {
			rows.Close()
			return out, err
		}
		if b < 0 || b >= n {
			continue
		}
		bk := &out.Series[b]
		bk.Requests, bk.S2xx, bk.S3xx, bk.S4xx, bk.S5xx = z(v[0]), z(v[1]), z(v[2]), z(v[3]), z(v[4])
		bk.Hit, bk.Miss, bk.Bypass, bk.BytesOut, bk.BytesIn = z(v[5]), z(v[6]), z(v[7]), z(v[8]), z(v[9])
		out.Total += bk.Requests
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return out, err
	}

	// The dimension's expression comes from the fixed Dimensions map, never from the caller's text.
	rows, err = s.Pool.Query(ctx, `select k, sum(w), sum(w) filter (where status >= 500), sum(w) filter (where cache = 'HIT'),
		sum(w) filter (where cache = 'MISS'), sum(w) filter (where cache = 'BYPASS'),
		sum(bytes_out::numeric * w)::bigint, sum(bytes_in::numeric * w)::bigint,
		percentile_disc(0.75) within group (order by ms)
		from (select `+expr+` as k, w, status, cache, bytes_out, bytes_in, ms from edge_requests where `+where+`) q
		group by k order by 2 desc, k limit $5`, sc.OrgID, sc.envs(), from, to, limit)
	if err != nil {
		return out, err
	}
	index := map[string]int{}
	for rows.Next() {
		var g GroupRow
		var v [7]*int64
		var p75 *int32
		if err := rows.Scan(&g.Key, &v[0], &v[1], &v[2], &v[3], &v[4], &v[5], &v[6], &p75); err != nil {
			rows.Close()
			return out, err
		}
		g.Requests, g.Errors, g.Cached, g.Miss, g.Bypass, g.BytesOut, g.BytesIn = z(v[0]), z(v[1]), z(v[2]), z(v[3]), z(v[4]), z(v[5]), z(v[6])
		if p75 != nil {
			g.P75MS = float64(*p75)
		}
		index[g.Key] = len(out.Groups)
		out.Groups = append(out.Groups, g)
	}
	rows.Close()
	if err := rows.Err(); err != nil || len(out.Groups) == 0 {
		return out, err
	}
	keys := make([]string, 0, len(index))
	for k := range index {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	twelfth := to.Sub(from).Seconds() / 12
	rows, err = s.Pool.Query(ctx, `select k, least(floor(extract(epoch from ts - $3) / $5)::int, 11), sum(w)
		from (select `+expr+` as k, ts, w from edge_requests where `+where+`) q
		where k = any($6) group by 1, 2`, sc.OrgID, sc.envs(), from, to, twelfth, keys)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var k string
		var b int
		var v *int64
		if err := rows.Scan(&k, &b, &v); err != nil {
			return out, err
		}
		if i, ok := index[k]; ok && b >= 0 && b < 12 {
			out.Groups[i].Series[b] = z(v)
		}
	}
	return out, rows.Err()
}

func z(v *int64) int64 {
	if v == nil {
		return 0
	}
	return *v
}
