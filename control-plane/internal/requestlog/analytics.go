package requestlog

import (
	"context"
	"fmt"
	"math"
	"slices"
	"strconv"
	"time"
)

// Web Analytics from the request log, with the dashboard's definitions (web/src/lib/analytics.ts): a page view is a GET
// for a page (not a file) that succeeded, from something that is not a bot or curl; a visitor is a client address with
// its browser; a session is one visitor on one day, and a bounce is a session of one page view.

// isView is the SQL condition for a page view.
const isView = `method = 'GET' and status < 400 and bot_name = '' and ua not like 'curl%' and path !~* '\.[a-z0-9]{2,5}$' and path <> '/healthz'`

const visitorExpr = `coalesce(host(ip), '') || '|' || ua`

const osExpr = `(case when ua ~ 'iPhone|iPad' then 'iOS' when ua ~ 'Android' then 'Android' when ua ~ 'Windows' then 'Windows'
	when ua ~ 'Mac OS X' then 'macOS' when ua ~ 'Linux' then 'Linux' else 'Other' end)`

// AnalyticsDimensions are the cards of the Analytics page, with the SQL that gives each one's value.
var AnalyticsDimensions = map[string]string{
	"page":         "path",
	"route":        "route",
	"hostname":     "host",
	"referrer":     `coalesce(nullif(regexp_replace(regexp_replace(referrer, '^https?://(www\.)?', ''), '/$', ''), ''), 'Direct')`,
	"utm_source":   "utm_source",
	"utm_medium":   "utm_medium",
	"utm_campaign": "utm_campaign",
	"utm_term":     "utm_term",
	"utm_content":  "utm_content",
	"country":      "country",
	"browser": `(case when ua ~ 'Firefox/' then 'Firefox' when ua ~ 'Edg/' then 'Edge' when ua ~ 'Chrome/' then 'Chrome'
		when ua ~ 'Safari/' then 'Safari' else 'Other' end)`,
	"os": osExpr,
	"device": `(case when ua ~ 'iPhone|Android.*Mobile|Mobile' then 'Mobile' when ua ~ 'iPad|Tablet' then 'Tablet'
		when ` + osExpr + ` = 'Other' then 'Other' else 'Desktop' end)`,
}

// AnalyticsDimensionOrder is the dashboard's order of the cards.
var AnalyticsDimensionOrder = []string{"page", "route", "hostname", "referrer", "utm_source", "utm_medium", "utm_campaign", "utm_term",
	"utm_content", "country", "device", "browser", "os"}

// Kpis are the three numbers of the Analytics page.
type Kpis struct {
	Visitors, PageViews int64
	BounceRate          float64
}

// KpiBucket is one step of the series.
type KpiBucket struct {
	T int64
	Kpis
}

// AnalyticsRow is one value of a card.
type AnalyticsRow struct {
	Key      string
	Visitors int64
}

// Analytics is the Analytics page over a range.
type Analytics struct {
	From, To         time.Time
	Totals, Previous Kpis
	Series           []KpiBucket
	Rows             map[string][]AnalyticsRow
}

