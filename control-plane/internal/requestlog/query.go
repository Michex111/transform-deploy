package requestlog

import (
	"context"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"transform-deploy/control-plane/internal/rules"
)

// Metric is what the Query page can chart, and how it may be combined over a bucket (web/src/lib/observability.ts).
type Metric struct {
	ID   string
	Aggs []string
	// value is the SQL for one record's number; count metrics are summed with the weight.
	value string
}

// Metrics are the query metrics, in the dashboard's order.
var Metrics = []Metric{
	{ID: "requests", Aggs: []string{"sum"}, value: "w"},
	{ID: "errors", Aggs: []string{"sum"}, value: "(case when status >= 500 then w else 0 end)"},
	{ID: "latency", Aggs: []string{"avg", "p75", "p95", "p99", "max", "min"}, value: "ms"},
	{ID: "bytes_out", Aggs: []string{"sum"}, value: "bytes_out::numeric * w"},
	{ID: "bytes_in", Aggs: []string{"sum"}, value: "bytes_in::numeric * w"},
	{ID: "cache_hits", Aggs: []string{"sum"}, value: "(case when cache = 'HIT' then w else 0 end)"},
}

// MetricOf finds a metric.
func MetricOf(id string) (Metric, bool) {
	for _, m := range Metrics {
		if m.ID == id {
			return m, true
		}
	}
	return Metric{}, false
}

// Query is one query of the Query page.
type Query struct {
	Metric, Agg string
	By          []string
	Filter      rules.Groups
}

// QueryError is what is wrong with a query, in the dashboard's words, or "".
func QueryError(q Query) string {
	m, ok := MetricOf(q.Metric)
	if !ok {
		return "Unknown metric."
	}
	if !slices.Contains(m.Aggs, q.Agg) {
		return fmt.Sprintf("%s cannot be combined with “%s”.", metricLabel(q.Metric), q.Agg)
	}
	if len(q.By) > 3 {
		return "Break results down by at most three things."
	}
	for _, d := range q.By {
		if _, ok := Dimensions[d]; !ok {
			return "“" + d + "” is not something results can be broken down by."
		}
	}
	if e := rules.FilterError(q.Filter, rules.QueryAttrs); e != "" {
		return e
	}
	return ""
}

func metricLabel(id string) string {
	return map[string]string{"requests": "Requests Count", "errors": "Error Count (5xx)", "latency": "Response Time",
		"bytes_out": "Data Transfer Out", "bytes_in": "Data Transfer In", "cache_hits": "Cache Hits"}[id]
}

// QueryRow is one combination of the breakdown's values.
type QueryRow struct {
	Key    map[string]string
	Total  float64
	Values []float64
}

// QueryResult is a query's answer over a range.
type QueryResult struct {
	From, To time.Time
	Step     time.Duration
	TS       []int64
	Rows     []QueryRow
}

// MaxQueryRows is how many rows a query answers, largest first.
const MaxQueryRows = 50

// aggregate is the SQL that combines a metric's values.
func aggregate(m Metric, agg string) string {
	switch agg {
	case "sum":
		return "coalesce(sum(" + m.value + "), 0)::float8"
	case "avg":
		return "coalesce(sum(" + m.value + "::numeric * w) / nullif(sum(w), 0), 0)::float8"
	case "min":
		return "coalesce(min(" + m.value + "), 0)::float8"
	case "max":
		return "coalesce(max(" + m.value + "), 0)::float8"
	case "p75", "p95", "p99":
		f, _ := strconv.Atoi(agg[1:])
		return fmt.Sprintf("coalesce(percentile_cont(%.2f) within group (order by %s), 0)::float8", float64(f)/100, m.value)
	}
	return "0::float8"
}

// filterSQL turns conditions into SQL over the fixed dimension expressions; values become parameters.
func filterSQL(g rules.Groups, args *[]any) string {
	param := func(v any) string { *args = append(*args, v); return "$" + strconv.Itoa(len(*args)) }
	var ors []string
	for _, grp := range g {
		if len(grp) == 0 {
			continue
		}
		var ands []string
		for _, c := range grp {
			expr, ok := queryDims[c.Attr]
			if !ok {
				ands = append(ands, "false")
				continue
			}
			list := func() []string {
				var out []string
				for _, v := range strings.Split(c.Value, ",") {
					if v = strings.TrimSpace(v); v != "" {
						out = append(out, v)
					}
				}
				return out
			}
			var sql string
			switch c.Op {
			case "eq":
				sql = expr + " = " + param(c.Value)
			case "neq":
				sql = expr + " <> " + param(c.Value)
			case "in":
				sql = expr + " = any(" + param(list()) + "::text[])"
			case "nin":
				sql = "not (" + expr + " = any(" + param(list()) + "::text[]))"
			case "contains":
				sql = "strpos(" + expr + ", " + param(c.Value) + ") > 0"
			case "ncontains":
				sql = "strpos(" + expr + ", " + param(c.Value) + ") = 0"
			case "starts":
				sql = "starts_with(" + expr + ", " + param(c.Value) + ")"
			case "ends":
				p := param(c.Value)
				sql = "right(" + expr + ", length(" + p + ")) = " + p
			case "regex":
				sql = expr + " ~ " + param(c.Value)
			case "exists":
				sql = expr + " <> ''"
			default:
				sql = "false"
			}
			ands = append(ands, sql)
		}
		ors = append(ors, "("+strings.Join(ands, " and ")+")")
	}
	if len(ors) == 0 {
		return "true"
	}
	return "(" + strings.Join(ors, " or ") + ")"
}

