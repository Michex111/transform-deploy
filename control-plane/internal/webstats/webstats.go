// Package webstats is Speed Insights: the timings browsers report (FCP, LCP, INP, CLS, TTFB), judged against the
// dashboard's thresholds and blended into the Real Experience Score (web/src/lib/insights.ts), and the beacon the
// routers serve to collect them.
package webstats

import (
	"math"
	"slices"
	"sort"
	"time"
)

// Metrics are what a report holds, without the score (res).
var Metrics = []string{"fcp", "lcp", "inp", "cls", "ttfb"}

// AllMetrics include the score, in the dashboard's order.
var AllMetrics = []string{"res", "fcp", "lcp", "inp", "cls", "ttfb"}

// Percentiles a page may ask for.
var Percentiles = []int{75, 90, 95, 99}

type def struct{ good, poor, weight float64 }

var defs = map[string]def{
	"fcp": {1800, 3000, 0.15}, "lcp": {2500, 4000, 0.3}, "inp": {200, 500, 0.3}, "cls": {0.1, 0.25, 0.15}, "ttfb": {800, 1800, 0.1},
}

// ScoreOf scores one value: 90 to 100 good, 50 to 90 needs improvement, under 50 poor, linear inside each band.
func ScoreOf(m string, v float64) float64 {
	d := defs[m]
	switch {
	case v <= d.good:
		return math.Round(100 - 10*(v/d.good))
	case v <= d.poor:
		return math.Round(90 - 40*((v-d.good)/(d.poor-d.good)))
	}
	return math.Max(0, math.Round(50-50*((v-d.poor)/d.poor)))
}

// RESOf blends the scores of the values present; a metric a report lacks (no interaction, no INP) leaves its weight
// to the others.
func RESOf(v map[string]float64) float64 {
	var sum, weights float64
	for _, m := range Metrics {
		x, ok := v[m]
		if !ok {
			continue
		}
		sum += defs[m].weight * ScoreOf(m, x)
		weights += defs[m].weight
	}
	if weights == 0 {
		return 0
	}
	return math.Round(sum / weights)
}

// Rating is good, ni (needs improvement) or poor.
func Rating(score float64) string {
	switch {
	case score >= 90:
		return "good"
	case score >= 50:
		return "ni"
	}
	return "poor"
}

// Report is one page view's timings.
type Report struct {
	T                    time.Time
	Route, Path, Country string
	Values               map[string]float64 // only the measured ones
}

func (r Report) value(m string) (float64, bool) {
	if m == "res" {
		if len(r.Values) == 0 {
			return 0, false
		}
		return RESOf(r.Values), true
	}
	v, ok := r.Values[m]
	return v, ok
}

// percentile is the value pct percent of the reports are at or under.
func percentile(xs []float64, pct int) float64 {
	if len(xs) == 0 {
		return 0
	}
	sort.Float64s(xs)
	i := int(math.Ceil(float64(len(xs))*float64(pct)/100)) - 1
	return xs[min(max(i, 0), len(xs)-1)]
}

// metricAt is a metric over some reports: the percentile of each value, and for the score the blend of the
// percentiles (as the dashboard draws it).
func metricAt(rs []Report, m string, pct int) (float64, bool) {
	if m == "res" {
		vals := map[string]float64{}
		for _, x := range Metrics {
			if v, ok := metricAt(rs, x, pct); ok {
				vals[x] = v
			}
		}
		if len(vals) == 0 {
			return 0, false
		}
		return RESOf(vals), true
	}
	var xs []float64
	for _, r := range rs {
		if v, ok := r.Values[m]; ok {
			xs = append(xs, v)
		}
	}
	if len(xs) == 0 {
		return 0, false
	}
	return percentile(xs, pct), true
}

func scoreFor(m string, v float64) float64 {
	if m == "res" {
		return math.Round(v)
	}
	return ScoreOf(m, v)
}

// MetricSummary is one metric's card.
type MetricSummary struct {
	ID             string
	Value, Score   float64
	Good, NI, Poor float64 // shares of the reports
}

// Row is one route, path or country.
type Row struct {
	Key          string
	Value, Score float64
	Samples      int64
}

// Point is one step of the chosen metric's series; Value is nil where there were no reports.
type Point struct {
	T     int64
	Value *float64
}

// Summary is the Speed Insights page.
type Summary struct {
	Samples                  int64
	Metrics                  []MetricSummary
	Series                   []Point
	Routes, Paths, Countries []Row
}

// Summarize computes the page for one metric and percentile over a range.
func Summarize(rs []Report, metric string, pct int, from, to time.Time) Summary {
	out := Summary{Samples: int64(len(rs)), Routes: []Row{}, Paths: []Row{}, Countries: []Row{}}
	for _, m := range AllMetrics {
		ms := MetricSummary{ID: m}
		if v, ok := metricAt(rs, m, pct); ok {
			ms.Value, ms.Score = v, scoreFor(m, v)
		}
		var n float64
		for _, r := range rs {
			v, ok := r.value(m)
			if !ok {
				continue
			}
			n++
			switch Rating(scoreFor(m, v)) {
			case "good":
				ms.Good++
			case "ni":
				ms.NI++
			default:
				ms.Poor++
			}
		}
		if n > 0 {
			ms.Good, ms.NI, ms.Poor = ms.Good/n, ms.NI/n, ms.Poor/n
		}
		out.Metrics = append(out.Metrics, ms)
	}
	step := time.Duration(max(1, math.Ceil(to.Sub(from).Hours()/24))) * time.Hour
	count := int(math.Ceil(float64(to.Sub(from)) / float64(step)))
	buckets := make([][]Report, count)
	for _, r := range rs {
		b := min(count-1, int(r.T.Sub(from)/step))
		if b >= 0 {
			buckets[b] = append(buckets[b], r)
		}
	}
	for i := range count {
		p := Point{T: from.Add(time.Duration(i) * step).Unix()}
		if v, ok := metricAt(buckets[i], metric, pct); ok {
			p.Value = &v
		}
		out.Series = append(out.Series, p)
	}
	group := func(key func(Report) string) []Row {
		g := map[string][]Report{}
		for _, r := range rs {
			g[key(r)] = append(g[key(r)], r)
		}
		rows := make([]Row, 0, len(g))
		for k, list := range g {
			v, _ := metricAt(list, metric, pct)
			rows = append(rows, Row{Key: k, Value: v, Score: scoreFor(metric, v), Samples: int64(len(list))})
		}
		slices.SortFunc(rows, func(a, b Row) int {
			if a.Samples != b.Samples {
				return int(b.Samples - a.Samples)
			}
			if a.Key < b.Key {
				return -1
			}
			return 1
		})
		return rows
	}
	out.Routes = group(func(r Report) string { return r.Route })
	out.Paths = group(func(r Report) string { return r.Path })
	out.Countries = group(func(r Report) string { return r.Country })
	return out
}