// Analytics reads one service environment's page views from since on (nothing before it counts), with every filter
// `dimension = value`.
func (s *Store) Analytics(ctx context.Context, sc Scope, from, to, since time.Time, filters []Filter) (Analytics, error) {
	out := Analytics{From: from, To: to, Rows: map[string][]AnalyticsRow{}}
	for _, d := range AnalyticsDimensionOrder {
		out.Rows[d] = []AnalyticsRow{}
	}
	step := time.Duration(max(1, math.Ceil(to.Sub(from).Hours()/24))) * time.Hour
	n := int(math.Ceil(float64(to.Sub(from)) / float64(step)))
	out.Series = make([]KpiBucket, n)
	for i := range out.Series {
		out.Series[i].T = from.Add(time.Duration(i) * step).Unix()
	}
	if sc.ServiceEnvIDs != nil && len(sc.ServiceEnvIDs) == 0 {
		return out, nil
	}
	cond := ""
	var fargs []any
	for _, f := range filters {
		e, ok := AnalyticsDimensions[f.Dim]
		if !ok {
			return out, fmt.Errorf("requestlog: unknown dimension %q", f.Dim)
		}
		fargs = append(fargs, f.Value)
		cond += " and " + e + " = $" + strconv.Itoa(5+len(fargs))
	}
	// $5 is since; filters follow.
	views := func(extra string) string {
		return `from edge_requests where ` + where + ` and ts >= $5 and ` + isView + cond + extra
	}
	args := func(f, t time.Time, more ...any) []any {
		a := append([]any{sc.OrgID, sc.envs(), f, t, since}, fargs...)
		return append(a, more...)
	}
	kpis := func(f, t time.Time) (Kpis, error) {
		var k Kpis
		var pv, visitors, sessions, bounces *int64
		err := s.Pool.QueryRow(ctx, `with v as (select `+visitorExpr+` as who, date_trunc('day', ts) as day, w `+views("")+`),
			sess as (select who, day, sum(w) as views from v group by 1, 2)
			select (select sum(w) from v), (select count(distinct who) from v), (select count(*) from sess),
			(select count(*) from sess where views = 1)`, args(f, t)...).Scan(&pv, &visitors, &sessions, &bounces)
		if err != nil {
			return k, err
		}
		k.PageViews, k.Visitors = z(pv), z(visitors)
		if z(sessions) > 0 {
			k.BounceRate = float64(z(bounces)) / float64(z(sessions))
		}
		return k, nil
	}
	var err error
	if out.Totals, err = kpis(from, to); err != nil {
		return out, err
	}
	if out.Previous, err = kpis(from.Add(-to.Sub(from)), from); err != nil {
		return out, err
	}
	sa := args(from, to, step.Seconds(), n)
	stepArg, nArg := "$"+strconv.Itoa(len(sa)-1), "$"+strconv.Itoa(len(sa))
	rows, err := s.Pool.Query(ctx, `with v as (select least(floor(extract(epoch from ts - $3) / `+stepArg+`)::int, `+nArg+` - 1) as b,
			`+visitorExpr+` as who, date_trunc('day', ts) as day, w `+views("")+`),
		sess as (select b, who, day, sum(w) as views from v group by 1, 2, 3)
		select b, sum(views), count(distinct who), count(*), count(*) filter (where views = 1) from sess group by b`, sa...)
	if err != nil {
		return out, err
	}
	for rows.Next() {
		var b int
		var pv, visitors, sessions, bounces *int64
		if err := rows.Scan(&b, &pv, &visitors, &sessions, &bounces); err != nil {
			rows.Close()
			return out, err
		}
		if b < 0 || b >= n {
			continue
		}
		k := &out.Series[b].Kpis
		k.PageViews, k.Visitors = z(pv), z(visitors)
		if z(sessions) > 0 {
			k.BounceRate = float64(z(bounces)) / float64(z(sessions))
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return out, err
	}
	for _, d := range AnalyticsDimensionOrder {
		skip := ""
		if slices.Contains([]string{"utm_source", "utm_medium", "utm_campaign", "utm_term", "utm_content"}, d) {
			skip = " and " + AnalyticsDimensions[d] + " <> ''" // a visit without the parameter is not a row
		}
		rows, err := s.Pool.Query(ctx, `select k, count(distinct who) from (select `+AnalyticsDimensions[d]+` as k, `+visitorExpr+` as who `+views(skip)+`) q
			group by k order by 2 desc, k limit 10`, args(from, to)...)
		if err != nil {
			return out, err
		}
		for rows.Next() {
			var r AnalyticsRow
			if err := rows.Scan(&r.Key, &r.Visitors); err != nil {
				rows.Close()
				return out, err
			}
			out.Rows[d] = append(out.Rows[d], r)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return out, err
		}
	}
	return out, nil
}