// queryDims are the dimensions as a query names them; the service is its label ("api · production").
var queryDims = func() map[string]string {
	out := map[string]string{}
	for k, v := range Dimensions {
		out[k] = v
	}
	out["service"] = "coalesce(svc.label, r.service_env_id::text)"
	return out
}()

// Run answers a query. labels names the service environments ("api · production"); sc.ServiceEnvIDs is the scope.
func (s *Store) Run(ctx context.Context, sc Scope, labels map[uuid.UUID]string, q Query, from, to time.Time) (QueryResult, error) {
	m, _ := MetricOf(q.Metric)
	step := Step(from, to)
	n := Buckets(from, to, step)
	out := QueryResult{From: from, To: to, Step: step, TS: make([]int64, n), Rows: []QueryRow{}}
	for i := range out.TS {
		out.TS[i] = from.Add(time.Duration(i) * step).Unix()
	}
	if sc.ServiceEnvIDs != nil && len(sc.ServiceEnvIDs) == 0 {
		return out, nil
	}
	ids := make([]uuid.UUID, 0, len(labels))
	names := make([]string, 0, len(labels))
	for id, l := range labels {
		ids, names = append(ids, id), append(names, l)
	}
	args := []any{sc.OrgID, sc.envs(), from, to, ids, names}
	keys := make([]string, len(q.By))
	for i, d := range q.By {
		keys[i] = queryDims[d] + " as k" + strconv.Itoa(i)
	}
	cond := filterSQL(q.Filter, &args)
	agg := aggregate(m, q.Agg)
	// The records in scope, with the service's label; every expression is fixed text, only values are parameters.
	base := `with svc(id, label) as (select * from unnest($5::uuid[], $6::text[])),
		recs as (select r.*` + func() string {
		var b strings.Builder
		for _, k := range keys {
			b.WriteString(", " + k)
		}
		return b.String()
	}() + ` from edge_requests r left join svc on svc.id = r.service_env_id
		where r.org_id = $1 and ($2::uuid[] is null or r.service_env_id = any($2)) and r.ts >= $3 and r.ts < $4 and ` + cond + `)`
	group := make([]string, len(q.By))
	for i := range q.By {
		group[i] = "k" + strconv.Itoa(i)
	}
	sel, grp := "", ""
	if len(group) > 0 {
		sel = strings.Join(group, ", ") + ", "
		grp = " group by " + strings.Join(group, ", ")
	}
	limit := strconv.Itoa(MaxQueryRows)
	totals, err := s.Pool.Query(ctx, base+` select `+sel+agg+` as total, count(*) from recs`+grp+` order by total desc limit `+limit, args...)
	if err != nil {
		return out, err
	}
	index := map[string]int{}
	for totals.Next() {
		vals := make([]any, len(q.By)+2)
		strs := make([]string, len(q.By))
		var total float64
		var count int64
		for i := range strs {
			vals[i] = &strs[i]
		}
		vals[len(q.By)], vals[len(q.By)+1] = &total, &count
		if err := totals.Scan(vals...); err != nil {
			totals.Close()
			return out, err
		}
		if count == 0 {
			continue // no records: a breakdown-less query over nothing has no row
		}
		row := QueryRow{Key: map[string]string{}, Total: clean(total), Values: make([]float64, n)}
		for i, d := range q.By {
			row.Key[d] = strs[i]
		}
		index[strings.Join(strs, "\x00")] = len(out.Rows)
		out.Rows = append(out.Rows, row)
	}
	totals.Close()
	if err := totals.Err(); err != nil || len(out.Rows) == 0 {
		return out, err
	}
	stepArg := len(args) + 1
	args = append(args, step.Seconds(), n)
	buckets, err := s.Pool.Query(ctx, base+` select `+sel+`least(floor(extract(epoch from ts - $3) / $`+strconv.Itoa(stepArg)+`)::int, $`+strconv.Itoa(stepArg+1)+` - 1) as b, `+agg+
		` from recs group by `+sel+`b`, args...)
	if err != nil {
		return out, err
	}
	defer buckets.Close()
	for buckets.Next() {
		vals := make([]any, len(q.By)+2)
		strs := make([]string, len(q.By))
		var b int
		var v float64
		for i := range strs {
			vals[i] = &strs[i]
		}
		vals[len(q.By)], vals[len(q.By)+1] = &b, &v
		if err := buckets.Scan(vals...); err != nil {
			return out, err
		}
		if i, ok := index[strings.Join(strs, "\x00")]; ok && b >= 0 && b < n {
			out.Rows[i].Values[b] = clean(v)
		}
	}
	return out, buckets.Err()
}

func clean(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	return math.Round(v*1000) / 1000
}
